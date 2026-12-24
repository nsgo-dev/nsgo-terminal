package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
)

// server owns sessions that live on while nothing shows them, as a daemon on another computer does. Its program answers each line, so the example runs on phones and the web too. In an app of yours open dials the daemon, and the connection is a WebSocket, an SSH channel or anything else that reads and writes bytes.
type server struct {
	mu       sync.Mutex
	sessions map[string]*session
	order    []string
}

func newServer() *server {
	s := &server{sessions: map[string]*session{}}
	s.start("api", "GET /health 200\r\n")
	s.start("worker", "waiting for jobs\r\n")
	return s
}

func (s *server) start(id, greeting string) *session {
	sess := &session{id: id, screen: greeting + id + "> "}
	sess.changed = sync.NewCond(&sess.mu)
	s.sessions[id] = sess
	s.order = append(s.order, id)
	return sess
}

// open is the workspace.OpenFunc: it attaches to a session, or starts one when none is named.
func (s *server) open(_ context.Context, req workspace.OpenRequest) (workspace.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[req.SessionID]
	if sess == nil {
		if req.SessionID != "" {
			return workspace.Session{}, workspace.ErrSessionGone
		}
		sess = s.start(fmt.Sprintf("shell-%d", len(s.order)-1), "")
	}
	return workspace.Session{ID: sess.id, Conn: &connection{sess: sess}}, nil
}

// session is a program that repeats what it is told.
type session struct {
	id      string
	mu      sync.Mutex
	changed *sync.Cond
	screen  string // all output so far, which a new connection starts with
	line    strings.Builder
	ended   bool
	cols    int
}

func (s *session) input(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range string(p) {
		switch r {
		case '\r':
			line := strings.TrimSpace(s.line.String())
			s.line.Reset()
			switch line {
			case "":
				s.screen += "\r\n"
			case "exit":
				s.screen += "\r\nbye\r\n"
				s.ended = true
				s.changed.Broadcast()
				return
			case "size":
				s.screen += fmt.Sprintf("\r\n%d columns\r\n", s.cols)
			default:
				s.screen += "\r\nyou said: " + line + "\r\n"
			}
			s.screen += s.id + "> "
		case '\x7f':
			if text := []rune(s.line.String()); len(text) > 0 {
				s.line.Reset()
				s.line.WriteString(string(text[:len(text)-1]))
				s.screen += "\b \b"
			}
		default:
			if r >= ' ' {
				s.line.WriteRune(r)
				s.screen += string(r)
			}
		}
	}
	s.changed.Broadcast()
}

// connection is an io.ReadWriteCloser with a Resize method, all a workspace asks for.
type connection struct {
	sess   *session
	read   int
	closed bool
}

func (c *connection) Read(p []byte) (int, error) {
	s := c.sess
	s.mu.Lock()
	defer s.mu.Unlock()
	for c.read == len(s.screen) {
		if c.closed {
			return 0, io.ErrClosedPipe
		}
		if s.ended {
			return 0, io.EOF
		}
		s.changed.Wait()
	}
	n := copy(p, s.screen[c.read:])
	c.read += n
	return n, nil
}

func (c *connection) Write(p []byte) (int, error) {
	c.sess.input(p)
	return len(p), nil
}

func (c *connection) Resize(cols, _ int) error {
	c.sess.mu.Lock()
	defer c.sess.mu.Unlock()
	c.sess.cols = cols
	return nil
}

// Close only detaches: the session goes on.
func (c *connection) Close() error {
	c.sess.mu.Lock()
	defer c.sess.mu.Unlock()
	c.closed = true
	c.sess.changed.Broadcast()
	return nil
}
