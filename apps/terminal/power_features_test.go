package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
)

func TestShellQuoteAndDroppedPaths(t *testing.T) {
	if got := state.ShellQuotePath("/tmp/simple_file-1.go"); got != "/tmp/simple_file-1.go" {
		t.Fatalf("unexpected simple path quote: %q", got)
	}
	if got := state.ShellQuotePath("/Users/dev/My Folder/a'b.txt"); got != `'/Users/dev/My Folder/a'\''b.txt'` {
		t.Fatalf("unexpected quoted path: %q", got)
	}
	joined := state.FormatDroppedPaths([]string{
		"file:///tmp/hello%20world.txt",
		"/var/log/app.log",
	})
	if joined != `'/tmp/hello world.txt' /var/log/app.log` {
		t.Fatalf("unexpected dropped paths: %q", joined)
	}
	joined = state.FormatDroppedPaths([]string{"file:///C:/work/a.txt", "file:///C:/My%20Work/a.txt", "file://nas/share/a.txt"})
	if joined != `C:/work/a.txt 'C:/My Work/a.txt' //nas/share/a.txt` {
		t.Fatalf("unexpected dropped Windows paths: %q", joined)
	}
}

func TestQuickSelectExtractor(t *testing.T) {
	sample := strings.Join([]string{
		"weft v1.0.0 (darwin/arm64) — type help",
		"commit 42b4fd9a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e",
		"listening on 192.168.88.168:7502",
		"error at ./internal/pane/pane.go:142:9",
		"id=01a25044-28be-73c4-a259-beaed99270a6",
		"docs: https://github.com/nsgo-dev/nsgo-terminal/pull/1.",
	}, "\n")

	items := state.ExtractQuickSelectItems(sample, 16)
	if len(items) < 5 {
		t.Fatalf("expected >=5 extracted items, got %d: %+v", len(items), items)
	}
	// Newest line (URL) should get hint "1".
	if items[0].Kind != "url" || items[0].Text != "https://github.com/nsgo-dev/nsgo-terminal/pull/1" || items[0].Hint != "1" {
		t.Fatalf("unexpected first quick-select item: %+v", items[0])
	}
	kinds := map[string]bool{}
	for _, it := range items {
		kinds[it.Kind] = true
		if it.Text == "/arm64" {
			t.Fatalf("false-positive path extracted from darwin/arm64: %+v", items)
		}
	}
	for _, want := range []string{"url", "uuid", "path", "ip", "sha"} {
		if !kinds[want] {
			t.Fatalf("missing extracted kind %q in %+v", want, items)
		}
	}
}

func TestSnippetsLibraryAddRunAndDelete(t *testing.T) {
	a, store := startDesktopTestApp(t)
	initialCount := len(store.Snippets.Get())
	if initialCount == 0 {
		t.Fatal("expected seeded default snippets")
	}

	scopeRun(a, store, func() {
		store.Dispatch("client.snippets.toggle", nil)
	})
	a.Find("id:snippets-modal")

	a.Press("id:snippets-add-toggle")
	a.Find("id:snippets-new-form")
	a.Type("id:snippet-new-title", "Echo Test")
	a.Type("id:snippet-new-tag", "test")
	a.Type("id:snippet-new-cmd", "echo WEFT_SNIPPET_OK")
	a.Press("id:snippet-save-btn")

	if got := len(store.Snippets.Get()); got != initialCount+1 {
		t.Fatalf("expected %d snippets after save, got %d", initialCount+1, got)
	}

	// Run the newly created top snippet.
	a.Press("id:snippet-row-0")
	a.WaitUntil(2*time.Second, func() bool { return !store.SnippetsOpen.Get() })

	// Delete the added snippet via store API and verify count restores.
	id := store.Snippets.Get()[0].ID
	scopeRun(a, store, func() {
		store.DeleteSnippet(id)
	})
	if got := len(store.Snippets.Get()); got != initialCount {
		t.Fatalf("expected %d snippets after delete, got %d", initialCount, got)
	}
}

func TestBroadcastAndReadOnlyLock(t *testing.T) {
	a, store := startDesktopTestApp(t)
	scopeRun(a, store, func() {
		store.Dispatch("pane.split", map[string]any{"direction": "right"})
	})
	a.Advance(300 * time.Millisecond)

	win := store.ActiveWindow()
	order := win.Layout.Tiled.Tree.BlockOrder()
	if len(order) != 2 {
		t.Fatalf("expected 2 panes, got %d", len(order))
	}

	// Lock the second pane read-only.
	scopeRun(a, store, func() {
		store.Dispatch("pane.readonly.toggle", map[string]any{"block_id": order[1]})
		store.Dispatch("pane.broadcast.toggle", nil)
	})
	a.Find("id:broadcast-bar")
	a.Find("id:pane-readonly-badge")

	// Broadcast should write only to the 1 unlocked pane.
	var sent int
	scopeRun(a, store, func() {
		sent = store.SendInputToActiveOrBroadcast("echo broadcast\r")
	})
	if sent != 1 {
		t.Fatalf("expected broadcast to write 1 unlocked pane (skipping read-only), got %d", sent)
	}

	// Stop broadcast from bar.
	a.Press("id:broadcast-stop")
	if store.ActiveWindow().Broadcast {
		t.Fatal("expected broadcast disabled after pressing Stop")
	}
}

func TestLayoutPresetsPaneSwapInspectorAndQuickSelect(t *testing.T) {
	a, store := startDesktopTestApp(t)

	// Apply 2x2 grid preset.
	scopeRun(a, store, func() {
		store.Dispatch("layout.preset", map[string]any{"preset": "2x2-grid"})
	})
	order := store.ActiveWindow().Layout.Tiled.Tree.BlockOrder()
	if len(order) != 4 {
		t.Fatalf("expected 4 panes for 2x2-grid preset, got %d", len(order))
	}
	firstID, secondID := order[0], order[1]

	// Swap first and second pane.
	scopeRun(a, store, func() {
		store.Dispatch("pane.swap_next", nil)
	})
	afterSwap := store.ActiveWindow().Layout.Tiled.Tree.BlockOrder()
	if afterSwap[0] != secondID || afterSwap[1] != firstID {
		t.Fatalf("expected panes swapped (%s <-> %s), got %v", firstID, secondID, afterSwap)
	}

	// Tab rename, color tag, duplicate.
	winID := store.ActiveWindow().WindowID
	scopeRun(a, store, func() {
		store.Dispatch("client.tab.rename", map[string]any{"window_id": winID, "label": "Prod API"})
		store.Dispatch("client.tab.color", map[string]any{"window_id": winID, "color": "amber"})
		store.Dispatch("client.tab.duplicate", map[string]any{"window_id": winID})
	})
	sess := store.ActiveSession()
	if len(sess.Windows) != 2 || sess.Windows[0].Label != "Prod API" || sess.Windows[0].ColorTag != "amber" || sess.Windows[1].ColorTag != "amber" {
		t.Fatalf("unexpected tab metadata after rename/color/duplicate: %+v", sess.Windows)
	}

	// Opt-in Status bar & Inspector drawer.
	scopeRun(a, store, func() {
		store.Dispatch("client.statusbar.toggle", nil)
	})
	a.Find("id:status-bar")
	a.Press("id:statusbar-inspector")
	a.Find("id:inspector-drawer")
	a.Press("id:inspector-close")

	// Quick-Select overlay with real URL in active terminal scrollback.
	scopeRun(a, store, func() {
		blk := store.ActiveBlock()
		blk.Terminal.Feed([]byte("preview ready: https://weft.nsgo.dev/docs/mobile\r\n"))
	})
	a.Press("id:statusbar-quickselect")
	a.Find("id:quickselect-modal")
	a.Find("id:quickselect-item-0")
	a.Key("escape")
}
