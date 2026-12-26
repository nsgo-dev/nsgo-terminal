package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

const wait = 5 * time.Second

// daemon keeps sessions that outlive the connections to them, as one on another computer does.
type daemon struct {
	mu       sync.Mutex
	down     bool
	sessions map[string]*session
	opened   []OpenRequest
}

type session struct {
	history string
	input   strings.Builder
	conns   map[*conn]bool
}

type conn struct {
	d       *daemon
	s       *session
	r       *io.PipeReader
	w       *io.PipeWriter
	pending chan string
	size    [2]int
}

func newDaemon() *daemon { return &daemon{sessions: map[string]*session{}} }

func (d *daemon) open(_ context.Context, req OpenRequest) (Session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opened = append(d.opened, req)
	if d.down {
		return Session{}, errors.New("no route to host")
	}
	id := req.SessionID
	if id == "" {
		id = fmt.Sprintf("s%d", len(d.sessions)+1)
		d.sessions[id] = &session{history: "hello from " + id + "\r\n", conns: map[*conn]bool{}}
	}
	s := d.sessions[id]
	if s == nil {
		return Session{}, ErrSessionGone
	}
	r, w := io.Pipe()
	c := &conn{d: d, s: s, r: r, w: w, pending: make(chan string, 64)}
	s.conns[c] = true
	c.pending <- s.history
	go func() {
		for text := range c.pending {
			if _, err := io.WriteString(w, text); err != nil {
				return
			}
		}
	}()
	return Session{ID: id, Conn: c}, nil
}

func (c *conn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *conn) Write(p []byte) (int, error) {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if !c.s.conns[c] {
		return 0, io.ErrClosedPipe
	}
	return c.s.input.Write(p)
}

func (c *conn) Resize(cols, rows int) error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	c.size = [2]int{cols, rows}
	return nil
}

func (c *conn) Close() error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	c.end(io.ErrClosedPipe)
	return nil
}

func (c *conn) end(err error) {
	if c.s.conns[c] {
		delete(c.s.conns, c)
		close(c.pending)
		_ = c.w.CloseWithError(err)
	}
}

// say sends output to everyone connected to a session.
func (d *daemon) say(id, text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.sessions[id]
	s.history += text
	for c := range s.conns {
		c.pending <- text
	}
}

// cut drops all connections; exit ends a session.
func (d *daemon) cut(down bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.down = down
	for _, s := range d.sessions {
		for c := range s.conns {
			c.end(errors.New("connection reset"))
		}
	}
}

func (d *daemon) exit(id string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for c := range d.sessions[id].conns {
		c.end(err)
	}
	delete(d.sessions, id)
}

func (d *daemon) conns(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.sessions[id]; s != nil {
		return len(s.conns)
	}
	return -1
}

func (d *daemon) input(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessions[id].input.String()
}

func start(t *testing.T, opts Options, more ...nsgotest.Option) (*nsgotest.App, *Workspace) {
	t.Helper()
	var w *Workspace
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = New(cx, opts)
		return core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}, Children: []core.Node{w.View()}}
	}, append([]nsgotest.Option{nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1000, 700), nsgotest.Locale("en-US")}, more...)...)
	return a, w
}

func live(t *testing.T, a *nsgotest.App, w *Workspace, n int) {
	t.Helper()
	a.WaitUntil(wait, func() bool {
		panes := w.Panes()
		if len(panes) != n {
			return false
		}
		for _, p := range panes {
			if p.State != PaneLive || p.SessionID == "" {
				return false
			}
		}
		return true
	})
}

func shows(w *Workspace, paneID, text string) bool {
	term := w.Terminal(paneID)
	return term != nil && strings.Contains(term.Text(), text)
}

func TestTabsSplitsAndFloatingPanes(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, AutoFocus: true})
	live(t, a, w, 1)
	first, _ := w.Focused()
	a.WaitUntil(wait, func() bool { return shows(w, first.ID, "hello from s1") })

	w.Split(Right, OpenOptions{})
	w.Split(Down, OpenOptions{Title: "logs"})
	live(t, a, w, 3)
	root := w.Layout().Tabs[0].Root
	if root.Vertical || root.First.Pane.SessionID != "s1" || !root.Second.Vertical || root.Second.Second.Pane.SessionID != "s3" {
		t.Fatalf("layout %+v", root)
	}

	w.Float(OpenOptions{})
	live(t, a, w, 4)
	if f := w.Layout().Tabs[0].Floating; len(f) != 1 || f[0].Root.Pane.SessionID != "s4" {
		t.Fatalf("floating %+v", f)
	}

	w.NewTab(OpenOptions{})
	live(t, a, w, 5)
	tabs := w.Tabs()
	if len(tabs) != 2 || !tabs[1].Active {
		t.Fatalf("tabs %+v", tabs)
	}
	w.RenameTab(tabs[1].ID, "Build")
	w.SelectTab(tabs[0].ID)
	a.Settle()
	if tabs = w.Tabs(); tabs[1].Title != "Build" || !tabs[0].Active {
		t.Fatalf("tabs %+v", tabs)
	}
	w.CloseTab(tabs[1].ID)
	w.ClosePane(first.ID)
	a.Settle()
	if n := len(w.Panes()); n != 3 {
		t.Fatalf("%d panes left", n)
	}
	p, _ := w.Focused()
	w.Send(p.ID, "ls\r")
	a.WaitUntil(wait, func() bool { return strings.Contains(d.input(p.SessionID), "ls\r") })
}

func TestLayoutAttachesToTheSameSessions(t *testing.T) {
	d := newDaemon()
	var saved []Layout
	opts := Options{Open: d.open, OnLayout: func(l Layout) { saved = append(saved, l) }}
	// The subtest ends the app.
	t.Run("save", func(t *testing.T) {
		a, w := start(t, opts)
		live(t, a, w, 1)
		w.Split(Right, OpenOptions{})
		w.Split(Down, OpenOptions{})
		w.NewTab(OpenOptions{})
		live(t, a, w, 4)
		w.RenameTab(w.Tabs()[1].ID, "Build")
		a.Settle()
	})
	last := saved[len(saved)-1]
	data, err := json.Marshal(last)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s1", "s2", "s3", "s4"} {
		// Connections close in the background.
		for deadline := time.Now().Add(wait); d.conns(id) != 0; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("session %s has %d connections after the app closed; it must live on without any", id, d.conns(id))
			}
		}
	}

	var back Layout
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	b, w2 := start(t, Options{Open: d.open, Layout: &back})
	live(t, b, w2, 4)
	if got := w2.Layout(); !got.equal(last) {
		t.Fatalf("restored %+v\nwant %+v", got, last)
	}
	if len(d.sessions) != 4 {
		t.Fatalf("%d sessions: restoring opened new ones", len(d.sessions))
	}
}

func TestBrokenLayoutKeepsWhatItCan(t *testing.T) {
	d := newDaemon()
	leaf := &Node{Pane: &PaneLayout{ID: "p"}}
	a, w := start(t, Options{Open: d.open, Layout: &Layout{Active: "gone", Tabs: []TabLayout{
		{ID: "empty"},
		{ID: "one", Root: &Node{First: leaf, Second: &Node{}}, Focused: "gone", Zoomed: "gone"},
		{ID: "one", Root: &Node{First: leaf, Second: leaf, Ratio: 7}},
	}}})
	live(t, a, w, 3)
	tabs := w.Tabs()
	if len(tabs) != 2 || tabs[0].ID == tabs[1].ID || !tabs[0].Active {
		t.Fatalf("tabs %+v", tabs)
	}
}

func TestReconnectKeepsPanes(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open})
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{})
	live(t, a, w, 2)
	before := w.Layout()
	p, _ := w.Focused()
	d.cut(true)
	a.WaitUntil(wait, func() bool { q, _ := w.Pane(p.ID); return q.State == PaneReconnecting })
	if !shows(w, p.ID, "hello from s2") {
		t.Fatal("the pane lost its text with its connection")
	}
	a.WaitFor("id:pane-link-bar-"+p.ID, wait)

	d.mu.Lock()
	d.down = false
	d.sessions["s2"].history += "while you were away\r\n"
	d.mu.Unlock()
	w.Reconnect()
	live(t, a, w, 2)
	a.WaitUntil(wait, func() bool { return shows(w, p.ID, "while you were away") })
	if strings.Count(w.Terminal(p.ID).Text(), "hello from s2") != 1 {
		t.Fatalf("the replay did not clear the pane first:\n%s", w.Terminal(p.ID).Text())
	}
	if !w.Layout().equal(before) {
		t.Fatal("the layout changed")
	}
}

func TestSessionEnds(t *testing.T) {
	d := newDaemon()
	var exits, closed []Pane
	a, w := start(t, Options{
		Open:    d.open,
		OnExit:  func(p Pane) { exits = append(exits, p) },
		OnClose: func(p Pane) { closed = append(closed, p) },
	})
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{})
	w.Split(Right, OpenOptions{})
	live(t, a, w, 3)

	d.exit("s2", io.EOF)
	a.WaitUntil(wait, func() bool { return len(w.Panes()) == 2 })
	if len(exits) != 1 || exits[0].SessionID != "s2" || len(closed) != 1 {
		t.Fatalf("exits %+v closed %+v", exits, closed)
	}
	d.exit("s3", &ExitError{Code: 3})
	a.WaitUntil(wait, func() bool { return len(exits) == 2 })
	if p, ok := w.Pane(exits[1].ID); !ok || p.State != PaneExited || p.ExitCode != 3 {
		t.Fatalf("a failed program's pane must stay: %+v", p)
	}
}

func TestTheAppIsAskedBeforeAPaneCloses(t *testing.T) {
	d := newDaemon()
	var asked [][]Pane
	var agree []func()
	let := false
	closed := 0
	a, w := start(t, Options{
		Open: d.open, AutoFocus: true, KeepExited: true, OnEmpty: func() {},
		OnClose: func(Pane) { closed++ },
		BeforeClose: func(panes []Pane, close func()) bool {
			asked, agree = append(asked, panes), append(agree, close)
			return let
		},
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS}))
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{})
	w.Split(Right, OpenOptions{})
	live(t, a, w, 3)

	held := func(how string, sessions ...string) {
		t.Helper()
		a.Settle()
		var got []string
		if n := len(asked); n > 0 {
			for _, p := range asked[n-1] {
				got = append(got, p.SessionID)
			}
		}
		slices.Sort(got)
		if len(asked) != 1 || !slices.Equal(got, sessions) || len(w.Panes()) != 3 || closed != 0 {
			t.Fatalf("%s asked %d times, last about %v, and left %d panes", how, len(asked), got, len(w.Panes()))
		}
		asked = nil
	}
	a.Key("mod+w")
	held("the shortcut", "s3")
	a.Press("id:pane-close-" + w.Panes()[0].ID)
	held("the button of the header", "s1")
	a.RightClick("id:pane-" + w.Panes()[1].ID)
	a.ChoosePopup("Close")
	held("the menu", "s2")
	w.Do(CloseTab)
	held("a tab", "s1", "s2", "s3")

	// The answer may come late, and twice.
	agree[0]()
	agree[0]()
	a.Settle()
	if len(w.Panes()) != 2 || closed != 1 {
		t.Fatalf("after agreeing %d panes are left, %d closed", len(w.Panes()), closed)
	}
	// What the app closes by itself needs no answer.
	w.ClosePane(w.Panes()[1].ID)
	a.Settle()
	if len(w.Panes()) != 1 || len(asked) != 0 {
		t.Fatalf("ClosePane asked %d times and left %d panes", len(asked), len(w.Panes()))
	}
	let = true
	a.Key("mod+w")
	if len(w.Panes()) != 0 || len(asked) != 1 {
		t.Fatalf("asked %d times, and %d panes are left", len(asked), len(w.Panes()))
	}
	agree[len(agree)-1]()
	agree[2]()
	a.Settle()
	if closed != 3 {
		t.Fatalf("%d panes closed", closed)
	}
}

func TestAPaneWhoseSessionEndsClosesUnasked(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, BeforeClose: func([]Pane, func()) bool {
		t.Error("asked about a session that ended")
		return false
	}})
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{})
	live(t, a, w, 2)
	d.exit("s2", io.EOF)
	a.WaitUntil(wait, func() bool { return len(w.Panes()) == 1 })
}

func TestUnmountingTheViewKeepsSessions(t *testing.T) {
	d := newDaemon()
	var w *Workspace
	var shown *core.Signal[bool]
	closed := 0
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = New(cx, Options{Open: d.open, OnClose: func(Pane) { closed++ }})
		shown = core.NewSignal(cx, true)
		return core.Show{When: shown.Get, Then: func(*core.Scope) core.Node { return w.View() }}
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1000, 700))
	live(t, a, w, 1)
	shown.Set(false)
	a.Settle()
	d.say("s1", "unseen\r\n")
	p, _ := w.Focused()
	a.WaitUntil(wait, func() bool { return shows(w, p.ID, "unseen") })
	shown.Set(true)
	a.Settle()
	a.Find("id:terminal-workspace")
	if d.conns("s1") != 1 || closed != 0 || len(d.opened) != 1 {
		t.Fatalf("conns %d closed %d opened %d", d.conns("s1"), closed, len(d.opened))
	}
}

func TestShortcutsBelongToTheFocusedWorkspace(t *testing.T) {
	d := newDaemon()
	var one, two *Workspace
	ran := 0
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		one = New(cx, Options{Open: d.open})
		two = New(cx, Options{
			Open:      d.open,
			Shortcuts: map[Action]string{SplitRight: "ctrl+alt+x", NewTab: ""},
			Commands:  []Command{{ID: "hi", Title: func() string { return "Hi" }, Shortcut: "ctrl+alt+h", Run: func(p Pane) { ran++ }}},
		})
		return core.View{
			Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{one.View(), core.Input{TestID: "other", AutoFocus: true, Value: func() string { return "" }}, two.View()},
		}
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1200, 700))
	live(t, a, one, 1)
	live(t, a, two, 1)

	a.Key("ctrl+alt+x")
	a.Key("ctrl+alt+h")
	if ran != 0 || len(two.Panes()) != 1 {
		t.Fatal("a workspace took keys while a field beside it had the focus")
	}
	two.Focus()
	a.Settle()
	a.Key("ctrl+alt+x")
	a.Key("ctrl+alt+h")
	a.Key("mod+d")
	a.Key("mod+t")
	if ran != 1 || len(two.Panes()) != 2 || len(two.Tabs()) != 1 || len(one.Panes()) != 1 {
		t.Fatalf("ran %d, two has %d panes and %d tabs, one %d panes", ran, len(two.Panes()), len(two.Tabs()), len(one.Panes()))
	}
	one.Focus()
	a.Settle()
	a.Key("mod+d")
	if len(one.Panes()) != 2 || len(two.Panes()) != 2 {
		t.Fatalf("one has %d panes, two %d", len(one.Panes()), len(two.Panes()))
	}
}

func TestSelectedTextOfAPane(t *testing.T) {
	d := newDaemon()
	var w *Workspace
	var quoted []string
	offered := 0
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = New(cx, Options{Open: d.open, Commands: []Command{{
			ID: "quote", Title: func() string { return "Quote" }, Shortcut: "ctrl+alt+q",
			Disabled: func(p Pane) bool { return w.SelectedText(p.ID) == "" },
			Run:      func(p Pane) { quoted = append(quoted, w.SelectedText(p.ID)) },
		}}})
		return core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}, Children: []core.Node{
			core.Show{
				When: func() bool { p, ok := w.Focused(); return ok && w.Selected(p.ID) },
				Then: func(*core.Scope) core.Node { offered++; return core.Text{Content: "Quote it"} },
			},
			w.View(),
		}}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS}), nsgotest.Size(1000, 700), nsgotest.Locale("en-US"))
	live(t, a, w, 1)
	p, _ := w.Focused()
	a.WaitUntil(wait, func() bool { return shows(w, p.ID, "hello from s1") })
	w.Focus()
	a.Settle()
	menuItem := func() nsgotest.MenuItem {
		t.Helper()
		a.RightClick("id:terminal-active")
		i := slices.IndexFunc(a.PopupMenu, func(it nsgotest.MenuItem) bool { return it.Label == "Quote" })
		if i < 0 {
			t.Fatalf("the menu has no command: %+v", a.PopupMenu)
		}
		item := a.PopupMenu[i]
		a.ClosePopup()
		return item
	}

	if got := w.SelectedText(p.ID); got != "" || !menuItem().Disabled {
		t.Fatalf("%q is selected before anything was", got)
	}
	w.Focus()
	a.Settle()
	a.Key("ctrl+alt+q")
	if len(quoted) != 0 {
		t.Fatal("a disabled command ran")
	}

	w.Do(SelectAll)
	a.WaitFor("text:Quote it", wait)
	if menuItem().Disabled {
		t.Fatal("the command is disabled with a selection")
	}
	w.Focus()
	a.Settle()
	a.Key("ctrl+alt+q")
	if len(quoted) != 1 || strings.TrimSpace(quoted[0]) != "hello from s1" || offered != 1 {
		t.Fatalf("quoted %q, offered %d times", quoted, offered)
	}
	if got := w.SelectedText("gone"); got != "" || w.Selected("gone") {
		t.Fatalf("a pane that does not exist has %q selected", got)
	}
}

func TestDisabledFeatures(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, AutoFocus: true, Disable: FeatureTabBar | FeatureTabs | FeatureSplits | FeatureFind})
	live(t, a, w, 1)
	for _, id := range []string{"toolbar-new-tab", "toolbar-split-right"} {
		if a.Exists("id:" + id) {
			t.Errorf("%s is shown", id)
		}
	}
	for _, act := range []Action{NewTab, SplitRight, Find} {
		w.Do(act)
	}
	a.Key("mod+d")
	a.Key("mod+f")
	a.Settle()
	if len(w.Panes()) != 1 || len(w.Tabs()) != 1 || a.Exists("id:find-input") {
		t.Fatal("a disabled action ran")
	}
}

func TestHostPanes(t *testing.T) {
	d := newDaemon()
	kinds := []PaneKind{{
		ID:     "clock",
		Title:  func() string { return "Clock" },
		Render: func(_ *core.Scope, p Pane) core.Node { return core.Text{TestID: "clock-" + p.ID, Content: "noon"} },
	}}
	a, w := start(t, Options{Open: d.open, Panes: kinds})
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{Kind: "clock"})
	a.Settle()
	p, _ := w.Focused()
	if p.Kind != "clock" || p.Title != "Clock" || p.State != PaneLive {
		t.Fatalf("pane %+v", p)
	}
	a.Find("id:clock-" + p.ID)
	if n := w.Layout().Tabs[0].Root.Second; n.Pane.Kind != "clock" {
		t.Fatalf("layout %+v", n.Pane)
	}
}

func TestLastTab(t *testing.T) {
	d := newDaemon()
	empty := 0
	a, w := start(t, Options{Open: d.open, OnEmpty: func() { empty++ }})
	live(t, a, w, 1)
	w.CloseTab(w.Tabs()[0].ID)
	a.Settle()
	if empty != 1 || len(w.Tabs()) != 0 {
		t.Fatalf("empty %d, tabs %+v", empty, w.Tabs())
	}
	if _, ok := w.Focused(); ok {
		t.Fatal("an empty workspace has a focused pane")
	}
	w.NewTab(OpenOptions{SessionID: "s1"})
	live(t, a, w, 1)
}

func TestFailedSessionCanBeRetried(t *testing.T) {
	d := newDaemon()
	d.down = true
	a, w := start(t, Options{Open: d.open})
	a.WaitUntil(wait, func() bool { p, _ := w.Focused(); return p.State == PaneFailed })
	p, _ := w.Focused()
	d.mu.Lock()
	d.down = false
	d.mu.Unlock()
	a.Press("id:pane-reconnect-" + p.ID)
	live(t, a, w, 1)
}

func TestSettingsFollowTheApp(t *testing.T) {
	d := newDaemon()
	var w *Workspace
	var settings *core.Signal[Settings]
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		settings = core.NewSignal(cx, Settings{FontSize: 15, Strings: Strings{CatTerminal: "Konsole"}})
		w = New(cx, Options{Open: d.open, Settings: settings.Get})
		return w.View()
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1000, 700), nsgotest.Locale("en-US"))
	live(t, a, w, 1)
	if st := w.store.Settings.Get(); st.FontSize != 15 {
		t.Fatalf("font size %v", st.FontSize)
	}
	if title := w.Tabs()[0].Title; title != "Konsole" {
		t.Fatalf("title %q", title)
	}
	settings.Set(Settings{FontSize: 18, Appearance: Light, LightTheme: "GitHub Light Default"})
	a.Settle()
	if st := w.store.Settings.Get(); st.FontSize != 18 || w.store.IsDark() || st.LightTheme != "GitHub Light Default" {
		t.Fatalf("settings %+v", st)
	}
}

// The zero Settings must be Weft's look, and every replaceable text must exist.
func TestSettingsMatchWeft(t *testing.T) {
	want, got := state.DefaultSettings(), state.DefaultSettings()
	Settings{}.apply(&got)
	got.ColorScheme = want.ColorScheme // An embedded workspace follows its app instead.
	if !reflect.DeepEqual(got, want) {
		t.Errorf("zero settings\n%+v\nwant\n%+v", got, want)
	}
	from, to := reflect.TypeFor[Strings](), reflect.TypeFor[i18n.Strings]()
	for i := range from.NumField() {
		if f, ok := to.FieldByName(from.Field(i).Name); !ok || f.Type.Kind() != reflect.String {
			t.Errorf("Weft has no text %s", from.Field(i).Name)
		}
	}
}

func TestEveryShortcutParses(t *testing.T) {
	for action, spec := range actions {
		if spec.key == "" {
			continue
		}
		if err := CheckShortcut(spec.key); err != nil {
			t.Errorf("%s: %v", action, err)
		}
	}
	got := bindings(Options{
		Shortcuts: map[Action]string{Find: "mod+d", Zoom: "mod+k"},
		Commands:  []Command{{ID: "k", Shortcut: "mod+k"}, {ID: "bad", Shortcut: "mod+"}},
	}, false)
	by := map[string]string{}
	for _, b := range got {
		by[b.RawKey] = b.Action
	}
	if by["mod+d"] != "client.find.open" || by["mod+k"] != "command:k" || by["mod+f"] != "" {
		t.Fatalf("bindings %v", by)
	}
}

func TestNothingIsSaved(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, Settings: func() Settings { return Settings{FontSize: 20} }})
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{})
	w.Do(FontIncrease)
	live(t, a, w, 2)
	if s := a.Storage().Keys(); len(s) != 0 {
		t.Fatalf("the workspace saved %v", s)
	}
}

func TestPhone(t *testing.T) {
	d := newDaemon()
	var w *Workspace
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = New(cx, Options{Open: d.open, Disable: FeatureTabBar})
		return w.View()
	}, nsgotest.Idiom(core.IdiomPhone), nsgotest.Size(390, 844))
	live(t, a, w, 1)
	p, _ := w.Focused()
	a.WaitUntil(wait, func() bool { return shows(w, p.ID, "hello from s1") })
	a.Find("id:terminal-active")
}

func TestShortcutsUseTheKeyboardOfTheUser(t *testing.T) {
	for apple, want := range map[bool]string{true: "cmd+d", false: "ctrl+d"} {
		found := false
		for _, b := range bindings(Options{}, apple) {
			found = found || (b.Key == want && b.Action == "pane.split")
		}
		if !found {
			t.Errorf("no %s with a Command key: %v", want, apple)
		}
	}
}

// slot returns where the pane is within the workspace.
func slot(a *nsgotest.App, id string) core.Bounds { return a.Find("id:tiled-pane-slot-" + id).Bounds() }

// Neither test moves the clock after the tab changes: the panes stand in place at once.
func TestSplitTabShowsItsPanesInPlace(t *testing.T) {
	for name, back := range map[string]func(w *Workspace, first, second string){
		"selected":     func(w *Workspace, first, _ string) { w.SelectTab(first) },
		"other closed": func(w *Workspace, _, second string) { w.CloseTab(second) },
	} {
		t.Run(name, func(t *testing.T) {
			a, w := start(t, Options{Open: newDaemon().open})
			live(t, a, w, 1)
			w.Split(Right, OpenOptions{})
			live(t, a, w, 2)
			a.Advance(time.Second)
			left, right := w.Panes()[0].ID, w.Panes()[1].ID
			wantLeft, wantRight := slot(a, left), slot(a, right)
			first := w.Tabs()[0].ID
			w.NewTab(OpenOptions{})
			live(t, a, w, 3)
			a.Advance(time.Second)

			back(w, first, w.Tabs()[1].ID)
			a.Settle()
			if gotLeft, gotRight := slot(a, left), slot(a, right); gotLeft != wantLeft || gotRight != wantRight {
				t.Fatalf("the panes are at %v and %v, want %v and %v", gotLeft, gotRight, wantLeft, wantRight)
			}
		})
	}
}

func TestSplitGlidesToItsEndWhileTheSessionOpens(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, AutoFocus: true})
	live(t, a, w, 1)
	first, _ := w.Focused()
	second := w.Split(Right, OpenOptions{})
	live(t, a, w, 2) // The session gets its ID while the panes still move.
	a.Advance(time.Second)
	left, right := slot(a, first.ID), slot(a, second)
	if left.Size.Width < 450 || right.Size.Width < 450 || right.Origin.X < 450 {
		t.Fatalf("the panes stopped at %+v and %+v", left, right)
	}
}

func typed(a *nsgotest.App, d *daemon, session, want string) {
	a.WaitUntil(wait, func() bool { return strings.HasSuffix(d.input(session), want) })
}

func TestChangesKeepTheFocus(t *testing.T) {
	d := newDaemon()
	var w *Workspace
	var settings *core.Signal[Settings]
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		settings = core.NewSignal(cx, Settings{})
		w = New(cx, Options{Open: d.open, Settings: settings.Get, Shortcuts: map[Action]string{SplitRight: "ctrl+a |"}})
		return core.View{
			Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{core.Input{TestID: "other", Value: func() string { return "" }}, w.View()},
		}
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1200, 700))
	live(t, a, w, 1)
	w.Focus()
	a.Settle()
	a.Key("a")
	typed(a, d, "s1", "a")
	for i, change := range []func(){
		func() { settings.Set(Settings{FontSize: 17}) },
		func() { w.Do(FontIncrease) },
		func() { a.Key("mod+=") },
		func() { settings.Set(Settings{Language: "zh", Appearance: Light}) },
	} {
		change()
		a.Settle()
		key := string(rune('b' + i))
		a.Key(key)
		typed(a, d, "s1", key)
	}
	a.Key("ctrl+a")
	a.Key("shift+\\")
	live(t, a, w, 2)
	w.Do(FloatPane)
	a.Settle()
	a.Key("z")
	typed(a, d, "s2", "z")

	// What did not have the focus must not get it this way.
	a.Focus("id:other")
	settings.Set(Settings{FontSize: 20})
	a.Settle()
	a.Key("x")
	a.Settle()
	if got := d.input("s2") + d.input("s1"); strings.Contains(got, "x") {
		t.Fatalf("the workspace took the focus: %q", got)
	}
}

func TestEndingSessionLeavesTheFocusAlone(t *testing.T) {
	d := newDaemon()
	var w *Workspace
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = New(cx, Options{Open: d.open})
		return core.View{
			Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{core.Input{TestID: "other", Value: func() string { return "" }}, w.View()},
		}
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1200, 700))
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{})
	live(t, a, w, 2)
	w.Split(Right, OpenOptions{})
	live(t, a, w, 3)
	a.Settle()
	a.Focus("id:other")
	d.exit("s3", io.EOF)
	a.WaitUntil(wait, func() bool { return len(w.Panes()) == 2 })
	a.Settle()
	a.Key("x")
	a.Settle()
	if got := d.input("s1") + d.input("s2"); got != "" {
		t.Fatalf("a terminal took the focus and got %q", got)
	}
	w.Focus()
	a.Settle()
	d.exit("s2", io.EOF)
	a.WaitUntil(wait, func() bool { return len(w.Panes()) == 1 })
	a.Settle()
	a.Key("y")
	typed(a, d, "s1", "y")
}

func TestSessionOpenedAsTheWorkspaceGoesIsReported(t *testing.T) {
	opening, release, orphans := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	d := newDaemon()
	t.Run("app", func(t *testing.T) {
		start(t, Options{OnOrphan: func(id string) { orphans <- id }, Open: func(ctx context.Context, req OpenRequest) (Session, error) {
			close(opening)
			<-release
			return d.open(ctx, req)
		}})
		<-opening
	})
	close(release)
	select {
	case id := <-orphans:
		if id != "s1" {
			t.Fatalf("orphan %q", id)
		}
	case <-time.After(wait):
		t.Fatal("nobody heard of the session")
	}
}

func TestEmptyLayoutStaysEmpty(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, Layout: &Layout{}, Disable: FeatureTabs})
	a.Settle()
	if len(w.Tabs()) != 0 || len(d.opened) != 0 {
		t.Fatalf("tabs %+v, asked for %+v", w.Tabs(), d.opened)
	}
	id := w.NewTab(OpenOptions{})
	live(t, a, w, 1)
	if p, _ := w.Focused(); id == "" || p.ID != id {
		t.Fatalf("NewTab returned %q, the pane is %+v", id, p)
	}
	if id := w.NewTab(OpenOptions{}); id != "" || len(w.Tabs()) != 1 {
		t.Fatalf("a second tab opened without FeatureTabs: %q", id)
	}
}

func TestUndoCloseReturnsToTheSession(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open})
	live(t, a, w, 1)
	w.Split(Right, OpenOptions{})
	live(t, a, w, 2)
	w.Do(ClosePane)
	w.Do(UndoClose)
	live(t, a, w, 2)
	if len(d.sessions) != 2 {
		t.Fatalf("%d sessions: undoing opened a new one", len(d.sessions))
	}

	w.Float(OpenOptions{})
	live(t, a, w, 3)
	before := w.Layout()
	w.CloseTab(w.Tabs()[0].ID)
	a.WaitUntil(wait, func() bool { return len(w.Panes()) == 1 })
	w.Do(UndoClose)
	live(t, a, w, 4)
	got := w.Layout()
	got.Tabs = got.Tabs[:1]
	if !got.equal(before) {
		t.Fatalf("undo gave %+v\nwant %+v", got, before)
	}

	// A session that ended meanwhile is replaced.
	w.Do(ClosePane)
	d.exit("s3", io.EOF)
	w.Do(UndoClose)
	live(t, a, w, 4)
}

func TestUndoCloseWithoutTabs(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, Disable: FeatureTabs})
	live(t, a, w, 1)
	w.Do(ClosePane)
	live(t, a, w, 1)
	w.Do(UndoClose)
	live(t, a, w, 2)
	if len(w.Tabs()) != 1 || len(d.sessions) != 2 {
		t.Fatalf("%d tabs, %d sessions", len(w.Tabs()), len(d.sessions))
	}
}

func TestNewPanesStartWhereTheActiveOneIs(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open})
	live(t, a, w, 1)
	d.say("s1", "\x1b]7;file:///srv/app\x07")
	a.WaitUntil(wait, func() bool { p, _ := w.Focused(); return p.Dir == "/srv/app" })
	first, _ := w.Focused()
	for i, open := range []func() string{
		func() string { return w.Split(Down, OpenOptions{}) },
		func() string { return w.Float(OpenOptions{}) },
		func() string { return w.NewTab(OpenOptions{}) },
		func() string { w.Do(SplitRight); return "" },
	} {
		w.FocusPane(first.ID)
		id := open()
		live(t, a, w, i+2)
		d.mu.Lock()
		req := d.opened[len(d.opened)-1]
		d.mu.Unlock()
		if req.Dir != "/srv/app" || (id != "" && id != req.PaneID) {
			t.Errorf("%d: returned %q and asked for %+v", i, id, req)
		}
	}
}

func TestPaneHeaderShowsTheGivenName(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, Disable: FeatureTabBar})
	live(t, a, w, 1)
	first, _ := w.Focused()
	w.Split(Right, OpenOptions{})
	live(t, a, w, 2)
	d.say("s1", "\x1b]7;file:///srv/app\x07")
	a.WaitUntil(wait, func() bool { return slices.Contains(a.Texts(), "app") })
	w.RenamePane(first.ID, "API")
	a.Settle()
	if texts := a.Texts(); !slices.Contains(texts, "API") || slices.Contains(texts, "app") {
		t.Fatalf("the headers after naming the pane: %q", texts)
	}
	w.RenamePane(first.ID, "")
	a.Settle()
	if texts := a.Texts(); slices.Contains(texts, "API") || !slices.Contains(texts, "app") {
		t.Fatalf("the headers after giving the name back: %q", texts)
	}
}

func TestRenameWithoutTheTabBar(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, AutoFocus: true, Disable: FeatureTabBar})
	live(t, a, w, 1)
	w.Do(RenameTab)
	a.Key("mod+r")
	a.Settle()
	a.Key("mod+d")
	live(t, a, w, 2)
	tab := w.Tabs()[0]
	w.RenameTab(tab.ID, "Build")
	if got := w.Tabs()[0].Title; got != "Build" {
		t.Fatalf("title %q", got)
	}
	w.RenameTab(tab.ID, "")
	if got := w.Tabs()[0].Title; got == "Build" {
		t.Fatal("the tab kept its name")
	}
}

// The directory of a session is one on the daemon's computer, even when this one has it too.
func TestRemoteDirectoriesAreNotLookedUp(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := newDaemon()
	a, w := start(t, Options{Open: d.open})
	live(t, a, w, 1)
	d.say("s1", "\x1b]7;file://"+dir+"\x07")
	a.WaitUntil(wait, func() bool { p, _ := w.Focused(); return p.Dir == dir })
	time.Sleep(300 * time.Millisecond) // Weft looks in the background.
	a.Settle()
	if blk := w.store.ActiveBlock(); blk.GitBranch != "" {
		t.Errorf("found branch %q", blk.GitBranch)
	}
}

func TestPaneTellsWhyItFailed(t *testing.T) {
	d := newDaemon()
	d.down = true
	a, w := start(t, Options{Open: d.open})
	a.WaitUntil(wait, func() bool { p, _ := w.Focused(); return p.State == PaneFailed })
	if p, _ := w.Focused(); p.Error != "no route to host" {
		t.Fatalf("pane %+v", p)
	}
}

func TestRestartedPaneIsNotExited(t *testing.T) {
	d := newDaemon()
	hold := make(chan struct{})
	a, w := start(t, Options{KeepExited: true, Open: func(ctx context.Context, req OpenRequest) (Session, error) {
		d.mu.Lock()
		again := len(d.opened) > 0
		d.mu.Unlock()
		if again {
			<-hold
		}
		return d.open(ctx, req)
	}})
	live(t, a, w, 1)
	p, _ := w.Focused()
	d.exit("s1", io.EOF)
	a.WaitUntil(wait, func() bool { q, _ := w.Pane(p.ID); return q.State == PaneExited })
	a.Press("id:pane-restart-" + p.ID)
	if q, _ := w.Pane(p.ID); q.State != PaneConnecting {
		t.Errorf("a pane that starts again is %+v", q)
	}
	close(hold)
	live(t, a, w, 1)
}

func TestKeyboardFocusIsReported(t *testing.T) {
	d := newDaemon()
	var w *Workspace
	var got string
	var shown *core.Signal[bool]
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shown = core.NewSignal(cx, true)
		w = New(cx, Options{Open: d.open, OnKeyboardFocus: func(p Pane) { got = p.SessionID }})
		return core.View{
			Style: core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{
				core.Input{TestID: "other", Value: func() string { return "" }},
				core.Show{When: shown.Get, Then: func(*core.Scope) core.Node { return w.View() }},
			},
		}
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1200, 700))
	expect := func(want string) {
		t.Helper()
		a.Settle()
		if got != want {
			t.Fatalf("the keyboard is in %q, want %q", got, want)
		}
	}
	live(t, a, w, 1)
	expect("")
	first, _ := w.Focused()
	w.Focus()
	expect("s1")
	w.Split(Right, OpenOptions{})
	live(t, a, w, 2)
	expect("s2")
	w.FocusPane(first.ID)
	expect("s1")
	a.Focus("id:other")
	expect("")
	if p, _ := w.Focused(); p.SessionID != "s1" {
		t.Fatalf("the active pane is %+v", p)
	}
	w.Focus()
	expect("s1")
	w.ClosePane(first.ID)
	expect("s2")
	shown.Set(false)
	expect("")
}

func TestBackgroundTabLeavesTheActiveOneAlone(t *testing.T) {
	d := newDaemon()
	a, w := start(t, Options{Open: d.open, AutoFocus: true, Layout: &Layout{}})
	first := w.NewTab(OpenOptions{Background: true})
	live(t, a, w, 1)
	if tabs := w.Tabs(); len(tabs) != 1 || !tabs[0].Active {
		t.Fatalf("the first tab is not active: %+v", tabs)
	}
	id := w.NewTab(OpenOptions{Background: true})
	live(t, a, w, 2)
	tabs := w.Tabs()
	if len(tabs) != 2 || !tabs[0].Active || tabs[1].Active || tabs[1].Pane != id {
		t.Fatalf("tabs %+v", tabs)
	}
	a.Settle()
	a.Key("x")
	typed(a, d, "s1", "x")
	if p, _ := w.Focused(); p.ID != first {
		t.Fatalf("the active pane is %+v", p)
	}
	w.SelectTab(tabs[1].ID)
	a.WaitUntil(wait, func() bool { return shows(w, id, "hello from s2") })
}

func TestRenamedPaneKeepsItsTitle(t *testing.T) {
	d := newDaemon()
	var saved Layout
	a, w := start(t, Options{Open: d.open, OnLayout: func(l Layout) { saved = l }})
	live(t, a, w, 1)
	p, _ := w.Focused()
	title := func() string { p, _ := w.Pane(p.ID); return p.Title }
	d.say("s1", "\x1b]2;vim\x07")
	a.WaitUntil(wait, func() bool { return title() == "vim" })
	w.RenamePane(p.ID, " API ")
	a.Settle()
	d.say("s1", "\x1b]2;top\x07done")
	a.WaitUntil(wait, func() bool { return shows(w, p.ID, "done") })
	a.Settle()
	if title() != "API" || w.Tabs()[0].Title != "API" {
		t.Fatalf("the title is %q", title())
	}
	if pane := saved.Tabs[0].Root.Pane; !pane.Named || pane.Title != "API" {
		t.Fatalf("saved %+v", pane)
	}
	b, w2 := start(t, Options{Open: d.open, Layout: &saved})
	live(t, b, w2, 1)
	d.say("s1", "\x1b]2;less\x07again")
	b.WaitUntil(wait, func() bool { return shows(w2, p.ID, "again") })
	b.Settle()
	if got, _ := w2.Pane(p.ID); got.Title != "API" {
		t.Fatalf("the restored title is %q", got.Title)
	}
	w2.RenamePane(p.ID, "")
	b.Settle()
	if got, _ := w2.Pane(p.ID); got.Title != "less" {
		t.Fatalf("the title is %q after giving it back to the program", got.Title)
	}
}
