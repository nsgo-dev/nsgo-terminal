// Package hostconn keeps a terminal's connection to a session its host app provides.
//
// base/terminal ends a terminal for good once its Conn fails, which would lose the scrollback and the pane whenever a network drops. Conn hides those drops: it opens the session again and only reports an end when the session itself ended.
package hostconn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// ErrGone reports that a session no longer exists, so opening it again is pointless.
var ErrGone = errors.New("terminal session is gone")

// ExitError is the read error of a session whose program ended with Code.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// GoneCode is the exit code reported for a session that was gone when it was opened again.
const GoneCode = -1

// Request describes the session a pane needs.
type Request struct {
	PaneID     string
	SessionID  string
	Dir        string
	Cols, Rows int
}

// Options are what a Conn does besides opening its session.
type Options struct {
	Events
	// OrNew opens a new session when the one of the request is gone before the first connection to it.
	OrNew bool
}

// Session is an open connection to a session.
type Session struct {
	ID      string
	Conn    io.ReadWriteCloser
	Resumed bool
}

// OpenFunc opens the session of a request, or creates one when it names none.
type OpenFunc func(ctx context.Context, req Request) (Session, error)

// State tells how a Conn stands.
type State int

const (
	Connecting State = iota
	Connected
	Reconnecting
	Failed
	Ended
)

// Events are called from the goroutine that reads the Conn.
type Events struct {
	OnState func(State, error)
	// OnSession reports the ID the host gave the session.
	OnSession func(id string)
	OnExit    func(code int)
	// OnLate reports a new session the host made for a Conn that was closed meanwhile.
	OnLate func(id string)
}

// steady is how long a connection must have lasted for the next one to be made at once. A shorter one counts as a failed attempt: a proxy may accept connections to a server that is down.
const steady = 5 * time.Second

// maxEarlyInput bounds what is typed before the first connection.
const maxEarlyInput = 64 << 10

var backoff = []time.Duration{300 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

var errClosed = errors.New("connection closed")

// Conn is an io.ReadWriteCloser for base/terminal that outlives its underlying connections.
type Conn struct {
	open   OpenFunc
	events Events
	orNew  bool
	ctx    context.Context
	cancel context.CancelFunc
	retry  chan struct{}

	// writeMu keeps input typed before the first connection ahead of what follows it.
	writeMu sync.Mutex

	// Only the reader uses these.
	failures int       // attempts in a row that led to no lasting connection
	since    time.Time // when inner was opened

	mu        sync.Mutex
	req       Request
	inner     io.ReadWriteCloser
	cellW     int
	cellH     int
	early     []byte
	inject    []byte
	replays   bool // the next output repeats what the terminal shows
	readErr   error
	connected bool // a connection was made at least once
	broken    bool // inner was closed here because a write failed
	closed    bool
}

// New returns a Conn that opens req on its first Read.
func New(open OpenFunc, req Request, opts Options) *Conn {
	ctx, cancel := context.WithCancel(context.Background())
	return &Conn{open: open, events: opts.Events, orNew: opts.OrNew, ctx: ctx, cancel: cancel, retry: make(chan struct{}, 1), req: req}
}

// Retry opens the session now if the Conn is waiting to do so.
func (c *Conn) Retry() {
	select {
	case c.retry <- struct{}{}:
	default:
	}
}

// Close detaches from the session, which goes on running.
func (c *Conn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	inner := c.inner
	c.inner = nil
	c.mu.Unlock()
	c.cancel()
	if inner != nil {
		drop(inner)
	}
	return nil
}

// drop closes a connection without waiting for it: a WebSocket's Close waits for an answer that a dead network never brings, and the caller may be the UI thread.
func drop(inner io.Closer) { go func() { _ = inner.Close() }() }

func (c *Conn) Read(p []byte) (int, error) {
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return 0, io.EOF
		}
		if len(c.inject) > 0 {
			n := copy(p, c.inject)
			c.inject = c.inject[n:]
			c.mu.Unlock()
			return n, nil
		}
		inner, err := c.inner, c.readErr
		c.readErr = nil
		c.mu.Unlock()

		if inner == nil {
			if !c.connect() {
				return 0, io.EOF
			}
			continue
		}
		if err == nil {
			var n int
			n, err = inner.Read(p)
			if n > 0 {
				c.mu.Lock()
				c.readErr = err
				replays := c.replays
				c.replays = false
				if replays {
					// CAN ends an escape sequence the drop cut short, RIS resets the terminal and ED 3 drops the scrollback. Doing so only now keeps the text when a connection breaks before it brought any.
					c.inject = append([]byte("\x18\x1bc\x1b[3J"), p[:n]...)
				}
				c.mu.Unlock()
				if replays {
					continue
				}
				return n, nil
			}
			if err == nil {
				continue
			}
		}
		if c.ended(inner, err) {
			return 0, io.EOF
		}
	}
}

// ended drops a failed connection and reports whether the session is over with it.
func (c *Conn) ended(inner io.ReadWriteCloser, err error) bool {
	c.mu.Lock()
	closed, broken := c.closed, c.broken
	c.inner = nil
	c.broken = false
	c.mu.Unlock()
	if closed {
		return true
	}
	if !broken { // Else write closed it. A host's Close need not bear being called twice.
		drop(inner)
	}
	var exit *ExitError
	switch {
	case errors.As(err, &exit):
		c.exit(exit.Code)
		return true
	case errors.Is(err, ErrGone):
		c.exit(GoneCode)
		return true
	case errors.Is(err, io.EOF) && !broken:
		c.exit(0)
		return true
	}
	if time.Since(c.since) < steady {
		c.failures++
	} else {
		c.failures = 0
	}
	c.state(Reconnecting, err)
	return false
}

func (c *Conn) exit(code int) {
	c.state(Ended, nil)
	if c.events.OnExit != nil {
		c.events.OnExit(code)
	}
}

func (c *Conn) state(s State, err error) {
	if c.events.OnState != nil {
		c.events.OnState(s, err)
	}
}

// connect opens the session, trying again until it is open, gone or the Conn is closed. It reports whether it is open.
func (c *Conn) connect() bool {
	for {
		if c.failures > 0 && !c.pause(backoff[min(c.failures, len(backoff))-1]) {
			return false
		}
		c.mu.Lock()
		req, connected := c.req, c.connected
		c.mu.Unlock()
		if c.ctx.Err() != nil {
			return false
		}
		sess, err := c.open(c.ctx, req)
		if err == nil && sess.Conn == nil {
			err = errors.New("the session has no connection")
		}
		if err == nil {
			if err = c.install(sess); err == nil {
				c.since = time.Now()
				c.state(Connected, nil)
				return true
			}
			_ = sess.Conn.Close()
		}
		if c.ctx.Err() != nil || errors.Is(err, errClosed) {
			if req.SessionID == "" && sess.ID != "" {
				c.late(sess.ID)
			}
			return false
		}
		if errors.Is(err, ErrGone) {
			if !c.orNew || connected || req.SessionID == "" {
				c.exit(GoneCode)
				return false
			}
			c.mu.Lock()
			c.req.SessionID = ""
			c.mu.Unlock()
			continue
		}
		c.failures++
		if req.SessionID == "" && sess.ID != "" {
			// The host made the session but could not reach it. Asking for a new one again would leave this one running unseen.
			c.mu.Lock()
			closed := c.closed
			if !closed {
				c.req.SessionID = sess.ID
			}
			c.mu.Unlock()
			if closed {
				c.late(sess.ID)
				return false
			}
			c.named(sess.ID)
			req.SessionID = sess.ID
		}
		if req.SessionID != "" || connected {
			c.state(Reconnecting, err)
			continue
		}
		// Retrying by itself could create a session for every failure that came after the host made one.
		c.state(Failed, err)
		c.failures = 0
		if !c.pause(0) {
			return false
		}
		c.state(Connecting, nil)
	}
}

// pause waits for d, or without end when d is zero, until Retry is called. It reports false when the Conn was closed.
func (c *Conn) pause(d time.Duration) bool {
	var wait <-chan time.Time
	if d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		wait = timer.C
	}
	select {
	case <-c.ctx.Done():
		return false
	case <-c.retry:
		c.failures = 0
	case <-wait:
	}
	return true
}

// SessionID returns the ID the host gave the session, also when OnSession has not told yet.
func (c *Conn) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.req.SessionID
}

func (c *Conn) late(id string) {
	if c.events.OnLate != nil {
		c.events.OnLate(id)
	}
}

func (c *Conn) named(id string) {
	if c.events.OnSession != nil {
		c.events.OnSession(id)
	}
}

func (c *Conn) install(sess Session) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errClosed
	}
	first := !c.connected
	c.connected = true
	c.inner = sess.Conn
	if sess.ID != "" {
		c.req.SessionID = sess.ID
	}
	c.replays = c.replays || (!first && !sess.Resumed)
	early := c.early
	c.early = nil
	req, cellW, cellH := c.req, c.cellW, c.cellH
	c.mu.Unlock()

	if req.Cols > 0 && req.Rows > 0 {
		_ = resize(sess.Conn, req.Cols, req.Rows, cellW, cellH)
	}
	if len(early) > 0 {
		c.write(sess.Conn, early)
	}
	if sess.ID != "" {
		c.named(sess.ID)
	}
	return nil
}

// Write sends input to the session. What is typed while the connection is down is dropped: running it later, unseen, would be worse than losing it.
func (c *Conn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	inner := c.inner
	if inner == nil && !c.connected && len(c.early)+len(p) <= maxEarlyInput {
		c.early = append(c.early, p...)
	}
	c.mu.Unlock()
	if inner != nil {
		c.write(inner, p)
	}
	return len(p), nil
}

// write closes a connection it cannot write to, which makes the reader open the session again.
func (c *Conn) write(inner io.ReadWriteCloser, p []byte) {
	if _, err := inner.Write(p); err == nil {
		return
	}
	c.mu.Lock()
	current := c.inner == inner && !c.broken
	if current {
		c.broken = true
	}
	c.mu.Unlock()
	if current {
		drop(inner)
	}
}

// Resize tells the session its size in cells.
func (c *Conn) Resize(cols, rows int) error { return c.ResizePixels(cols, rows, 0, 0) }

// ResizePixels tells the session its size in cells and the size of a cell in pixels.
func (c *Conn) ResizePixels(cols, rows, cellW, cellH int) error {
	c.mu.Lock()
	c.req.Cols, c.req.Rows, c.cellW, c.cellH = cols, rows, cellW, cellH
	inner := c.inner
	c.mu.Unlock()
	if inner == nil {
		return nil
	}
	return resize(inner, cols, rows, cellW, cellH)
}

func resize(conn io.ReadWriteCloser, cols, rows, cellW, cellH int) error {
	switch r := conn.(type) {
	case interface {
		ResizePixels(int, int, int, int) error
	}:
		return r.ResizePixels(cols, rows, cellW, cellH)
	case interface{ Resize(int, int) error }:
		return r.Resize(cols, rows)
	}
	return nil
}
