//go:build !js && !ios && !android

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/app"
	"github.com/nsgo-dev/nsgo-terminal/internal/launch"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	weftcli "github.com/nsgo-dev/nsgo-terminal/pkg/cli"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestGUIConnectedToLivePersistentServerE2E(t *testing.T) {
	// Use /bin/sh so user ~/.zshrc / Powerlevel10k startup latency cannot flake PTY E2E assertions.
	t.Setenv("SHELL", "/bin/sh")
	dir, err := os.MkdirTemp("", "wefte2e-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "r.sock")

	srv, err := server.New(server.Options{
		SocketPath: sock,
		StateDir:   dir,
		Version:    "test",
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	var store *state.Store
	apple := true
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			ServerAddr: "unix://" + sock,
			AppleKeys:  &apple,
		}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomDesktop),
		nsgotest.Size(1280, 800),
		nsgotest.Locale("en-US"),
	)
	if store == nil {
		t.Fatal("store was not initialized")
	}
	a.Find("id:weft-root")
	a.Find("id:terminal-active")

	// Connect an independent CLI client to the exact same persistent server
	cli, err := client.Dial(ctx, "unix://"+sock, client.DialOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("client.Dial: %v", err)
	}
	defer cli.Close()

	sessions, err := cli.ListSessions(ctx)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) == 0 {
		t.Fatal("expected at least 1 session bootstrapped by GUI on persistent server")
	}

	sessionID := sessions[0].SessionID
	view, err := cli.ViewSession(ctx, sessionID)
	if err != nil {
		t.Fatalf("ViewSession: %v", err)
	}
	if len(view.Windows) == 0 || view.Windows[0].FocusedBlockID == "" {
		t.Fatalf("expected active window with focused block, got %+v", view)
	}
	blockID := view.Windows[0].FocusedBlockID

	// Drive real PTY input from the CLI client and verify output in server capture
	if err := cli.TerminalWrite(ctx, sessionID, blockID, []byte("echo NSGO_GUI_SERVER_E2E_OK\r")); err != nil {
		t.Fatalf("TerminalWrite: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	var captured string
	for time.Now().Before(deadline) {
		res, err := cli.TerminalFormat(ctx, sessionID, blockID, client.TerminalFormatParams{Format: "text", Trim: true})
		if err == nil && strings.Contains(res.Content, "NSGO_GUI_SERVER_E2E_OK") {
			captured = res.Content
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !strings.Contains(captured, "NSGO_GUI_SERVER_E2E_OK") {
		t.Fatalf("expected echoed marker in server PTY capture, got %q", captured)
	}

	// Verify GUI mirrored terminal also received the live output from MirrorConn
	var guiText string
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		blk := store.ActiveBlock()
		if blk != nil && blk.Terminal != nil {
			guiText = blk.Terminal.Text()
			if strings.Contains(guiText, "NSGO_GUI_SERVER_E2E_OK") {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !strings.Contains(guiText, "NSGO_GUI_SERVER_E2E_OK") {
		t.Fatalf("expected GUI MirrorConn terminal to display echoed marker, got %q", guiText)
	}

	assertLiveBlockEcho := func(label, marker string) {
		t.Helper()
		blk := store.ActiveBlock()
		if blk == nil || blk.Terminal == nil {
			t.Fatalf("%s: expected live non-nil Terminal backed by server PTY, got blk=%+v", label, blk)
		}
		a.Find("id:terminal-active")
		if err := cli.TerminalWrite(ctx, store.ActiveSessionID.Get(), blk.BlockID, []byte("echo "+marker+"\r")); err != nil {
			t.Fatalf("%s: TerminalWrite(%s): %v", label, blk.BlockID, err)
		}
		dl := time.Now().Add(4 * time.Second)
		for time.Now().Before(dl) {
			if strings.Contains(blk.Terminal.Text(), marker) {
				return
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Fatalf("%s: expected %q in GUI MirrorConn output, got %q", label, marker, blk.Terminal.Text())
	}

	// 1. Click New Tab (+) -> must create real server window + live PTY (never "No open panes")
	a.Press("id:toolbar-new-tab")
	assertLiveBlockEcho("new-tab", "WEFT_TAB2_LIVE_OK")

	// 2. Split Right -> must create real server block + live PTY
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
	})
	assertLiveBlockEcho("split-right", "WEFT_SPLIT_LIVE_OK")

	// 3. New Floating Pane -> must create real server floating layer + live PTY
	scopeRun(a, store, func() {
		store.Dispatch("pane.new_floating", nil)
	})
	assertLiveBlockEcho("floating-pane", "WEFT_FLOAT_LIVE_OK")

	// 4. Layout preset 2x2-grid -> all 4 tiled panes must have live server PTYs
	scopeRun(a, store, func() {
		store.Dispatch("layout.preset", map[string]any{"preset": "2x2-grid"})
	})
	order := store.ActiveWindow().Layout.Tiled.Tree.BlockOrder()
	if len(order) != 4 {
		t.Fatalf("2x2-grid: expected 4 panes, got %d", len(order))
	}
	for i, bid := range order {
		b := store.Blocks[bid]
		if b == nil || b.Terminal == nil {
			t.Fatalf("2x2-grid pane %d (%s): expected live Terminal, got %+v", i, bid, b)
		}
	}

	// 5. New Session -> must create real server session + live PTY
	a.Press("id:sidebar-new-session")
	assertLiveBlockEcho("new-session", "WEFT_SESSION2_LIVE_OK")

	// 6. Live server OSC 7501 block.status_changed event propagates into GUI store
	sess2ID := store.ActiveSessionID.Get()
	blk2 := store.ActiveBlock()
	_, err = cli.RawCall(ctx, "block.event", sess2ID, map[string]any{
		"block_id": blk2.BlockID,
		"event":    "osc",
		"data":     map[string]any{"data": "\x1b]7501;working;Live E2E Build\x07"},
	})
	if err != nil {
		t.Fatalf("block.event osc: %v", err)
	}
	a.WaitUntil(3*time.Second, func() bool {
		return blk2.Status.State == "working" && blk2.Status.Message == "Live E2E Build"
	})

	// 7. Split + CommitSplitRatio persists ratio to server; clean `exit 0` auto-closes split pane
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
	})
	a.Advance(300 * time.Millisecond)
	splitWin := store.ActiveWindow()
	splitOrder := splitWin.Layout.Tiled.Tree.BlockOrder()
	if len(splitOrder) != 2 {
		t.Fatalf("expected 2 split panes, got %d", len(splitOrder))
	}
	scopeRun(a, store, func() {
		store.SetSplitRatio(splitWin.WindowID, "", 0.35)
		store.CommitSplitRatio(splitWin.WindowID, "", 0.35)
	})
	a.WaitUntil(3*time.Second, func() bool {
		sv, err := cli.ViewSession(ctx, sess2ID)
		if err != nil || len(sv.Windows) == 0 || len(sv.Windows[0].Layers) == 0 || sv.Windows[0].Layers[0].Layout == nil {
			return false
		}
		r := sv.Windows[0].Layers[0].Layout.Ratio
		return r > 0.33 && r < 0.37
	})

	// Clean exit (exit 0) in the split pane must auto-close the split pane smoothly
	splitBlkID := splitOrder[1]
	if err := cli.TerminalWrite(ctx, sess2ID, splitBlkID, []byte("exit 0\r")); err != nil {
		t.Fatalf("TerminalWrite exit 0: %v", err)
	}
	a.WaitUntil(4*time.Second, func() bool {
		return len(splitWin.Layout.Tiled.Tree.BlockOrder()) == 1
	})
	a.Advance(300 * time.Millisecond)

	// 8. Non-zero exit on the sole remaining pane stays open with Exited recovery bar + Restart works
	soleID := splitWin.Layout.Tiled.Tree.BlockOrder()[0]
	if err := cli.TerminalWrite(ctx, sess2ID, soleID, []byte("exit 42\r")); err != nil {
		t.Fatalf("TerminalWrite exit 42: %v", err)
	}
	a.WaitUntil(4*time.Second, func() bool {
		b := store.Blocks[soleID]
		return b != nil && b.Exited && b.ExitCode == 42
	})
	a.Find("id:pane-exited-bar-" + soleID)
	a.Press("id:pane-restart-" + soleID)
	assertLiveBlockEcho("restarted-pane", "WEFT_RESTARTED_OK")
}

func TestMultiClientLiveSyncAndOnClientPerformE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	sockDir, err := os.MkdirTemp("", "weft-sync-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s.sock")
	stateDir := t.TempDir()

	srv, err := server.New(server.Options{
		SocketPath: sock,
		StateDir:   stateDir,
		ConfigPath: filepath.Join(stateDir, "init.lua"),
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			ServerAddr: "unix://" + sock,
			ConfigPath: filepath.Join(stateDir, "init.lua"),
		}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomDesktop),
		nsgotest.Size(1280, 800),
		nsgotest.Locale("en-US"),
	)

	a.WaitUntil(3*time.Second, func() bool {
		return store != nil && len(store.Sessions) == 1 && len(store.Sessions[0].Windows) == 1
	})
	sessID := store.Sessions[0].SessionID

	// Connect an external CLI client and create a second window; GUI must live-sync it.
	cli, err := client.Dial(ctx, "unix://"+sock, client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial cli: %v", err)
	}
	defer cli.Close()

	if _, err := cli.NewWindow(ctx, sessID, client.NewWindowParams{Label: "FromCLI", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}
	a.WaitUntil(4*time.Second, func() bool {
		return len(store.Sessions) == 1 && len(store.Sessions[0].Windows) == 2 && store.Sessions[0].Windows[1].Label == "FromCLI"
	})

	run := func(env map[string]string, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		cmd := weftcli.App{Stdout: &out, Stderr: &errs, Env: func(k string) string { return env[k] }}
		if code := cmd.Run(ctx, append([]string{"--socket", sock, "--no-autostart", "--json"}, args...)); code != 0 {
			t.Fatalf("weft %v: %s", args, errs.String())
		}
		return out.String()
	}
	first, second := store.Sessions[0].Windows[0], store.Sessions[0].Windows[1]
	run(map[string]string{"WEFT_BLOCK": first.Layout.FocusedBlockID}, "tab", "rename", "First tab")
	a.WaitUntil(3*time.Second, func() bool { return first.Label == "First tab" && second.Label == "FromCLI" })
	run(nil, "-b", first.Layout.FocusedBlockID, "do", "client.tab.rename", "label=123")
	a.WaitUntil(3*time.Second, func() bool { return first.Label == "123" && second.Label == "FromCLI" })
	run(nil, "-w", first.WindowID, "tab", "rename", "First tab")
	a.WaitUntil(3*time.Second, func() bool { return first.Label == "First tab" })
	run(nil, "do", "client.tab.rename", "window_id="+second.WindowID, "label=Build")
	a.WaitUntil(3*time.Second, func() bool { return second.Label == "Build" })
	run(nil, "tab", "previous")
	a.WaitUntil(3*time.Second, func() bool { return store.ActiveWindow().WindowID == first.WindowID })
	run(nil, "tab", "next")
	a.WaitUntil(3*time.Second, func() bool { return store.ActiveWindow().WindowID == second.WindowID })

	run(nil, "tab", "move", "Build", "--before", "First tab")
	a.WaitUntil(3*time.Second, func() bool { return store.Sessions[0].Windows[0] == second })
	run(nil, "window", "move", "Build", "--after", "First tab")
	a.WaitUntil(3*time.Second, func() bool { return store.Sessions[0].Windows[1] == second })
	run(nil, "tab", "move", "Build", "--index", "1")
	a.WaitUntil(3*time.Second, func() bool { return store.Sessions[0].Windows[0] == second })
	run(nil, "do", "client.tab.move.forward")
	a.WaitUntil(3*time.Second, func() bool { return store.Sessions[0].Windows[1] == second })

	// Locate GUI client ID and invoke ClientPerform("client.notify") from CLI -> GUI handles immediately.
	clients, err := cli.ListClients(ctx)
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	var guiClientID string
	for _, rec := range clients {
		if rec.Info.Kind == "gui" {
			guiClientID = rec.ClientID
			break
		}
	}
	if guiClientID == "" {
		t.Fatalf("expected connected gui client, got %+v", clients)
	}
	extra, err := client.Dial(ctx, "unix://"+sock, client.DialOptions{ClientInfo: protocol.ClientInfo{Kind: "gui", Name: "Second"}})
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	if _, err := extra.Bootstrap(ctx, client.BootstrapParams{}); err != nil {
		t.Fatal(err)
	}
	var ambiguity bytes.Buffer
	cmd := weftcli.App{Stderr: &ambiguity, Env: func(string) string { return "" }}
	if code := cmd.Run(ctx, []string{"--socket", sock, "app", "maximize"}); code == 0 || !strings.Contains(ambiguity.String(), "multiple Weft") {
		t.Fatalf("ambiguous target: %d %s", code, ambiguity.String())
	}
	run(nil, "-C", guiClientID, "app", "maximize", "--toggle")
	a.WaitUntil(2*time.Second, func() bool {
		return slices.ContainsFunc(a.Window, func(req nsgotest.WindowRequest) bool { return req.Action == nsgotest.WindowToggleMaximize })
	})
	extra.Close()
	a.WaitUntil(2*time.Second, func() bool {
		clients, err := cli.ListClients(ctx)
		return err == nil && !slices.ContainsFunc(clients, func(cl protocol.ClientRecord) bool { return cl.Info.Name == "Second" })
	})
	var actions []protocol.ActionSpec
	if err := json.Unmarshal([]byte(run(nil, "-C", guiClientID, "actions")), &actions); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"client.tab.rename", "client.window.maximize", "client.window.fullscreen.toggle", "pane.split.down"} {
		if !slices.ContainsFunc(actions, func(action protocol.ActionSpec) bool { return action.Name == name }) {
			t.Fatalf("missing action %q", name)
		}
	}
	for _, tc := range []struct {
		args   []string
		action nsgotest.WindowAction
		on     bool
	}{
		{[]string{"app", "maximize"}, nsgotest.WindowSetMaximized, true},
		{[]string{"-C", guiClientID, "do", "client.window.restore"}, nsgotest.WindowSetMaximized, false},
		{[]string{"app", "fullscreen", "--on"}, nsgotest.WindowSetFullScreen, true},
		{[]string{"do", "client.window.fullscreen.toggle"}, nsgotest.WindowToggleFullScreen, false},
	} {
		start := len(a.Window)
		run(nil, tc.args...)
		a.WaitUntil(2*time.Second, func() bool {
			return slices.ContainsFunc(a.Window[start:], func(req nsgotest.WindowRequest) bool {
				return req.Action == tc.action && req.On == tc.on
			})
		})
	}
	if _, err := cli.ClientPerform(ctx, guiClientID, sessID, "client.notify", map[string]any{"message": "CLI_PERFORM_OK"}); err != nil {
		t.Fatalf("ClientPerform client.notify: %v", err)
	}
	a.WaitUntil(3*time.Second, func() bool {
		return store.ToastMessage.Get() == "CLI_PERFORM_OK"
	})
	run(nil, "new", "destination", "--", "/bin/sh")
	run(nil, "session", "move", "destination", "--before", sessID)
	run(nil, "-s", sessID, "tab", "move", "Build", "--to", "destination", "--index", "1", "--focus")
	run(map[string]string{"WEFT_SESSION": sessID, "WEFT_BLOCK": second.Layout.FocusedBlockID, "WEFT_WINDOW": second.WindowID}, "rename", "tab", "Moved")
	sessions, err := cli.ListSessions(ctx)
	if err != nil || len(sessions) != 2 || sessions[0].Label != "destination" {
		t.Fatalf("session order %v: %v", sessions, err)
	}
	dst, err := cli.ViewSession(ctx, sessions[0].SessionID)
	if err != nil || len(dst.Windows) != 2 || dst.Windows[0].Label != "Moved" || dst.ActiveWindowID != second.WindowID {
		t.Fatalf("transferred window %+v: %v", dst, err)
	}
}

func TestRealShellMultiTabEmbeddedServerNoDisconnect(t *testing.T) {
	dir, err := os.MkdirTemp("", "weftreal-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "server.sock")

	if !(launch.App{ID: "weft", Version: version, ServerCommand: "weft", Listen: "0.0.0.0:7502"}).EnsureServer(sock, "127.0.0.1:0", "") {
		t.Fatalf("ensureLocalServer failed on %s", sock)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if c, err := client.Dial(ctx, "unix://"+sock, client.DialOptions{Timeout: time.Second}); err == nil {
			_ = c.ServerStop(ctx)
			_ = c.Close()
		}
	})

	var store *state.Store
	apple := true
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			ServerAddr: "unix://" + sock,
			AppleKeys:  &apple,
		}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomDesktop),
		nsgotest.Size(1280, 800),
		nsgotest.Locale("en-US"),
	)
	a.Find("id:terminal-active")
	for i := 0; i < 3; i++ {
		a.Press("id:toolbar-new-tab")
		time.Sleep(400 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	for id, blk := range store.Blocks {
		if blk.Terminal == nil {
			t.Fatalf("block %s has nil terminal", id)
		}
		txt := blk.Terminal.Text()
		if strings.Contains(txt, "[Disconnected]") {
			t.Fatalf("block %s disconnected unexpectedly! text=%q", id, txt)
		}
		select {
		case <-blk.Terminal.Done():
			t.Fatalf("block %s terminal exited/disconnected! text=%q", id, txt)
		default:
		}
	}
}

func TestLocalServerCrashAutoRecoveryAndDesktopBanner(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir, err := os.MkdirTemp("", "weftrecover-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "server.sock")

	startSrv := func() *server.Server {
		srv, err := server.New(server.Options{
			SocketPath: sock,
			StateDir:   dir,
			Version:    "test",
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		if err := srv.Start(context.Background()); err != nil {
			t.Fatalf("server.Start: %v", err)
		}
		return srv
	}

	srv1 := startSrv()
	var (
		srv2Mu    sync.Mutex
		srv2      *server.Server
		restarted atomic.Bool
	)
	defer func() {
		srv2Mu.Lock()
		s := srv2
		srv2Mu.Unlock()
		if s != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.Shutdown(ctx)
			cancel()
		}
	}()

	var store *state.Store
	apple := true
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			ServerAddr: "unix://" + sock,
			AppleKeys:  &apple,
			EnsureLocalServer: func() bool {
				srv2Mu.Lock()
				srv2 = startSrv()
				srv2Mu.Unlock()
				restarted.Store(true)
				return true
			},
		}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomDesktop),
		nsgotest.Size(1280, 800),
		nsgotest.Locale("en-US"),
	)
	a.Find("id:terminal-active")
	oldBlockID := store.ActiveBlock().BlockID

	// Kill the first local server out from under the live GUI (simulating an older Weft.app closing).
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = srv1.Shutdown(shutCtx)
	shutCancel()

	// GUI must automatically invoke EnsureLocalServer, reconnect to the respawned server,
	// and bring back a live terminal instead of staying stuck on [Disconnected].
	a.WaitUntil(5*time.Second, func() bool {
		blk := store.ActiveBlock()
		return restarted.Load() && store.ConnectionStatus.Get() == "connected" && blk != nil && blk.BlockID != oldBlockID && blk.Terminal != nil
	})
	blk := store.ActiveBlock()
	select {
	case <-blk.Terminal.Done():
		t.Fatalf("recovered block %s should be live, not exited/disconnected", blk.BlockID)
	default:
	}
}

func TestClientBackendSpecialPanesRecipesPromptQueuePortsAndTabMove(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir, err := os.MkdirTemp("", "weft-full-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")

	srv, err := server.New(server.Options{
		SocketPath: sock,
		StateDir:   dir,
		ConfigPath: filepath.Join(dir, "init.lua"),
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("srv.Start: %v", err)
	}
	t.Cleanup(func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(shutCtx)
		shutCancel()
	})

	cli, err := client.Dial(ctx, "unix://"+sock, client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("client.Dial: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })

	var store *state.Store
	apple := true
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			ServerAddr: "unix://" + sock,
			AppleKeys:  &apple,
		}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomDesktop),
		nsgotest.Size(1280, 800),
		nsgotest.Locale("zh-CN"),
	)
	a.Find("id:terminal-active")
	mainBlkID := store.ActiveBlock().BlockID

	// 1. OpenSpecialPane("browser", ...) creates an authoritative server block that survives remote sync.
	var browserBlk *state.BlockState
	scopeRun(a, store, func() {
		browserBlk = store.OpenSpecialPane("browser", "localhost:5173", "http://127.0.0.1:5173", "")
	})
	if browserBlk == nil {
		t.Fatalf("OpenSpecialPane returned nil")
	}
	a.Find("id:pane-browser-" + browserBlk.BlockID)
	// Confirm the browser block exists on the server and survives reconciliation.
	a.WaitUntil(3*time.Second, func() bool {
		views, err := cli.AttachAll(ctx)
		if err != nil || len(views) == 0 {
			return false
		}
		for _, w := range views[0].Windows {
			for _, l := range w.Layers {
				for _, b := range l.Blocks {
					if b.BlockID == browserBlk.BlockID && b.Flavor == "browser" {
						return true
					}
				}
			}
		}
		return false
	})

	// 2. ClientBackend Prompt Queue syncs server queued prompts back into GUI store!
	scopeRun(a, store, func() {
		store.FocusBlock(mainBlkID)
	})
	_, err = cli.RawCall(ctx, "block.event", store.ActiveSessionID.Get(), map[string]any{
		"block_id": mainBlkID,
		"event":    "osc",
		"data":     map[string]any{"data": "\x1b]7501;working;Compiling\x07"},
	})
	if err != nil {
		t.Fatalf("set working status: %v", err)
	}
	a.WaitUntil(3*time.Second, func() bool {
		return store.Blocks[mainBlkID].Status.State == protocol.ProgramStateWorking
	})
	scopeRun(a, store, func() {
		_ = store.QueuePrompt(mainBlkID, "run unit tests", false)
	})
	a.WaitUntil(3*time.Second, func() bool {
		b := store.Blocks[mainBlkID]
		return b != nil && len(b.QueuedPrompts) == 1 && b.QueuedPrompts[0].Text == "run unit tests"
	})

	// 3. Inspector ports card & Sidebar per-tab port badge render strictly for owning block.
	scopeRun(a, store, func() {
		store.ListeningPorts.Set([]protocol.PortInfo{
			{Port: 5173, Protocol: "tcp", Address: "127.0.0.1", PID: 999, Process: "vite", BlockID: mainBlkID},
		})
		store.InspectorOpen.Set(true)
	})
	a.Find("id:inspector-ports-card")
	a.Find("id:inspector-port-5173")
	a.Find("id:sidebar-tab-port-5173")
	scopeRun(a, store, func() {
		store.InspectorOpen.Set(false)
	})

	// 4. client.find.toggle opens and closes Find bar; tab.move reorders tabs cleanly.
	scopeRun(a, store, func() {
		store.Dispatch("client.find.toggle", nil)
	})
	a.Find("id:find-input")
	scopeRun(a, store, func() {
		store.Dispatch("client.find.toggle", nil)
	})
	if store.Blocks[mainBlkID].FindOpen {
		t.Fatalf("expected second client.find.toggle to close Find")
	}

	// Create second tab and move it to index 0 via tab.move.
	scopeRun(a, store, func() {
		store.Dispatch("client.tab.new", map[string]any{"label": "Second"})
	})
	sess := store.ActiveSession()
	if len(sess.Windows) < 2 {
		t.Fatalf("expected 2 windows, got %d", len(sess.Windows))
	}
	secondWinID := sess.Windows[1].WindowID
	scopeRun(a, store, func() {
		store.Dispatch("tab.move", map[string]any{"window_id": secondWinID, "index": 0})
	})
	if store.ActiveSession().Windows[0].WindowID != secondWinID {
		t.Fatalf("expected tab.move to place %s at index 0, got %s", secondWinID, store.ActiveSession().Windows[0].WindowID)
	}

	// 5. OpenRecipe("agent-dev") creates real server-backed terminal splits (no Terminal == nil panes).
	scopeRun(a, store, func() {
		store.OpenRecipe("agent-dev")
	})
	a.WaitUntil(5*time.Second, func() bool {
		s := store.ActiveSession()
		if s == nil || len(s.Windows) < 3 {
			return false
		}
		lastWin := s.Windows[len(s.Windows)-1]
		if lastWin.Layout == nil || lastWin.Layout.Tiled == nil || lastWin.Layout.Tiled.Tree == nil {
			return false
		}
		ids := lastWin.Layout.Tiled.Tree.BlockOrder()
		if len(ids) < 2 {
			return false
		}
		for _, id := range ids {
			b := store.Blocks[id]
			if b == nil || (b.Flavor == "terminal" && b.Terminal == nil) {
				return false
			}
		}
		return true
	})

	// 6. Closing the sole session destroys the old session on the server (no ghost session leak).
	oldSessID := store.ActiveSessionID.Get()
	scopeRun(a, store, func() {
		store.Dispatch("session.close", map[string]any{"session_id": oldSessID})
	})
	a.WaitUntil(4*time.Second, func() bool {
		views, err := cli.AttachAll(ctx)
		if err != nil {
			return false
		}
		for _, v := range views {
			if v.SessionID == oldSessID {
				return false
			}
		}
		return len(views) >= 1
	})
}
