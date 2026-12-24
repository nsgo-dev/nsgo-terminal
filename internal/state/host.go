package state

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/nsgo-dev/nsgo-terminal/internal/hostconn"
	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
)

// HostFlavorPrefix marks the flavor of a pane the host app renders, such as "app:monitor".
const HostFlavorPrefix = protocol.HostFlavorPrefix

// ActionContextMenu is not an action but the menus of panes and tabs, which a host can turn off with Options.Allow.
const ActionContextMenu = "client.context_menu"

// ActionHosts is not an action either but the connections to servers on other computers.
const ActionHosts = "client.hosts"

// HostCommand is an action the host app adds to the menus and the command palette. Run gets the pane it is for, or nil when there is none.
type HostCommand struct {
	Action   string
	Title    func() string
	Shortcut string
	Run      func(*Store, *BlockState)
}

// HostPane is a kind of pane the host app renders.
type HostPane struct {
	Title  func() string
	Render func(cx *core.Scope, blk *BlockState) core.Node
}

// Shell is the program of a local terminal: the login shell in the home directory when empty.
type Shell struct {
	Command []string
	Dir     string
	Env     []string
}

// Embedding makes a Store one component of a host app: it saves nothing, reads no configuration files and leaves the app's window, menus, badge and notifications alone.
type Embedding struct {
	// Scope limits shortcuts to the component that has the keyboard focus.
	Scope *core.Ref
	// Bindings are all the shortcuts there are.
	Bindings []config.Binding
	Shell    Shell
	// AutoFocus gives the component the keyboard focus whenever it is shown.
	AutoFocus  bool
	KeepExited bool
	// Restore builds the first tabs instead of a new terminal.
	Restore func(*Store) (tabs []*WindowState, active string)

	// OnEmpty runs when the last tab closed. A new tab opens when it is nil.
	OnEmpty        func()
	OnClose        func(*BlockState)
	OnExit         func(*BlockState)
	OnNotification func(blk *BlockState, title, body string)
	OnBell         func(*BlockState)
	OnOpenLink     func(terminal.Link) bool
}

// BlockSpec describes a pane to open.
type BlockSpec struct {
	SessionID string
	Flavor    string
	Title     string
	Dir       string
}

// aliases maps the short names pkg/config binds to the ones menus use, so that turning an action off covers both.
var aliases = map[string]string{
	"tab.create":         "client.tab.new",
	"tab.close":          "client.tab.close",
	"tab.next":           "client.tab.next",
	"tab.prev":           "client.tab.previous",
	"tab.select":         "client.tab.goto",
	"tab.rename":         "client.tab.rename",
	"tab.move":           "client.tab.move",
	"pane.find":          "client.find.open",
	"pane.undo_close":    "session.undo_close",
	"ui.font.increase":   "client.font.increase",
	"ui.font.decrease":   "client.font.decrease",
	"ui.font.reset":      "client.font.reset",
	"ui.sidebar.toggle":  "client.sidebar.toggle",
	"ui.palette.toggle":  "client.palette.toggle",
	"ui.settings.open":   "client.settings",
	"window.create":      "client.window.new",
	"client.find.toggle": "client.find.open",
}

// CanonicalAction returns the name an action goes by in Options.Allow.
func CanonicalAction(action string) string {
	if name, ok := aliases[action]; ok {
		return name
	}
	return action
}

// Allowed reports whether the host app left action on.
func (s *Store) Allowed(action string) bool {
	return s.opts.Allow == nil || s.command(action) != nil || s.opts.Allow(CanonicalAction(action))
}

// Embedded reports whether the Store is a component of a host app.
func (s *Store) Embedded() bool { return s.opts.Embed != nil }

// Commands returns the host app's own actions.
func (s *Store) Commands() []HostCommand { return s.opts.Commands }

func (s *Store) command(action string) *HostCommand {
	for i := range s.opts.Commands {
		if s.opts.Commands[i].Action == action {
			return &s.opts.Commands[i]
		}
	}
	return nil
}

// HostPane returns the pane kind of flavor when the host app renders it.
func (s *Store) HostPane(flavor string) (HostPane, bool) {
	kind, ok := s.opts.Panes[flavor]
	return kind, ok
}

// HostPanes returns the pane kinds the host app renders, by flavor.
func (s *Store) HostPanes() map[string]HostPane { return s.opts.Panes }

// OpenHostPane splits the active pane with one the host app renders.
func (s *Store) OpenHostPane(flavor, title string) {
	kind, ok := s.HostPane(flavor)
	if !ok {
		return
	}
	if title == "" && kind.Title != nil {
		title = kind.Title()
	}
	s.OpenSpecialPane(flavor, title, "", "")
}

// Keys returns how the Store's shortcuts bind: anywhere in Weft's own window, and only inside the component when it is embedded.
func (s *Store) Keys() core.KeyOptions {
	opts := core.KeyOptions{When: core.KeyAlways}
	if e := s.opts.Embed; e != nil {
		opts.FocusWithin = e.Scope
	}
	return opts
}

// TakesFocus reports whether a pane may take the keyboard focus as it mounts. An embedded one must not take it from the views around the component.
func (s *Store) TakesFocus() bool {
	e := s.opts.Embed
	return e == nil || s.autoFocus || e.Scope.HoldsFocus()
}

// Shown prepares an embedded Store for its view to mount.
func (s *Store) Shown() {
	s.autoFocus = s.opts.Embed.AutoFocus
	s.post(func() { s.autoFocus = false })
}

// Shortcut returns the keys bound to an action, as a menu shows them. A chord of several strokes has no menu form.
func (s *Store) Shortcut(action string, args map[string]any) string {
	for _, b := range core.Untracked(s.cx, s.Settings.Get).KeyBindings {
		if CanonicalAction(b.Action) != CanonicalAction(action) || b.Mode != "" || len(b.Strokes) != 1 {
			continue
		}
		if dir := strArg(args, "direction", ""); dir != strArg(b.Args, "direction", "") {
			continue
		}
		return b.Strokes[0]
	}
	return ""
}

// AppName is the product name shown to the user.
func (s *Store) AppName() string {
	if s.opts.AppName == "" {
		return "Weft"
	}
	return s.opts.AppName
}

func (s *Store) localize(tr i18n.Strings) i18n.Strings {
	tr = i18n.WithAppName(tr, s.AppName())
	if s.opts.Localize != nil {
		s.opts.Localize(&tr)
	}
	return tr
}

// withCommands binds the shortcuts of the host app's actions over the built-in ones, but not over those of the user's configuration.
func (s *Store) withCommands(snap *config.Snapshot) *config.Snapshot {
	if len(s.opts.Commands) == 0 {
		return snap
	}
	out := *snap
	out.Bindings = append([]config.Binding(nil), snap.Bindings...)
	for _, cmd := range s.opts.Commands {
		spec, err := config.ParseKeySpecWith(cmd.Shortcut, s.isAppleKeys())
		if cmd.Shortcut == "" || err != nil {
			continue
		}
		b := config.Binding{
			Key: spec.Canonical(), Display: spec.Display(), Mode: spec.Mode, Strokes: spec.Strokes,
			Action: cmd.Action, Source: "builtin", RawKey: cmd.Shortcut,
		}
		at := slices.IndexFunc(out.Bindings, func(old config.Binding) bool { return old.Key == b.Key })
		switch {
		case at < 0:
			out.Bindings = append(out.Bindings, b)
		case out.Bindings[at].Source == "builtin":
			out.Bindings[at] = b
		}
	}
	return &out
}

// recipesDir is where the recipes of the app are, or empty for Weft's own place.
func (s *Store) recipesDir() string {
	if s.opts.ConfigPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.opts.ConfigPath), "recipes")
}

// usesHostSessions reports whether terminals come from the host app rather than from Weft's own backends.
func (s *Store) usesHostSessions() bool { return s.opts.Open != nil || s.opts.Embed != nil }

func (s *Store) newLocalBackend(demo bool) Backend {
	if s.usesHostSessions() {
		return &hostBackend{store: s}
	}
	return NewLocalBackend(demo)
}

// hostBackend opens terminals through Options.Open, or runs local programs without Weft's shell integration when there is none.
type hostBackend struct{ store *Store }

func (b *hostBackend) Kind() string    { return "host" }
func (b *hostBackend) Address() string { return "local" }
func (b *hostBackend) Connected() bool { return true }
func (b *hostBackend) Close() error    { return nil }

func hasLocalPrograms() bool {
	return runtime.GOOS != "ios" && runtime.GOOS != "android" && runtime.GOOS != "js"
}

func (b *hostBackend) OpenBlockTerminal(_ context.Context, blockID string, settings Settings, cb BlockCallbacks) (*terminal.Terminal, error) {
	s := b.store
	blk := s.opening
	if blk == nil || blk.BlockID != blockID {
		return nil, errors.New("no pane is being opened")
	}
	opts := terminalOptions(blockID, settings, cb)
	open := s.opts.Open
	if open == nil && !hasLocalPrograms() {
		open = func(context.Context, hostconn.Request) (hostconn.Session, error) {
			return hostconn.Session{}, errors.New("this platform runs no local programs")
		}
	}
	if open == nil {
		var shell Shell
		if e := s.opts.Embed; e != nil {
			shell = e.Shell
		}
		opts.Command, opts.Env, opts.Dir = shell.Command, shell.Env, shell.Dir
		if blk.Pwd != "" && blk.Pwd != "~" {
			opts.Dir = blk.Pwd
		}
		return terminal.New(opts)
	}

	opts.OnExit = nil // The connection reports the end of the session, with its exit code.
	dir := blk.Pwd
	if dir == "~" {
		dir = ""
	}
	conn := hostconn.New(open, hostconn.Request{PaneID: blockID, SessionID: blk.SessionID, Dir: dir}, hostconn.Events{
		OnState: func(st hostconn.State, err error) {
			s.post(func() {
				if b := s.Blocks[blockID]; b != nil {
					b.Link, b.LinkError = st, ""
					if err != nil {
						b.LinkError = err.Error()
					}
					s.bumpStatus()
				}
			})
		},
		OnSession: func(id string) {
			s.post(func() {
				if b := s.Blocks[blockID]; b != nil && b.SessionID != id {
					b.SessionID = id
					s.bump()
				}
			})
		},
		OnExit: func(code int) { cb.OnExit(blockID, code) },
		OnLate: func(id string) {
			s.post(func() {
				if e := s.opts.Embed; e != nil && e.OnClose != nil && !s.closed.Load() {
					late := *blk
					late.SessionID = id
					e.OnClose(&late)
				}
			})
		},
	})
	opts.Conn = conn
	term, err := terminal.New(opts)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	blk.Conn = conn
	return term, nil
}

// ReconnectBlock opens the session of a pane now instead of waiting for the next attempt.
func (s *Store) ReconnectBlock(blockID string) {
	if blk := s.Blocks[blockID]; blk != nil && blk.Conn != nil {
		blk.Conn.Retry()
	}
}

// OpenWith runs fn, which opens a pane through an action, and gives that pane spec instead of a new terminal.
func (s *Store) OpenWith(spec BlockSpec, fn func()) {
	s.nextSpec = &spec
	defer func() { s.nextSpec = nil }()
	fn()
}

// newEmbeddedBlock opens what OpenWith asks for, or a new terminal in the directory of the active pane.
func (s *Store) newEmbeddedBlock() *BlockState {
	spec := BlockSpec{}
	if s.nextSpec != nil {
		spec, s.nextSpec = *s.nextSpec, nil
	} else if active := s.ActiveBlock(); active != nil {
		spec.Dir = active.Pwd
	}
	return s.NewBlockFrom(protocol.NewBlockID(), spec)
}

// NewBlockFrom opens the pane spec describes under blockID.
func (s *Store) NewBlockFrom(blockID string, spec BlockSpec) *BlockState {
	if spec.Flavor == "" {
		return s.createBlockFrom(blockID, spec.Title, spec)
	}
	title := spec.Title
	if kind, ok := s.HostPane(spec.Flavor); ok && title == "" && kind.Title != nil {
		title = kind.Title()
	}
	blk := s.createSpecialBlockWithID(blockID, spec.Flavor, title, "", "", "", spec.Dir)
	blk.SessionID = spec.SessionID
	return blk
}

// CloseBlock closes a pane on whichever tab it is.
func (s *Store) CloseBlock(blockID string) {
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.Layout != nil && w.Layout.FindLayer(blockID) != nil {
				s.closePaneInWindow(sess, w, blockID)
				return
			}
		}
	}
}

// WindowTitle is the name of a tab: the one it was given, else that of its focused pane.
func (s *Store) WindowTitle(w *WindowState) string {
	if w == nil {
		return ""
	}
	if w.Label != "" || w.Layout == nil {
		return w.Label
	}
	if blk := s.Blocks[w.Layout.FocusedBlockID]; blk != nil && blk.Title != "" {
		return blk.Title
	}
	return s.Strings().CatTerminal
}

// Closed reports whether the Store has been shut down.
func (s *Store) Closed() bool { return s.closed.Load() }

// firstWindows builds the tabs an embedded Store starts with and names the active one.
func (s *Store) firstWindows() ([]*WindowState, string) {
	if restore := s.opts.Embed.Restore; restore != nil {
		s.opts.Embed.Restore = nil // A later start is an empty one.
		if wins, active := restore(s); len(wins) > 0 {
			return wins, active
		}
	}
	win := s.newEmbeddedWindow()
	return []*WindowState{win}, win.WindowID
}

func (s *Store) newEmbeddedWindow() *WindowState {
	blk := s.newEmbeddedBlock()
	return &WindowState{
		WindowID: protocol.NewWindowID(),
		Layout:   layout.NewWindowLayout(protocol.NewLayerID(), blk.BlockID),
	}
}
