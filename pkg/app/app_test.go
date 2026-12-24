//go:build !js && !ios && !android

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	internalapp "github.com/nsgo-dev/nsgo-terminal/internal/app"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// The test binary stands in for the app's executable: started with "server run" it is the server.
func TestMain(m *testing.M) {
	opts := acme()
	opts.Mode = Persistent
	if code, ran := opts.launcher().RunServer(os.Args[1:]); ran {
		os.Exit(code)
	}
	nsgotest.Main(m)
}

func start(t *testing.T, opts Options) (*nsgotest.App, *state.Store) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var store *state.Store
	a := nsgotest.Start(t, internalapp.NewRoot(opts.storeOptions(nil), func(s *state.Store) { store = s }),
		nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1280, 800), nsgotest.Locale("en-US"))
	return a, store
}

func acme() Options { return Options{Name: "Acme", ID: "acme-terminal", Mode: Standalone} }

func TestBrandedApp(t *testing.T) {
	opts := acme()
	opts.Settings = workspace.Settings{Appearance: workspace.Dark, DarkTheme: "Dracula", FontSize: 15}
	a, store := start(t, opts)
	a.Find("id:terminal-active")
	if st := store.Settings.Get(); st.DarkTheme != "Dracula" || st.FontSize != 15 {
		t.Fatalf("settings %+v", st)
	}
	if tr := store.Strings(); tr.AppName != "Acme" || strings.Contains(tr.ScanHint, "Weft") {
		t.Fatalf("strings %q %q", tr.AppName, tr.ScanHint)
	}
	if got, want := store.Settings.Get().ConfigPath, config.AppConfigPath("acme-terminal"); got != want {
		t.Fatalf("config %q, want %q", got, want)
	}
}

func TestCommandsAndPanes(t *testing.T) {
	opts := acme()
	var got []workspace.Pane
	opts.Commands = []Command{{ID: "deploy", Title: func() string { return "Deploy it" }, Shortcut: "ctrl+alt+y", Run: func(w *Window, p workspace.Pane) {
		got = append(got, p)
		w.OpenPane("board", "")
	}}}
	opts.Panes = []workspace.PaneKind{{
		ID: "board", Title: func() string { return "Board" },
		Render: func(*core.Scope, workspace.Pane) core.Node { return core.Text{TestID: "board", Content: "all green"} },
	}}
	a, store := start(t, opts)
	first := store.ActiveBlock().BlockID
	a.Press("id:toolbar-palette")
	a.Type("id:palette-input", "Deploy it")
	a.Key("enter")
	a.Settle()
	a.Find("id:board")
	a.Key("ctrl+alt+y")
	if len(got) != 2 || got[0].ID != first || got[1].Kind != "board" {
		t.Fatalf("command ran for %+v", got)
	}
}

func TestDisabledFeatures(t *testing.T) {
	a, _ := start(t, acme())
	buttons := []string{"id:sidebar-settings", "id:tabbar-pair", "id:sidebar-tab-activity"}
	for _, id := range buttons {
		a.Find(id)
	}
	opts := acme()
	opts.Disable = FeaturePairing | FeatureHosts | FeatureAgents | FeatureSettings | FeatureSnippets | FeatureInspector | FeatureConfigFile
	b, store := start(t, opts)
	for _, id := range buttons {
		if b.Exists(id) {
			t.Errorf("%s is shown", id)
		}
	}
	for _, action := range []string{"client.settings", "client.pair_device", "client.snippets.toggle", "client.inspector.toggle"} {
		store.Dispatch(action, nil)
	}
	b.Settle()
	if store.SettingsOpen.Get() || store.PairModalOpen.Get() || store.SnippetsOpen.Get() || store.InspectorOpen.Get() {
		t.Error("a disabled action ran")
	}
	if store.ConfigManager() != nil {
		t.Error("the app reads a configuration file")
	}
	if l := opts.launcher(); l.Listen != "" {
		t.Errorf("the server listens on %q without pairing", l.Listen)
	}
}

func TestOwnSessions(t *testing.T) {
	opts := acme()
	opts.Mode = Persistent
	asked := make(chan workspace.OpenRequest, 4)
	opts.Open = func(_ context.Context, req workspace.OpenRequest) (workspace.Session, error) {
		asked <- req
		return workspace.Session{}, errors.New("offline")
	}
	a, store := start(t, opts)
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the app never asked for a session")
	}
	a.WaitFor("id:pane-link-bar-"+store.ActiveBlock().BlockID, 5*time.Second)
}

// A pane the app renders keeps its place on the server, for a window opened later.
func TestOwnPanesOnTheServer(t *testing.T) {
	dir, err := os.MkdirTemp("", "acme-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "server.sock")
	srv, err := server.New(server.Options{SocketPath: socket, StateDir: dir, ConfigPath: filepath.Join(dir, "init.lua")})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	t.Setenv("ACME_TERMINAL_SERVER", "unix://"+socket)
	opts := acme()
	opts.Mode = Persistent
	opts.Panes = []workspace.PaneKind{{
		ID: "board", Title: func() string { return "Board" },
		Render: func(*core.Scope, workspace.Pane) core.Node { return core.Text{TestID: "board", Content: "all green"} },
	}}
	a, store := start(t, opts)
	if !store.IsRemoteConnected() {
		t.Fatal("not connected")
	}
	(&Window{store}).OpenPane("board", "")
	a.WaitFor("id:board", 5*time.Second)
	b, _ := start(t, opts)
	b.WaitFor("id:board", 5*time.Second)
}

func TestFeaturesNameKnownActions(t *testing.T) {
	_, store := start(t, acme())
	for feature := FeaturePairing; feature <= FeatureViewers; feature <<= 1 {
		if len(featureActions[feature]) == 0 {
			t.Errorf("feature %d turns nothing off", feature)
		}
		for _, action := range featureActions[feature] {
			if state.CanonicalAction(action) != action || !store.Allowed(action) {
				t.Errorf("%s is not a canonical action", action)
			}
		}
	}
}

func TestAppIsItsOwnServer(t *testing.T) {
	dir, err := os.MkdirTemp("", "acme-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("ACME_TERMINAL_CONFIG", filepath.Join(dir, "init.lua"))
	opts := acme()
	opts.Mode = Persistent
	opts.Disable = FeaturePairing
	socket := filepath.Join(dir, "server.sock")
	if !opts.launcher().EnsureServer(socket, "", "") {
		t.Fatal("no server")
	}
	if log, err := os.Stat(filepath.Join(dir, "server.log")); err != nil || log.IsDir() {
		t.Fatalf("the server did not start in the background: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := client.Dial(ctx, "unix://"+socket, client.DialOptions{Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	status, err := c.ServerStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.PID == os.Getpid() {
		t.Error("the server runs in the app")
	}
	_ = c.ServerStop(ctx) // It hangs up as it answers.
}
