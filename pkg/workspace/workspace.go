// Package workspace is a terminal workspace to place anywhere in an NSGo app: tabs, nested splits, floating panes, find, copy mode, quick select, themes and shortcuts.
//
// The host app decides where terminals run. Without Options.Open each pane runs the user's shell in a local pseudo-terminal; with it a pane is any io.ReadWriteCloser, so the same component works on phones and the web, against a daemon on another computer.
//
// A workspace writes nothing to disk, starts no server, reads no configuration file and keeps no global state, so an app may have several. Its methods belong to NSGo's UI thread, like the signals they change.
package workspace

import (
	"context"
	"io"

	"github.com/nsgo-dev/nsgo-terminal/internal/bridge"
	"github.com/nsgo-dev/nsgo-terminal/internal/hostconn"
	"github.com/nsgo-dev/nsgo-terminal/internal/keyengine"
	"github.com/nsgo-dev/nsgo-terminal/internal/quickselect"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/tabbar"
	"github.com/nsgo-dev/nsgo-terminal/internal/toast"
	internalworkspace "github.com/nsgo-dev/nsgo-terminal/internal/workspace"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrSessionGone is what an OpenFunc, or a read from its connection, returns when the session no longer exists. The pane then shows that it ended instead of trying to reach it again.
var ErrSessionGone = hostconn.ErrGone

// ExitError is the read error of a connection whose program ended with an exit code. io.EOF means it ended with code 0.
type ExitError = hostconn.ExitError

// OpenRequest describes the session a pane needs.
type OpenRequest struct {
	// PaneID identifies the pane for its whole life, in this workspace and in its saved Layout.
	PaneID string
	// SessionID is the session to attach to, or empty for a new one.
	SessionID string
	// Dir is where a new session should start: the directory of the pane it was split from, when known.
	Dir string
	// Cols and Rows are the size of the pane, or zero before it is laid out. Changes go to the connection.
	Cols, Rows int
}

// Session is an open connection to a terminal session.
type Session struct {
	// ID names the session. The workspace keeps it in the Layout and asks for it when it connects again. Without one, a lost connection opens a new session.
	//
	// Return it with the error, too, when a new session was made but could not be connected to: the workspace then asks for that session again instead of another new one.
	ID string
	// Conn carries the terminal's output and input. It learns its size from a method ResizePixels(cols, rows, cellWidth, cellHeight int) error or Resize(cols, rows int) error, if it has one.
	//
	// Closing it detaches: the workspace closes connections when it goes away and never ends a session itself. See Options.OnClose. Close runs on a goroutine of its own and may take its time.
	Conn io.ReadWriteCloser
	// Resumed says the output goes on exactly where the last connection stopped. Otherwise the session replays its screen and the pane is cleared as the first output arrives.
	Resumed bool
}

// OpenFunc opens the session a pane needs. It runs on a goroutine of its own and should give up when ctx ends, which is when the pane closed or the workspace went away. A session it made by then goes to Options.OnClose or Options.OnOrphan if it returns its ID.
type OpenFunc func(ctx context.Context, req OpenRequest) (Session, error)

func (open OpenFunc) adapt() hostconn.OpenFunc {
	if open == nil {
		return nil
	}
	return func(ctx context.Context, req hostconn.Request) (hostconn.Session, error) {
		sess, err := open(ctx, OpenRequest(req))
		return hostconn.Session(sess), err
	}
}

func init() {
	bridge.Open = func(open any, opts *state.Options) { opts.Open = open.(OpenFunc).adapt() }
	bridge.Restore = func(layout any, opts *state.Options) { opts.Restore = layout.(*Layout).restore }
	bridge.Follow = func(s *state.Store, fn func(layout any)) {
		var last Layout
		first := true
		s.Scope().Effect(func() {
			s.Rev.Get()
			s.ActiveSessionID.Get()
			next := layoutOf(s)
			if first || !next.equal(last) {
				first, last = false, next
				s.Scope().Untrack(func() { fn(next) })
			}
		})
	}
	bridge.PaneOf = func(blk *state.BlockState) any { return paneOf(blk) }
	bridge.Settings = func(settings any, opts *state.Options) {
		s := settings.(Settings)
		opts.Defaults, opts.Localize = s.apply, s.Strings.apply
	}
}

// Shell is the program of a local pane.
type Shell struct {
	// Command is the program and its arguments: the user's login shell when empty.
	Command []string
	// Dir is the working directory: the home directory when empty.
	Dir string
	// Env adds to the app's environment.
	Env []string
}

// Options configure a workspace. The zero value is a working one with local shells.
type Options struct {
	// Open provides the sessions. Panes run Shell on this computer when it is nil, which phones and the web cannot.
	Open  OpenFunc
	Shell Shell

	// Settings are the appearance and the language. It may read signals, and the workspace follows them.
	Settings func() Settings
	// Layout restores tabs and panes, attaching each pane to the session it had. The workspace starts with one new terminal when it is nil, and empty when it has no tabs.
	Layout *Layout
	// Disable turns features off, with their buttons, menu items and shortcuts.
	Disable Feature

	// Shortcuts replaces the keys of actions, such as "mod+t" or "ctrl+a |". An empty string removes them. See CheckShortcut.
	Shortcuts map[Action]string
	// NoDefaultShortcuts leaves only the keys in Shortcuts.
	NoDefaultShortcuts bool
	// Commands are the app's own actions, shown in the menu of a pane.
	Commands []Command
	// Panes are kinds of pane the app renders itself, opened with OpenOptions.Kind.
	Panes []PaneKind

	// AutoFocus gives the workspace the keyboard focus whenever its view is shown.
	AutoFocus bool
	// KeepExited leaves a pane open after its session ended. Otherwise it closes when the session ended with code 0 and it is not the only pane.
	KeepExited bool

	// OnLayout runs when tabs or panes changed, also while a divider is dragged.
	OnLayout func(Layout)
	// OnFocus runs when another pane becomes the active one. The pane is the zero Pane when none is left.
	OnFocus func(Pane)
	// OnKeyboardFocus runs when the keyboard focus enters the terminal of a pane, and with the zero Pane when it leaves to the find field or to another part of the app. OnFocus is about the active pane, which stays active without the keyboard.
	OnKeyboardFocus func(Pane)
	// OnChange runs when the title, directory or state of a pane changed.
	OnChange func(Pane)
	// OnExit runs when the session of a pane ended.
	OnExit func(Pane)
	// BeforeClose is asked when the user closes a pane, or a tab with all of its panes, and returns whether they may close now. An app that wants to ask first returns false and calls close, on the goroutine of the UI, if the user agrees; close does nothing for what is gone by then. It is not asked when a session ends by itself, nor by the methods ClosePane and CloseTab.
	BeforeClose func(panes []Pane, close func()) bool
	// OnClose runs when a pane was closed, by the user or because its session ended. End the session here if it should not outlive its pane. It does not run when the workspace itself goes away.
	//
	// SessionID is empty for a pane the app renders and for one that never got a session. A pane closed while Open makes its session is reported again once Open returns the ID.
	OnClose func(Pane)
	// OnOrphan gets the ID of a new session that Open returned as the workspace went away, too late for any Layout to name it. End the session here, or nothing will show it again. Unlike the other functions it may run on any goroutine.
	OnOrphan func(sessionID string)
	// OnEmpty runs when the last tab closed. A new tab opens when it is nil.
	OnEmpty func()
	// OnNotification runs when a program asks for a notification (OSC 9 or OSC 777).
	OnNotification func(pane Pane, title, body string)
	// OnBell runs when a program rings the bell.
	OnBell func(Pane)
	// OnOpenLink opens a link the user clicked or tapped and reports whether it did. Otherwise a web link opens in the browser.
	OnOpenLink func(terminal.Link) bool
}

// Command is an action of the host app.
type Command struct {
	// ID is unique among the commands.
	ID string
	// Title is the text of the menu item.
	Title func() string
	// Shortcut runs the command while the workspace has the focus. It may be empty.
	Shortcut string
	// Disabled grays out the menu item of a pane and keeps the command from running there. It may be nil.
	Disabled func(Pane) bool
	// Run gets the pane the command is for.
	Run func(Pane)
}

// PaneKind is a kind of pane the host app renders.
type PaneKind struct {
	// ID names the kind in OpenOptions.Kind and in a saved Layout.
	ID string
	// Title is the title of a pane that was given none.
	Title func() string
	// Render draws the pane.
	Render func(cx *core.Scope, pane Pane) core.Node
}

// PaneState tells how the session of a pane stands.
type PaneState int

const (
	// PaneConnecting is a pane whose session was not reached yet.
	PaneConnecting PaneState = iota
	// PaneLive is a pane with a running session, or one the app renders.
	PaneLive
	// PaneReconnecting is a pane whose connection was lost. It keeps its place and what it shows, and tries again by itself.
	PaneReconnecting
	// PaneFailed is a pane whose new session could not be opened. It tries again when asked to.
	PaneFailed
	// PaneExited is a pane whose session ended.
	PaneExited
)

// Pane describes a pane at one moment.
type Pane struct {
	ID string
	// SessionID is the ID Open gave the session.
	SessionID string
	// Kind is the PaneKind, or empty for a terminal.
	Kind  string
	Title string
	Dir   string
	State PaneState
	// ExitCode is the exit code of a PaneExited, -1 when the session was gone.
	ExitCode int
	// Error is why a pane is PaneReconnecting or PaneFailed.
	Error string
}

// Tab describes a tab at one moment.
type Tab struct {
	ID string
	// Title is the name the tab was given, else the title of its active pane.
	Title  string
	Active bool
	// Pane is the ID of the tab's active pane.
	Pane string
}

// OpenOptions describe what a new pane shows. The zero value is a new session.
type OpenOptions struct {
	// SessionID attaches to an existing session.
	SessionID string
	// Kind opens a pane the host app renders.
	Kind string
	// Title is the title until the program sets one. See Workspace.RenamePane for one that stays.
	Title string
	// Dir is where a new session starts: the directory of the active pane when empty.
	Dir string
	// Background opens a tab without going to it or moving the keyboard focus, for a session that started elsewhere. The first tab is active all the same. Splits and floating panes ignore it.
	Background bool
}

// Workspace is a terminal workspace. It lives as long as the scope it was made in; its view may come and go without its sessions noticing.
type Workspace struct {
	store *state.Store
	scope *core.Ref
	opts  Options
}

// New makes a workspace that lives as long as cx.
func New(cx *core.Scope, opts Options) *Workspace {
	w := &Workspace{opts: opts, scope: &core.Ref{}}
	w.store = state.NewStore(cx, w.storeOptions(core.Untracked(cx, cx.Env().AppleKeys)))
	if opts.Settings != nil {
		first := true
		cx.Effect(func() {
			settings := opts.Settings()
			if first {
				first = false // The Store began with these.
				return
			}
			cx.Untrack(func() { w.store.UpdateSettings(settings.apply) })
		})
	}
	w.observe(cx)
	return w
}

// storeOptions gets whether the keyboard has a Command key, which in a browser depends on the user's computer.
func (w *Workspace) storeOptions(apple bool) state.Options {
	opts := w.opts
	embed := &state.Embedding{
		Scope:      w.scope,
		Bindings:   bindings(opts, apple),
		Shell:      state.Shell(opts.Shell),
		AutoFocus:  opts.AutoFocus,
		KeepExited: opts.KeepExited,
		OnEmpty:    opts.OnEmpty,
		OnOpenLink: opts.OnOpenLink,
		OnExit:     w.report(opts.OnExit),
		OnBell:     w.report(opts.OnBell),

		OnKeyboardFocus: w.report(opts.OnKeyboardFocus),
	}
	if opts.OnNotification != nil {
		embed.OnNotification = func(blk *state.BlockState, title, body string) {
			opts.OnNotification(paneOf(blk), title, body)
		}
	}
	if opts.BeforeClose != nil {
		embed.BeforeClose = func(blks []*state.BlockState, close func()) bool {
			panes := make([]Pane, len(blks))
			for i, blk := range blks {
				panes[i] = paneOf(blk)
			}
			return opts.BeforeClose(panes, close)
		}
	}
	so := state.Options{
		OnClose:   w.report(opts.OnClose),
		OnOrphan:  opts.OnOrphan,
		AppleKeys: &apple,
		Allow:     allow(opts.Disable),
		Embed:     embed,
		Panes:     map[string]state.HostPane{},
		Defaults: func(st *state.Settings) {
			settings := Settings{}
			if opts.Settings != nil {
				settings = opts.Settings()
			}
			settings.apply(st)
		},
	}
	if opts.Settings != nil {
		so.Localize = func(tr *localized) { opts.Settings().Strings.apply(tr) }
	}
	so.Open = opts.Open.adapt()
	if opts.Layout != nil {
		so.Restore = opts.Layout.restore
	}
	for _, cmd := range opts.Commands {
		disabled := func(blk *state.BlockState) bool { return cmd.Disabled != nil && cmd.Disabled(paneOf(blk)) }
		so.Commands = append(so.Commands, state.HostCommand{
			Action:   commandAction(cmd.ID),
			Title:    cmd.Title,
			Shortcut: cmd.Shortcut,
			Disabled: disabled,
			Run: func(_ *state.Store, blk *state.BlockState) {
				if !disabled(blk) {
					cmd.Run(paneOf(blk))
				}
			},
		})
	}
	for _, kind := range opts.Panes {
		so.Panes[state.HostFlavorPrefix+kind.ID] = state.HostPane{
			Title: kind.Title,
			Render: func(cx *core.Scope, blk *state.BlockState) core.Node {
				return kind.Render(cx, paneOf(blk))
			},
		}
	}
	return so
}

func (w *Workspace) report(fn func(Pane)) func(*state.BlockState) {
	if fn == nil {
		return nil
	}
	return func(blk *state.BlockState) { fn(paneOf(blk)) }
}

// observe tells the host app what changed.
func (w *Workspace) observe(cx *core.Scope) {
	watchChange := w.opts.OnChange != nil
	watchFocus := w.opts.OnFocus != nil
	watchLayout := w.opts.OnLayout != nil
	if !watchChange && !watchFocus && !watchLayout {
		return
	}
	var layout Layout
	var focused string
	var panes map[string]Pane
	if watchChange {
		panes = map[string]Pane{}
	}
	first := true
	cx.Effect(func() {
		w.store.Rev.Get()
		if watchChange || watchLayout {
			w.store.StatusRev.Get()
		}
		w.store.ActiveSessionID.Get()
		cx.Untrack(func() {
			var nextLayout Layout
			var layoutChanged bool
			if watchLayout {
				nextLayout = layoutOf(w.store)
				layoutChanged = !layout.equal(nextLayout)
				layout = nextLayout
			}
			var nextFocused Pane
			var focusChanged bool
			if watchFocus {
				if blk := w.store.ActiveBlock(); blk != nil {
					nextFocused = paneOf(blk)
				}
				focusChanged = focused != nextFocused.ID
				focused = nextFocused.ID
			}
			var changed []Pane
			if watchChange {
				curPanes := w.Panes()
				next := make(map[string]Pane, len(curPanes))
				for _, p := range curPanes {
					next[p.ID] = p
					if old, ok := panes[p.ID]; ok && old != p {
						changed = append(changed, p)
					}
				}
				panes = next
			}
			if first {
				first = false
				return
			}
			if watchChange {
				for _, p := range changed {
					w.opts.OnChange(p)
				}
			}
			if focusChanged {
				w.opts.OnFocus(nextFocused)
			}
			if layoutChanged {
				w.opts.OnLayout(nextLayout)
			}
		})
	})
}

// View returns the workspace as a node that fills its flex container. Show it in one place at a time.
func (w *Workspace) View() core.Node { return view{w} }

type view struct{ w *Workspace }

func (v view) Render(cx *core.Scope) core.Node {
	store := v.w.store
	store.Shown()

	// What covers the panes hands the keyboard back when it goes.
	covered := false
	cx.Effect(func() {
		now := store.HasModalOpen()
		if covered && !now {
			store.FocusActiveTerminal()
		}
		covered = now
	})

	var tabs core.Node = core.Group{}
	if v.w.opts.Disable&(FeatureTabBar|FeatureTabs) == 0 {
		tabs = tabbar.View{Store: store}
	}
	return core.View{
		Ref:    v.w.scope,
		TestID: "terminal-workspace",
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				MinWidth:   core.Pt(0),
				MinHeight:  core.Pt(0),
				Position:   core.Relative,
				Overflow:   core.Hidden,
				Background: store.Palette().TermBG,
			}
		},
		Children: []core.Node{
			keyengine.Binder{Store: store},
			tabs,
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					MinHeight:  core.Pt(0),
				},
				Children: []core.Node{internalworkspace.View{Store: store}},
			},
			keyengine.HUD{Store: store},
			core.Presence{
				When: store.QuickSelectOpen.Get,
				Then: func(*core.Scope) core.Node { return quickselect.View{Store: store} },
			},
			toast.View{Store: store},
		},
	}
}

// Do runs an action on the active pane.
func (w *Workspace) Do(action Action) {
	if spec, ok := actions[action]; ok {
		w.store.Dispatch(spec.name, spec.args)
	}
}

// NewTab opens a tab, makes it the active one unless opts.Background is set, and returns the ID of its pane, or an empty string when FeatureTabs is off and there is a tab already.
func (w *Workspace) NewTab(opts OpenOptions) string {
	return w.store.OpenWith(opts.spec(), func() { w.store.Dispatch("client.tab.new", nil) })
}

// SelectTab makes a tab the active one.
func (w *Workspace) SelectTab(id string) {
	if sess := w.store.ActiveSession(); sess != nil {
		w.store.SelectWindow(sess.SessionID, id)
	}
}

// RenameTab names a tab. With an empty title it is named after its active pane again.
func (w *Workspace) RenameTab(id, title string) { w.store.RenameWindow(id, title) }

// RenamePane gives a pane a title that stays whatever its program calls itself. With an empty title the program names it again.
func (w *Workspace) RenamePane(id, title string) { w.store.RenameBlock(id, title) }

// CloseTab closes a tab and its panes without asking Options.BeforeClose.
func (w *Workspace) CloseTab(id string) {
	if w.store.Allowed("client.tab.close") {
		w.store.CloseTab(id)
	}
}

// Split opens a pane beside the active one and returns its ID, or an empty string when FeatureSplits is off or there is no pane to split.
func (w *Workspace) Split(dir Direction, opts OpenOptions) string {
	return w.store.OpenWith(opts.spec(), func() {
		w.store.Dispatch("pane.split", map[string]any{"direction": string(dir)})
	})
}

// Float opens a pane that floats over the others and returns its ID, or an empty string when FeatureFloating is off or there is no tab.
func (w *Workspace) Float(opts OpenOptions) string {
	return w.store.OpenWith(opts.spec(), func() { w.store.Dispatch("pane.new_floating", nil) })
}

// FocusPane makes a pane the active one, on whichever tab it is.
func (w *Workspace) FocusPane(id string) { w.store.FocusBlock(id) }

// ClosePane closes a pane, on whichever tab it is, without asking Options.BeforeClose.
func (w *Workspace) ClosePane(id string) { w.store.CloseBlock(id) }

// Focus gives the active pane the keyboard focus.
func (w *Workspace) Focus() { w.store.FocusActiveTerminal() }

// Send types text into a pane, as if it came from the keyboard.
func (w *Workspace) Send(paneID, text string) {
	if blk := w.store.Blocks[paneID]; blk != nil && blk.Terminal != nil && !blk.ReadOnly {
		blk.Terminal.Send([]byte(text))
	}
}

// Terminal returns the emulator of a pane, to read its text or search it, or nil for a pane without one.
func (w *Workspace) Terminal(paneID string) *terminal.Terminal {
	if blk := w.store.Blocks[paneID]; blk != nil {
		return blk.Terminal
	}
	return nil
}

// Selected reports whether text is selected in a pane. It is a signal, which a view can follow once the pane is on screen.
func (w *Workspace) Selected(paneID string) bool {
	w.follow()
	blk := w.store.Blocks[paneID]
	return blk != nil && blk.Ref != nil && blk.Ref.Selected()
}

// SelectedText returns the text selected in a pane as copying it would, or "" without a selection. Call it from an event; Selected is the signal.
func (w *Workspace) SelectedText(paneID string) string {
	if blk := w.store.Blocks[paneID]; blk != nil && blk.Ref != nil {
		return blk.Ref.SelectedText()
	}
	return ""
}

// Reconnect makes panes that lost their connection try again now, as when the app learns that the network is back.
func (w *Workspace) Reconnect() {
	for id := range w.store.Blocks {
		w.store.ReconnectBlock(id)
	}
}

// Tabs returns the tabs in order. Called while rendering, the caller follows their changes.
func (w *Workspace) Tabs() []Tab {
	w.follow()
	sess := w.store.ActiveSession()
	if sess == nil {
		return nil
	}
	tabs := make([]Tab, 0, len(sess.Windows))
	for _, win := range sess.Windows {
		tab := Tab{ID: win.WindowID, Title: w.store.WindowTitle(win), Active: win.WindowID == sess.ActiveWindowID}
		if win.Layout != nil {
			tab.Pane = win.Layout.FocusedBlockID
		}
		tabs = append(tabs, tab)
	}
	return tabs
}

// Panes returns the panes of all tabs. Called while rendering, the caller follows their changes.
func (w *Workspace) Panes() []Pane {
	w.follow()
	sess := w.store.ActiveSession()
	if sess == nil {
		return nil
	}
	panes := make([]Pane, 0, len(w.store.Blocks))
	appendBlock := func(id string) bool {
		if blk := w.store.Blocks[id]; blk != nil {
			panes = append(panes, paneOf(blk))
		}
		return true
	}
	for _, win := range sess.Windows {
		if win.Layout == nil {
			continue
		}
		if win.Layout.Tiled != nil && win.Layout.Tiled.Tree != nil {
			win.Layout.Tiled.Tree.ForEachBlock(appendBlock)
		}
		for _, layer := range win.Layout.Floating {
			if layer.Tree != nil {
				layer.Tree.ForEachBlock(appendBlock)
			}
		}
	}
	return panes
}

// Pane returns a pane by its ID.
func (w *Workspace) Pane(id string) (Pane, bool) {
	blk := w.store.Blocks[id]
	if blk == nil {
		return Pane{}, false
	}
	return paneOf(blk), true
}

// Focused returns the active pane of the active tab.
func (w *Workspace) Focused() (Pane, bool) {
	w.follow()
	if blk := w.store.ActiveBlock(); blk != nil {
		return paneOf(blk), true
	}
	return Pane{}, false
}

func (w *Workspace) follow() {
	w.store.Rev.Get()
	w.store.StatusRev.Get()
}
