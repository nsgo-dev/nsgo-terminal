package agent

import (
	"bytes"
	"cmp"
	"math/bits"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// MarkKind mirrors OSC 133 semantic prompt/command boundaries without importing
// UI packages, keeping pkg/agent dependency-light and usable from pkg/server and GUI.
type MarkKind uint8

const (
	MarkPromptStart MarkKind = 1 // OSC 133;A
	MarkInputStart  MarkKind = 2 // OSC 133;B
	MarkOutputStart MarkKind = 3 // OSC 133;C
	MarkCommandEnd  MarkKind = 4 // OSC 133;D
)

const (
	explicitGraceWindow = 15 * time.Second
	progressGraceWindow = 5 * time.Second
	maxRecentBytes      = 2048
)

// Detector fuses explicit OSC 7501 / hook reports, native OSC 9;4 progress,
// OSC 9/777 notifications, OSC 133 command marks, OSC 0/2 title spinners, bell
// signals, and ANSI-stripped PTY output into a single debounced ProgramStatus stream.
type Detector struct {
	mu       sync.Mutex
	onChange func(protocol.ProgramStatus)
	nowFunc  func() time.Time

	activeAgent   Info
	hasAgent      bool
	explicitUntil time.Time
	status        protocol.ProgramStatus
	hasEmitted    bool

	// Lightweight streaming ANSI stripper state for FeedOutput.
	ansiState uint8
	recentBuf []byte
}

// NewDetector creates a Detector that invokes onChange whenever the derived
// ProgramStatus meaningfully changes.
func NewDetector(onChange func(protocol.ProgramStatus)) *Detector {
	return &Detector{
		onChange: onChange,
		nowFunc:  func() time.Time { return time.Now().UTC() },
	}
}

func (d *Detector) now() time.Time {
	if d.nowFunc != nil {
		return d.nowFunc()
	}
	return time.Now().UTC()
}

// ActiveAgent returns the currently detected AI coding agent, if any.
func (d *Detector) ActiveAgent() (Info, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.activeAgent, d.hasAgent
}

// Status returns the current ProgramStatus snapshot.
func (d *Detector) Status() protocol.ProgramStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}

// FeedExplicitStatus ingests an authoritative OSC 7501 or `weft status` hook report.
func (d *Detector) FeedExplicitStatus(st protocol.ProgramStatus) {
	d.mu.Lock()
	now := d.now()
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = now
	}
	clearedNative := false
	if d.nativeCodexLocked() && st.App == "" {
		identity := cmp.Or(st.ID, st.Label)
		info, known := Lookup(identity)
		switch {
		case st.State == protocol.ProgramStateIdle && (identity == "" || (known && info.Kind == KindCodex)):
			// Codex sends a bare clear on exit (or a user clears Codex explicitly).
			// Forget its banner and stale footer before the shell resumes.
			d.activeAgent = Info{}
			d.hasAgent = false
			d.recentBuf = d.recentBuf[:0]
			d.ansiState = ansiGround
			st.ID = ""
			st.Label = ""
			clearedNative = true
		case st.State == protocol.ProgramStateIdle && !known && st.ID != "" && st.Label == "":
			// Dialog-scoped clear (e.g. state=clear:id=dialog-1) clears only the matching
			// dialog without exiting Codex.
			if st.ID != d.status.ID {
				d.mu.Unlock()
				return
			}
			st.App = string(KindCodex)
			st.ID = string(KindCodex)
			st.Label = d.activeAgent.Name
		case known && info.Kind == KindCodex:
			// Native Codex lifecycle takes precedence over legacy `weft status --agent codex` hooks.
			d.mu.Unlock()
			return
		}
	}
	if !clearedNative {
		if identity := cmp.Or(st.App, st.ID, st.Label); identity != "" {
			if info, ok := Lookup(identity); ok {
				d.activeAgent = info
				d.hasAgent = true
				if st.App != "" {
					st.App = string(info.Kind)
				}
				st.ID = cmp.Or(st.ID, string(info.Kind))
				st.Label = cmp.Or(st.Label, info.Name)
			}
		} else if d.hasAgent && st.State != protocol.ProgramStateIdle {
			st.ID = string(d.activeAgent.Kind)
			st.Label = d.activeAgent.Name
		}
	}

	if st.App == string(KindCodex) {
		d.recentBuf = d.recentBuf[:0]
		d.ansiState = ansiGround
	}
	if st.State == protocol.ProgramStateIdle || st.App == string(KindCodex) {
		d.explicitUntil = time.Time{}
	} else {
		d.explicitUntil = now.Add(explicitGraceWindow)
	}
	cb, emit := d.commitLocked(st)
	d.mu.Unlock()
	if emit && cb != nil {
		cb(st)
	}
}

// Native Codex emits a complete lifecycle, including idle and clear. Redraws and keystrokes must not override it when a turn lasts longer than the hook grace window.
func (d *Detector) nativeCodexLocked() bool {
	return d.status.App == string(KindCodex)
}

// FeedOSC9Progress ingests Ghostty/ConEmu OSC 9;4 progress reports emitted
// natively by modern CLIs and coding agents (e.g., Claude Code, Codex).
func (d *Detector) FeedOSC9Progress(st protocol.ProgramStatus) {
	d.mu.Lock()
	if d.nativeCodexLocked() {
		d.mu.Unlock()
		return
	}
	now := d.now()
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = now
	}
	if d.hasAgent {
		if st.ID == "" {
			st.ID = string(d.activeAgent.Kind)
		}
		if st.Label == "" {
			st.Label = d.activeAgent.Name
		}
	}
	if st.State == protocol.ProgramStateIdle {
		// When an active agent clears its progress bar after working, treat it as done
		// unless an explicit hook already reported status.
		if d.hasAgent && d.status.State == protocol.ProgramStateWorking && now.After(d.explicitUntil) {
			st.State = protocol.ProgramStateDone
			st.ID = string(d.activeAgent.Kind)
			st.Label = d.activeAgent.Name
		}
	} else {
		if now.Add(progressGraceWindow).After(d.explicitUntil) {
			d.explicitUntil = now.Add(progressGraceWindow)
		}
	}
	cb, emit := d.commitLocked(st)
	d.mu.Unlock()
	if emit && cb != nil {
		cb(st)
	}
}

// FeedNotification ingests OSC 9 / OSC 777 notifications emitted by agents or tools.
func (d *Detector) FeedNotification(n protocol.TerminalNotification) {
	d.mu.Lock()
	if d.nativeCodexLocked() {
		d.mu.Unlock()
		return
	}
	now := d.now()
	combined := strings.TrimSpace(n.Title + " " + n.Body)
	if info, ok := IdentifyFromTitle(n.Title); ok {
		d.activeAgent = info
		d.hasAgent = true
	} else if info, ok := IdentifyFromText(combined); ok {
		d.activeAgent = info
		d.hasAgent = true
	}
	if now.Before(d.explicitUntil) || (!d.hasAgent && combined == "") {
		d.mu.Unlock()
		return
	}

	lower := strings.ToLower(combined)
	var nextState string
	switch {
	case containsAny(lower,
		"permission", "approval", "approve", "confirm", "waiting for", "needs your",
		"input required", "attention", "action required", "allow",
	):
		nextState = protocol.ProgramStateBlocked
	case containsAny(lower, "error", "failed", "failure", "exception"):
		nextState = protocol.ProgramStateError
	case containsAny(lower, "done", "complete", "finished", "ready", "responded"):
		nextState = protocol.ProgramStateDone
	case d.hasAgent:
		// An agent ringing an attention notification without explicit "done" normally wants user input.
		nextState = protocol.ProgramStateBlocked
	}
	if nextState == "" {
		d.mu.Unlock()
		return
	}

	msg := strings.TrimSpace(n.Body)
	if msg == "" {
		msg = strings.TrimSpace(n.Title)
	}
	st := d.makeStatusLocked(nextState, msg, now)
	cb, emit := d.commitLocked(st)
	d.mu.Unlock()
	if emit && cb != nil {
		cb(st)
	}
}

// FeedTitle ingests OSC 0/2 window title updates (used heavily by Claude Code,
// Codex, Gemini CLI, and shells to communicate spinner/active states).
func (d *Detector) FeedTitle(title string) {
	d.mu.Lock()
	if d.nativeCodexLocked() && !isShellTitle(title) {
		d.mu.Unlock()
		return
	}
	if info, ok := IdentifyFromTitle(title); ok {
		d.activeAgent = info
		d.hasAgent = true
	} else if d.hasAgent && isShellTitle(title) {
		// Shell reclaimed the window title: the coding agent exited back to the shell.
		now := d.now()
		d.hasAgent = false
		d.activeAgent = Info{}
		d.recentBuf = d.recentBuf[:0]
		d.ansiState = ansiGround
		if d.nativeCodexLocked() || (now.After(d.explicitUntil) && d.status.State != protocol.ProgramStateIdle) {
			st := protocol.ProgramStatus{State: protocol.ProgramStateIdle, UpdatedAt: now}
			cb, emit := d.commitLocked(st)
			d.mu.Unlock()
			if emit && cb != nil {
				cb(st)
			}
			return
		}
		d.mu.Unlock()
		return
	}

	if !d.hasAgent {
		d.mu.Unlock()
		return
	}
	if !d.explicitUntil.IsZero() && d.now().Before(d.explicitUntil) {
		d.mu.Unlock()
		return
	}

	// Claude Code / Codex / Gemini place Braille or star spinner runes in the window title while working.
	hasSpinner := false
	for i := 0; i < len(title); {
		if title[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(title[i:])
		if isSpinnerRune(r) {
			hasSpinner = true
			break
		}
		i += sz
	}

	var nextState string
	if hasSpinner {
		nextState = protocol.ProgramStateWorking
	} else if d.status.State == protocol.ProgramStateWorking && strings.ContainsRune(title, '✳') {
		// Claude Code switches title prefix from Braille spinner (⠋..⠏) to steady '✳' when finished.
		nextState = protocol.ProgramStateDone
	} else {
		d.mu.Unlock()
		return
	}

	// Avoid time.Now() on steady-state spinner frames that debounce to a no-op.
	if d.hasEmitted &&
		d.status.App == "" &&
		d.status.State == nextState &&
		d.status.Message == "" &&
		d.status.Progress == nil &&
		d.status.ID == string(d.activeAgent.Kind) &&
		d.status.Label == d.activeAgent.Name {
		d.mu.Unlock()
		return
	}

	next := d.makeStatusLocked(nextState, "", d.now())
	cb, emit := d.commitLocked(next)
	d.mu.Unlock()
	if emit && cb != nil {
		cb(next)
	}
}

// FeedOSC26 ingests an OSC 26 Terminal Agent Protocol event (processing, awaiting, idle, done, error).
func (d *Detector) FeedOSC26(agentName, state, sessionID, message string, progress int) {
	mapped := ""
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "processing", "working", "running", "busy", "thinking":
		mapped = protocol.ProgramStateWorking
	case "awaiting", "blocked", "waiting", "approval", "attention", "needs_input":
		mapped = protocol.ProgramStateBlocked
	case "done", "complete", "completed", "finished":
		mapped = protocol.ProgramStateDone
	case "error", "failed", "fail":
		mapped = protocol.ProgramStateError
	case "idle", "ready", "clear", "none":
		mapped = protocol.ProgramStateIdle
	default:
		return
	}
	st := protocol.ProgramStatus{
		State:   mapped,
		Message: strings.TrimSpace(message),
	}
	if progress > 0 {
		p := float64(progress)
		if p > 100 {
			p = 100
		}
		st.Progress = &p
	}
	if agentName != "" {
		if info, ok := Lookup(agentName); ok {
			d.mu.Lock()
			d.activeAgent = info
			d.hasAgent = true
			d.mu.Unlock()
		}
		if st.Message == "" {
			st.Message = agentName
		}
	}
	_ = sessionID
	d.FeedExplicitStatus(st)
}

// FeedCommandMark ingests OSC 133 shell prompt/command boundaries.
func (d *Detector) FeedCommandMark(kind MarkKind, command string, exitCode int, hasExitCode bool) {
	d.mu.Lock()
	now := d.now()
	switch kind {
	case MarkOutputStart:
		if info, ok := IdentifyFromCommand(command); ok {
			d.activeAgent = info
			d.hasAgent = true
			d.recentBuf = d.recentBuf[:0]
			if now.After(d.explicitUntil) {
				st := d.makeStatusLocked(protocol.ProgramStateWorking, "", now)
				cb, emit := d.commitLocked(st)
				d.mu.Unlock()
				if emit && cb != nil {
					cb(st)
				}
				return
			}
		}
	case MarkCommandEnd:
		if d.hasAgent {
			nextState := protocol.ProgramStateDone
			msg := ""
			if hasExitCode && exitCode != 0 {
				nextState = protocol.ProgramStateError
				msg = "Exited with error"
			}
			st := d.makeStatusLocked(nextState, msg, now)
			d.hasAgent = false
			d.activeAgent = Info{}
			d.recentBuf = d.recentBuf[:0]
			cb, emit := d.commitLocked(st)
			d.mu.Unlock()
			if emit && cb != nil {
				cb(st)
			}
			return
		}
	case MarkPromptStart:
		if !d.hasAgent && d.status.State == protocol.ProgramStateWorking && now.After(d.explicitUntil) {
			st := protocol.ProgramStatus{State: protocol.ProgramStateIdle, UpdatedAt: now}
			cb, emit := d.commitLocked(st)
			d.mu.Unlock()
			if emit && cb != nil {
				cb(st)
			}
			return
		}
	}
	d.mu.Unlock()
}

// FeedBell records a terminal BEL (\x07) event.
func (d *Detector) FeedBell() {
	d.mu.Lock()
	now := d.now()
	if d.nativeCodexLocked() || !d.hasAgent || now.Before(d.explicitUntil) {
		d.mu.Unlock()
		return
	}
	if d.status.State == protocol.ProgramStateWorking {
		st := d.makeStatusLocked(protocol.ProgramStateBlocked, "Needs attention", now)
		cb, emit := d.commitLocked(st)
		d.mu.Unlock()
		if emit && cb != nil {
			cb(st)
		}
		return
	}
	d.mu.Unlock()
}

// FeedInput records user keyboard input sent to the PTY so approval responses or
// acknowledgments transition blocked/done/error states smoothly.
func (d *Detector) FeedInput(data []byte) {
	if len(data) == 0 {
		return
	}
	d.mu.Lock()
	if d.nativeCodexLocked() {
		d.mu.Unlock()
		return
	}
	now := d.now()
	hasEnter := false
	for _, b := range data {
		if b == '\r' || b == '\n' {
			hasEnter = true
			break
		}
	}
	if !hasEnter && d.status.State != protocol.ProgramStateBlocked {
		d.mu.Unlock()
		return
	}

	var next protocol.ProgramStatus
	var shouldEmit bool
	switch d.status.State {
	case protocol.ProgramStateBlocked:
		// Clear the answered prompt from the rolling output window so echoed
		// keystrokes do not immediately re-match the old approval question.
		d.recentBuf = d.recentBuf[:0]
		if d.hasAgent {
			next = d.makeStatusLocked(protocol.ProgramStateWorking, "", now)
			shouldEmit = true
		} else {
			next = protocol.ProgramStatus{State: protocol.ProgramStateIdle, UpdatedAt: now}
			shouldEmit = true
		}
	case protocol.ProgramStateDone, protocol.ProgramStateError:
		if hasEnter {
			if d.hasAgent {
				next = d.makeStatusLocked(protocol.ProgramStateWorking, "", now)
			} else {
				next = protocol.ProgramStatus{State: protocol.ProgramStateIdle, UpdatedAt: now}
			}
			shouldEmit = true
		}
	}
	if !shouldEmit {
		d.mu.Unlock()
		return
	}
	// Clear explicit grace so the agent's fresh turn can update naturally.
	d.explicitUntil = time.Time{}
	cb, emit := d.commitLocked(next)
	d.mu.Unlock()
	if emit && cb != nil {
		cb(next)
	}
}

// FeedOutput consumes raw PTY bytes, strips terminal escape sequences into a small
// rolling plain-text buffer, and infers coding agent identity and live state.
func (d *Detector) FeedOutput(raw []byte) {
	if len(raw) == 0 {
		return
	}
	d.mu.Lock()
	if d.nativeCodexLocked() {
		d.mu.Unlock()
		return
	}
	changed := d.appendStrippedLocked(raw)

	if !d.hasAgent {
		if !changed || len(d.recentBuf) == 0 {
			d.mu.Unlock()
			return
		}
		if info, ok := identifyFromRawBytes(d.recentBuf); ok {
			d.activeAgent = info
			d.hasAgent = true
		} else {
			d.mu.Unlock()
			return
		}
	}

	if !d.explicitUntil.IsZero() && d.now().Before(d.explicitUntil) {
		d.mu.Unlock()
		return
	}

	// Inspect the tail of recent plain text (last ~600 bytes) for live state cues.
	tail := d.recentBuf
	if len(tail) > 600 {
		tail = tail[len(tail)-600:]
	}
	nextState, msg := classifyAgentOutputBytes(d.activeAgent.Kind, tail, d.status.State)
	if nextState == "" {
		d.mu.Unlock()
		return
	}

	st := d.makeStatusLocked(nextState, msg, d.now())
	cb, emit := d.commitLocked(st)
	d.mu.Unlock()
	if emit && cb != nil {
		cb(st)
	}
}

func (d *Detector) makeStatusLocked(state, msg string, now time.Time) protocol.ProgramStatus {
	st := protocol.ProgramStatus{
		State:     state,
		Message:   msg,
		UpdatedAt: now,
	}
	if d.hasAgent {
		st.ID = string(d.activeAgent.Kind)
		st.Label = d.activeAgent.Name
	}
	return st
}

func (d *Detector) commitLocked(st protocol.ProgramStatus) (func(protocol.ProgramStatus), bool) {
	if d.hasEmitted && statusEquivalent(d.status, st) {
		return nil, false
	}
	d.status = st
	d.hasEmitted = true
	return d.onChange, true
}

func statusEquivalent(a, b protocol.ProgramStatus) bool {
	if a.App != b.App || a.State != b.State || a.ID != b.ID || a.Label != b.Label || a.Message != b.Message {
		return false
	}
	if (a.Progress == nil) != (b.Progress == nil) {
		return false
	}
	if a.Progress != nil && *a.Progress != *b.Progress {
		return false
	}
	return true
}

// Fast streaming ANSI escape stripper (ground / ESC / CSI / OSC / OSC-ESC).
const (
	ansiGround uint8 = iota
	ansiESC
	ansiCSI
	ansiOSC
	ansiOSCESC
)

func compactRecentBuf(buf []byte) []byte {
	if len(buf) <= maxRecentBytes {
		return buf
	}
	trim := len(buf) - maxRecentBytes
	// Avoid splitting a multi-byte UTF-8 rune.
	for trim < len(buf) && !utf8.RuneStart(buf[trim]) {
		trim++
	}
	return append(buf[:0], buf[trim:]...)
}

func (d *Detector) appendStrippedLocked(raw []byte) bool {
	appended := false
	state := d.ansiState
	buf := d.recentBuf
	i := 0
	n := len(raw)
	const maxSlack = maxRecentBytes * 8
	for i < n {
		switch state {
		case ansiGround:
			const (
				sp8 = 0x2020202020202020
				hi8 = 0x8080808080808080
			)
			for i < n {
				start := i
				for i+8 <= n {
					w := uint64(raw[i]) | uint64(raw[i+1])<<8 | uint64(raw[i+2])<<16 | uint64(raw[i+3])<<24 |
						uint64(raw[i+4])<<32 | uint64(raw[i+5])<<40 | uint64(raw[i+6])<<48 | uint64(raw[i+7])<<56
					if z := (w - sp8) & ^w & hi8; z != 0 {
						i += bits.TrailingZeros64(z) >> 3
						break
					}
					i += 8
				}
				for i < n && raw[i] >= 0x20 {
					i++
				}
				if i > start {
					seg := raw[start:i]
					appended = true
					if len(seg) >= maxRecentBytes {
						trim := len(seg) - maxRecentBytes
						for trim < len(seg) && !utf8.RuneStart(seg[trim]) {
							trim++
						}
						buf = append(buf[:0], seg[trim:]...)
					} else {
						if len(buf)+len(seg) > maxSlack {
							buf = compactRecentBuf(buf)
						}
						buf = append(buf, seg...)
					}
				}
				if i >= n {
					break
				}
				b := raw[i]
				i++
				if b == 0x1b {
					// Fast inline CSI skip (\x1b[...<final>) without state-machine bounce.
					if i < n && raw[i] == '[' {
						i++
						found := false
						for i < n {
							c := raw[i]
							i++
							if c >= 0x40 && c <= 0x7e {
								found = true
								break
							}
						}
						if !found {
							state = ansiCSI
							break
						}
						continue
					}
					state = ansiESC
					break
				}
				if b == '\n' || b == '\r' {
					if len(buf) == 0 || buf[len(buf)-1] != '\n' {
						if len(buf) >= maxSlack {
							buf = compactRecentBuf(buf)
						}
						buf = append(buf, '\n')
						appended = true
					}
				} else if b == '\t' {
					if len(buf) >= maxSlack {
						buf = compactRecentBuf(buf)
					}
					buf = append(buf, '\t')
					appended = true
				}
			}
		case ansiESC:
			b := raw[i]
			i++
			switch b {
			case '[':
				state = ansiCSI
			case ']':
				state = ansiOSC
			default:
				state = ansiGround
			}
		case ansiCSI:
			for i < n {
				b := raw[i]
				i++
				if b >= 0x40 && b <= 0x7e {
					state = ansiGround
					break
				}
			}
		case ansiOSC:
			for i < n {
				b := raw[i]
				i++
				if b == 0x07 {
					state = ansiGround
					break
				}
				if b == 0x1b {
					state = ansiOSCESC
					break
				}
			}
		case ansiOSCESC:
			b := raw[i]
			i++
			if b == '\\' {
				state = ansiGround
			} else if b == ']' {
				state = ansiOSC
			} else {
				state = ansiGround
			}
		}
	}
	d.ansiState = state
	d.recentBuf = compactRecentBuf(buf)
	return appended
}

// acDFA is a compact, alphabet-compressed Aho-Corasick DFA that folds ASCII uppercase
// to lowercase during transition lookup so multi-pattern detection runs in one zero-alloc pass.
type acDFA struct {
	charClass [256]uint8
	stride    int
	next      []uint16 // flat [numStates * stride] transition table
	out       []uint16 // per-state bitmask of matched patterns
}

type acPattern struct {
	lit string
	bit uint16
}

func buildACDFA(patterns []acPattern) acDFA {
	var d acDFA
	nextClass := uint8(1)
	for _, p := range patterns {
		for i := 0; i < len(p.lit); i++ {
			b := p.lit[i]
			if d.charClass[b] == 0 {
				d.charClass[b] = nextClass
				if b >= 'a' && b <= 'z' {
					d.charClass[b-('a'-'A')] = nextClass
				}
				nextClass++
			}
		}
	}
	stride := int(nextClass)
	d.stride = stride

	// Build trie.
	trie := [][]int{make([]int, stride)}
	out := []uint16{0}
	for _, p := range patterns {
		cur := 0
		for i := 0; i < len(p.lit); i++ {
			c := int(d.charClass[p.lit[i]])
			nxt := trie[cur][c]
			if nxt == 0 {
				nxt = len(trie)
				trie[cur][c] = nxt
				trie = append(trie, make([]int, stride))
				out = append(out, 0)
			}
			cur = nxt
		}
		out[cur] |= p.bit
	}

	// Build Aho-Corasick failure links and complete DFA transitions via BFS.
	fail := make([]int, len(trie))
	queue := make([]int, 0, len(trie))
	for c := 0; c < stride; c++ {
		if nxt := trie[0][c]; nxt != 0 {
			queue = append(queue, nxt)
		}
	}
	for head := 0; head < len(queue); head++ {
		u := queue[head]
		f := fail[u]
		out[u] |= out[f]
		for c := 0; c < stride; c++ {
			if v := trie[u][c]; v != 0 {
				fail[v] = trie[f][c]
				queue = append(queue, v)
			} else {
				trie[u][c] = trie[f][c]
			}
		}
	}

	d.next = make([]uint16, len(trie)*stride)
	for s, row := range trie {
		base := s * stride
		for c, nxt := range row {
			d.next[base+c] = uint16(nxt)
		}
	}
	d.out = out
	return d
}

func (d *acDFA) matchBytes(b []byte) uint16 {
	var state uint16
	var mask uint16
	stride := d.stride
	next := d.next
	out := d.out
	cls := &d.charClass
	for _, c := range b {
		state = next[int(state)*stride+int(cls[c])]
		mask |= out[state]
	}
	return mask
}

func (d *acDFA) matchString(s string) uint16 {
	var state uint16
	var mask uint16
	stride := d.stride
	next := d.next
	out := d.out
	cls := &d.charClass
	for i := 0; i < len(s); i++ {
		state = next[int(state)*stride+int(cls[s[i]])]
		mask |= out[state]
	}
	return mask
}

const (
	bannerBitClaude uint16 = 1 << iota
	bannerBitCodex
	bannerBitGemini
	bannerBitOpenCodeSpace
	bannerBitCtrlPlus
	bannerBitAider
	bannerBitGoose
)

const (
	cueBitBlocked uint16 = 1 << iota
	cueBitWorking
	cueBitError
	cueBitDone
)

var (
	bannerDFA = buildACDFA([]acPattern{
		{"claude code", bannerBitClaude},
		{"welcome to claude", bannerBitClaude},
		{"openai codex", bannerBitCodex},
		{"codex cli", bannerBitCodex},
		{"gemini cli", bannerBitGemini},
		{"google gemini", bannerBitGemini},
		{"opencode ", bannerBitOpenCodeSpace},
		{"ctrl+", bannerBitCtrlPlus},
		{"aider v", bannerBitAider},
		{"aider.chat", bannerBitAider},
		{"starting goose", bannerBitGoose},
		{"goose session", bannerBitGoose},
	})

	cueDFA = buildACDFA([]acPattern{
		{"allow once", cueBitBlocked},
		{"allow for this session", cueBitBlocked},
		{"yes, allow", cueBitBlocked},
		{"allow this tool", cueBitBlocked},
		{"allow execution", cueBitBlocked},
		{"waiting for confirmation", cueBitBlocked},
		{"press enter to confirm", cueBitBlocked},
		{"apply this change?", cueBitBlocked},
		{"run shell command?", cueBitBlocked},
		{"continue? [y/n]", cueBitBlocked},
		{"do you want to proceed", cueBitBlocked},
		{"would you like to run", cueBitBlocked},
		{"approve command", cueBitBlocked},
		{"permission required", cueBitBlocked},
		{"(y)es/(n)o", cueBitBlocked},

		{"esc to interrupt", cueBitWorking},
		{"esc to cancel", cueBitWorking},
		{"esc interrupt", cueBitWorking},
		{"thinking…", cueBitWorking},
		{"thinking...", cueBitWorking},
		{"generating…", cueBitWorking},
		{"generating...", cueBitWorking},
		{"ctrl+c to cancel", cueBitWorking},
		{"working (", cueBitWorking},
		{"compacting conversation", cueBitWorking},

		{"apierror", cueBitError},
		{"overloadederror", cueBitError},
		{"rate limit exceeded", cueBitError},
		{"authentication failed", cueBitError},
		{"invalid api key", cueBitError},
		{"quota exceeded", cueBitError},

		{"total cost:", cueBitDone},
		{"applied edit to", cueBitDone},
		{"what can i help", cueBitDone},
		{"type your message", cueBitDone},
	})

	litPromptHeavy   = []byte("❯")
	litPromptHeavySp = []byte("❯ ")
	litPromptAngle   = []byte("›")
	litPromptAngleSp = []byte("› ")
	litPromptGT      = []byte(">")
	litPromptGTSp    = []byte("> ")
)

func lastIndexNLBytes(b []byte) int {
	const (
		lo8 = 0x0101010101010101
		hi8 = 0x8080808080808080
		nl8 = 0x0a0a0a0a0a0a0a0a
	)
	i := len(b)
	for i >= 8 {
		i -= 8
		w := uint64(b[i]) | uint64(b[i+1])<<8 | uint64(b[i+2])<<16 | uint64(b[i+3])<<24 |
			uint64(b[i+4])<<32 | uint64(b[i+5])<<40 | uint64(b[i+6])<<48 | uint64(b[i+7])<<56
		x := w ^ nl8
		if z := (x - lo8) & ^x & hi8; z != 0 {
			return i + 7 - (bits.LeadingZeros64(z) >> 3)
		}
	}
	for i > 0 {
		i--
		if b[i] == '\n' {
			return i
		}
	}
	return -1
}

// classifyAgentOutputBytes inspects the most recent plain-text terminal tail for
// high-precision approval, working, error, and turn-complete signals in one DFA pass.
func classifyAgentOutputBytes(kind Kind, tail []byte, curState string) (string, string) {
	// Scan from newest non-empty lines backwards (top 8 lines capture live footer/prompts).
	var recent [8][]byte
	recentCount := 0
	for end := len(tail); end >= 0 && recentCount < 8; {
		nl := lastIndexNLBytes(tail[:end])
		ln := bytes.TrimSpace(tail[nl+1 : end])
		if len(ln) > 0 {
			recent[recentCount] = ln
			recentCount++
		}
		if nl < 0 {
			break
		}
		end = nl
	}
	if recentCount == 0 {
		return "", ""
	}

	// Run single-pass Aho-Corasick DFA over newest lines up to 616 bytes (matching prior cap).
	var state uint16
	var mask uint16
	stride := cueDFA.stride
	next := cueDFA.next
	out := cueDFA.out
	cls := &cueDFA.charClass
	rem := 616
	for i := 0; i < recentCount && rem > 0; i++ {
		if i > 0 {
			state = 0 // '\n' separator resets pattern match state
			rem--
			if rem == 0 {
				break
			}
		}
		ln := recent[i]
		if len(ln) > rem {
			ln = ln[:rem]
		}
		rem -= len(ln)
		for _, c := range ln {
			state = next[int(state)*stride+int(cls[c])]
			mask |= out[state]
		}
		if mask&cueBitBlocked != 0 {
			return protocol.ProgramStateBlocked, "Approval needed"
		}
	}

	// 1. Blocked / waiting for explicit user approval (highest priority).
	if mask&cueBitBlocked != 0 {
		return protocol.ProgramStateBlocked, "Approval needed"
	}

	// 2. Working / actively executing or thinking.
	if mask&cueBitWorking != 0 {
		return protocol.ProgramStateWorking, ""
	}
	// Check for active spinner glyph at the start of the newest lines.
	for i := 0; i < recentCount && i < 3; i++ {
		if recent[i][0] >= utf8.RuneSelf {
			r, _ := utf8.DecodeRune(recent[i])
			if isSpinnerRune(r) {
				return protocol.ProgramStateWorking, ""
			}
		}
	}

	// 3. Explicit API / rate-limit / runtime failure.
	if mask&cueBitError != 0 {
		return protocol.ProgramStateError, "Agent error"
	}

	// 4. Turn-complete / idle prompt transition (only when previously working).
	if curState == protocol.ProgramStateWorking {
		newest := recent[0]
		if bytes.Equal(newest, litPromptHeavy) || bytes.Equal(newest, litPromptAngle) ||
			bytes.HasPrefix(newest, litPromptHeavySp) || bytes.HasPrefix(newest, litPromptAngleSp) ||
			mask&cueBitDone != 0 {
			return protocol.ProgramStateDone, ""
		}
		if kind == KindAider && (bytes.Equal(newest, litPromptGT) || bytes.HasPrefix(newest, litPromptGTSp)) {
			return protocol.ProgramStateDone, ""
		}
	}

	return "", ""
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
