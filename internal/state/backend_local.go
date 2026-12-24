package state

import (
	"context"
	"runtime"

	"github.com/nsgo-dev/nsgo-terminal/pkg/shellint"
	"github.com/nsgo-dev/nsgo/base/terminal"
)

// LocalBackend runs terminals locally via base/terminal.New on desktop,
// or falls back to interactive in-process DemoConn on mobile/Web/test mode.
type LocalBackend struct {
	demoMode bool
	seq      int
}

// NewLocalBackend constructs a standalone local backend.
func NewLocalBackend(demoMode bool) *LocalBackend {
	return &LocalBackend{demoMode: demoMode}
}

func (b *LocalBackend) Kind() string    { return "local" }
func (b *LocalBackend) Address() string { return "local" }
func (b *LocalBackend) Connected() bool { return true }
func (b *LocalBackend) Close() error    { return nil }

func (b *LocalBackend) useDemo() bool {
	if b.demoMode {
		return true
	}
	return runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js"
}

// terminalOptions are the options of a terminal whose output this process reads.
func terminalOptions(blockID string, settings Settings, cb BlockCallbacks) terminal.Options {
	sb := settings.ScrollbackMB
	if sb <= 0 {
		sb = 10
	}
	return terminal.Options{
		Scrollback:  sb << 20,
		Cursor:      settings.TerminalCursorStyle(),
		CursorBlink: settings.CursorBlink,
		OnOutput: func(p []byte) {
			if cb.OnOutput != nil {
				cb.OnOutput(blockID, p)
			}
		},
		OnDir: func(dir string) {
			if cb.OnDir != nil && dir != "" {
				cb.OnDir(blockID, dir)
			}
		},
		OnTitle: func(title string) {
			if cb.OnTitle != nil {
				cb.OnTitle(blockID, title)
			}
		},
		OnBell: func() {
			if cb.OnBell != nil {
				cb.OnBell(blockID)
			}
		},
		OnCommandMark: func(mark terminal.CommandMark) {
			if cb.OnCommandMark != nil {
				cb.OnCommandMark(blockID, mark)
			}
		},
		OnExit: func(code int) {
			if cb.OnExit != nil {
				cb.OnExit(blockID, code)
			}
		},
		OnSearch: func(s terminal.SearchStatus) {
			if cb.OnSearch != nil {
				cb.OnSearch(blockID, s)
			}
		},
		OnNotification: func(title, body string) {
			if cb.OnNotification != nil {
				cb.OnNotification(blockID, title, body)
			}
		},
	}
}

func (b *LocalBackend) OpenBlockTerminal(_ context.Context, blockID string, settings Settings, cb BlockCallbacks) (*terminal.Terminal, error) {
	b.seq++
	opts := terminalOptions(blockID, settings, cb)
	wrapDemo := func() {
		// terminal.Options.OnOutput already receives every chunk read from Conn.
		opts.Conn = NewDemoConn("shell")
	}
	if b.useDemo() {
		wrapDemo()
	} else {
		opts.Env = append(opts.Env, "WEFT_BLOCK="+blockID)
		cmd, env := shellint.Inject(opts.Command, opts.Env)
		opts.Command = cmd
		opts.Env = env
	}
	term, err := terminal.New(opts)
	if err != nil && !b.useDemo() {
		// Graceful fallback to DemoConn if PTY spawn fails in restricted sandbox.
		wrapDemo()
		term, err = terminal.New(opts)
	}
	return term, err
}
