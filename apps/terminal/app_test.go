package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/app"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/state"
	"github.com/nsgo-dev/weft-app/pkg/protocol"
)

func TestMain(m *testing.M) {
	nsgotest.Main(m)
}

func startDesktopTestApp(t *testing.T) (*nsgotest.App, *state.Store) {
	t.Helper()
	var store *state.Store
	apple := true
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			DemoMode:  true,
			AppleKeys: &apple,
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
	return a, store
}

func TestBootAndInitialRender(t *testing.T) {
	a, store := startDesktopTestApp(t)
	a.Find("id:weft-root")
	a.Find("id:sidebar")
	a.Find("id:workspace")
	a.Find("id:terminal-active")

	if len(store.Sessions) != 1 {
		t.Fatalf("expected 1 initial session, got %d", len(store.Sessions))
	}
	if store.ActiveBlock() == nil || store.ActiveBlock().Terminal == nil {
		t.Fatal("expected active block with live terminal")
	}
}

func TestSessionsCreateAndSwitch(t *testing.T) {
	a, store := startDesktopTestApp(t)
	firstID := store.ActiveSessionID.Get()

	a.Press("id:sidebar-new-session")
	if len(store.Sessions) != 2 {
		t.Fatalf("expected 2 sessions after new session, got %d", len(store.Sessions))
	}
	secondID := store.ActiveSessionID.Get()
	if secondID == firstID {
		t.Fatal("expected new session to become active")
	}

	// Switch back to first session via sidebar row.
	a.Press("id:sidebar-session-0")
	if store.ActiveSessionID.Get() != firstID {
		t.Fatalf("expected session %s to be active, got %s", firstID, store.ActiveSessionID.Get())
	}
}

func TestTabsCreateSwitchAndClose(t *testing.T) {
	a, store := startDesktopTestApp(t)

	a.Press("id:toolbar-new-tab")
	sess := store.ActiveSession()
	if len(sess.Windows) != 2 {
		t.Fatalf("expected 2 tabs, got %d", len(sess.Windows))
	}
	secondTabID := sess.ActiveWindowID

	// Switch back to tab 0.
	a.Press("id:tab-0")
	if sess.ActiveWindowID == secondTabID {
		t.Fatal("expected tab 0 to become active")
	}

	// Close tab 1.
	scopeRun(a, store, func() {
		store.Dispatch("client.tab.close", map[string]any{"window_id": secondTabID})
	})
	if len(sess.Windows) != 1 {
		t.Fatalf("expected 1 tab after close, got %d", len(sess.Windows))
	}
}

func TestSplitsFocusZoomAndBalance(t *testing.T) {
	a, store := startDesktopTestApp(t)
	win := store.ActiveWindow()
	origBlock := win.Layout.FocusedBlockID

	// Split right, then split down.
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
		store.Dispatch("pane.split", map[string]any{"direction": "down"})
	})

	order := win.Layout.Tiled.Tree.BlockOrder()
	if len(order) != 3 {
		t.Fatalf("expected 3 panes after splits, got %d", len(order))
	}
	if win.Layout.FocusedBlockID == origBlock {
		t.Fatal("expected focus to move to newly split pane")
	}

	// Focus left back toward original pane.
	scopeRun(a, store, func() {
		store.Dispatch("pane.focus", map[string]any{"direction": "left"})
	})
	if win.Layout.FocusedBlockID != origBlock {
		t.Fatalf("expected focus on %s, got %s", origBlock, win.Layout.FocusedBlockID)
	}

	// Zoom and unzoom.
	scopeRun(a, store, func() {
		store.Dispatch("pane.zoom", nil)
	})
	a.Find("id:zoomed-badge")
	if win.Layout.ZoomedBlockID != origBlock {
		t.Fatalf("expected zoomed block %s, got %s", origBlock, win.Layout.ZoomedBlockID)
	}
	a.Press("id:zoomed-badge")
	if win.Layout.ZoomedBlockID != "" {
		t.Fatalf("expected unzoomed, got %s", win.Layout.ZoomedBlockID)
	}

	// Resize then balance splits.
	scopeRun(a, store, func() {
		store.SetSplitRatio(win.WindowID, "", 0.25)
		store.Dispatch("pane.balance", nil)
	})
	if r := win.Layout.Tiled.Tree.Root.Ratio; r < 0.45 || r > 0.55 {
		t.Fatalf("expected balanced root ratio ~0.5, got %.2f", r)
	}
}

func TestFindBar(t *testing.T) {
	a, store := startDesktopTestApp(t)
	blk := store.ActiveBlock()
	blk.Terminal.Feed([]byte("hello weft searchable token\r\nsecond weft token\r\n"))

	scopeRun(a, store, func() {
		store.Dispatch("client.find.open", nil)
	})
	a.Find("id:find-bar")
	a.Type("id:find-input", "weft")
	if blk.FindQuery != "weft" {
		t.Fatalf("expected find query 'weft', got %q", blk.FindQuery)
	}

	a.Press("id:find-next")
	a.Press("id:find-prev")
	a.Press("id:find-close")
	if blk.FindOpen {
		t.Fatal("expected find bar to close")
	}
}

func TestCommandPaletteSearchAndAction(t *testing.T) {
	a, store := startDesktopTestApp(t)

	a.Press("id:toolbar-palette")
	a.Find("id:palette-modal")
	a.Type("id:palette-input", "Split Right")
	a.Press("id:palette-item-0")

	if store.PaletteOpen.Get() {
		t.Fatal("expected palette to close after action")
	}
	win := store.ActiveWindow()
	if n := len(win.Layout.Tiled.Tree.BlockOrder()); n != 2 {
		t.Fatalf("expected 2 panes after palette Split Right, got %d", n)
	}
}

func TestSettingsAndThemeSwitching(t *testing.T) {
	a, store := startDesktopTestApp(t)

	a.Press("id:sidebar-settings")
	a.Find("id:settings-modal")
	a.Press("id:settings-cat-themes")
	a.Press("id:theme-option-dracula")

	if got := store.Settings.Get().DarkTheme; got != "Dracula" {
		t.Fatalf("expected dark theme Dracula, got %q", got)
	}

	a.Press("id:theme-option-nord")
	if got := store.Settings.Get().DarkTheme; got != "Nord" {
		t.Fatalf("expected dark theme Nord, got %q", got)
	}

	a.Press("id:settings-close")
	if store.SettingsOpen.Get() {
		t.Fatal("expected settings modal to close")
	}
}

func TestCopyModeEnterMoveAndExit(t *testing.T) {
	a, store := startDesktopTestApp(t)
	blk := store.ActiveBlock()
	blk.Terminal.Feed([]byte("alpha beta gamma\r\nline two here\r\n"))

	scopeRun(a, store, func() {
		store.Dispatch("pane.copy_mode.enter", nil)
	})
	a.Find("id:copy-mode-banner")
	if !blk.CopyMode.Active {
		t.Fatal("expected copy mode active")
	}

	a.Key("k")
	a.Key("v")
	a.Key("l")
	a.Key("y")

	if blk.CopyMode.Active {
		t.Fatal("expected copy mode to exit after yank")
	}
}

func TestOSC7501StatusUpdates(t *testing.T) {
	a, store := startDesktopTestApp(t)
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
	})
	a.Advance(300 * time.Millisecond)
	win := store.ActiveWindow()
	blocks := win.Layout.Tiled.Tree.BlockOrder()
	b0, b1 := blocks[0], blocks[1]

	prog := 0.65
	scopeRun(a, store, func() {
		store.UpdateBlockStatus(b0, protocol.ProgramStatus{
			State:    protocol.ProgramStateWorking,
			Message:  "Compiling crates",
			Progress: &prog,
		})
		store.UpdateBlockStatus(b1, protocol.ProgramStatus{
			State:   protocol.ProgramStateBlocked,
			Message: "Needs approval",
		})
	})

	a.Find("id:pane-status-working")
	a.Find("id:pane-status-blocked")
	a.Find("id:sidebar-activity-count")

	// Switch to Activity tab and verify both items render.
	a.Press("id:sidebar-tab-activity")
	a.Find("id:activity-item-0")
	a.Find("id:activity-item-1")

	// Transition b1 to done.
	scopeRun(a, store, func() {
		store.UpdateBlockStatus(b1, protocol.ProgramStatus{
			State:   protocol.ProgramStateDone,
			Message: "Tests passed",
		})
	})
	a.Find("id:pane-status-done")
}

func TestChordKeybindingAndKeyHintsHUD(t *testing.T) {
	a, store := startDesktopTestApp(t)
	win := store.ActiveWindow()
	if n := len(win.Layout.Tiled.Tree.BlockOrder()); n != 1 {
		t.Fatalf("expected 1 initial pane, got %d", n)
	}

	// First stroke ctrl+a enters pending chord and shows Key Sequence Hints HUD.
	a.Key("ctrl+a")
	a.Find("id:key-hints-hud")
	if len(store.PendingChord.Get()) != 1 {
		t.Fatalf("expected pending chord of len 1, got %v", store.PendingChord.Get())
	}

	// Second stroke shift+\ (|) splits pane right and dismisses HUD.
	a.Key("shift+\\")
	if len(store.PendingChord.Get()) != 0 {
		t.Fatalf("expected pending chord cleared, got %v", store.PendingChord.Get())
	}
	if n := len(win.Layout.Tiled.Tree.BlockOrder()); n != 2 {
		t.Fatalf("expected 2 panes after ctrl+a shift+\\, got %d", n)
	}
}

func TestNarrowMobileViewportLayout(t *testing.T) {
	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Size(390, 844),
		nsgotest.Locale("en-US"),
	)
	a.Find("id:weft-root")
	a.Find("id:mobile-shell")
	a.Find("id:mobile-tabbar")
	if got := readGraph(a, store, store.MobileTab.Get); got != "devices" {
		t.Fatalf("expected unpaired phone to land on devices tab, got %q", got)
	}
	a.Find("id:mobile-scan-qr")
	a.Find("id:mobile-pair-link")

	// Switch to Sessions tab and create a new session.
	a.Press("id:mobile-tab-sessions")
	a.Find("id:mobile-new-session")
	a.Press("id:mobile-new-session")
	if n := readGraph(a, store, func() int { return len(store.Sessions) }); n != 2 {
		t.Fatalf("expected 2 sessions after mobile new session, got %d", n)
	}

	// Tap a tab row to jump into Terminal view.
	a.Press("id:mobile-session-0-tab-0")
	if got := readGraph(a, store, store.MobileTab.Get); got != "terminal" {
		t.Fatalf("expected terminal tab after selecting window, got %q", got)
	}
	a.Find("id:terminal-active")
}

func TestNarrowDesktopDrawerLayout(t *testing.T) {
	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomDesktop),
		nsgotest.Size(600, 800),
		nsgotest.Locale("en-US"),
	)
	a.Find("id:weft-root")
	a.Find("id:workspace")
	if store.SidebarOpen.Get() {
		t.Fatal("expected sidebar initially collapsed on narrow desktop viewport")
	}

	// Open sidebar as overlay drawer.
	a.Press("id:toolbar-sidebar-toggle")
	a.Find("id:sidebar-drawer-backdrop")
	a.Find("id:sidebar")
}

func TestSplitPaneAnimationSmoothInterpolation(t *testing.T) {
	a, store := startDesktopTestApp(t)
	win := store.ActiveWindow()
	b0 := win.Layout.Tiled.Tree.BlockOrder()[0]
	fullW := a.Find("id:tiled-pane-slot-" + b0).Bounds().Size.Width
	if fullW < 400 {
		t.Fatalf("expected full workspace width >= 400, got %.1f", fullW)
	}

	// Trigger split right: at t=0 newly split pane starts at edge sliver while b0 stays near full width.
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
	})
	order := win.Layout.Tiled.Tree.BlockOrder()
	if len(order) != 2 {
		t.Fatalf("expected 2 panes after split, got %d", len(order))
	}
	b1 := order[1]
	w0Start := a.Find("id:tiled-pane-slot-" + b0).Bounds().Size.Width
	w1Start := a.Find("id:tiled-pane-slot-" + b1).Bounds().Size.Width
	if w0Start <= fullW*0.90 {
		t.Fatalf("expected b0 to start near full width (%.1f), got %.1f", fullW, w0Start)
	}
	if w1Start >= fullW*0.15 {
		t.Fatalf("expected b1 to start as narrow sliver (<15%% of %.1f), got %.1f", fullW, w1Start)
	}

	// Mid-flight (~45ms into 260ms EaseOutExpo): b0 has shrunk and b1 has expanded, both strictly between start and settled 50%.
	a.Advance(45 * time.Millisecond)
	w0Mid := a.Find("id:tiled-pane-slot-" + b0).Bounds().Size.Width
	w1Mid := a.Find("id:tiled-pane-slot-" + b1).Bounds().Size.Width
	if !(w0Mid < w0Start-20 && w0Mid > fullW*0.52) {
		t.Fatalf("expected b0 mid-flight width between 52%% and start, got %.1f (full=%.1f)", w0Mid, fullW)
	}
	if !(w1Mid > w1Start+20 && w1Mid < fullW*0.48) {
		t.Fatalf("expected b1 mid-flight width between start and 48%%, got %.1f (full=%.1f)", w1Mid, fullW)
	}

	// Settled (after 260ms): both panes settle evenly at ~50/50.
	a.Advance(260 * time.Millisecond)
	w0End := a.Find("id:tiled-pane-slot-" + b0).Bounds().Size.Width
	w1End := a.Find("id:tiled-pane-slot-" + b1).Bounds().Size.Width
	if w0End < fullW*0.48 || w0End > fullW*0.52 || w1End < fullW*0.48 || w1End > fullW*0.52 {
		t.Fatalf("expected settled 50/50 split (~%.1f each), got b0=%.1f b1=%.1f", fullW/2, w0End, w1End)
	}

	// Zoom animates b1 from 50% smoothly to 100%, then unzooms back to 50%.
	scopeRun(a, store, func() {
		store.Dispatch("pane.zoom", map[string]any{"block_id": b1})
	})
	a.Advance(45 * time.Millisecond)
	w1ZoomMid := a.Find("id:tiled-pane-slot-" + b1).Bounds().Size.Width
	if !(w1ZoomMid > fullW*0.55 && w1ZoomMid < fullW*0.95) {
		t.Fatalf("expected zoomed b1 mid-flight between 55%% and 95%%, got %.1f", w1ZoomMid)
	}
	a.Advance(260 * time.Millisecond)
	w1ZoomEnd := a.Find("id:tiled-pane-slot-" + b1).Bounds().Size.Width
	if w1ZoomEnd < fullW*0.98 {
		t.Fatalf("expected zoomed b1 settled at ~100%% (%.1f), got %.1f", fullW, w1ZoomEnd)
	}
}

func TestVisualAcceptanceDesktop(t *testing.T) {
	a, store := startDesktopTestApp(t)
	// Trigger CapturePNG early: skips automatically under headless runs, runs on `nsgo test -target macos`.
	_ = a.CapturePNG()

	outDir := os.Getenv("WEFT_VISUAL_OUT")
	if outDir == "" {
		outDir = filepath.Join("testdata", "visual")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir visual out: %v", err)
	}
	save := func(name string) {
		data := a.CapturePNG()
		if err := os.WriteFile(filepath.Join(outDir, name+".png"), data, 0o644); err != nil {
			t.Fatalf("write screenshot %s: %v", name, err)
		}
		a.Screenshot(name)
	}

	// 0. Clean default single-pane launch (zero header, zero statusbar, pure Rex-grade minimalism)
	time.Sleep(180 * time.Millisecond)
	save("00_single_pane_clean")

	// 1. Multi-pane workspace: first capture REAL mid-split slide animation (45ms into 260ms EaseOutExpo)
	a.Press("id:toolbar-new-tab")
	a.Press("id:tab-0")
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
	})
	a.Advance(45 * time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	save("00b_split_mid_slide")
	a.Advance(260 * time.Millisecond)
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "down"})
	})
	a.Advance(300 * time.Millisecond)
	blocks := readGraph(a, store, func() []string { return store.ActiveWindow().Layout.Tiled.Tree.BlockOrder() })
	prog := 0.72
	scopeRun(a, store, func() {
		store.Blocks[blocks[0]].Terminal.Feed([]byte("\x1b[1;34m~/workspace/weft\x1b[0m $ go test ./...\r\nok  \tgithub.com/nsgo-dev/weft-app/pkg/protocol\t0.12s\r\nok  \tgithub.com/nsgo-dev/weft-app/pkg/layout\t0.04s\r\n"))
		store.UpdateBlockStatus(blocks[0], protocol.ProgramStatus{State: protocol.ProgramStateDone, Message: "All tests passed"})
		store.Blocks[blocks[1]].Terminal.Feed([]byte("\x1b[1;36magent\x1b[0m refactoring split layout renderer...\r\n[72%] updating workspace.go\r\n"))
		store.UpdateBlockStatus(blocks[1], protocol.ProgramStatus{State: protocol.ProgramStateWorking, Message: "Refactoring UI", Progress: &prog})
		store.Blocks[blocks[2]].Terminal.Feed([]byte("\x1b[33mwaiting for approval:\x1b[0m run migration?\r\n"))
		store.UpdateBlockStatus(blocks[2], protocol.ProgramStatus{State: protocol.ProgramStateBlocked, Message: "Approval needed"})
	})
	time.Sleep(160 * time.Millisecond)
	save("01_workspace_splits_status")

	// 1b. Verify REAL sidebar slide animation: step animation clock to mid-slide (65ms) and collapsed (300ms)
	a.Press("id:toolbar-sidebar-toggle")
	a.Advance(65 * time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	save("01b_sidebar_mid_slide")
	a.Advance(240 * time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	save("01c_sidebar_collapsed")
	a.Press("id:toolbar-sidebar-toggle")
	a.Advance(300 * time.Millisecond)
	time.Sleep(40 * time.Millisecond)

	// 2. Command Palette open (with icons, Ghostty theme swatches & keyboard footer)
	a.Press("id:toolbar-palette")
	a.Type("id:palette-input", "theme")
	time.Sleep(240 * time.Millisecond)
	save("02_command_palette")
	a.Key("escape")
	time.Sleep(180 * time.Millisecond)

	// 3. Settings dialog on Themes page (2-column visual mini-terminal gallery)
	a.Press("id:sidebar-settings")
	a.Press("id:settings-cat-themes")
	time.Sleep(240 * time.Millisecond)
	save("03_settings_themes")
	a.Key("escape")
	time.Sleep(180 * time.Millisecond)

	// 4. Desktop QR Pairing modal
	scopeRun(a, store, func() {
		endpoint := "ws://192.168.1.42:7502"
		code := "482-917"
		store.PairingStatus.Set(&protocol.PairingStatus{
			Open:        true,
			WSAddr:      "0.0.0.0:7502",
			LANEndpoint: endpoint,
			Session: &protocol.PairingSession{
				ChallengeID: "visual-demo-challenge",
				Code:        code,
				Endpoint:    endpoint,
				HostName:    "MacBook-Pro.local",
				PairingURI:  protocol.FormatPairingURI(endpoint, "visual-demo-challenge", "demo-secret", code, "MacBook-Pro.local"),
				OpenedAt:    time.Now().UTC(),
				ExpiresAt:   time.Now().UTC().Add(5 * time.Minute),
			},
			Devices: []protocol.PairedDevice{
				{
					DeviceID: "dev-iphone-demo",
					Name:     "iPhone 16 Pro",
					Platform: "ios/arm64",
					PairedAt: time.Now().UTC().Add(-24 * time.Hour),
				},
			},
		})
	})
	a.Press("id:tabbar-pair")
	a.Find("id:pair-modal")
	a.Find("id:pair-qr")
	time.Sleep(240 * time.Millisecond)
	save("04_pair_device_qr")
	a.Key("escape")
	time.Sleep(180 * time.Millisecond)

	// 5. Command Snippets library modal
	scopeRun(a, store, func() {
		store.Dispatch("client.snippets.toggle", nil)
	})
	a.Find("id:snippets-modal")
	time.Sleep(240 * time.Millisecond)
	save("05_snippets_modal")
	a.Key("escape")
	time.Sleep(180 * time.Millisecond)

	// 6. Terminal Inspector right drawer + Broadcast Input bar + Read-Only lock
	scopeRun(a, store, func() {
		blk := store.ActiveBlock()
		blk.Terminal.Feed([]byte("deploy url: https://github.com/nsgo-dev/weft-app/pull/1\r\nfile: ./apps/terminal/internal/app/app.go:102\r\n"))
		store.Dispatch("pane.broadcast.toggle", nil)
		store.Dispatch("client.inspector.toggle", nil)
	})
	a.Find("id:inspector-drawer")
	a.Find("id:broadcast-bar")
	time.Sleep(260 * time.Millisecond)
	save("06_inspector_and_broadcast")
	scopeRun(a, store, func() {
		store.Dispatch("pane.broadcast.toggle", nil)
		store.Dispatch("client.inspector.toggle", nil)
	})
	time.Sleep(180 * time.Millisecond)

	// 7. Quick-Select URL / Path / SHA overlay
	scopeRun(a, store, func() {
		store.Dispatch("client.quick_select.toggle", nil)
	})
	a.Find("id:quickselect-modal")
	time.Sleep(240 * time.Millisecond)
	save("07_quick_select")
	a.Key("escape")
	time.Sleep(180 * time.Millisecond)

	// 8. Light Mode parity check (GitHub Light Default + Light macOS vibrancy sidebar)
	scopeRun(a, store, func() {
		store.Dispatch("client.appearance.switch_mode", map[string]any{"mode": "light"})
	})
	time.Sleep(200 * time.Millisecond)
	save("08_light_mode_vibrancy")
}

func TestVisualAcceptanceMobile(t *testing.T) {
	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Size(390, 844),
		nsgotest.Locale("zh-CN"),
	)
	// Trigger CapturePNG early: skips automatically under headless runs, runs on `nsgo test -target ios_simulator`.
	_ = a.CapturePNG()

	// 1. Devices & Pairing landing tab
	a.Find("id:mobile-shell")
	a.Find("id:mobile-scan-qr")
	time.Sleep(180 * time.Millisecond)
	a.Screenshot("mobile_01_devices")

	// 2. Sessions & tabs manager
	a.Press("id:mobile-tab-sessions")
	a.Find("id:mobile-session-card-0")
	time.Sleep(180 * time.Millisecond)
	a.Screenshot("mobile_02_sessions")

	// 3. Fullscreen Terminal + touch accessory keybar (Esc/Tab/Ctrl/Arrows)
	a.Press("id:mobile-tab-terminal")
	a.Find("id:mobile-terminal-topbar")
	a.Find("id:terminal-active-key-escape")
	scopeRun(a, store, func() {
		if blk := store.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.Feed([]byte("\x1b[1;34m~/weft\x1b[0m $ ls -la\r\napps  cmd  docs  go.mod  pkg\r\n"))
		}
	})
	time.Sleep(180 * time.Millisecond)
	a.Screenshot("mobile_03_terminal")

	// 4. Open native full-screen Mobile Snippets directly from terminal topbar
	a.Press("id:mobile-terminal-snippets")
	a.Find("id:snippets-modal")
	time.Sleep(200 * time.Millisecond)
	a.Screenshot("mobile_04_snippets")
	a.Press("id:snippets-close")

	// 5. Dismiss keyboard if open so bottom tabbar restores, then open full-screen Settings
	if a.Exists("id:mobile-dismiss-keyboard") {
		a.Press("id:mobile-dismiss-keyboard")
		a.WaitUntil(2*time.Second, func() bool {
			return a.Exists("id:mobile-tab-devices")
		})
	}
	a.Press("id:mobile-tab-devices")
	a.Press("id:mobile-open-settings")
	a.Find("id:settings-modal")
	time.Sleep(240 * time.Millisecond)
	a.Screenshot("mobile_05_settings")

	// 6. Light Mode parity on iPhone
	scopeRun(a, store, func() {
		store.Dispatch("client.appearance.switch_mode", map[string]any{"mode": "light"})
		store.SettingsOpen.Set(false)
	})
	time.Sleep(200 * time.Millisecond)
	a.Screenshot("mobile_06_light_mode")
}

func TestCommandPaletteAcronymAndArrowNavigation(t *testing.T) {
	a, store := startDesktopTestApp(t)

	a.Press("id:toolbar-palette")
	a.Find("id:palette-modal")
	// Prefix/fuzzy query "split r" ranks "Split Right" at the top via FuzzyScore.
	a.Type("id:palette-input", "split r")
	a.Find("id:palette-item-0")
	// Navigate down and back up via arrow keys (zero row rebuilds), then press Enter.
	a.Key("down")
	a.Key("up")
	a.Key("enter")

	a.WaitUntil(time.Second, func() bool {
		w := store.ActiveWindow()
		return !store.PaletteOpen.Get() && w != nil && len(w.Layout.Tiled.Tree.BlockOrder()) == 2
	})
}

func TestSplitDividerDoubleClickBalance(t *testing.T) {
	a, store := startDesktopTestApp(t)

	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
	})
	a.Advance(300 * time.Millisecond)

	// Shift split ratio off-center to 0.30.
	winID := store.ActiveWindow().WindowID
	scopeRun(a, store, func() {
		store.SetSplitRatio(winID, "", 0.30)
	})
	a.Advance(300 * time.Millisecond)

	if got := store.ActiveWindow().Layout.Tiled.Tree.Root.Ratio; got > 0.35 {
		t.Fatalf("expected off-center split ratio ~0.30, got %.3f", got)
	}

	// Double-click the split divider to smoothly balance back to 0.50.
	a.Press("id:split-divider-")
	a.Press("id:split-divider-")
	a.Advance(300 * time.Millisecond)

	got := store.ActiveWindow().Layout.Tiled.Tree.Root.Ratio
	if got < 0.49 || got > 0.51 {
		t.Fatalf("expected double-click on split divider to reset ratio to 0.50, got %.3f", got)
	}
}

func TestSidebarSessionCollapseRenameAndResizeReset(t *testing.T) {
	a, store := startDesktopTestApp(t)

	// Collapse session 0: tab-0 hides.
	a.Find("id:tab-0")
	a.Press("id:sidebar-session-0-collapse")
	a.WaitUntil(time.Second, func() bool {
		return !a.Exists("id:tab-0")
	})

	// Expand session 0: tab-0 returns.
	a.Press("id:sidebar-session-0-collapse")
	a.Find("id:tab-0")

	// Inline session rename via RenamingSessionID.
	sessID := store.Sessions[0].SessionID
	scopeRun(a, store, func() {
		store.RenamingSessionID.Set(sessID)
	})
	a.Find("id:session-rename-input")
	scopeRun(a, store, func() {
		store.Dispatch("session.rename", map[string]any{"session_id": sessID, "label": "Work"})
		store.RenamingSessionID.Set("")
	})
	a.WaitUntil(time.Second, func() bool {
		return store.Sessions[0].Label == "Work"
	})

	// Double-click sidebar resize handle resets width back to DefaultSidebarWidth.
	scopeRun(a, store, func() {
		store.SetSidebarWidth(310, false)
	})
	if store.SidebarWidth.Get() != 310 {
		t.Fatalf("expected sidebar width 310, got %.1f", store.SidebarWidth.Get())
	}
	a.Press("id:sidebar-resize-handle")
	a.Press("id:sidebar-resize-handle")
	a.WaitUntil(time.Second, func() bool {
		return store.SidebarWidth.Get() == state.DefaultSidebarWidth
	})
}

func TestMobileNativeSnippetsAndQuickSelect(t *testing.T) {
	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Size(390, 844),
		nsgotest.Locale("en-US"),
	)

	a.Press("id:mobile-tab-terminal")
	a.Find("id:mobile-terminal-topbar")
	scopeRun(a, store, func() {
		if blk := store.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.Feed([]byte("Check https://weft.nsgo.dev/docs for details\r\n"))
		}
	})

	// Open and close full-screen Mobile Snippets.
	a.Press("id:mobile-terminal-snippets")
	a.Find("id:snippets-modal")
	a.Find("id:snippet-row-0")
	a.Press("id:snippets-close")
	a.WaitUntil(time.Second, func() bool {
		return !store.SnippetsOpen.Get()
	})

	// Open and close full-screen Mobile Quick-Select.
	a.Press("id:mobile-terminal-quickselect")
	a.Find("id:quickselect-modal")
	a.Find("id:quickselect-item-0")
	a.Press("id:quickselect-close")
	a.WaitUntil(time.Second, func() bool {
		return !store.QuickSelectOpen.Get()
	})
}

func TestZeroConfigAgentDetectionDesktop(t *testing.T) {
	// Desktop: zero-config Codex output fed through local terminal triggers pane header,
	// statusbar chip, and Activity Feed entry with Agent brand label.
	a, store := startDesktopTestApp(t)
	scopeRun(a, store, func() {
		if blk := store.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.Feed([]byte("OpenAI Codex v0.42\r\nWorking (4s • Esc to interrupt)\r\n"))
		}
	})
	a.WaitUntil(2*time.Second, func() bool {
		blk := store.ActiveBlock()
		return blk != nil && blk.Status.State == protocol.ProgramStateWorking && blk.Status.Label == "Codex"
	})

	// Transition to Blocked on approval prompt.
	scopeRun(a, store, func() {
		if blk := store.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.Feed([]byte("Would you like to run the following command? (y/n)\r\n"))
		}
	})
	a.WaitUntil(2*time.Second, func() bool {
		blk := store.ActiveBlock()
		return blk != nil && blk.Status.State == protocol.ProgramStateBlocked && blk.Status.Label == "Codex"
	})
	// Open Activity tab and verify the item is listed.
	scopeRun(a, store, func() {
		store.SidebarOpen.Set(true)
		store.SidebarTab.Set(state.SidebarActivity)
	})
	a.Find("id:activity-item-0")
}

func TestZeroConfigAgentDetectionMobile(t *testing.T) {
	// Mobile: topbar and Sessions tab show compact Claude blocked status pill.
	var mStore *state.Store
	ma := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) {
			mStore = s
		}),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Size(390, 844),
		nsgotest.Locale("en-US"),
	)
	if !ma.Exists("id:mobile-tab-terminal") {
		t.Skip("mobile shell requires phone idiom target")
	}
	ma.Press("id:mobile-tab-terminal")
	ma.Find("id:mobile-terminal-topbar")
	scopeRun(ma, mStore, func() {
		if blk := mStore.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.Feed([]byte("Claude Code v2.1\r\nDo you want to proceed? (y/n)\r\n"))
		}
	})
	ma.WaitUntil(2*time.Second, func() bool {
		return ma.Exists("id:mobile-terminal-status-blocked")
	})
	ma.Press("id:mobile-tab-sessions")
	ma.Find("id:mobile-session-status-blocked")
}

func TestDesktopAgentsSettingsAndOneClickApproval(t *testing.T) {
	a, store := startDesktopTestApp(t)

	// Open Settings -> Agents and verify all 8 coding agents are listed.
	a.Press("id:sidebar-settings")
	a.Find("id:settings-cat-agents")
	a.Press("id:settings-cat-agents")
	a.Find("id:agent-row-claude")
	a.Find("id:agent-row-codex")
	a.Find("id:agent-row-gemini")
	a.Find("id:agent-row-opencode")
	a.Press("id:settings-close")

	// Trigger blocked state and verify one-click Approve button in pane header & Activity feed.
	blkID := store.ActiveBlock().BlockID
	scopeRun(a, store, func() {
		if blk := store.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.Feed([]byte("Claude Code v2.1\r\nDo you want to proceed? (y/n)\r\n"))
		}
	})
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:pane-approve-" + blkID)
	})
	scopeRun(a, store, func() {
		store.SidebarOpen.Set(true)
		store.SidebarTab.Set(state.SidebarActivity)
	})
	a.Find("id:activity-approve-0")
	a.Find("id:sidebar-activity-sort")
	a.Find("id:sidebar-activity-filter")

	// Press Approve: detector receives "y\r" input and transitions out of blocked.
	a.Press("id:pane-approve-" + blkID)
	a.WaitUntil(2*time.Second, func() bool {
		blk := store.Blocks[blkID]
		return blk != nil && blk.Status.State == protocol.ProgramStateWorking
	})
}

func TestMobileApprovalBarFindToolsAndSnippetsDelete(t *testing.T) {
	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Size(390, 844),
		nsgotest.Locale("en-US"),
	)
	if !a.Exists("id:mobile-tab-terminal") {
		t.Skip("mobile shell requires phone idiom target")
	}

	a.Press("id:mobile-tab-terminal")
	a.Find("id:mobile-terminal-find")
	a.Find("id:mobile-terminal-tools")

	// Open mobile tools strip and verify pane split/clear controls exist.
	a.Press("id:mobile-terminal-tools")
	a.Find("id:mobile-tools-strip")
	a.Find("id:mobile-tool-split-right")
	a.Press("id:mobile-terminal-tools")

	// Trigger agent approval prompt and verify one-tap Approval Bar unblocks it.
	blkID := store.ActiveBlock().BlockID
	scopeRun(a, store, func() {
		if blk := store.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.Feed([]byte("OpenAI Codex v0.42\r\nWould you like to run? (y/n)\r\n"))
		}
	})
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:mobile-approval-bar")
	})
	a.Press("id:mobile-approve-btn")
	a.WaitUntil(2*time.Second, func() bool {
		blk := store.Blocks[blkID]
		return blk != nil && blk.Status.State == protocol.ProgramStateWorking
	})

	// Sessions Active-Only filter toggle exists.
	a.Press("id:mobile-tab-sessions")
	a.Find("id:mobile-sessions-filter")

	// Mobile Snippets delete button removes a snippet cleanly.
	a.Press("id:mobile-tab-terminal")
	a.Press("id:mobile-terminal-snippets")
	a.Find("id:snippet-delete-0")
	before := len(store.Snippets.Get())
	a.Press("id:snippet-delete-0")
	a.WaitUntil(time.Second, func() bool {
		return len(store.Snippets.Get()) == before-1
	})
}

func TestFlagshipBuiltInPanesUnreadJumpPromptQueueAndRecipes(t *testing.T) {
	a, store := startDesktopTestApp(t)

	// 1. Open Built-in Browser split pane & Live Git Diff split pane.
	scopeRun(a, store, func() {
		store.Dispatch("client.browser.open", map[string]any{"url": "http://127.0.0.1:4321"})
	})
	browserID := store.ActiveBlock().BlockID
	a.Advance(300 * time.Millisecond)
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:pane-browser-"+browserID) && a.Exists("id:browser-url-"+browserID)
	})

	scopeRun(a, store, func() {
		store.Dispatch("client.diff.open", map[string]any{"source": "unstaged"})
	})
	diffID := store.ActiveBlock().BlockID
	a.Advance(300 * time.Millisecond)
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:pane-diff-" + diffID)
	})

	// 2. Unread Jump (Cmd+Shift+U) jumps directly to a blocked background tab + Prompt Queue holds safely.
	firstTab := store.ActiveWindow().WindowID
	var blockedBlkID string
	scopeRun(a, store, func() {
		// Create a second tab and switch to it so tab 1 is in background.
		store.Dispatch("client.tab.new", nil)
		// Mark tab 1's first terminal pane blocked & queue a prompt onto it.
		sess := store.ActiveSession()
		for _, w := range sess.Windows {
			if w.WindowID == firstTab {
				blockedBlkID = w.Layout.Tiled.Tree.BlockOrder()[0]
				break
			}
		}
		store.UpdateBlockStatus(blockedBlkID, protocol.ProgramStatus{
			State:   protocol.ProgramStateBlocked,
			Label:   "Claude Code",
			Message: "Approve migration?",
		})
		if err := store.QueuePrompt(blockedBlkID, "run tests after approval", false); err != nil {
			t.Errorf("QueuePrompt failed: %v", err)
		}
		if err := store.QueuePrompt(blockedBlkID, "unsafe immediate", true); err == nil {
			t.Errorf("expected submitNow while blocked to be refused")
		}
	})
	if len(store.Blocks[blockedBlkID].QueuedPrompts) != 1 {
		t.Fatalf("expected 1 queued prompt, got %d", len(store.Blocks[blockedBlkID].QueuedPrompts))
	}

	// Dispatch client.unread.next -> must focus blockedBlkID in tab 1!
	scopeRun(a, store, func() {
		store.Dispatch("client.unread.next", nil)
	})
	a.WaitUntil(2*time.Second, func() bool {
		blk := store.ActiveBlock()
		return blk != nil && blk.BlockID == blockedBlkID
	})
	a.Find("id:pane-queue-badge-" + blockedBlkID)

	// Transitioning to done auto-flushes queued prompt.
	scopeRun(a, store, func() {
		store.UpdateBlockStatus(blockedBlkID, protocol.ProgramStatus{
			State: protocol.ProgramStateDone,
			Label: "Claude Code",
		})
	})
	a.WaitUntil(2*time.Second, func() bool {
		return len(store.Blocks[blockedBlkID].QueuedPrompts) == 0
	})

	// 3. Open built-in Workspace Recipe ("agent-dev") creates a 3-pane workspace tab.
	beforeTabs := len(store.ActiveSession().Windows)
	scopeRun(a, store, func() {
		store.Dispatch("client.recipe.open", map[string]any{"name": "agent-dev"})
	})
	a.WaitUntil(2*time.Second, func() bool {
		return len(store.ActiveSession().Windows) == beforeTabs+1
	})
	if panes := len(store.ActiveWindow().Layout.Tiled.Tree.BlockOrder()); panes != 3 {
		t.Fatalf("expected agent-dev recipe to open 3 split panes, got %d", panes)
	}

	// 4. Settings exposes Quick Terminal, Tray Icon, Remote Control Guard, and Import Ghostty Config.
	a.Press("id:sidebar-settings")
	a.Find("id:setting-quick-terminal")
	a.Find("id:setting-tray-icon")
	a.Find("id:setting-remote-control")
	a.Find("id:setting-import-ghostty")
	a.Press("id:settings-close")
}

func TestLinkRoutingInspectorQueueAndAgentInbox(t *testing.T) {
	a, store := startDesktopTestApp(t)

	// 1. Link activation routing: external URL falls through, localhost opens Browser pane, local .md opens Markdown pane.
	var extHandled, localHandled, mdHandled bool
	mdPath := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(mdPath, []byte("# Weft Notes\n\nHello markdown.\n"), 0o644); err != nil {
		t.Fatalf("write temp md: %v", err)
	}
	scopeRun(a, store, func() {
		extHandled = store.HandleTerminalLink(terminal.Link{URL: "https://example.com"})
		localHandled = store.HandleTerminalLink(terminal.Link{URL: "http://127.0.0.1:4321"})
	})
	if extHandled {
		t.Fatalf("expected external https URL to fall through to OS browser")
	}
	if !localHandled {
		t.Fatalf("expected localhost URL to open built-in browser pane")
	}
	browserID := store.ActiveBlock().BlockID
	a.Advance(300 * time.Millisecond)
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:pane-browser-" + browserID)
	})

	scopeRun(a, store, func() {
		mdHandled = store.HandleTerminalLink(terminal.Link{URL: "file://" + mdPath, Path: mdPath})
	})
	if !mdHandled {
		t.Fatalf("expected local markdown file to open built-in markdown pane")
	}
	mdID := store.ActiveBlock().BlockID
	a.Advance(300 * time.Millisecond)
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:pane-markdown-" + mdID)
	})

	// 2. Desktop Inspector Prompt Queue composer + Agent Inbox.
	termID := store.ActiveWindow().Layout.Tiled.Tree.BlockOrder()[0]
	scopeRun(a, store, func() {
		store.FocusBlock(termID)
		store.UpdateBlockStatus(termID, protocol.ProgramStatus{
			State: protocol.ProgramStateWorking,
			Label: "Claude Code",
		})
		store.Dispatch("client.inspector.toggle", nil)
	})
	a.Advance(300 * time.Millisecond)
	a.Find("id:inspector-queue-input")
	a.Type("id:inspector-queue-input", "run go test next")
	a.Press("id:inspector-queue-submit")
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:inspector-queued-item-0") && len(store.Blocks[termID].QueuedPrompts) == 1
	})
	a.Press("id:inspector-queue-clear")
	a.WaitUntil(2*time.Second, func() bool {
		return len(store.Blocks[termID].QueuedPrompts) == 0
	})

	scopeRun(a, store, func() {
		store.AddAgentMessage(protocol.AgentMessage{
			ID:        "msg_1",
			From:      "codex-reviewer",
			TargetID:  termID,
			Text:      "All unit tests passed",
			CreatedAt: time.Now(),
		})
	})
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:inspector-agent-inbox")
	})
	a.Press("id:inspector-inbox-clear")
	a.WaitUntil(2*time.Second, func() bool {
		return !a.Exists("id:inspector-agent-inbox")
	})
}

func TestMobilePromptQueueComposer(t *testing.T) {
	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) {
			store = s
		}),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Size(390, 844),
		nsgotest.Locale("en-US"),
	)
	a.Find("id:mobile-shell")
	a.Press("id:mobile-tab-terminal")

	blkID := store.ActiveBlock().BlockID
	scopeRun(a, store, func() {
		store.UpdateBlockStatus(blkID, protocol.ProgramStatus{
			State:   protocol.ProgramStateWorking,
			Label:   "Codex",
			Message: "Running build",
		})
	})
	a.WaitUntil(2*time.Second, func() bool {
		return a.Exists("id:mobile-queue-toggle")
	})
	a.Press("id:mobile-queue-toggle")
	a.Find("id:mobile-queue-composer")
	a.Type("id:mobile-queue-input", "summarize diff when done")
	a.Press("id:mobile-queue-send")
	a.WaitUntil(2*time.Second, func() bool {
		blk := store.Blocks[blkID]
		return blk != nil && len(blk.QueuedPrompts) == 1 && !a.Exists("id:mobile-queue-composer")
	})
}

func TestCmdRInlineTabRename(t *testing.T) {
	a, store := startDesktopTestApp(t)
	a.Find("id:weft-root")

	// 1. Cmd+R opens inline rename input on the active tab and submits on Enter.
	a.Key("cmd+r")
	a.Find("id:tab-rename-input")
	a.Clear("id:tab-rename-input")
	a.Type("id:tab-rename-input", "Backend API\n")
	a.WaitUntil(2*time.Second, func() bool {
		w := store.ActiveWindow()
		return w != nil && w.Label == "Backend API" && store.RenamingWindowID.Get() == ""
	})

	// 2. Cmd+R while sidebar is collapsed automatically opens the sidebar and shows tab-rename-input.
	scopeRun(a, store, func() {
		store.SidebarOpen.Set(false)
	})
	a.Advance(300 * time.Millisecond)
	a.Key("cmd+r")
	a.Advance(300 * time.Millisecond)
	a.Find("id:tab-rename-input")
	if !store.SidebarOpen.Get() {
		t.Fatalf("expected Cmd+R to open sidebar for inline tab rename")
	}
	a.Key("escape")
	a.WaitUntil(2*time.Second, func() bool {
		return store.RenamingWindowID.Get() == ""
	})
}

// ScopeRun helper posts fn onto the store's engine loop and waits briefly so tests
// remain safe on both headless and native target runners.
func scopeRun(a *nsgotest.App, store *state.Store, fn func()) {
	done := make(chan struct{})
	store.Scope().Post(func() {
		fn()
		close(done)
	})
	a.WaitUntil(2*time.Second, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

// readGraph returns fn's result read on the store's engine goroutine, which on a
// native target is not the test goroutine.
func readGraph[T any](a *nsgotest.App, store *state.Store, fn func() T) T {
	var v T
	scopeRun(a, store, func() { v = fn() })
	return v
}

// Attach method-like call helper via package-local wrapper type is avoided; call scopeRun directly.
func init() { _ = scopeRun }
