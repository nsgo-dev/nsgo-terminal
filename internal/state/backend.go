package state

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
)

// BlockCallbacks routes terminal emulator events back to the Store.
type BlockCallbacks struct {
	OnTitle       func(blockID, title string)
	OnDir         func(blockID, dir string)
	OnExit        func(blockID string, code int)
	OnOutput      func(blockID string, data []byte)
	OnBell        func(blockID string)
	OnCommandMark func(blockID string, mark terminal.CommandMark)
	OnSearch      func(blockID string, status terminal.SearchStatus)
	// OnNotification reports OSC 9 and OSC 777 requests.
	OnNotification func(blockID, title, body string)
}

// tapConn wraps an io.ReadWriteCloser (preserving Resize / ResizePixels) and forwards
// every chunk read from the stream synchronously to onOutput for live OSC parsing.
// Callers must consume the slice synchronously without retaining it.
type tapConn struct {
	inner    io.ReadWriteCloser
	onOutput func([]byte)
}

func (t *tapConn) Read(p []byte) (int, error) {
	n, err := t.inner.Read(p)
	if n > 0 && t.onOutput != nil {
		t.onOutput(p[:n])
	}
	return n, err
}

func (t *tapConn) Write(p []byte) (int, error) { return t.inner.Write(p) }
func (t *tapConn) Close() error                { return t.inner.Close() }

func (t *tapConn) Resize(cols, rows int) error {
	if r, ok := t.inner.(interface{ Resize(int, int) error }); ok {
		return r.Resize(cols, rows)
	}
	return nil
}

func (t *tapConn) ResizePixels(cols, rows, cellW, cellH int) error {
	if r, ok := t.inner.(interface{ ResizePixels(int, int, int, int) error }); ok {
		return r.ResizePixels(cols, rows, cellW, cellH)
	}
	return t.Resize(cols, rows)
}

// Backend abstracts local embedded PTYs / DemoConns vs remote Weft daemon via pkg/client.
type Backend interface {
	Kind() string
	Address() string
	Connected() bool
	OpenBlockTerminal(ctx context.Context, blockID string, settings Settings, cb BlockCallbacks) (*terminal.Terminal, error)
	Close() error
}

// RemoteSyncer is optionally implemented by ClientBackend to mirror actions to a Weft server.
type RemoteSyncer interface {
	ClientID() string
	Bootstrap(ctx context.Context) ([]protocol.SessionView, error)
	SubscribeEvents() (<-chan protocol.Event, func())
	SyncCreateSession(ctx context.Context, label string) (*protocol.SessionView, error)
	SyncDestroySession(ctx context.Context, sessionID string) error
	SyncRenameSession(ctx context.Context, sessionID, label string) error
	SyncNewWindow(ctx context.Context, sessionID, label string) (*protocol.WindowView, error)
	SyncCloseWindow(ctx context.Context, sessionID, windowID string) error
	SyncFocusWindow(ctx context.Context, sessionID, windowID string) error
	SyncRenameWindow(ctx context.Context, sessionID, windowID, label string) error
	SyncMoveWindow(ctx context.Context, sessionID, windowID string, index int) error
	SyncSplit(ctx context.Context, sessionID, blockID, direction string) (*protocol.BlockView, error)
	SyncCloseBlock(ctx context.Context, sessionID, blockID string) error
	SyncFocusBlock(ctx context.Context, sessionID, blockID string) error
	SyncSwapBlocks(ctx context.Context, sessionID, firstBlockID, secondBlockID string) error
	SyncZoomBlock(ctx context.Context, sessionID, blockID string) error
	SyncResizePane(ctx context.Context, sessionID, blockID, direction string, delta float64) error
	SyncSetSplitRatio(ctx context.Context, sessionID, windowID, blockID, path string, ratio float64) error
	SyncClearBlock(ctx context.Context, sessionID, blockID string) error
	SyncResetBlock(ctx context.Context, sessionID, blockID string) error
	SyncBalance(ctx context.Context, sessionID, windowID string) error
	SyncUndoClose(ctx context.Context, sessionID string) (*protocol.SessionView, error)
	SyncFloatBlock(ctx context.Context, sessionID, blockID string) (*protocol.LayerView, error)
	SyncNewFloating(ctx context.Context, sessionID, windowID string, bounds *[4]float64) (*protocol.LayerView, error)
	SyncResizeLayer(ctx context.Context, sessionID, layerID string, bounds [4]float64) error
	SyncCloseLayer(ctx context.Context, sessionID, layerID string) error
	SyncMinimizeLayer(ctx context.Context, sessionID, layerID string, minimized bool) error
	SyncAttachAll(ctx context.Context) ([]protocol.SessionView, error)
	SyncRawCall(ctx context.Context, method, sessionID string, params map[string]any) (any, error)
	SyncServerPorts(ctx context.Context, sessionID string) ([]protocol.PortInfo, error)
	SyncListHosts(ctx context.Context) ([]protocol.HostConfig, error)
	SyncPutHost(ctx context.Context, host protocol.HostConfig) error
	SyncRemoveHost(ctx context.Context, hostID string) error
}

// DemoConn is a lightweight interactive in-process terminal session used on mobile,
// Web/WASM, and deterministic nsgotest runs when no remote server URL is connected.
type DemoConn struct {
	out *io.PipeReader
	w   *io.PipeWriter

	mu         sync.Mutex
	line       []rune
	esc        []byte
	cols, rows int
	closed     bool
	name       string
}

var demoFiles = map[string]string{
	"README.md":  "# Weft Terminal\n\nCross-platform NSGo multiplexer with Ghostty VT.\nType `help` for commands.\n",
	"init.lua":   "weft.bind('ctrl+a |', 'pane.split', { direction = 'right' })\nweft.bind('ctrl+a -', 'pane.split', { direction = 'down' })\n",
	"deploy.log": "2026-12-07 09:00:01 [INFO] build succeeded in 1.42s\n2026-12-07 09:00:02 [INFO] 48 tests passed\n",
}

// NewDemoConn creates an interactive demo terminal Conn.
func NewDemoConn(name string) *DemoConn {
	r, w := io.Pipe()
	c := &DemoConn{out: r, w: w, cols: 80, rows: 24, name: name}
	go func() {
		c.print("\x1b]2;weft — %s\x07\x1b]7;file://localhost/workspace/weft\x07", name)
		c.print("\x1b[1;36mweft\x1b[0m \x1b[2mv1.0.0 (%s/%s)\x1b[0m — type \x1b[32mhelp\x1b[0m\r\n", runtime.GOOS, runtime.GOARCH)
		c.prompt()
	}()
	return c
}

func (c *DemoConn) Read(p []byte) (int, error) { return c.out.Read(p) }

func (c *DemoConn) Resize(cols, rows int) error {
	c.mu.Lock()
	c.cols, c.rows = cols, rows
	c.mu.Unlock()
	return nil
}

func (c *DemoConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return c.w.Close()
}

func (c *DemoConn) print(format string, args ...any) {
	_, _ = fmt.Fprintf(c.w, format, args...)
}

func (c *DemoConn) prompt() {
	c.print("\x1b[32mweft\x1b[0m:\x1b[34m~/workspace\x1b[0m$ ")
}

func (c *DemoConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, io.ErrClosedPipe
	}
	n := len(p)
	for len(p) > 0 {
		b := p[0]
		if len(c.esc) > 0 || b == 0x1b {
			c.esc = append(c.esc, b)
			p = p[1:]
			c.consumeEscape()
			continue
		}
		r, sz := utf8.DecodeRune(p)
		p = p[sz:]
		switch {
		case r == '\r' || r == '\n':
			c.print("\r\n")
			cmd := strings.TrimSpace(string(c.line))
			c.line = c.line[:0]
			c.exec(cmd)
		case r == 0x7f || r == 0x08:
			if len(c.line) > 0 {
				c.line = c.line[:len(c.line)-1]
				c.print("\b \b")
			}
		case r == 0x03:
			c.line = c.line[:0]
			c.print("^C\r\n")
			c.prompt()
		case r == 0x0c:
			c.print("\x1b[H\x1b[2J")
			c.prompt()
			c.print("%s", string(c.line))
		case r >= ' ':
			c.line = append(c.line, r)
			c.print("%c", r)
		}
	}
	return n, nil
}

func (c *DemoConn) consumeEscape() {
	seq := string(c.esc)
	if len(seq) < 2 || (seq[1] == '[' && len(seq) < 3) {
		return
	}
	if seq[1] == '[' || seq[1] == 'O' {
		last := seq[len(seq)-1]
		if last < 0x40 || last > 0x7e {
			return
		}
	}
	c.esc = c.esc[:0]
}

func (c *DemoConn) exec(line string) {
	name, arg, _ := strings.Cut(line, " ")
	arg = strings.TrimSpace(arg)
	switch name {
	case "":
	case "help":
		c.print("Commands: help, ls, cat FILE, echo TEXT, title TEXT, status STATE [MSG], colors, size, date, clear\r\n")
	case "ls":
		names := make([]string, 0, len(demoFiles))
		for k := range demoFiles {
			names = append(names, k)
		}
		sort.Strings(names)
		c.print("%s\r\n", strings.Join(names, "  "))
	case "cat":
		body, ok := demoFiles[arg]
		if !ok {
			c.print("cat: %s: No such file\r\n", arg)
		} else {
			c.print("%s", strings.ReplaceAll(body, "\n", "\r\n"))
		}
	case "echo":
		c.print("%s\r\n", arg)
	case "title":
		c.print("\x1b]2;%s\x07", arg)
	case "status":
		st, msg, _ := strings.Cut(arg, " ")
		if st == "" {
			st = "idle"
		}
		if msg != "" {
			c.print("\x1b]7501;%s;%s\x07", st, msg)
		} else {
			c.print("\x1b]7501;%s\x07", st)
		}
		c.print("status -> %s\r\n", st)
	case "colors":
		for i := range 16 {
			c.print("\x1b[48;5;%dm  ", i)
			if i == 7 {
				c.print("\x1b[0m\r\n")
			}
		}
		c.print("\x1b[0m\r\n")
	case "size":
		c.print("%dx%d\r\n", c.cols, c.rows)
	case "date":
		c.print("%s\r\n", time.Now().Format(time.RFC1123))
	case "clear":
		c.print("\x1b[H\x1b[2J")
	default:
		c.print("%s: command not found\r\n", name)
	}
	c.prompt()
}
