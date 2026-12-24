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
	once sync.Once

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

func (l *link) Close() error { l.once.Do(func() { close(l.gone) }); return nil }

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
	c := New(o.open, Request{PaneID: "p"}, rec.events())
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
			c := New(o.open, Request{SessionID: "s1"}, rec.events())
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
	c := New(o.open, Request{}, rec.events())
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
	c := New(o.open, Request{SessionID: "s1"}, rec.events())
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
	c := New(o.open, Request{SessionID: "s1"}, rec.events())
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
	}, Request{}, rec.events())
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
