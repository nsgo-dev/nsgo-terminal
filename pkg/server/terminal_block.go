package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-terminal/pkg/agent"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/osc"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/shellint"
	"github.com/nsgo-dev/nsgo-terminal/pkg/sysinfo"
	"github.com/nsgo-dev/nsgo/base/terminal"
	segjson "github.com/segmentio/encoding/json"
)

const (
	defaultTermCols = 80
	defaultTermRows = 24

	CreatorTerminal      = "weft.terminal"
	CreatorTerminalShell = "weft.terminal.shell"
	CreatorFS            = "weft.fs"
	CreatorFSFull        = "weft.fs.fs"
	CreatorTunnel        = "weft.tunnel"
	CreatorOnboarding    = "weft.onboarding"
	CreatorOnboard2      = "weft.onboarding.onboarding"
	CreatorBrowser       = "weft.browser"
	CreatorMarkdown      = "weft.markdown"
	CreatorDiff          = "weft.diff"
	CreatorFile          = "weft.file"
)

// BlockRuntime is implemented by all runtime block backends hosted inside a Weft Server.
type BlockRuntime interface {
	Flavor() string
	CreatorName() string
	FillView(view *protocol.BlockView)
	HandleMethod(ctx context.Context, srv *Server, clientID, method string, params map[string]any) (any, error)
	HandleEvent(ctx context.Context, srv *Server, clientID, eventType string, data map[string]any) (any, error)
	Close() error
}

// TerminalBlockOptions configures a new PTY-backed TerminalBlock.
type TerminalBlockOptions struct {
	BlockID    string
	SessionID  string
	WindowID   string
	SocketPath string
	Command    []string
	Dir        string
	Env        map[string]string
	Cols       int
	Rows       int
	OnEvent    func(ev protocol.Event)
}

// TerminalBlock wraps a live NSGo base/terminal PTY, streaming Mirror deltas,
// OSC metadata tracking, and terminal RPC methods.
type TerminalBlock struct {
	id         string
	sessionID  string
	windowID   string
	socketPath string
	command    []string
	createdAt  time.Time
	onEvent    func(ev protocol.Event)

	term *terminal.Terminal

	mu                  sync.RWMutex
	shellPID            int
	title               string
	pwd                 string
	cols                int
	rows                int
	owner               string
	exited              bool
	exitCode            *int
	status              *protocol.ProgramStatus
	agentSessionID      string
	resumeRecords       []protocol.ResumeRecord
	notifications       []protocol.TerminalNotification
	clipboard           string
	closed              bool
	hasShellIntegration bool
	atPrompt            bool
	cmdRunning          bool
	cmdSeq              uint64
	lastCommand         string
	lastCmdExit         int
	hasLastCmdExit      bool
	promptQueue         []protocol.QueuedPrompt
	promptSeq           uint64

	oscParser *osc.Parser
	detector  *agent.Detector

	wakeMu     sync.Mutex
	wakers     map[chan struct{}]struct{}
	wakerCount atomic.Int32
	stopCh     chan struct{}
	stopOnce   sync.Once
}

// NewTerminalBlock starts a real PTY terminal block backed by base/terminal.
func NewTerminalBlock(opts TerminalBlockOptions) (*TerminalBlock, error) {
	cols := opts.Cols
	if cols <= 0 {
		cols = defaultTermCols
	}
	rows := opts.Rows
	if rows <= 0 {
		rows = defaultTermRows
	}

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dir = home
		}
	}
	if dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}

	env := make([]string, 0, len(opts.Env)+4)
	for k, v := range opts.Env {
		if k != "" {
			env = append(env, k+"="+v)
		}
	}
	env = append(env,
		"WEFT_BLOCK="+opts.BlockID,
		"WEFT_SESSION="+opts.SessionID,
		"WEFT_WINDOW="+opts.WindowID,
	)
	if opts.SocketPath != "" {
		env = append(env, "WEFT_SOCKET="+opts.SocketPath)
	}

	b := &TerminalBlock{
		id:         opts.BlockID,
		sessionID:  opts.SessionID,
		windowID:   opts.WindowID,
		socketPath: opts.SocketPath,
		command:    append([]string(nil), opts.Command...),
		createdAt:  time.Now().UTC(),
		onEvent:    opts.OnEvent,
		pwd:        dir,
		cols:       cols,
		rows:       rows,
		wakers:     make(map[chan struct{}]struct{}),
		stopCh:     make(chan struct{}),
	}

	b.detector = agent.NewDetector(b.handleOSCStatus)

	b.oscParser = osc.NewParser(osc.Callbacks{
		OnStatus:   b.detector.FeedExplicitStatus,
		OnProgress: b.detector.FeedOSC9Progress,
		OnResume:   b.handleOSCResume,
		OnNotification: func(n protocol.TerminalNotification) {
			b.handleOSCNotification(n)
			b.detector.FeedNotification(n)
		},
		OnAgentProtocol: func(ev osc.AgentProtocolEvent) {
			if ev.SessionID != "" {
				b.mu.Lock()
				b.agentSessionID = ev.SessionID
				b.mu.Unlock()
			}
			b.detector.FeedOSC26(ev.Agent, ev.State, ev.SessionID, ev.Message, ev.Progress)
		},
		OnDir: b.handleOSCDir,
		OnTitle: func(title string) {
			b.handleOSCTitle(title)
			b.detector.FeedTitle(title)
		},
		OnClipboard: func(text string) {
			b.mu.Lock()
			b.clipboard = text
			b.mu.Unlock()
		},
		OnShellPID: b.handleShellPID,
	})

	// If the block was launched directly with a coding agent command, bind it immediately.
	if len(opts.Command) > 0 {
		b.detector.FeedCommandMark(agent.MarkOutputStart, strings.Join(opts.Command, " "), 0, false)
	}

	spawnCmd, spawnEnv := shellint.Inject(opts.Command, env)

	term, err := terminal.New(terminal.Options{
		Command: spawnCmd,
		Dir:     dir,
		Env:     spawnEnv,
		OnOutput: func(p []byte) {
			b.FeedOSC(p)
			b.detector.FeedOutput(p)
			b.signalWakers()
		},
		OnDir: func(d string) {
			b.handleOSCDir(d)
		},
		OnTitle: func(title string) {
			b.handleOSCTitle(title)
			b.detector.FeedTitle(title)
			b.signalWakers()
		},
		OnBell: func() {
			b.detector.FeedBell()
			b.signalWakers()
		},
		OnCommandMark: func(mark terminal.CommandMark) {
			b.handleCommandMark(mark)
			b.detector.FeedCommandMark(agent.MarkKind(mark.Kind), mark.Command, mark.ExitCode, mark.HasExitCode)
			b.signalWakers()
		},
		OnExit: func(code int) {
			b.handleExit(code)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("start terminal block: %w", err)
	}
	b.term = term

	// Calling Resize immediately cancels base/terminal's 500ms initial-layout delay
	// so the PTY process starts right away with the requested grid dimensions.
	term.Resize(cols, rows)

	go b.runMonitor()
	return b, nil
}

func (b *TerminalBlock) Flavor() string      { return "terminal" }
func (b *TerminalBlock) CreatorName() string { return CreatorTerminal }

func (b *TerminalBlock) emit(typ string, payload any) {
	if b.onEvent == nil {
		return
	}
	var raw json.RawMessage
	if payload != nil {
		if encoded, err := segjson.Marshal(payload); err == nil {
			raw = encoded
		}
	}
	b.onEvent(protocol.Event{
		Type:      typ,
		SessionID: b.sessionID,
		WindowID:  b.windowID,
		BlockID:   b.id,
		Data:      raw,
	})
}

func (b *TerminalBlock) handleShellPID(pid int) {
	if pid <= 0 {
		return
	}
	b.mu.Lock()
	// Keep the root PTY shell PID so nested subshells do not mask sibling jobs.
	if b.shellPID == 0 {
		b.shellPID = pid
	}
	b.mu.Unlock()
}

// ShellPID returns the cached root child PID of this terminal block, or 0 if not yet known.
func (b *TerminalBlock) ShellPID() int {
	b.mu.RLock()
	pid := b.shellPID
	b.mu.RUnlock()
	return pid
}

// ResolveShellPID returns the block's root PTY child PID, falling back to WEFT_BLOCK
// environment inspection on direct children of the server when OSC 7502 has not fired
// (e.g. direct non-shell commands). Workaround until NSGo exposes base/terminal.Terminal.Pid():
// https://github.com/nsgo-dev/nsgo/issues/3559
func (b *TerminalBlock) ResolveShellPID() int {
	b.mu.RLock()
	pid := b.shellPID
	exited := b.exited || b.closed
	b.mu.RUnlock()
	if pid > 0 || exited {
		return pid
	}
	if byBlock := sysinfo.BlockPIDsFromEnv(os.Getpid()); len(byBlock) > 0 {
		if found := byBlock[b.id]; found > 0 {
			b.handleShellPID(found)
			return found
		}
	}
	return 0
}

// ListeningPorts returns TCP listening ports owned strictly by this block's process tree.
func (b *TerminalBlock) ListeningPorts() []protocol.PortInfo {
	pid := b.ResolveShellPID()
	if pid <= 0 {
		return []protocol.PortInfo{}
	}
	ports := sysinfo.ListeningPortsForTrees(map[int]string{pid: b.id}, 0)
	if ports == nil {
		return []protocol.PortInfo{}
	}
	return ports
}

func (b *TerminalBlock) handleOSCStatus(st protocol.ProgramStatus) {
	b.mu.Lock()
	cp := st
	b.status = &cp
	b.mu.Unlock()
	b.emit("block.status_changed", cp)
	if cp.State == protocol.ProgramStateDone || cp.State == protocol.ProgramStateIdle {
		b.flushPromptQueueIfReady()
	}
}

func (b *TerminalBlock) handleCommandMark(mark terminal.CommandMark) {
	shouldFlush := false
	b.mu.Lock()
	b.hasShellIntegration = true
	switch mark.Kind {
	case terminal.CommandPromptStart, terminal.CommandInputStart:
		b.atPrompt = true
		b.cmdRunning = false
		shouldFlush = len(b.promptQueue) > 0
	case terminal.CommandOutputStart:
		b.atPrompt = false
		b.cmdRunning = true
		if mark.Command != "" {
			b.lastCommand = mark.Command
		}
	case terminal.CommandEnd:
		b.cmdSeq++
		b.cmdRunning = false
		b.lastCmdExit = mark.ExitCode
		b.hasLastCmdExit = mark.HasExitCode
		shouldFlush = len(b.promptQueue) > 0
	}
	b.mu.Unlock()
	if shouldFlush {
		b.flushPromptQueueIfReady()
	}
}

// QueuePrompt submits text to the terminal immediately if idle/forced, or enqueues
// it on the pane's FIFO Prompt Queue until the active turn/command completes.
// Never sends Enter while the pane is waiting on a Blocked approval prompt.
func (b *TerminalBlock) QueuePrompt(text, source string, submitNow bool) (status string, queued int, err error) {
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return "", 0, errors.New("empty prompt text")
	}
	b.mu.Lock()
	if b.exited || b.closed {
		b.mu.Unlock()
		return "", 0, errors.New("terminal block is not running")
	}
	curState := ""
	if b.status != nil {
		curState = b.status.State
	}
	if curState == protocol.ProgramStateBlocked {
		if submitNow {
			b.mu.Unlock()
			return "", len(b.promptQueue), errors.New("pane is awaiting approval (blocked); refusing immediate submit")
		}
		b.promptSeq++
		b.promptQueue = append(b.promptQueue, protocol.QueuedPrompt{
			ID:        fmt.Sprintf("pq_%d", b.promptSeq),
			Text:      text,
			Source:    source,
			CreatedAt: time.Now().UTC(),
		})
		q := len(b.promptQueue)
		b.mu.Unlock()
		b.emit("block.queue_changed", map[string]any{"count": q})
		return "queued", q, nil
	}

	busy := curState == protocol.ProgramStateWorking || b.cmdRunning || len(b.promptQueue) > 0
	if !submitNow && busy {
		b.promptSeq++
		b.promptQueue = append(b.promptQueue, protocol.QueuedPrompt{
			ID:        fmt.Sprintf("pq_%d", b.promptSeq),
			Text:      text,
			Source:    source,
			CreatedAt: time.Now().UTC(),
		})
		q := len(b.promptQueue)
		b.mu.Unlock()
		b.emit("block.queue_changed", map[string]any{"count": q})
		return "queued", q, nil
	}
	b.mu.Unlock()

	if !b.sendSubmittedPrompt(text) {
		return "", b.QueuedPromptCount(), errInputRefused
	}
	return "sent", b.QueuedPromptCount(), nil
}

// sendSubmittedPrompt types text followed by Enter and reports whether the
// terminal accepted the text.
func (b *TerminalBlock) sendSubmittedPrompt(text string) bool {
	if strings.Contains(text, "\n") {
		if !b.Paste(text) {
			return false
		}
		b.WriteInput([]byte("\r"))
		return true
	}
	return b.WriteInput([]byte(text + "\r"))
}

func (b *TerminalBlock) flushPromptQueueIfReady() {
	b.mu.Lock()
	if b.exited || b.closed || len(b.promptQueue) == 0 || b.cmdRunning {
		b.mu.Unlock()
		return
	}
	if b.status != nil && (b.status.State == protocol.ProgramStateBlocked || b.status.State == protocol.ProgramStateWorking) {
		b.mu.Unlock()
		return
	}
	next := b.promptQueue[0]
	b.promptQueue = append([]protocol.QueuedPrompt(nil), b.promptQueue[1:]...)
	b.mu.Unlock()

	if !b.sendSubmittedPrompt(next.Text) {
		// Keep the prompt at the head of the queue for the next flush.
		b.mu.Lock()
		b.promptQueue = append([]protocol.QueuedPrompt{next}, b.promptQueue...)
		b.mu.Unlock()
		return
	}
	b.mu.Lock()
	rem := len(b.promptQueue)
	b.mu.Unlock()
	b.emit("block.queue_changed", map[string]any{"count": rem, "flushed_id": next.ID})
}

func (b *TerminalBlock) ListQueuedPrompts() []protocol.QueuedPrompt {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]protocol.QueuedPrompt, len(b.promptQueue))
	copy(out, b.promptQueue)
	return out
}

func (b *TerminalBlock) QueuedPromptCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.promptQueue)
}

func (b *TerminalBlock) ClearQueuedPrompts() int {
	b.mu.Lock()
	n := len(b.promptQueue)
	b.promptQueue = nil
	b.mu.Unlock()
	if n > 0 {
		b.emit("block.queue_changed", map[string]any{"count": 0})
	}
	return n
}

// ExecInPane runs command inside this live shell pane, waits for completion
// (via OSC 133;D when shell integration is active, or via POSIX sentinels otherwise),
// and returns the captured output and exact exit code.
func (b *TerminalBlock) ExecInPane(ctx context.Context, command string, timeout time.Duration) (output string, exitCode int, err error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", 1, errors.New("empty command")
	}
	if b.term == nil {
		return "", 1, errors.New("terminal not initialized")
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Use unique begin/end sentinels so exact exit code and stdout/stderr capture work
	// reliably across zsh, bash, fish, and plain /bin/sh (even when OSC 133 isn't loaded).
	token := fmt.Sprintf("WEFTEXEC%d", time.Now().UnixNano())
	beginMark := "__" + token + "_BEGIN__"
	endPrefix := "__" + token + "_END_"
	// Emit markers via printf so the echoed input line (which contains printf '...') never
	// matches the literal output marker lines.
	wrapped := fmt.Sprintf(
		"printf '\\n__%s''_BEGIN__\\n'; ( %s ); __weft_ec=$?; printf '\\n__%s''_END_%%d__\\n' \"$__weft_ec\"\r",
		token, command, token,
	)

	waker := b.registerWaker()
	defer b.unregisterWaker(waker)

	if !b.WriteInput([]byte(wrapped)) {
		return "", 1, errInputRefused
	}

	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	for {
		text := strings.ReplaceAll(b.term.Text(), "\r\n", "\n")
		if bIdx := strings.LastIndex(text, beginMark); bIdx >= 0 {
			after := text[bIdx+len(beginMark):]
			if eIdx := strings.Index(after, endPrefix); eIdx >= 0 {
				rest := after[eIdx+len(endPrefix):]
				if closeIdx := strings.Index(rest, "__"); closeIdx > 0 {
					if ec, err := strconv.Atoi(rest[:closeIdx]); err == nil && ec >= 0 {
						body := strings.TrimPrefix(after[:eIdx], "\n")
						body = strings.TrimSuffix(body, "\n")
						return body, ec, nil
					}
				}
			}
		}
		b.mu.RLock()
		exited := b.exited || b.closed
		b.mu.RUnlock()
		if exited {
			return "", 1, errors.New("terminal exited while executing command")
		}
		select {
		case <-execCtx.Done():
			return "", 124, fmt.Errorf("exec timed out after %s", timeout)
		case <-waker:
		case <-ticker.C:
		}
	}
}

// ScrollbackTail returns up to maxLines / maxBytes of recent scrollback text for snapshot recovery.
func (b *TerminalBlock) ScrollbackTail(maxLines, maxBytes int) string {
	if b.term == nil {
		return ""
	}
	return scrollbackTailFromText(b.term.Text(), maxLines, maxBytes)
}

func scrollbackTailFromText(raw string, maxLines, maxBytes int) string {
	if raw == "" {
		return ""
	}
	var stackSpans [64][2]int
	spans := stackSpans[:0]
	totalBytes := 0
	skippingBlank := true
	modified := false
	cur := len(raw)

	for {
		nl := strings.LastIndexByte(raw[:cur], '\n')
		start := nl + 1
		end := cur
		if end < len(raw) && end > start && raw[end-1] == '\r' {
			end--
			if !skippingBlank {
				modified = true
			}
		}
		if skippingBlank {
			if strings.TrimSpace(raw[start:end]) == "" {
				if nl < 0 {
					break
				}
				cur = nl
				continue
			}
			skippingBlank = false
		}
		lineLen := end - start
		if len(spans) > 0 {
			totalBytes++ // '\n' separator
		}
		totalBytes += lineLen
		spans = append(spans, [2]int{start, end})
		if (maxLines > 0 && len(spans) >= maxLines) || (maxBytes > 0 && totalBytes >= maxBytes) {
			break
		}
		if nl < 0 {
			break
		}
		cur = nl
	}
	if len(spans) == 0 {
		return ""
	}
	var out string
	if !modified {
		out = raw[spans[len(spans)-1][0]:spans[0][1]]
	} else if len(spans) == 1 {
		out = raw[spans[0][0]:spans[0][1]]
	} else {
		var sb strings.Builder
		sb.Grow(totalBytes)
		for i := len(spans) - 1; i >= 0; i-- {
			if i < len(spans)-1 {
				sb.WriteByte('\n')
			}
			sp := spans[i]
			sb.WriteString(raw[sp[0]:sp[1]])
		}
		out = sb.String()
	}
	if maxBytes > 0 && len(out) > maxBytes {
		out = out[len(out)-maxBytes:]
	}
	return out
}

// FeedRecoveryTranscript writes a dimmed prior-session scrollback transcript into the VT
// without emitting it to the PTY process.
func (b *TerminalBlock) FeedRecoveryTranscript(transcript string) {
	if b.term == nil || strings.TrimSpace(transcript) == "" {
		return
	}
	var buf strings.Builder
	buf.WriteString("\x1b[2m")
	buf.WriteString(strings.ReplaceAll(transcript, "\n", "\r\n"))
	buf.WriteString("\x1b[0m\r\n\x1b[2m--- restored session ---\x1b[0m\r\n")
	b.term.Feed([]byte(buf.String()))
}

func (b *TerminalBlock) handleOSCResume(rec protocol.ResumeRecord) {
	b.mu.Lock()
	b.resumeRecords = append(b.resumeRecords, rec)
	if len(b.resumeRecords) > 64 {
		b.resumeRecords = b.resumeRecords[len(b.resumeRecords)-64:]
	}
	b.mu.Unlock()
	b.emit("block.resume_recorded", rec)
}

func (b *TerminalBlock) handleOSCNotification(n protocol.TerminalNotification) {
	b.mu.Lock()
	b.notifications = append(b.notifications, n)
	if len(b.notifications) > 64 {
		b.notifications = b.notifications[len(b.notifications)-64:]
	}
	b.mu.Unlock()
	b.emit("block.notification", n)
}

func (b *TerminalBlock) handleOSCDir(dir string) {
	if dir == "" {
		return
	}
	b.mu.Lock()
	changed := b.pwd != dir
	b.pwd = dir
	b.mu.Unlock()
	if changed {
		b.emit("block.pwd_changed", map[string]any{"pwd": dir})
	}
}

func (b *TerminalBlock) handleOSCTitle(title string) {
	b.mu.Lock()
	changed := b.title != title
	b.title = title
	b.mu.Unlock()
	if changed {
		b.emit("block.title_changed", map[string]any{"title": title})
	}
}

func (b *TerminalBlock) handleExit(code int) {
	b.mu.Lock()
	if b.exited {
		b.mu.Unlock()
		return
	}
	c := code
	b.exited = true
	b.exitCode = &c
	b.mu.Unlock()

	b.signalWakers()
	b.emit("block.exited", map[string]any{"exit_code": code})
}

// FeedOSC feeds raw or mirrored terminal byte chunks into the block's OSC parser.
func (b *TerminalBlock) FeedOSC(data []byte) {
	if len(data) == 0 || b.oscParser == nil {
		return
	}
	b.oscParser.Feed(data)
}

func (b *TerminalBlock) runMonitor() {
	// Title and exit changes arrive immediately via callbacks/Done(); this low-frequency
	// fallback ticker only tracks CWD and grid dimensions without burning idle CPU.
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	doneCh := b.term.Done()
	for {
		select {
		case <-b.stopCh:
			return
		case <-doneCh:
			b.syncFromTerminal()
			b.handleExit(b.term.ExitCode())
			return
		case <-ticker.C:
			b.syncFromTerminal()
		}
	}
}

func (b *TerminalBlock) syncFromTerminal() {
	if b.term == nil {
		return
	}
	if d := b.term.Dir(); d != "" {
		b.handleOSCDir(d)
	}
	if t := b.term.Title(); t != "" {
		b.handleOSCTitle(t)
	}
	cols, rows := b.term.Size()
	if cols > 0 && rows > 0 {
		b.mu.Lock()
		b.cols = cols
		b.rows = rows
		b.mu.Unlock()
	}
}

func (b *TerminalBlock) registerWaker() chan struct{} {
	ch := make(chan struct{}, 1)
	b.wakeMu.Lock()
	b.wakers[ch] = struct{}{}
	b.wakerCount.Store(int32(len(b.wakers)))
	b.wakeMu.Unlock()
	return ch
}

func (b *TerminalBlock) unregisterWaker(ch chan struct{}) {
	b.wakeMu.Lock()
	delete(b.wakers, ch)
	b.wakerCount.Store(int32(len(b.wakers)))
	b.wakeMu.Unlock()
}

func (b *TerminalBlock) signalWakers() {
	if b.wakerCount.Load() == 0 {
		return
	}
	b.wakeMu.Lock()
	for ch := range b.wakers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	b.wakeMu.Unlock()
}

func (b *TerminalBlock) FillView(view *protocol.BlockView) {
	b.syncFromTerminal()
	b.mu.RLock()
	pwd := b.pwd
	view.CreatorName = CreatorTerminal
	view.Flavor = "terminal"
	view.Owner = b.owner
	view.Title = b.title
	view.Pwd = pwd
	view.Exited = b.exited
	if b.exitCode != nil {
		c := *b.exitCode
		view.ExitCode = &c
	}
	if b.status != nil {
		st := *b.status
		view.Status = &st
	}
	view.AgentSessionID = b.agentSessionID
	view.QueuedPrompts = len(b.promptQueue)
	view.Cols = b.cols
	view.Rows = b.rows
	b.mu.RUnlock()

	if pwd != "" {
		gi := sysinfo.InspectGit(pwd)
		view.GitBranch = gi.Branch
		view.GitDirty = gi.Dirty
	}
}

func (b *TerminalBlock) SetOwner(clientID string) {
	b.mu.Lock()
	b.owner = clientID
	b.mu.Unlock()
}

func (b *TerminalBlock) Owner() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.owner
}

func (b *TerminalBlock) Pwd() string {
	b.syncFromTerminal()
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.pwd
}

func (b *TerminalBlock) Title() string {
	b.syncFromTerminal()
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.title
}

func (b *TerminalBlock) Command() []string {
	return append([]string(nil), b.command...)
}

// errInputRefused reports that the terminal refused input because its input
// queue is full or it has closed.
var errInputRefused = protocol.NewRPCError(protocol.ErrCodeConflict, "terminal refused input: its input queue is full or it has closed", nil)

// WriteInput sends data to the program as if typed and reports whether the
// terminal accepted it; it refuses data while its input queue is full or after
// it closes.
func (b *TerminalBlock) WriteInput(data []byte) bool {
	if len(data) == 0 || b.term == nil {
		return true
	}
	if !b.term.Send(data) {
		return false
	}
	if b.detector != nil {
		b.detector.FeedInput(data)
	}
	b.signalWakers()
	return true
}

// Paste pastes text into the program and reports whether the terminal accepted it.
func (b *TerminalBlock) Paste(text string) bool {
	if b.term == nil {
		return true
	}
	if !b.term.Paste(text) {
		return false
	}
	if b.detector != nil && len(text) > 0 {
		b.detector.FeedInput([]byte(text))
	}
	b.signalWakers()
	return true
}

// ResizeFromClient negotiates terminal resize with ownership awareness.
// If the block has no owner, or clientID matches the owner, or force is true,
// the PTY is resized and owner is updated if previously unset.
func (b *TerminalBlock) ResizeFromClient(clientID string, cols, rows, cellW, cellH int, force bool) bool {
	if cols <= 0 || rows <= 0 || b.term == nil {
		return false
	}
	b.mu.Lock()
	if b.owner != "" && clientID != "" && b.owner != clientID && !force {
		b.mu.Unlock()
		return false
	}
	if b.owner == "" && clientID != "" {
		b.owner = clientID
	}
	b.cols = cols
	b.rows = rows
	b.mu.Unlock()

	if cellW > 0 && cellH > 0 {
		b.term.ResizePixels(cols, rows, cellW, cellH)
	} else {
		b.term.Resize(cols, rows)
	}
	b.signalWakers()
	return true
}

func (b *TerminalBlock) Size() (int, int) {
	if b.term != nil {
		if cols, rows := b.term.Size(); cols > 0 && rows > 0 {
			return cols, rows
		}
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cols, b.rows
}

func (b *TerminalBlock) Clear() bool {
	if b.term == nil {
		return false
	}
	ok := b.term.ClearScreen()
	b.term.ClearScrollback()
	b.signalWakers()
	return ok
}

func (b *TerminalBlock) Reset() {
	if b.term == nil {
		return
	}
	b.term.Reset()
	b.term.ClearScrollback()
	b.signalWakers()
}

func (b *TerminalBlock) Format(params client.TerminalFormatParams) client.TerminalFormatResult {
	cols, rows := b.Size()
	format := strings.ToLower(strings.TrimSpace(params.Format))
	if format == "" {
		format = "plain"
	}

	var content string
	switch format {
	case "ansi", "vt":
		raw := b.term.History()
		if len(raw) == 0 {
			content = b.term.Text()
		} else {
			content = string(raw)
		}
	case "html":
		plain := sliceLines(b.term.Text(), rows, params.Scrollback, params.Lines, params.Trim)
		content = "<pre class=\"weft-terminal\">" + html.EscapeString(plain) + "</pre>"
		return client.TerminalFormatResult{
			BlockID: b.id,
			Format:  format,
			Content: content,
			Cols:    cols,
			Rows:    rows,
		}
	case "json":
		plain := sliceLines(b.term.Text(), rows, params.Scrollback, params.Lines, params.Trim)
		lines := strings.Split(plain, "\n")
		encoded, _ := segjson.Marshal(struct {
			Cols  int      `json:"cols"`
			Rows  int      `json:"rows"`
			Lines []string `json:"lines"`
		}{
			Cols:  cols,
			Rows:  rows,
			Lines: lines,
		})
		return client.TerminalFormatResult{
			BlockID: b.id,
			Format:  format,
			Content: string(encoded),
			Cols:    cols,
			Rows:    rows,
		}
	default: // "plain", "text"
		content = b.term.Text()
	}

	content = sliceLines(content, rows, params.Scrollback, params.Lines, params.Trim)
	return client.TerminalFormatResult{
		BlockID: b.id,
		Format:  format,
		Content: content,
		Cols:    cols,
		Rows:    rows,
	}
}

func sliceLines(text string, rows int, scrollback bool, maxLines int, trim bool) string {
	limit := 0
	if maxLines > 0 {
		limit = maxLines
	} else if !scrollback && rows > 0 {
		limit = rows
	}

	if limit > 0 {
		var stackSpans [64][2]int
		spans := stackSpans[:0]
		if limit > len(stackSpans) {
			spans = make([][2]int, 0, min(limit, 512))
		}
		totalBytes := 0
		skippingEmpty := trim
		modified := false
		cur := len(text)

		for len(spans) < limit {
			nl := strings.LastIndexByte(text[:cur], '\n')
			start := nl + 1
			end := cur
			if end < len(text) && end > start && text[end-1] == '\r' {
				end--
				if len(spans) > 0 {
					modified = true
				}
			}
			if trim {
				origEnd := end
				for end > start && (text[end-1] == ' ' || text[end-1] == '\t') {
					end--
				}
				if skippingEmpty {
					if end == start {
						if nl < 0 {
							break
						}
						cur = nl
						continue
					}
					skippingEmpty = false
				} else if end != origEnd && len(spans) > 0 {
					modified = true
				}
			}
			if len(spans) > 0 {
				totalBytes++ // '\n' separator
			}
			totalBytes += end - start
			spans = append(spans, [2]int{start, end})
			if nl < 0 {
				break
			}
			cur = nl
		}
		if len(spans) == 0 {
			return ""
		}
		if !modified {
			return text[spans[len(spans)-1][0]:spans[0][1]]
		}
		if len(spans) == 1 {
			return text[spans[0][0]:spans[0][1]]
		}
		var sb strings.Builder
		sb.Grow(totalBytes)
		for i := len(spans) - 1; i >= 0; i-- {
			if i < len(spans)-1 {
				sb.WriteByte('\n')
			}
			sp := spans[i]
			sb.WriteString(text[sp[0]:sp[1]])
		}
		return sb.String()
	}

	// Unbounded scrollback output.
	if !trim {
		if strings.Index(text, "\r\n") < 0 {
			return text
		}
		return strings.ReplaceAll(text, "\r\n", "\n")
	}

	// Find the end of the last non-empty trimmed line by scanning backwards.
	cur := len(text)
	lastLineEnd := -1
	for {
		nl := strings.LastIndexByte(text[:cur], '\n')
		start := nl + 1
		end := cur
		if end < len(text) && end > start && text[end-1] == '\r' {
			end--
		}
		for end > start && (text[end-1] == ' ' || text[end-1] == '\t') {
			end--
		}
		if end > start {
			lastLineEnd = cur
			break
		}
		if nl < 0 {
			break
		}
		cur = nl
	}
	if lastLineEnd < 0 {
		return ""
	}

	var sb strings.Builder
	sb.Grow(lastLineEnd)
	pos := 0
	for {
		nl := strings.IndexByte(text[pos:lastLineEnd], '\n')
		var end int
		var hasNL bool
		if nl >= 0 {
			end = pos + nl
			hasNL = true
		} else {
			end = lastLineEnd
		}
		lineEnd := end
		if lineEnd < len(text) && lineEnd > pos && text[lineEnd-1] == '\r' {
			lineEnd--
		}
		for lineEnd > pos && (text[lineEnd-1] == ' ' || text[lineEnd-1] == '\t') {
			lineEnd--
		}
		if pos > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(text[pos:lineEnd])
		if !hasNL {
			break
		}
		pos = end + 1
	}
	return sb.String()
}

// ServeMirror streams base/terminal.Mirror frames to a connected weft.terminal.mirror.v1
// client and routes incoming FrameInput / FrameResize frames back to the PTY.
func (b *TerminalBlock) ServeMirror(ctx context.Context, conn client.DataConn, clientID string) error {
	defer conn.Close()

	if b.term == nil {
		_ = conn.WriteFrame(protocol.FrameError, []byte("terminal runtime unavailable"))
		return errors.New("terminal runtime unavailable")
	}

	mirror, err := b.term.NewMirror()
	if err != nil {
		_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
		return err
	}
	defer mirror.Close()

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	waker := b.registerWaker()
	defer b.unregisterWaker(waker)

	// Read client frames (input, resize, ping, EOF) concurrently.
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer cancel()
		into, hasInto := conn.(client.FrameIntoReader)
		var inBuf []byte
		if hasInto {
			inBuf = make([]byte, 4096)
		}
		for {
			var (
				typ     byte
				payload []byte
				err     error
			)
			if hasInto {
				typ, payload, err = into.ReadFrameInto(inBuf)
			} else {
				typ, payload, err = conn.ReadFrame()
			}
			if err != nil {
				return
			}
			switch typ {
			case protocol.FrameInput:
				if len(payload) > 0 {
					b.WriteInput(payload)
				}
			case protocol.FrameResize:
				if r, err := protocol.ParseResizePayload(payload); err == nil {
					b.ResizeFromClient(clientID, r.Cols, r.Rows, r.CellW, r.CellH, false)
				}
			case protocol.FramePing:
				_ = conn.WriteFrame(protocol.FramePong, payload)
			case protocol.FrameEOF:
				return
			}
		}
	}()

	sentCols, sentRows := 0, 0
	var resizeBuf [96]byte
	var resizeReq protocol.ResizePayload
	sendResize := func(cols, rows int) error {
		resizeReq = protocol.ResizePayload{
			Cols: cols,
			Rows: rows,
		}
		payload := protocol.AppendResizePayloadPtr(resizeBuf[:0], &resizeReq)
		return conn.WriteFrame(protocol.FrameResize, payload)
	}

	sendFrame := func() (sent bool, due bool, err error) {
		for attempt := 0; attempt < 4; attempt++ {
			cols, rows := b.term.Size()
			if cols > 0 && rows > 0 && (cols != sentCols || rows != sentRows) {
				if err := sendResize(cols, rows); err != nil {
					return false, false, err
				}
				sentCols, sentRows = cols, rows
				sent = true
			}
			frame, frameDue := mirror.Frame()
			afterCols, afterRows := b.term.Size()
			if afterCols > 0 && afterRows > 0 && (afterCols != sentCols || afterRows != sentRows) {
				// A concurrent PTY resize raced with mirror.Frame(); sync the new
				// dimensions first and re-emit a clean frame for the client.
				mirror.Reset()
				continue
			}
			if len(frame) > 0 {
				sent = true
				if err := conn.WriteFrame(protocol.FrameData, frame); err != nil {
					return sent, false, err
				}
			}
			return sent, frameDue, nil
		}
		return sent, true, nil
	}

	// Send initial full snapshot immediately.
	if _, _, err := sendFrame(); err != nil {
		return err
	}

	// Adaptive polling: stay at 60Hz (16ms) during active typing/output and for a ~250ms
	// grace window afterwards, then back off smoothly up to 150ms when idle to save CPU/battery.
	// Any input, resize, title, bell, or command mark wakes the loop immediately via waker.
	idleStreak := 0
	timer := time.NewTimer(mirrorPollInterval(0))
	defer timer.Stop()

	doneCh := b.term.Done()
	for {
		select {
		case <-streamCtx.Done():
			return nil
		case <-b.stopCh:
			_ = conn.WriteFrame(protocol.FrameEOF, nil)
			return nil
		case <-doneCh:
			// Flush any final screen updates after process exit, then signal EOF.
			_, _, _ = sendFrame()
			_ = conn.WriteFrame(protocol.FrameEOF, nil)
			return nil
		case <-waker:
			idleStreak = 0
			if _, _, err := sendFrame(); err != nil {
				return err
			}
			resetTimer(timer, mirrorPollInterval(0))
		case <-timer.C:
			sent, due, err := sendFrame()
			if err != nil {
				return err
			}
			if sent || due {
				idleStreak = 0
			} else {
				idleStreak++
			}
			timer.Reset(mirrorPollInterval(idleStreak))
		}
	}
}

func mirrorPollInterval(idleStreak int) time.Duration {
	switch {
	case idleStreak < 16:
		return 16 * time.Millisecond
	case idleStreak < 32:
		return 33 * time.Millisecond
	case idleStreak < 48:
		return 80 * time.Millisecond
	default:
		return 150 * time.Millisecond
	}
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

func (b *TerminalBlock) HandleEvent(_ context.Context, _ *Server, clientID, eventType string, data map[string]any) (any, error) {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "key", "send_key":
		key := stringArg(data, "key")
		if key == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing key", nil)
		}
		seq := encodeKeyFallback(key)
		if len(seq) == 0 {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("unsupported key %q", key), nil)
		}
		if !b.WriteInput(seq) {
			return nil, errInputRefused
		}
		return map[string]any{"ok": true}, nil
	case "input", "write", "text":
		raw, err := decodeWriteData(data)
		if err != nil {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
		}
		if !b.WriteInput(raw) {
			return nil, errInputRefused
		}
		return map[string]any{"ok": true, "bytes": len(raw)}, nil
	case "paste":
		if !b.Paste(stringArg(data, "text")) {
			return nil, errInputRefused
		}
		return map[string]any{"ok": true}, nil
	case "resize":
		cols := intArg(data, "cols")
		rows := intArg(data, "rows")
		cellW := intArg(data, "cell_w")
		cellH := intArg(data, "cell_h")
		applied := b.ResizeFromClient(clientID, cols, rows, cellW, cellH, boolArg(data, "force"))
		return map[string]any{"applied": applied}, nil
	case "osc":
		raw := stringArg(data, "data")
		b.FeedOSC([]byte(raw))
		return map[string]any{"ok": true}, nil
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unsupported terminal event %q", eventType), nil)
	}
}

func (b *TerminalBlock) HandleMethod(ctx context.Context, srv *Server, clientID, method string, params map[string]any) (any, error) {
	m := strings.TrimPrefix(method, "weft.terminal.")
	m = strings.TrimPrefix(m, "terminal.")

	switch m {
	case "write":
		data, err := decodeWriteData(params)
		if err != nil {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
		}
		if !b.WriteInput(data) {
			return nil, errInputRefused
		}
		return map[string]any{"ok": true, "bytes": len(data)}, nil

	case "send_key":
		key := stringArg(params, "key")
		if key == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing key", nil)
		}
		seq := encodeKeyFallback(key)
		if len(seq) == 0 {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("unsupported key %q", key), nil)
		}
		if !b.WriteInput(seq) {
			return nil, errInputRefused
		}
		return map[string]any{"ok": true}, nil

	case "format":
		fp := client.TerminalFormatParams{
			Format:     stringArg(params, "format"),
			Lines:      intArg(params, "lines"),
			Scrollback: boolArg(params, "scrollback"),
			Trim:       boolArg(params, "trim"),
		}
		return b.Format(fp), nil

	case "clear":
		cleared := b.Clear()
		return map[string]any{"cleared": cleared}, nil

	case "reset":
		b.Reset()
		return map[string]any{"reset": true}, nil

	case "resize":
		cols := intArg(params, "cols")
		rows := intArg(params, "rows")
		if cols <= 0 || rows <= 0 {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "cols and rows must be positive", nil)
		}
		cellW := intArg(params, "cell_w")
		cellH := intArg(params, "cell_h")
		force := boolArg(params, "force")
		applied := b.ResizeFromClient(clientID, cols, rows, cellW, cellH, force)
		c, r := b.Size()
		return map[string]any{"applied": applied, "cols": c, "rows": r}, nil

	case "size":
		c, r := b.Size()
		return protocol.ResizePayload{Cols: c, Rows: r}, nil

	case "modes":
		out := protocol.TerminalModes{
			AutoWrap:      true,
			CursorVisible: true,
		}
		if b.term != nil {
			m := b.term.Modes()
			out.AltScreen = m.AltScreen
			out.BracketedPaste = m.BracketedPaste
			out.ApplicationCursor = m.ApplicationCursor
			out.ApplicationKeypad = m.ApplicationKeypad
			out.FocusReporting = m.FocusEvents
			if m.MouseTracking {
				out.MouseTracking = 1
				out.MouseSGR = true
			}
			out.SynchronizedOutput = m.SynchronizedOutput
			out.KittyKeyboardFlags = m.KittyKeyboardFlags
		}
		return out, nil

	case "search":
		query := stringArg(params, "query", "text")
		if query == "" {
			return map[string]any{"matches": []map[string]any{}, "total": 0}, nil
		}
		useRegex := boolArg(params, "regex")
		caseSensitive := boolArg(params, "case_sensitive")
		limit := intArg(params, "limit")
		if limit <= 0 || limit > 500 {
			limit = 100
		}
		text := ""
		if b.term != nil {
			text = b.term.Text()
		}
		matches, total, err := searchTerminalText(text, query, useRegex, caseSensitive, limit)
		if err != nil {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("invalid search regex: %v", err), nil)
		}
		return map[string]any{"matches": matches, "total": total}, nil

	case "pwd":
		return map[string]any{"pwd": b.Pwd()}, nil

	case "title":
		return map[string]any{"title": b.Title()}, nil

	case "process":
		pid := b.ResolveShellPID()
		procs := sysinfo.ProcessesForRoot(pid)
		if len(procs) == 0 {
			cmd := b.Command()
			name := "shell"
			cmdLine := ""
			if len(cmd) > 0 {
				name = filepath.Base(cmd[0])
				cmdLine = strings.Join(cmd, " ")
			}
			state := "running"
			b.mu.RLock()
			if b.exited {
				state = "exited"
			}
			b.mu.RUnlock()
			procs = append(procs, protocol.ProcessInfo{
				PID:     pid,
				Name:    name,
				Command: cmdLine,
				Args:    cmd,
				Cwd:     b.Pwd(),
				State:   state,
			})
		} else {
			procs[0].Cwd = b.Pwd()
		}
		return map[string]any{"processes": procs}, nil

	case "ports":
		return map[string]any{"ports": b.ListeningPorts()}, nil

	case "exec":
		command := stringArg(params, "command", "cmd")
		if command == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing command", nil)
		}
		timeoutSec := intArg(params, "timeout_sec")
		timeout := 60 * time.Second
		if timeoutSec > 0 {
			timeout = time.Duration(timeoutSec) * time.Second
		}
		out, code, err := b.ExecInPane(ctx, command, timeout)
		if err != nil {
			return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), map[string]any{"exit_code": code})
		}
		return map[string]any{"output": out, "exit_code": code}, nil

	case "queue_prompt":
		text := stringArg(params, "text", "prompt")
		if text == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing text", nil)
		}
		source := stringArg(params, "source")
		submitNow := boolArg(params, "now", "submit_now")
		st, count, err := b.QueuePrompt(text, source, submitNow)
		if err != nil {
			return nil, protocol.NewRPCError(protocol.ErrCodeConflict, err.Error(), map[string]any{"queued": count})
		}
		return map[string]any{"status": st, "queued": count}, nil

	case "queue_list":
		return map[string]any{"prompts": b.ListQueuedPrompts()}, nil

	case "queue_clear":
		cleared := b.ClearQueuedPrompts()
		return map[string]any{"cleared": cleared}, nil

	case "program_status":
		b.mu.RLock()
		st := b.status
		b.mu.RUnlock()
		if st == nil {
			return protocol.ProgramStatus{State: protocol.ProgramStateIdle}, nil
		}
		return *st, nil

	case "program_resume_records", "resume_records":
		b.mu.RLock()
		recs := append([]protocol.ResumeRecord(nil), b.resumeRecords...)
		b.mu.RUnlock()
		if recs == nil {
			recs = []protocol.ResumeRecord{}
		}
		return map[string]any{"records": recs}, nil

	case "clipboard_read":
		b.mu.RLock()
		clip := b.clipboard
		b.mu.RUnlock()
		return map[string]any{"text": clip}, nil

	case "list_dir":
		p := stringArg(params, "path")
		if p == "" {
			p = b.Pwd()
		} else if !filepath.IsAbs(p) && b.Pwd() != "" {
			p = filepath.Join(b.Pwd(), p)
		}
		return listDirResult(p)

	case "download_begin":
		p := resolveBlockPath(stringArg(params, "path"), b.Pwd())
		return srv.beginFSDownload(p, boolArg(params, "recursive"))

	case "upload_begin":
		p := resolveBlockPath(stringArg(params, "path"), b.Pwd())
		return srv.beginFSUpload(p, boolArg(params, "recursive"))

	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown terminal method %q", method), nil)
	}
}

func (b *TerminalBlock) Close() error {
	b.stopOnce.Do(func() {
		close(b.stopCh)
	})
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.mu.Unlock()

	b.signalWakers()
	if b.term != nil {
		return b.term.Close()
	}
	return nil
}

func resolveBlockPath(p, cwd string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return cwd
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p)
}

func decodeWriteData(params map[string]any) ([]byte, error) {
	raw := stringArg(params, "data")
	if raw == "" {
		raw = stringArg(params, "text")
	}
	if boolArg(params, "base64") {
		decoded, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("decode base64 data: %w", err)
		}
		return decoded, nil
	}
	return []byte(raw), nil
}

func searchTerminalText(text, query string, useRegex, caseSensitive bool, limit int) ([]map[string]any, int, error) {
	var re *regexp.Regexp
	if useRegex {
		pattern := query
		if !caseSensitive {
			pattern = "(?i)" + pattern
		}
		var err error
		re, err = regexp.Compile(pattern)
		if err != nil {
			return nil, 0, err
		}
	}

	needle := query
	asciiFold := false
	if re == nil && !caseSensitive {
		needle = strings.ToLower(query)
		asciiFold = isASCIIString(needle)
	}

	// Whole-text stdlib SIMD jumping fast path for non-empty plain ASCII searches.
	if re == nil && len(needle) > 0 && (caseSensitive || asciiFold) {
		matches := make([]map[string]any, 0, min(limit, 32))
		if strings.IndexByte(needle, '\n') >= 0 {
			return matches, 0, nil
		}
		var finder asciiFoldFinder
		if !caseSensitive {
			finder = newASCIIFoldFinder(needle)
		}
		total := 0
		lineNum := 1
		pos := 0
		for pos <= len(text) {
			var rel int
			if caseSensitive {
				rel = strings.Index(text[pos:], needle)
			} else {
				rel = finder.index(text[pos:])
			}
			if rel < 0 {
				break
			}
			matchIdx := pos + rel
			nlAfter := strings.IndexByte(text[matchIdx+len(needle):], '\n')
			var lineEnd int
			if nlAfter >= 0 {
				lineEnd = matchIdx + len(needle) + nlAfter
			} else {
				lineEnd = len(text)
			}
			total++
			if len(matches) < limit {
				nlBefore := strings.LastIndexByte(text[pos:matchIdx], '\n')
				var lineStart int
				if nlBefore >= 0 {
					lineStart = pos + nlBefore + 1
					lineNum += strings.Count(text[pos:lineStart], "\n")
				} else {
					lineStart = pos
				}
				trimEnd := lineEnd
				for trimEnd > lineStart && (text[trimEnd-1] == '\r' || text[trimEnd-1] == ' ') {
					trimEnd--
				}
				matches = append(matches, map[string]any{
					"line": lineNum,
					"text": text[lineStart:trimEnd],
				})
				if nlAfter >= 0 {
					lineNum++
				}
			}
			if nlAfter < 0 {
				break
			}
			pos = lineEnd + 1
		}
		return matches, total, nil
	}

	matches := make([]map[string]any, 0, min(limit, 32))
	total := 0
	lineNum := 1
	for rest := text; ; {
		nl := strings.IndexByte(rest, '\n')
		var line string
		if nl >= 0 {
			line = rest[:nl]
		} else {
			line = rest
		}
		matched := false
		switch {
		case re != nil:
			matched = re.MatchString(line)
		case caseSensitive:
			matched = strings.Contains(line, needle)
		case asciiFold:
			matched = indexFoldASCII(line, needle) >= 0
		default:
			matched = strings.Contains(strings.ToLower(line), needle)
		}
		if matched {
			total++
			if len(matches) < limit {
				matches = append(matches, map[string]any{
					"line": lineNum,
					"text": strings.TrimRight(line, "\r "),
				})
			}
		}
		if nl < 0 {
			break
		}
		rest = rest[nl+1:]
		lineNum++
	}
	return matches, total, nil
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func lowerASCIIByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// asciiFreqRank ranks ASCII bytes from rarest (lowest) to most common (highest)
// in typical terminal logs and source code so case-insensitive search anchors on
// the rarest byte of the needle.
var asciiFreqRank = func() [256]uint8 {
	var r [256]uint8
	for i := range r {
		r[i] = 2
	}
	// Digits are moderately common in timestamps/logs.
	for c := '0'; c <= '9'; c++ {
		r[c] = 8
	}
	r[' '] = 60
	r['/'] = 12
	r['.'] = 14
	r['-'] = 14
	r['_'] = 10
	r[':'] = 10
	// Lowercase letters ordered roughly rarest -> most common in English/code logs.
	letters := "zqxjkvbpygfwmucldhroisnate"
	for idx := 0; idx < len(letters); idx++ {
		rank := uint8(20 + idx)
		r[letters[idx]] = rank
		r[letters[idx]-('a'-'A')] = rank
	}
	return r
}()

type asciiFoldFinder struct {
	lowerNeedle string
	anchorIdx   int
	checkIdx    int
	lo, hi      byte
	checkLo     byte
	checkHi     byte
	isLetter    bool
	skipTwo     bool // true when checkIdx == anchorIdx+1 && checkLo == lo
}

func newASCIIFoldFinder(lowerNeedle string) asciiFoldFinder {
	nLen := len(lowerNeedle)
	if nLen == 0 {
		return asciiFoldFinder{}
	}
	// Pick rarest byte as SIMD anchor and second-rarest byte as inline pre-filter.
	anchorIdx := 0
	bestRank := asciiFreqRank[lowerNeedle[0]]
	for i := 1; i < nLen; i++ {
		if rk := asciiFreqRank[lowerNeedle[i]]; rk < bestRank {
			bestRank = rk
			anchorIdx = i
		}
	}

	checkIdx := 0
	if nLen > 1 {
		if anchorIdx == 0 {
			checkIdx = nLen - 1
		}
		bestCheckRank := asciiFreqRank[lowerNeedle[checkIdx]]
		for i := 0; i < nLen; i++ {
			if i == anchorIdx {
				continue
			}
			if rk := asciiFreqRank[lowerNeedle[i]]; rk < bestCheckRank {
				bestCheckRank = rk
				checkIdx = i
			}
		}
	}

	lo := lowerNeedle[anchorIdx]
	hi := lo
	isLetter := lo >= 'a' && lo <= 'z'
	if isLetter {
		hi = lo - ('a' - 'A')
	}
	checkLo := lowerNeedle[checkIdx]
	checkHi := checkLo
	if checkLo >= 'a' && checkLo <= 'z' {
		checkHi = checkLo - ('a' - 'A')
	}

	return asciiFoldFinder{
		lowerNeedle: lowerNeedle,
		anchorIdx:   anchorIdx,
		checkIdx:    checkIdx,
		lo:          lo,
		hi:          hi,
		checkLo:     checkLo,
		checkHi:     checkHi,
		isLetter:    isLetter,
		skipTwo:     nLen > 1 && checkIdx == anchorIdx+1 && checkLo == lo,
	}
}

func (f *asciiFoldFinder) index(s string) int {
	lowerNeedle := f.lowerNeedle
	nLen := len(lowerNeedle)
	if nLen == 0 {
		return 0
	}
	if nLen > len(s) {
		return -1
	}

	anchorIdx := f.anchorIdx
	checkIdx := f.checkIdx
	lo := f.lo
	checkLo := f.checkLo
	checkHi := f.checkHi
	searchStart := anchorIdx
	searchEnd := len(s) - nLen + 1 + anchorIdx

	if !f.isLetter {
		for i := searchStart; i < searchEnd; {
			off := strings.IndexByte(s[i:searchEnd], lo)
			if off < 0 {
				return -1
			}
			hit := i + off
			pos := hit - anchorIdx
			if nLen == 1 {
				return pos
			}
			c2 := s[pos+checkIdx]
			if (c2 == checkLo || c2 == checkHi || c2 >= utf8.RuneSelf) &&
				(nLen == 2 && c2 < utf8.RuneSelf || equalFoldLowerASCIIAll(s[pos:pos+nLen], lowerNeedle)) {
				return pos
			}
			if f.skipTwo && c2 < utf8.RuneSelf {
				i = hit + 2
			} else {
				i = hit + 1
			}
		}
		return -1
	}

	hi := f.hi
	skipTwo := f.skipTwo
	const chunkSize = 16 * 1024
	for chunkStart := searchStart; chunkStart < searchEnd; chunkStart += chunkSize {
		chunkEnd := min(chunkStart+chunkSize, searchEnd)
		chunk := s[chunkStart:chunkEnd]
		loOff := strings.IndexByte(chunk, lo)
		hiOff := strings.IndexByte(chunk, hi)
		if loOff < 0 && hiOff < 0 {
			continue
		}
		for loOff >= 0 || hiOff >= 0 {
			if loOff >= 0 && (hiOff < 0 || loOff < hiOff) {
				// Tight inner loop over lowercase hits while ahead of the next uppercase hit.
				bound := hiOff
				for loOff >= 0 && (bound < 0 || loOff < bound) {
					pos := chunkStart + loOff - anchorIdx
					if nLen == 1 {
						return pos
					}
					c2 := s[pos+checkIdx]
					if (c2 == checkLo || c2 == checkHi || c2 >= utf8.RuneSelf) &&
						(nLen == 2 && c2 < utf8.RuneSelf || equalFoldLowerASCIIAll(s[pos:pos+nLen], lowerNeedle)) {
						return pos
					}
					next := loOff + 1
					if skipTwo && c2 < utf8.RuneSelf {
						next = loOff + 2
					}
					if next >= len(chunk) {
						loOff = -1
						break
					}
					if rel := strings.IndexByte(chunk[next:], lo); rel >= 0 {
						loOff = next + rel
					} else {
						loOff = -1
					}
				}
				continue
			}

			// Tight inner loop over uppercase hits while ahead of the next lowercase hit.
			bound := loOff
			for hiOff >= 0 && (bound < 0 || hiOff < bound) {
				pos := chunkStart + hiOff - anchorIdx
				if nLen == 1 {
					return pos
				}
				c2 := s[pos+checkIdx]
				if (c2 == checkLo || c2 == checkHi || c2 >= utf8.RuneSelf) &&
					(nLen == 2 && c2 < utf8.RuneSelf || equalFoldLowerASCIIAll(s[pos:pos+nLen], lowerNeedle)) {
					return pos
				}
				next := hiOff + 1
				if skipTwo && c2 < utf8.RuneSelf {
					next = hiOff + 2
				}
				if next >= len(chunk) {
					hiOff = -1
					break
				}
				if rel := strings.IndexByte(chunk[next:], hi); rel >= 0 {
					hiOff = next + rel
				} else {
					hiOff = -1
				}
			}
		}
	}
	return -1
}

// indexFoldASCII finds the first index of lowerNeedle (which must be non-empty lowercase ASCII)
// in s using stdlib SIMD strings.IndexByte anchored on the rarest byte of lowerNeedle, with
// single-case fast paths and inline second-byte verification without allocating.
func indexFoldASCII(s, lowerNeedle string) int {
	f := newASCIIFoldFinder(lowerNeedle)
	return f.index(s)
}

// equalFoldLowerASCIIAll reports whether cand (same length as lowerNeedle)
// equals lowerNeedle under ASCII case-folding, falling back to strings.EqualFold if non-ASCII bytes appear.
func equalFoldLowerASCIIAll(cand, lowerNeedle string) bool {
	for j := 0; j < len(lowerNeedle); j++ {
		c := cand[j]
		if c >= utf8.RuneSelf {
			return strings.EqualFold(cand, lowerNeedle)
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerNeedle[j] {
			return false
		}
	}
	return true
}

// Pre-allocated read-only byte sequences for encodeKeyFallback so common keystrokes allocate zero bytes.
var (
	asciiSingleBytes [128][]byte
	altASCIISeqs     [128][]byte
	csiArrowSeqs     [8][6][]byte // [modCode-1][arrowIdx: A,B,C,D,H,F]
	f1To4Seqs        [8][4][]byte // [modCode-1][P,Q,R,S]
	csiTildeSeqs     [8][25][]byte
	seqBacktab       = []byte{0x1b, '[', 'Z'}
)

func init() {
	for i := 0; i < 128; i++ {
		asciiSingleBytes[i] = []byte{byte(i)}
		altASCIISeqs[i] = []byte{0x1b, byte(i)}
	}
	arrows := [6]byte{'A', 'B', 'C', 'D', 'H', 'F'}
	for m := 1; m <= 8; m++ {
		for idx, fin := range arrows {
			if m == 1 {
				csiArrowSeqs[m-1][idx] = []byte{0x1b, '[', fin}
			} else {
				csiArrowSeqs[m-1][idx] = []byte{0x1b, '[', '1', ';', byte('0' + m), fin}
			}
		}
		fFinals := [4]byte{'P', 'Q', 'R', 'S'}
		for idx, fin := range fFinals {
			if m == 1 {
				f1To4Seqs[m-1][idx] = []byte{0x1b, 'O', fin}
			} else {
				f1To4Seqs[m-1][idx] = []byte{0x1b, '[', '1', ';', byte('0' + m), fin}
			}
		}
		for _, num := range []int{2, 3, 5, 6, 15, 17, 18, 19, 20, 21, 23, 24} {
			p := append(make([]byte, 0, 8), 0x1b, '[')
			p = strconv.AppendInt(p, int64(num), 10)
			if m > 1 {
				p = append(p, ';', byte('0'+m))
			}
			p = append(p, '~')
			csiTildeSeqs[m-1][num] = p
		}
	}
}

// encodeKeyFallback translates Weft named key specifications (e.g. "enter",
// "ctrl+c", "alt+x", "up", "f5") into VT/ANSI byte sequences.
// Temporary helper until NSGo exposes Terminal.SendKey (https://github.com/nsgo-dev/nsgo/issues/3055).
func encodeKeyFallback(name string) []byte {
	raw := strings.TrimSpace(name)
	if raw == "" {
		return nil
	}
	if len(raw) == 1 {
		b := raw[0]
		if b < utf8.RuneSelf {
			return asciiSingleBytes[b]
		}
	}

	var ctrl, alt, shift bool
	key := raw
	if strings.HasSuffix(raw, "++") {
		parseKeyModifiers(raw[:len(raw)-2], &ctrl, &alt, &shift)
		key = "+"
	} else if lastPlus := strings.LastIndexByte(raw, '+'); lastPlus >= 0 {
		parseKeyModifiers(raw[:lastPlus], &ctrl, &alt, &shift)
		key = raw[lastPlus+1:]
	}

	// Fast path for modified single ASCII character keys (e.g. "ctrl+c", "alt+x", "shift+a").
	if len(key) == 1 && key[0] < utf8.RuneSelf {
		b := key[0]
		var singleByte byte
		if ctrl {
			lb := lowerASCIIByte(b)
			switch {
			case lb >= 'a' && lb <= 'z':
				singleByte = (lb - 'a') + 1
			case lb == '@' || lb == ' ':
				singleByte = 0x00
			case lb == '[':
				singleByte = 0x1b
			case lb == '\\':
				singleByte = 0x1c
			case lb == ']':
				singleByte = 0x1d
			case lb == '^' || lb == '6':
				singleByte = 0x1e
			case lb == '_' || lb == '/':
				singleByte = 0x1f
			default:
				singleByte = b
			}
		} else {
			if shift && b >= 'a' && b <= 'z' {
				b -= 'a' - 'A'
			}
			singleByte = b
		}
		if alt {
			return altASCIISeqs[singleByte]
		}
		return asciiSingleBytes[singleByte]
	}

	trimmedKey := strings.TrimSpace(key)
	var lowBuf [16]byte
	low := trimmedKey
	if len(trimmedKey) <= len(lowBuf) {
		needsFold := false
		nonASCII := false
		for i := 0; i < len(trimmedKey); i++ {
			c := trimmedKey[i]
			if c >= utf8.RuneSelf {
				nonASCII = true
				break
			}
			if c >= 'A' && c <= 'Z' {
				needsFold = true
			}
		}
		if nonASCII {
			low = strings.ToLower(trimmedKey)
		} else if needsFold {
			for i := 0; i < len(trimmedKey); i++ {
				lowBuf[i] = lowerASCIIByte(trimmedKey[i])
			}
			low = string(lowBuf[:len(trimmedKey)])
		}
	} else {
		low = strings.ToLower(trimmedKey)
	}

	modIdx := 0
	if shift {
		modIdx += 1
	}
	if alt {
		modIdx += 2
	}
	if ctrl {
		modIdx += 4
	}

	var singleByte byte
	hasSingle := false
	switch low {
	case "enter", "return", "ret", "cr":
		singleByte, hasSingle = '\r', true
	case "escape", "esc":
		singleByte, hasSingle = 0x1b, true
	case "tab":
		if shift {
			return seqBacktab
		}
		singleByte, hasSingle = '\t', true
	case "backtab":
		return seqBacktab
	case "backspace", "bs":
		if ctrl {
			singleByte, hasSingle = 0x08, true
		} else {
			singleByte, hasSingle = 0x7f, true
		}
	case "space", "spc":
		if ctrl {
			singleByte, hasSingle = 0x00, true
		} else {
			singleByte, hasSingle = ' ', true
		}
	case "delete", "del":
		return csiTildeSeqs[modIdx][3]
	case "insert", "ins":
		return csiTildeSeqs[modIdx][2]
	case "up", "arrowup":
		return csiArrowSeqs[modIdx][0]
	case "down", "arrowdown":
		return csiArrowSeqs[modIdx][1]
	case "right", "arrowright":
		return csiArrowSeqs[modIdx][2]
	case "left", "arrowleft":
		return csiArrowSeqs[modIdx][3]
	case "home":
		return csiArrowSeqs[modIdx][4]
	case "end":
		return csiArrowSeqs[modIdx][5]
	case "pageup", "pgup", "page_up", "page-up":
		return csiTildeSeqs[modIdx][5]
	case "pagedown", "pgdn", "pgdown", "page_down", "page-down":
		return csiTildeSeqs[modIdx][6]
	case "f1":
		return f1To4Seqs[modIdx][0]
	case "f2":
		return f1To4Seqs[modIdx][1]
	case "f3":
		return f1To4Seqs[modIdx][2]
	case "f4":
		return f1To4Seqs[modIdx][3]
	case "f5":
		return csiTildeSeqs[modIdx][15]
	case "f6":
		return csiTildeSeqs[modIdx][17]
	case "f7":
		return csiTildeSeqs[modIdx][18]
	case "f8":
		return csiTildeSeqs[modIdx][19]
	case "f9":
		return csiTildeSeqs[modIdx][20]
	case "f10":
		return csiTildeSeqs[modIdx][21]
	case "f11":
		return csiTildeSeqs[modIdx][23]
	case "f12":
		return csiTildeSeqs[modIdx][24]
	default:
		r, sz := utf8.DecodeRuneInString(key)
		if sz == 0 || sz != len(key) {
			return nil
		}
		if !ctrl && shift && unicode.IsLetter(r) {
			r = unicode.ToUpper(r)
		}
		if alt {
			var out [8]byte
			p := append(out[:0], 0x1b)
			p = utf8.AppendRune(p, r)
			res := make([]byte, len(p))
			copy(res, p)
			return res
		}
		return utf8.AppendRune(nil, r)
	}

	if hasSingle {
		if alt {
			return altASCIISeqs[singleByte]
		}
		return asciiSingleBytes[singleByte]
	}
	return nil
}

func parseKeyModifiers(prefix string, ctrl, alt, shift *bool) {
	for rest := prefix; ; {
		tok, after, hasPlus := strings.Cut(rest, "+")
		tok = strings.TrimSpace(tok)
		if len(tok) > 0 && len(tok) <= 8 {
			switch tok {
			case "ctrl", "control", "ctl":
				*ctrl = true
			case "alt", "opt", "option", "meta":
				*alt = true
			case "shift":
				*shift = true
			default:
				var buf [8]byte
				for i := 0; i < len(tok); i++ {
					buf[i] = lowerASCIIByte(tok[i])
				}
				switch string(buf[:len(tok)]) {
				case "ctrl", "control", "ctl":
					*ctrl = true
				case "alt", "opt", "option", "meta":
					*alt = true
				case "shift":
					*shift = true
				}
			}
		}
		if !hasPlus {
			break
		}
		rest = after
	}
}

// Compile-time interface check.
var _ BlockRuntime = (*TerminalBlock)(nil)
var _ io.Closer = (*TerminalBlock)(nil)
