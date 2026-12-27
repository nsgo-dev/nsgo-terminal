package agent

import (
	"bytes"
	"cmp"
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
	now := d.now()
	if d.nativeCodexLocked() && !isShellTitle(title) {
		d.mu.Unlock()
		return
	}
	if info, ok := IdentifyFromTitle(title); ok {
		d.activeAgent = info
		d.hasAgent = true
	} else if d.hasAgent && isShellTitle(title) {
		// Shell reclaimed the window title: the coding agent exited back to the shell.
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

	if !d.hasAgent || now.Before(d.explicitUntil) {
		d.mu.Unlock()
		return
	}

	// Claude Code / Codex / Gemini place Braille or star spinner runes in the window title while working.
	hasSpinner := false
	for _, r := range title {
		if isSpinnerRune(r) {
			hasSpinner = true
			break
		}
	}

	var next protocol.ProgramStatus
	var shouldEmit bool
	if hasSpinner {
		next = d.makeStatusLocked(protocol.ProgramStateWorking, "", now)
		shouldEmit = true
	} else if strings.ContainsRune(title, '✳') && d.status.State == protocol.ProgramStateWorking {
		// Claude Code switches title prefix from Braille spinner (⠋..⠏) to steady '✳' when finished.
		next = d.makeStatusLocked(protocol.ProgramStateDone, "", now)
		shouldEmit = true
	}

	if !shouldEmit {
		d.mu.Unlock()
		return
	}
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
		var lowerArr [maxRecentBytes]byte
		lower := lowerASCIIBuf(lowerArr[:], d.recentBuf)
		if info, ok := identifyFromLowerBytes(lower); ok {
			d.activeAgent = info
			d.hasAgent = true
		} else {
			d.mu.Unlock()
			return
		}
	}

	now := d.now()
	if now.Before(d.explicitUntil) {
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

	st := d.makeStatusLocked(nextState, msg, now)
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

func lowerASCIIBuf(dst, src []byte) []byte {
	n := min(len(dst), len(src))
	dst = dst[:n]
	for i := 0; i < n; i++ {
		c := src[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst[i] = c
	}
	return dst
}

func (d *Detector) compactRecentLocked() {
	if len(d.recentBuf) <= maxRecentBytes {
		return
	}
	trim := len(d.recentBuf) - maxRecentBytes
	// Avoid splitting a multi-byte UTF-8 rune.
	for trim < len(d.recentBuf) && !utf8.RuneStart(d.recentBuf[trim]) {
		trim++
	}
	d.recentBuf = append(d.recentBuf[:0], d.recentBuf[trim:]...)
}

func (d *Detector) appendStrippedLocked(raw []byte) bool {
	appended := false
	i := 0
	n := len(raw)
	for i < n {
		switch d.ansiState {
		case ansiGround:
			start := i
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
					d.recentBuf = append(d.recentBuf[:0], seg[trim:]...)
				} else {
					if len(d.recentBuf)+len(seg) > maxRecentBytes*4 {
						d.compactRecentLocked()
					}
					d.recentBuf = append(d.recentBuf, seg...)
				}
			}
			if i >= n {
				break
			}
			b := raw[i]
			i++
			if b == 0x1b {
				d.ansiState = ansiESC
			} else if b == '\n' || b == '\r' {
				if len(d.recentBuf) == 0 || d.recentBuf[len(d.recentBuf)-1] != '\n' {
					if len(d.recentBuf) >= maxRecentBytes*4 {
						d.compactRecentLocked()
					}
					d.recentBuf = append(d.recentBuf, '\n')
					appended = true
				}
			} else if b == '\t' {
				if len(d.recentBuf) >= maxRecentBytes*4 {
					d.compactRecentLocked()
				}
				d.recentBuf = append(d.recentBuf, '\t')
				appended = true
			}
		case ansiESC:
			b := raw[i]
			i++
			switch b {
			case '[':
				d.ansiState = ansiCSI
			case ']':
				d.ansiState = ansiOSC
			default:
				d.ansiState = ansiGround
			}
		case ansiCSI:
			for i < n {
				b := raw[i]
				i++
				if b >= 0x40 && b <= 0x7e {
					d.ansiState = ansiGround
					break
				}
			}
		case ansiOSC:
			for i < n {
				b := raw[i]
				i++
				if b == 0x07 {
					d.ansiState = ansiGround
					break
				}
				if b == 0x1b {
					d.ansiState = ansiOSCESC
					break
				}
			}
		case ansiOSCESC:
			b := raw[i]
			i++
			if b == '\\' {
				d.ansiState = ansiGround
			} else if b == ']' {
				d.ansiState = ansiOSC
			} else {
				d.ansiState = ansiGround
			}
		}
	}
	d.compactRecentLocked()
	return appended
}

var (
	litAllow      = []byte("allow")
	litConfirm    = []byte("confirm")
	litEscSp      = []byte("esc ")
	litThinking   = []byte("thinking")
	litGenerating = []byte("generating")
	litError      = []byte("error")

	blockedAllowNeedles = [][]byte{
		[]byte("allow once"),
		[]byte("allow for this session"),
		[]byte("yes, allow"),
		[]byte("allow this tool"),
		[]byte("allow execution"),
	}
	blockedConfirmNeedles = [][]byte{
		[]byte("waiting for confirmation"),
		[]byte("press enter to confirm"),
	}
	blockedQuestionNeedles = [][]byte{
		[]byte("apply this change?"),
		[]byte("run shell command?"),
		[]byte("continue? [y/n]"),
	}
	blockedOtherNeedles = [][]byte{
		[]byte("do you want to proceed"),
		[]byte("would you like to run"),
		[]byte("approve command"),
		[]byte("permission required"),
		[]byte("(y)es/(n)o"),
	}
	workingEscNeedles = [][]byte{
		[]byte("esc to interrupt"),
		[]byte("esc to cancel"),
		[]byte("esc interrupt"),
	}
	workingThinkingNeedles = [][]byte{
		[]byte("thinking…"),
		[]byte("thinking..."),
	}
	workingGeneratingNeedles = [][]byte{
		[]byte("generating…"),
		[]byte("generating..."),
	}
	workingOtherNeedles = [][]byte{
		[]byte("ctrl+c to cancel"),
		[]byte("working ("),
		[]byte("compacting conversation"),
	}
	errorErrNeedles = [][]byte{
		[]byte("apierror"),
		[]byte("overloadederror"),
	}
	errorOtherNeedles = [][]byte{
		[]byte("rate limit exceeded"),
		[]byte("authentication failed"),
		[]byte("invalid api key"),
		[]byte("quota exceeded"),
	}
	doneNeedles = [][]byte{
		[]byte("total cost:"),
		[]byte("applied edit to"),
		[]byte("what can i help"),
		[]byte("type your message"),
	}
	litPromptHeavy   = []byte("❯")
	litPromptHeavySp = []byte("❯ ")
	litPromptAngle   = []byte("›")
	litPromptAngleSp = []byte("› ")
	litPromptGT      = []byte(">")
	litPromptGTSp    = []byte("> ")
)

func hasBlockedCue(joined []byte) bool {
	if bytes.Contains(joined, litAllow) && bytesContainsAny(joined, blockedAllowNeedles) {
		return true
	}
	if bytes.IndexByte(joined, '?') >= 0 && bytesContainsAny(joined, blockedQuestionNeedles) {
		return true
	}
	if bytes.Contains(joined, litConfirm) && bytesContainsAny(joined, blockedConfirmNeedles) {
		return true
	}
	return bytesContainsAny(joined, blockedOtherNeedles)
}

func hasWorkingCue(joined []byte) bool {
	if bytes.Contains(joined, litEscSp) && bytesContainsAny(joined, workingEscNeedles) {
		return true
	}
	if bytes.Contains(joined, litThinking) && bytesContainsAny(joined, workingThinkingNeedles) {
		return true
	}
	if bytes.Contains(joined, litGenerating) && bytesContainsAny(joined, workingGeneratingNeedles) {
		return true
	}
	return bytesContainsAny(joined, workingOtherNeedles)
}

func hasErrorCue(joined []byte) bool {
	if bytes.Contains(joined, litError) && bytesContainsAny(joined, errorErrNeedles) {
		return true
	}
	return bytesContainsAny(joined, errorOtherNeedles)
}

// classifyAgentOutputBytes inspects the most recent plain-text terminal tail for
// high-precision approval, working, error, and turn-complete signals without heap allocations.
func classifyAgentOutputBytes(kind Kind, tail []byte, curState string) (string, string) {
	// Scan from newest non-empty lines backwards (top 8 lines capture live footer/prompts).
	var recent [8][]byte
	recentCount := 0
	for end := len(tail); end >= 0 && recentCount < 8; {
		nl := bytes.LastIndexByte(tail[:end], '\n')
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

	var joinedArr [616]byte
	jLen := 0
	for i := 0; i < recentCount; i++ {
		if i > 0 && jLen < len(joinedArr) {
			joinedArr[jLen] = '\n'
			jLen++
		}
		ln := recent[i]
		for k := 0; k < len(ln) && jLen < len(joinedArr); k++ {
			c := ln[k]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			joinedArr[jLen] = c
			jLen++
		}
	}
	joined := joinedArr[:jLen]

	// 1. Blocked / waiting for explicit user approval (highest priority).
	if hasBlockedCue(joined) {
		return protocol.ProgramStateBlocked, "Approval needed"
	}

	// 2. Working / actively executing or thinking.
	if hasWorkingCue(joined) {
		return protocol.ProgramStateWorking, ""
	}
	// Check for active spinner glyph at the start of the newest lines.
	for i := 0; i < recentCount && i < 3; i++ {
		r, _ := utf8.DecodeRune(recent[i])
		if isSpinnerRune(r) {
			return protocol.ProgramStateWorking, ""
		}
	}

	// 3. Explicit API / rate-limit / runtime failure.
	if hasErrorCue(joined) {
		return protocol.ProgramStateError, "Agent error"
	}

	// 4. Turn-complete / idle prompt transition (only when previously working).
	if curState == protocol.ProgramStateWorking {
		newest := recent[0]
		if bytes.Equal(newest, litPromptHeavy) || bytes.Equal(newest, litPromptAngle) ||
			bytes.HasPrefix(newest, litPromptHeavySp) || bytes.HasPrefix(newest, litPromptAngleSp) ||
			bytesContainsAny(joined, doneNeedles) {
			return protocol.ProgramStateDone, ""
		}
		if kind == KindAider && (bytes.Equal(newest, litPromptGT) || bytes.HasPrefix(newest, litPromptGTSp)) {
			return protocol.ProgramStateDone, ""
		}
	}

	return "", ""
}

func bytesContainsAny(s []byte, needles [][]byte) bool {
	for _, n := range needles {
		if bytes.Contains(s, n) {
			return true
		}
	}
	return false
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
