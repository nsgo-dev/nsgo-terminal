package agent

import (
	"bytes"
	"cmp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	ansiparser "github.com/charmbracelet/x/ansi/parser"
	"github.com/cloudflare/ahocorasick"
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

	csiFastOther uint8 = 0
	csiFastStay  uint8 = 1
	csiFastEnd   uint8 = 2
)

var (
	// Derived strictly from charmbracelet/x/ansi/parser.Table in init().
	csiFastTable    [256]uint8
	oscStopTable    [256]uint8 // 0 = put/continue in OscStringState, 1 = stop/transition
	utf8TrailTable  [256]uint8
	groundNonPrint  [256]uint8 // 0 = printable ASCII (0x20..0x7e), 1 = control/UTF-8
	lowerASCIITable [256]byte
)

func init() {
	for b := 0; b < 256; b++ {
		bb := byte(b)
		if bb < 0x20 || bb >= 0x7f {
			groundNonPrint[b] = 1
		}
		if bb >= 'A' && bb <= 'Z' {
			lowerASCIITable[b] = bb + ('a' - 'A')
		} else {
			lowerASCIITable[b] = bb
		}
		nextEntry, actEntry := ansiparser.Table.Transition(ansiparser.CsiEntryState, bb)
		nextParam, actParam := ansiparser.Table.Transition(ansiparser.CsiParamState, bb)
		if nextEntry == ansiparser.CsiParamState && nextParam == ansiparser.CsiParamState {
			csiFastTable[b] = csiFastStay
		} else if nextEntry == ansiparser.GroundState && actEntry == ansiparser.DispatchAction &&
			nextParam == ansiparser.GroundState && actParam == ansiparser.DispatchAction {
			csiFastTable[b] = csiFastEnd
		}

		nextOsc, actOsc := ansiparser.Table.Transition(ansiparser.OscStringState, bb)
		if !((nextOsc == ansiparser.OscStringState && actOsc == ansiparser.PutAction) || bb == 0x9c) {
			oscStopTable[b] = 1
		}

		nextGround, actGround := ansiparser.Table.Transition(ansiparser.GroundState, bb)
		if nextGround == ansiparser.Utf8State && actGround == ansiparser.CollectAction {
			utf8TrailTable[b] = utf8TrailingBytes(bb)
		}
	}
}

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

	// Streaming DEC ANSI stripper state backed by charmbracelet/x/ansi/parser.
	ansiState ansiparser.State
	utf8Rem   uint8
	recentBuf []byte
	lowerBuf  []byte

	// Cached title body after stripping leading spinner runes so spinner frames avoid rescanning.
	lastTitleRest  string
	lastTitleStar  bool
	lastTitleInfo  Info
	lastTitleKnown bool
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
			d.ansiState = ansiparser.GroundState
			d.utf8Rem = 0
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
		d.ansiState = ansiparser.GroundState
		d.utf8Rem = 0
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

	nmask := matchNotifMaskString(combined)
	var nextState string
	switch {
	case nmask&notifBitBlocked != 0:
		nextState = protocol.ProgramStateBlocked
	case nmask&notifBitError != 0:
		nextState = protocol.ProgramStateError
	case nmask&notifBitDone != 0:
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
	trimmed := strings.TrimSpace(title)
	var info Info
	var ok, sawLeadingSpinner bool
	if trimmed != "" {
		var rest string
		var hasStar bool
		rest, sawLeadingSpinner, hasStar = stripTitlePrefix(trimmed)
		if rest != "" && rest == d.lastTitleRest && hasStar == d.lastTitleStar {
			info, ok = d.lastTitleInfo, d.lastTitleKnown
		} else {
			info, ok = identifyFromTitleRest(rest, hasStar)
			d.lastTitleRest = rest
			d.lastTitleStar = hasStar
			d.lastTitleInfo = info
			d.lastTitleKnown = ok
		}
	}
	if ok {
		d.activeAgent = info
		d.hasAgent = true
	} else if d.hasAgent && isShellTitle(title) {
		// Shell reclaimed the window title: the coding agent exited back to the shell.
		now := d.now()
		d.hasAgent = false
		d.activeAgent = Info{}
		d.recentBuf = d.recentBuf[:0]
		d.ansiState = ansiparser.GroundState
		d.utf8Rem = 0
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
	hasSpinner := sawLeadingSpinner
	if !hasSpinner {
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
		d.lowerBuf = appendLowerASCIIBytes(d.lowerBuf, d.recentWindowLocked())
		if info, ok := infoFromBannerMask(matchBannerMaskLower(d.lowerBuf)); ok {
			d.activeAgent = info
			d.hasAgent = true
		} else {
			d.mu.Unlock()
			return
		}
	} else if !changed && d.explicitUntil.IsZero() {
		d.mu.Unlock()
		return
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

func utf8TrailingBytes(lead byte) uint8 {
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		return 1
	case lead >= 0xE0 && lead <= 0xEF:
		return 2
	case lead >= 0xF0 && lead <= 0xF4:
		return 3
	default:
		return 0
	}
}

func (d *Detector) recentWindowLocked() []byte {
	buf := d.recentBuf
	if len(buf) <= maxRecentBytes {
		return buf
	}
	trim := len(buf) - maxRecentBytes
	for trim < len(buf) && !utf8.RuneStart(buf[trim]) {
		trim++
	}
	return buf[trim:]
}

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

func appendRecentChunk(buf, seg []byte, maxSlack int) []byte {
	if len(seg) >= maxRecentBytes {
		trim := len(seg) - maxRecentBytes
		for trim < len(seg) && !utf8.RuneStart(seg[trim]) {
			trim++
		}
		return append(buf[:0], seg[trim:]...)
	}
	if len(buf)+len(seg) > maxSlack {
		buf = compactRecentBuf(buf)
	}
	return append(buf, seg...)
}

func (d *Detector) appendStrippedLocked(raw []byte) bool {
	appended := false
	state := d.ansiState
	utf8Rem := d.utf8Rem
	buf := d.recentBuf
	i := 0
	n := len(raw)
	const maxSlack = maxRecentBytes * 8

	for i < n {
		if state == ansiparser.Utf8State {
			take := min(int(utf8Rem), n-i)
			if take > 0 {
				buf = appendRecentChunk(buf, raw[i:i+take], maxSlack)
				appended = true
				i += take
				utf8Rem -= uint8(take)
			}
			if utf8Rem == 0 {
				state = ansiparser.GroundState
			}
			continue
		}

		if state == ansiparser.GroundState {
			for i < n {
				// Bulk-scan contiguous printable ASCII and complete in-chunk UTF-8 runs.
				start := i
				for i < n {
					for i+4 <= n {
						if groundNonPrint[raw[i]]|groundNonPrint[raw[i+1]]|groundNonPrint[raw[i+2]]|groundNonPrint[raw[i+3]] != 0 {
							break
						}
						i += 4
					}
					if i >= n {
						break
					}
					b := raw[i]
					if groundNonPrint[b] == 0 {
						i++
						continue
					}
					if b < 0xC2 {
						break
					}
					rem := int(utf8TrailTable[b])
					if rem == 0 || i+1+rem > n {
						break
					}
					i += 1 + rem
				}
				if i > start {
					seg := raw[start:i]
					if len(buf)+len(seg) <= maxSlack {
						buf = append(buf, seg...)
					} else {
						buf = appendRecentChunk(buf, seg, maxSlack)
					}
					appended = true
					if i >= n {
						break
					}
				}

				b := raw[i]
				// Fast-skip common CSI and OSC sequences directly in GroundState using
				// transitions derived from charmbracelet/x/ansi/parser.Table.
				if b == 0x1b && i+1 < n {
					next := raw[i+1]
					if next == '[' {
						j := i + 2
						for j < n && csiFastTable[raw[j]] == csiFastStay {
							j++
						}
						if j < n && csiFastTable[raw[j]] == csiFastEnd {
							i = j + 1
							continue
						}
					} else if next == ']' {
						j := i + 2
						for j+4 <= n {
							if oscStopTable[raw[j]]|oscStopTable[raw[j+1]]|oscStopTable[raw[j+2]]|oscStopTable[raw[j+3]] != 0 {
								break
							}
							j += 4
						}
						for j < n && oscStopTable[raw[j]] == 0 {
							j++
						}
						if j < n {
							if raw[j] == 0x07 || raw[j] == 0x18 || raw[j] == 0x1a {
								i = j + 1
								continue
							}
							if raw[j] == 0x1b && j+1 < n && raw[j+1] == '\\' {
								i = j + 2
								continue
							}
						}
					}
				}

				// Collapse consecutive CR/LF runs inline without leaving GroundState.
				if b == '\r' || b == '\n' {
					i++
					for i < n && (raw[i] == '\r' || raw[i] == '\n') {
						i++
					}
					if len(buf) == 0 || buf[len(buf)-1] != '\n' {
						if len(buf) >= maxSlack {
							buf = compactRecentBuf(buf)
						}
						buf = append(buf, '\n')
						appended = true
					}
					continue
				}

				i++
				nextState, action := ansiparser.Table.Transition(ansiparser.GroundState, b)
				switch {
				case action == ansiparser.CollectAction && nextState == ansiparser.Utf8State:
					rem := utf8TrailingBytes(b)
					if int(rem) <= n-i {
						buf = appendRecentChunk(buf, raw[i-1:i+int(rem)], maxSlack)
						appended = true
						i += int(rem)
					} else {
						if len(buf) >= maxSlack {
							buf = compactRecentBuf(buf)
						}
						buf = append(buf, b)
						appended = true
						state = ansiparser.Utf8State
						utf8Rem = rem
					}
				case action == ansiparser.ExecuteAction:
					if b == '\t' {
						if len(buf) >= maxSlack {
							buf = compactRecentBuf(buf)
						}
						buf = append(buf, '\t')
						appended = true
					}
					state = nextState
				default:
					state = nextState
				}
				if state != ansiparser.GroundState {
					break
				}
			}
			continue
		}

		// Non-ground escape / CSI / OSC / DCS / APC / PM / SOS states driven by DEC ANSI table.
		for i < n {
			b := raw[i]
			i++
			if state == ansiparser.OscStringState && b == 0x9c {
				continue
			}
			nextState, action := ansiparser.Table.Transition(state, b)
			if nextState == ansiparser.Utf8State && action == ansiparser.CollectAction {
				if len(buf) >= maxSlack {
					buf = compactRecentBuf(buf)
				}
				buf = append(buf, b)
				appended = true
				state = ansiparser.Utf8State
				utf8Rem = utf8TrailingBytes(b)
				break
			}
			state = nextState
			if state == ansiparser.GroundState {
				break
			}
		}
	}

	d.ansiState = state
	d.utf8Rem = utf8Rem
	if len(buf) > maxSlack {
		buf = compactRecentBuf(buf)
	}
	d.recentBuf = buf
	return appended
}

type acPattern struct {
	lit string
	bit uint16
}

func buildACMatcher(patterns []acPattern) (*ahocorasick.Matcher, []uint16) {
	dict := make([]string, len(patterns))
	bits := make([]uint16, len(patterns))
	for i, p := range patterns {
		dict[i] = p.lit
		bits[i] = p.bit
	}
	return ahocorasick.NewStringMatcher(dict), bits
}

func appendLowerASCIIBytes(dst, src []byte) []byte {
	if cap(dst) < len(src) {
		dst = make([]byte, len(src))
	} else {
		dst = dst[:len(src)]
	}
	for i, c := range src {
		dst[i] = lowerASCIITable[c]
	}
	return dst
}

func trimSpaceBytesFast(b []byte) []byte {
	start := 0
	end := len(b)
	for start < end {
		c := b[start]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			start++
			continue
		}
		if c >= utf8.RuneSelf {
			return bytes.TrimSpace(b[start:end])
		}
		break
	}
	for end > start {
		c := b[end-1]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			end--
			continue
		}
		if c >= utf8.RuneSelf {
			return bytes.TrimSpace(b[start:end])
		}
		break
	}
	return b[start:end]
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

const (
	notifBitBlocked uint16 = 1 << iota
	notifBitError
	notifBitDone
)

var (
	notifMatcher, notifBits = buildACMatcher([]acPattern{
		{"permission", notifBitBlocked},
		{"approval", notifBitBlocked},
		{"approve", notifBitBlocked},
		{"confirm", notifBitBlocked},
		{"waiting for", notifBitBlocked},
		{"needs your", notifBitBlocked},
		{"input required", notifBitBlocked},
		{"attention", notifBitBlocked},
		{"action required", notifBitBlocked},
		{"allow", notifBitBlocked},

		{"error", notifBitError},
		{"failed", notifBitError},
		{"failure", notifBitError},
		{"exception", notifBitError},

		{"done", notifBitDone},
		{"complete", notifBitDone},
		{"finished", notifBitDone},
		{"ready", notifBitDone},
		{"responded", notifBitDone},
	})

	bannerMatcher, bannerBits = buildACMatcher([]acPattern{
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

	cueMatcher, cueBits = buildACMatcher([]acPattern{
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

func matchBannerMaskLower(lower []byte) uint16 {
	if len(lower) == 0 || !bannerMatcher.Contains(lower) {
		return 0
	}
	var mask uint16
	for _, idx := range bannerMatcher.MatchThreadSafe(lower) {
		mask |= bannerBits[idx]
	}
	return mask
}

func matchBannerMaskString(s string) uint16 {
	if len(s) == 0 {
		return 0
	}
	var stack [2048]byte
	var lower []byte
	if len(s) <= len(stack) {
		lower = toLowerASCIIBytes(stack[:], s)
	} else {
		lower = toLowerASCIIBytes(make([]byte, len(s)), s)
	}
	return matchBannerMaskLower(lower)
}

func matchCueMaskLower(lower []byte) uint16 {
	if len(lower) == 0 || !cueMatcher.Contains(lower) {
		return 0
	}
	var mask uint16
	for _, idx := range cueMatcher.MatchThreadSafe(lower) {
		mask |= cueBits[idx]
	}
	return mask
}

func matchNotifMaskString(s string) uint16 {
	if len(s) == 0 {
		return 0
	}
	var stack [512]byte
	var lower []byte
	if len(s) <= len(stack) {
		lower = toLowerASCIIBytes(stack[:], s)
	} else {
		lower = toLowerASCIIBytes(make([]byte, len(s)), s)
	}
	if !notifMatcher.Contains(lower) {
		return 0
	}
	var mask uint16
	for _, idx := range notifMatcher.MatchThreadSafe(lower) {
		mask |= notifBits[idx]
	}
	return mask
}

// classifyAgentOutputBytes inspects the most recent plain-text terminal tail for
// high-precision approval, working, error, and turn-complete signals via Aho-Corasick.
func classifyAgentOutputBytes(kind Kind, tail []byte, curState string) (string, string) {
	// Scan tail forward using SIMD bytes.IndexByte into an 8-slot ring so we collect
	// the newest 8 non-empty lines without per-line backward LastIndexByte scans.
	var ring [8][]byte
	totalNonEmpty := 0
	for pos := 0; pos <= len(tail); {
		rel := bytes.IndexByte(tail[pos:], '\n')
		var end int
		if rel >= 0 {
			end = pos + rel
		} else {
			end = len(tail)
		}
		ln := trimSpaceBytesFast(tail[pos:end])
		if len(ln) > 0 {
			ring[totalNonEmpty&7] = ln
			totalNonEmpty++
		}
		if rel < 0 {
			break
		}
		pos = end + 1
	}
	if totalNonEmpty == 0 {
		return "", ""
	}
	recentCount := min(totalNonEmpty, 8)
	var recent [8][]byte
	for i := 0; i < recentCount; i++ {
		recent[i] = ring[(totalNonEmpty-1-i)&7]
	}

	// Fold newest lines up to 616 bytes (matching prior cap) with '\n' separators so
	// patterns never match across line boundaries, then run Aho-Corasick matching.
	var folded [616]byte
	n := 0
	for i := 0; i < recentCount && n < len(folded); i++ {
		if i > 0 {
			folded[n] = '\n'
			n++
			if n >= len(folded) {
				break
			}
		}
		ln := recent[i]
		if rem := len(folded) - n; len(ln) > rem {
			ln = ln[:rem]
		}
		for _, c := range ln {
			folded[n] = lowerASCIITable[c]
			n++
		}
	}
	mask := matchCueMaskLower(folded[:n])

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
