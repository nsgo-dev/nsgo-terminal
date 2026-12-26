// Package app is a finished terminal app to put a name on: Weft's sidebar, tabs, splits, command palette and settings, as a few lines of main.
//
//	func main() {
//		app.Run(app.Options{Name: "Acme Terminal", ID: "acme-terminal"})
//	}
//
// To place terminals inside an app with a layout of its own, use pkg/workspace.
package app

import (
	"os"

	"github.com/nsgo-dev/nsgo"
	internalapp "github.com/nsgo-dev/nsgo-terminal/internal/app"
	"github.com/nsgo-dev/nsgo-terminal/internal/bridge"
	"github.com/nsgo-dev/nsgo-terminal/internal/launch"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
)

// Mode says where the terminals of an app run.
type Mode int

const (
	// Persistent runs them in a server in the background. They go on when the app is closed, every window shows the same ones, and other devices can join. On phones and the web, which run no server, the app connects to one.
	Persistent Mode = iota
	// Standalone runs them in the app and ends them with it.
	Standalone
)

// Options describe a terminal app. Name and ID are required.
type Options struct {
	// Name is the product name shown to the user.
	Name string
	// ID names the app's directories, socket and environment variables: "acme-terminal" keeps its configuration in ~/.config/acme-terminal and reads ACME_TERMINAL_SOCKET. Use lowercase letters, digits and hyphens, and never change it once users have the app. It is not the bundle ID, which nsgo.yaml sets.
	ID string
	// Version is reported by the server.
	Version string
	Mode    Mode

	// Settings are what a new user starts with. The zero value looks like Weft. The user can change them unless FeatureSettings is off.
	Settings workspace.Settings
	// Disable turns features off, with their buttons, menu items, settings and shortcuts.
	Disable Feature
	// Commands are the app's own actions, shown in the command palette and the menus.
	Commands []Command
	// Panes are kinds of pane the app renders itself. The command palette opens them, and so does Window.OpenPane.
	Panes []workspace.PaneKind

	// Open provides the terminals instead of local shells. No server is started then, so what Persistent does is up to the app: end sessions in OnClose, and save the Layout to attach to the others the next time.
	Open workspace.OpenFunc
	// OnClose runs when a pane was closed, but not when a window closes or the app ends. See workspace.Options.OnClose.
	OnClose func(workspace.Pane)
	// OnOrphan is workspace.Options.OnOrphan.
	OnOrphan func(sessionID string)
	// Layout is what the first window starts with when Open is set. See workspace.Options.Layout.
	Layout *workspace.Layout
	// OnLayout runs when tabs or panes of any window changed while Open is set. The layout has the tabs of all windows, also of those closed meanwhile, whose sessions still run. It leaves out the built-in viewers.
	OnLayout func(workspace.Layout)

	// ServerCommand is an installed command line tool that runs the persistent server, as weft does for Weft. The app calls it with "--socket PATH server start", followed by "--ws ADDRESS" and "--token TOKEN" when there are any, and expects it to return once a server in the background listens on PATH. When that fails the app logs why and runs the server itself, so that terminals end with it.
	//
	// When ServerCommand is empty the app starts its own executable with the argument "server", which Run handles.
	ServerCommand string
	// Listen is the address where the persistent server accepts paired devices: "0.0.0.0:0" when empty, which is any free port. Other clients need the token given with -token or the app's TOKEN variable, and web pages an origin in its ALLOW_ORIGIN variable. Nothing listens when FeaturePairing is off.
	Listen string
}

// Command is an action of the app.
type Command struct {
	// ID is unique among the commands.
	ID    string
	Title func() string
	// Shortcut may be empty. The user's configuration wins over it.
	Shortcut string
	// Run gets the window and the pane the command is for.
	Run func(*Window, workspace.Pane)
}

// Window is a window of the app, as a Command sees it.
type Window struct{ store *state.Store }

// NewTab opens a tab with a new terminal. It is named by its position when title is empty.
func (w *Window) NewTab(title string) {
	w.store.Dispatch("client.tab.new", map[string]any{"label": title})
}

// Split opens a terminal beside the active pane.
func (w *Window) Split(dir workspace.Direction) {
	w.store.Dispatch("pane.split", map[string]any{"direction": string(dir)})
}

// OpenPane splits the active pane with one of Options.Panes.
func (w *Window) OpenPane(kind, title string) {
	w.store.OpenHostPane(state.HostFlavorPrefix+kind, title)
}

// Focused returns the active pane.
func (w *Window) Focused() (workspace.Pane, bool) {
	blk := w.store.ActiveBlock()
	return bridge.PaneOf(blk).(workspace.Pane), blk != nil
}

// Send types text into a pane, as if it came from the keyboard.
func (w *Window) Send(paneID, text string) {
	if blk := w.store.Blocks[paneID]; blk != nil && blk.Terminal != nil && !blk.ReadOnly {
		blk.Terminal.Send([]byte(text))
	}
}

// Notify shows a short message in the window.
func (w *Window) Notify(text string) { w.store.Notify(text) }

// Run runs the app until it ends, like nsgo.Run. It reads the command line: see the flags -server, -socket, -token, -ws, -standalone and -demo. extra adds to or replaces the options of its first window.
func Run(opts Options, extra ...nsgo.Option) {
	args := os.Args[1:]
	if code, ran := opts.launcher().RunServer(args); ran {
		os.Exit(code)
	}
	nsgo.Run(opts.root(args), append([]nsgo.Option{
		nsgo.WindowSize(1280, 800),
		nsgo.Appearance(core.AppearanceDark),
		nsgo.WindowMaterial(core.WindowMaterialSidebar),
	}, extra...)...)
}

// Root returns the root view of the app, for a test or for a call to nsgo.Run of one's own. It does not read the command line, so in Persistent mode an app without a ServerCommand must be started with Run.
func Root(opts Options) func(cx *core.Scope) core.Node { return opts.root(nil) }

func (o Options) root(args []string) func(cx *core.Scope) core.Node {
	return internalapp.NewRoot(o.storeOptions(args), nil)
}

func (o Options) launcher() launch.App {
	if o.Name == "" || o.ID == "" {
		panic("app: Options.Name and Options.ID are required")
	}
	a := launch.App{
		ID:            o.ID,
		Version:       o.Version,
		ServerCommand: o.ServerCommand,
		Listen:        o.Listen,
		Standalone:    o.Mode == Standalone || o.Open != nil,
	}
	if a.Listen == "" {
		a.Listen = "0.0.0.0:0"
	}
	if o.Disable&FeaturePairing != 0 {
		a.Listen = ""
	}
	return a
}

// followLayouts returns what each new window calls for OnLayout to hear of all windows at once: a layout per window would replace that of the others where the app saves it.
func (o Options) followLayouts() func(*state.Store) {
	var windows []workspace.Layout
	return func(s *state.Store) {
		n := len(windows)
		windows = append(windows, workspace.Layout{})
		bridge.Follow(s, func(layout any) {
			windows[n] = layout.(workspace.Layout)
			all := workspace.Layout{Active: windows[0].Active, Tabs: []workspace.TabLayout{}}
			for _, w := range windows {
				all.Tabs = append(all.Tabs, w.Tabs...)
			}
			o.OnLayout(all)
		})
	}
}

func (o Options) storeOptions(args []string) state.Options {
	so := o.launcher().Options(args)
	so.AppName = o.Name
	so.Allow = allow(o.Disable)
	so.NoAgents = o.Disable&FeatureAgents != 0
	so.NoLua = o.Disable&FeatureConfigFile != 0
	if o.Settings != (workspace.Settings{}) {
		bridge.Settings(o.Settings, &so)
	}
	if o.Open != nil {
		bridge.Open(o.Open, &so)
		so.DemoMode = false
		so.OnOrphan = o.OnOrphan
		if o.OnClose != nil {
			so.OnClose = func(blk *state.BlockState) { o.OnClose(bridge.PaneOf(blk).(workspace.Pane)) }
		}
		if o.Layout != nil {
			bridge.Restore(o.Layout, &so)
			restore := so.Restore
			so.Restore = func(s *state.Store) []*state.SessionState {
				if restore == nil {
					return nil // Another window shows it.
				}
				defer func() { restore = nil }()
				return restore(s)
			}
		}
		if o.OnLayout != nil {
			so.OnStart = o.followLayouts()
		}
	}
	for _, cmd := range o.Commands {
		so.Commands = append(so.Commands, state.HostCommand{
			Action:   "command:" + cmd.ID,
			Title:    cmd.Title,
			Shortcut: cmd.Shortcut,
			Run: func(s *state.Store, blk *state.BlockState) {
				cmd.Run(&Window{s}, bridge.PaneOf(blk).(workspace.Pane))
			},
		})
	}
	if len(o.Panes) > 0 {
		so.Panes = map[string]state.HostPane{}
	}
	for _, kind := range o.Panes {
		so.Panes[state.HostFlavorPrefix+kind.ID] = state.HostPane{
			Title: kind.Title,
			Render: func(cx *core.Scope, blk *state.BlockState) core.Node {
				return kind.Render(cx, bridge.PaneOf(blk).(workspace.Pane))
			},
		}
	}
	return so
}
