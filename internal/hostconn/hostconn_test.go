package hostconn

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// link is one connection to a fake session.
type link struct {
	out  chan string
	errs chan error
	gone chan struct{}

	mu       sync.Mutex
	in       strings.Builder
	sizes    [][2]int
	writeErr error
}

func newLink() *link {
	return &link{out: make(chan string, 8), errs: make(chan error, 1), gone: make(chan struct{})}
}

func (l *link) Read(p []byte) (int, error) {
	select {
	case s := <-l.out:
		return copy(p, s), nil
	default:
	}
	select {
	case s := <-l.out:
		return copy(p, s), nil
	case err := <-l.errs:
		return 0, err
	case <-l.gone:
		return 0, io.EOF
	}
}

func (l *link) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.writeErr != nil {
		return 0, l.writeErr
	}
	return l.in.Write(p)
}

// Close panics when called twice, as a host's connection may.
func (l *link) Close() error { close(l.gone); return nil }

func (l *link) Resize(cols, rows int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sizes = append(l.sizes, [2]int{cols, rows})
	return nil
}

func (l *link) input() string { l.mu.Lock(); defer l.mu.Unlock(); return l.in.String() }

type opener struct {
	mu    sync.Mutex
	reqs  []Request
	links chan any // *link or error
}

func (o *opener) open(ctx context.Context, req Request) (Session, error) {
	o.mu.Lock()
	o.reqs = append(o.reqs, req)
	o.mu.Unlock()
	select {
	case v := <-o.links:
		if err, ok := v.(error); ok {
			return Session{}, err
		}
		return Session{ID: "s1", Conn: v.(*link)}, nil
	case <-ctx.Done():
		return Session{}, ctx.Err()
	}
}

func (o *opener) requests() []Request { o.mu.Lock(); defer o.mu.Unlock(); return slices.Clone(o.reqs) }

type recorder struct {
	mu     sync.Mutex
	states []State
	exits  []int
	late   []string
}

func (r *recorder) events() Events {
	return Events{
		OnState: func(s State, _ error) { r.mu.Lock(); defer r.mu.Unlock(); r.states = append(r.states, s) },
		OnExit:  func(code int) { r.mu.Lock(); defer r.mu.Unlock(); r.exits = append(r.exits, code) },
		OnLate:  func(id string) { r.mu.Lock(); defer r.mu.Unlock(); r.late = append(r.late, id) },
	}
}

func (r *recorder) saw(s State) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.states, s)
}

// drain reads c as a terminal does and returns what arrived so far.
func drain(c *Conn) (func() string, <-chan struct{}) {
	var mu sync.Mutex
	var got strings.Builder
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 256)
		for {
			n, err := c.Read(buf)
			mu.Lock()
			got.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return func() string { mu.Lock(); defer mu.Unlock(); return got.String() }, done
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestDropReopensTheSameSession(t *testing.T) {
	o := &opener{links: make(chan any, 4)}
	first, second := newLink(), newLink()
	var rec recorder
	c := New(o.open, Request{PaneID: "p"}, Options{Events: rec.events()})
	defer c.Close()
	_, _ = c.Write([]byte("typed early"))
	_ = c.Resize(100, 30)
	got, _ := drain(c)
	o.links <- first
	eventually(t, "early input", func() bool { return first.input() == "typed early" })

	first.out <- "one"
	first.errs <- errors.New("network down")
	eventually(t, "the drop", func() bool { return rec.saw(Reconnecting) })
	_, _ = c.Write([]byte("lost"))
	o.links <- second
	second.out <- "two"
	eventually(t, "the replay", func() bool { return strings.HasSuffix(got(), "two") })

	if want := "one\x18\x1bc\x1b[3Jtwo"; got() != want {
		t.Errorf("output = %q, want %q", got(), want)
	}
	reqs := o.requests()
	if len(reqs) != 2 || reqs[0].SessionID != "" || reqs[1].SessionID != "s1" || reqs[1].Cols != 100 {
		t.Errorf("requests = %+v", reqs)
	}
	if second.input() != "" {
		t.Errorf("input typed while disconnected was sent: %q", second.input())
	}
	second.mu.Lock()
	defer second.mu.Unlock()
	if len(second.sizes) != 1 || second.sizes[0] != [2]int{100, 30} {
		t.Errorf("sizes after reconnecting = %v", second.sizes)
	}
}

func TestEndsWithTheSession(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		code int
	}{
		{"end of file", io.EOF, 0},
		{"exit status", &ExitError{Code: 3}, 3},
		{"gone", ErrGone, GoneCode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := &opener{links: make(chan any, 1)}
			l := newLink()
			var rec recorder
			c := New(o.open, Request{SessionID: "s1"}, Options{Events: rec.events()})
			_, done := drain(c)
			o.links <- l
			l.errs <- tt.err
			<-done
			if !slices.Equal(rec.exits, []int{tt.code}) || !rec.saw(Ended) {
				t.Errorf("exits = %v, states = %v", rec.exits, rec.states)
			}
		})
	}
}

func TestNewSessionIsNotRetriedByItself(t *testing.T) {
	o := &opener{links: make(chan any, 4)}
	var rec recorder
	c := New(o.open, Request{}, Options{Events: rec.events()})
	defer c.Close()
	_, _ = drain(c)
	o.links <- errors.New("refused")
	eventually(t, "the failure", func() bool { return rec.saw(Failed) })
	time.Sleep(20 * time.Millisecond)
	if n := len(o.requests()); n != 1 {
		t.Fatalf("opened %d times without being asked", n)
	}
	c.Retry()
	o.links <- newLink()
	eventually(t, "the connection", func() bool { return rec.saw(Connected) })
}

func TestFailedWriteReconnects(t *testing.T) {
	o := &opener{links: make(chan any, 4)}
	first, second := newLink(), newLink()
	first.writeErr = errors.New("broken pipe")
	var rec recorder
	c := New(o.open, Request{SessionID: "s1"}, Options{Events: rec.events()})
	defer c.Close()
	_, _ = drain(c)
	o.links <- first
	eventually(t, "the connection", func() bool { return rec.saw(Connected) })
	_, _ = c.Write([]byte("x"))
	o.links <- second
	eventually(t, "a second request", func() bool { return len(o.requests()) == 2 })
	if len(rec.exits) != 0 {
		t.Errorf("a broken connection was taken for the end of the session: %v", rec.exits)
	}
}

func TestCloseDetaches(t *testing.T) {
	o := &opener{links: make(chan any, 1)}
	l := newLink()
	var rec recorder
	c := New(o.open, Request{SessionID: "s1"}, Options{Events: rec.events()})
	_, done := drain(c)
	o.links <- l
	eventually(t, "the connection", func() bool { return rec.saw(Connected) })
	_ = c.Close()
	<-done
	<-l.gone
	if len(rec.exits) != 0 {
		t.Errorf("closing reported an exit: %v", rec.exits)
	}
}

func TestSessionOpenedAfterCloseIsReported(t *testing.T) {
	opening, release := make(chan struct{}), make(chan struct{})
	l := newLink()
	var rec recorder
	c := New(func(context.Context, Request) (Session, error) {
		close(opening)
		<-release
		return Session{ID: "late", Conn: l}, nil
	}, Request{}, Options{Events: rec.events()})
	_, done := drain(c)
	<-opening
	_ = c.Close()
	close(release)
	<-done
	<-l.gone
	if !slices.Equal(rec.late, []string{"late"}) {
		t.Errorf("late sessions = %v", rec.late)
	}
}

func TestSessionMadeButNotReachedAfterCloseIsReported(t *testing.T) {
	opening := make(chan struct{})
	var rec recorder
	c := New(func(ctx context.Context, _ Request) (Session, error) {
		close(opening)
		<-ctx.Done()
		return Session{ID: "late"}, ctx.Err()
	}, Request{}, Options{Events: rec.events()})
	_, done := drain(c)
	<-opening
	_ = c.Close()
	<-done
	if !slices.Equal(rec.late, []string{"late"}) {
		t.Errorf("late sessions = %v", rec.late)
	}
}

// A host that made a session but failed to connect to it must not be asked for another one.
func TestFailedOpenKeepsTheSession(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	var rec recorder
	c := New(func(_ context.Context, req Request) (Session, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, req.SessionID)
		if len(asked) == 1 {
			return Session{ID: "s1"}, errors.New("network down")
		}
		return Session{ID: "s1", Conn: newLink()}, nil
	}, Request{}, Options{Events: rec.events()})
	defer c.Close()
	_, _ = drain(c)
	eventually(t, "the connection", func() bool { return rec.saw(Connected) })
	if !slices.Equal(asked, []string{"", "s1"}) || rec.saw(Failed) {
		t.Errorf("asked for %q, states %v", asked, rec.states)
	}
}

// A proxy may accept every connection while the server behind it is down.
func TestShortLivedConnectionsBackOff(t *testing.T) {
	saved := backoff
	backoff = []time.Duration{20 * time.Millisecond, time.Hour}
	defer func() { backoff = saved }()
	o := &opener{links: make(chan any, 8)}
	first := newLink()
	first.out <- "text"
	first.errs <- errors.New("reset")
	o.links <- first
	for range 4 {
		l := newLink()
		l.errs <- errors.New("bad gateway")
		o.links <- l
	}
	var rec recorder
	c := New(o.open, Request{SessionID: "s1"}, Options{Events: rec.events()})
	got, done := drain(c)
	eventually(t, "a second connection", func() bool { return len(o.requests()) == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := len(o.requests()); n != 2 {
		t.Errorf("connected %d times without waiting", n)
	}
	if got() != "text" {
		t.Errorf("a connection that brought nothing changed the terminal: %q", got())
	}
	c.Retry()
	eventually(t, "the attempt asked for", func() bool { return len(o.requests()) == 3 })
	_ = c.Close()
	<-done
}

func TestGoneSessionIsReplacedOnlyWhenAsked(t *testing.T) {
	o := &opener{links: make(chan any, 2)}
	o.links <- ErrGone
	o.links <- newLink()
	var rec recorder
	c := New(o.open, Request{SessionID: "old"}, Options{Events: rec.events(), OrNew: true})
	defer c.Close()
	_, _ = drain(c)
	eventually(t, "the connection", func() bool { return rec.saw(Connected) })
	if reqs := o.requests(); len(reqs) != 2 || reqs[1].SessionID != "" {
		t.Errorf("requests %+v", reqs)
	}
}

// stuck is a connection whose Close waits for an answer from the other side.
type stuck struct {
	*link
	release chan struct{}
}

func (s stuck) Close() error { <-s.release; return s.link.Close() }

func TestCloseDoesNotWaitForTheConnection(t *testing.T) {
	s := stuck{newLink(), make(chan struct{})}
	var rec recorder
	c := New(func(context.Context, Request) (Session, error) { return Session{ID: "s1", Conn: s}, nil }, Request{}, Options{Events: rec.events()})
	_, done := drain(c)
	eventually(t, "the connection", func() bool { return rec.saw(Connected) })
	closed := make(chan struct{})
	go func() { _ = c.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Error("Close waited for the connection")
	}
	close(s.release)
	<-done
}
