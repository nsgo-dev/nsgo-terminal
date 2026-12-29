package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/app"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// NSGo keeps the keyboard focus on a view that a rebuilt list hands on to the next item, so each test here presses Enter twice on one item's button and expects the second press to leave the other items alone.

func startWithKeyboard(t *testing.T, env core.Environment, width, height core.Points) (*nsgotest.App, *state.Store) {
	t.Helper()
	env.Locale = "en-US"
	var store *state.Store
	a := nsgotest.Start(
		t,
		app.NewRoot(state.Options{DemoMode: true}, func(s *state.Store) { store = s }),
		nsgotest.Environment(env),
		nsgotest.Size(width, height),
	)
	return a, store
}

func startDesktopWithKeyboard(t *testing.T) (*nsgotest.App, *state.Store) {
	t.Helper()
	return startWithKeyboard(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}, 1280, 800)
}

// startPhoneWithKeyboard starts the phone layout in a browser, where pressable views take the keyboard focus.
func startPhoneWithKeyboard(t *testing.T) (*nsgotest.App, *state.Store) {
	t.Helper()
	return startWithKeyboard(t, core.Environment{OS: core.OSWeb, Idiom: core.IdiomPhone}, 390, 844)
}

// enterTwice focuses the button and presses Enter twice; count must fall by one, on the first press.
func enterTwice(t *testing.T, a *nsgotest.App, store *state.Store, button string, count func() int) {
	t.Helper()
	before := readGraph(a, store, count)
	a.Focus(button)
	for press := 1; press <= 2; press++ {
		a.Key("Enter")
		a.Advance(300 * time.Millisecond)
		if got := readGraph(a, store, count); got != before-1 {
			t.Fatalf("%d items after Enter %d on %s, want %d", got, press, button, before-1)
		}
	}
}

func openHosts(a *nsgotest.App, store *state.Store) {
	scopeRun(a, store, func() {
		store.AddHost("same", "127.0.0.1:1")
		store.AddHost("same", "127.0.0.1:1")
		store.AddHost("last", "127.0.0.1:2")
		store.SettingsCategory.Set(state.SettingsHosts)
		store.SettingsOpen.Set(true)
	})
	a.Advance(300 * time.Millisecond)
}

func TestSecondEnterKeepsNextHost(t *testing.T) {
	a, store := startDesktopWithKeyboard(t)
	openHosts(a, store)
	id := readGraph(a, store, func() string { return store.Hosts[1].HostID })
	enterTwice(t, a, store, "id:host-remove-"+id, func() int { return len(store.Hosts) })
}

func TestSecondEnterAfterConnectKeepsHost(t *testing.T) {
	a, store := startDesktopWithKeyboard(t)
	openHosts(a, store)
	before := readGraph(a, store, func() int { return len(store.Hosts) })
	// The first Connect button is the first remote host's; its row then shows only Remove.
	a.Focus(`role:button "Connect" >> nth=0`)
	scopeRun(a, store, func() {
		store.ConnectedHostID.Set(store.Hosts[1].HostID)
	})
	a.Key("Enter")
	if got := readGraph(a, store, func() int { return len(store.Hosts) }); got != before {
		t.Fatalf("%d hosts after Enter on a host that just connected, want %d", got, before)
	}
}

func TestSecondEnterKeepsNextSnippet(t *testing.T) {
	for name, start := range map[string]func(*testing.T) (*nsgotest.App, *state.Store){
		"desktop": startDesktopWithKeyboard,
		"phone":   startPhoneWithKeyboard,
	} {
		t.Run(name, func(t *testing.T) {
			a, store := start(t)
			scopeRun(a, store, func() { store.SnippetsOpen.Set(true) })
			a.Advance(300 * time.Millisecond)
			id := readGraph(a, store, func() string { return store.Snippets.Get()[0].ID })
			enterTwice(t, a, store, "id:snippet-delete-"+id, func() int { return len(store.Snippets.Get()) })
		})
	}
}

func TestSecondEnterKeepsNextMobileTab(t *testing.T) {
	a, store := startPhoneWithKeyboard(t)
	scopeRun(a, store, func() {
		for range 3 {
			store.Dispatch("client.tab.new", nil)
		}
	})
	a.Press("id:mobile-tab-sessions")
	id := readGraph(a, store, func() string { return store.Sessions[0].Windows[0].WindowID })
	enterTwice(t, a, store, "id:mobile-tab-close-"+id, func() int { return len(store.Sessions[0].Windows) })
}

func TestSecondEnterKeepsNextMobileSession(t *testing.T) {
	a, store := startPhoneWithKeyboard(t)
	scopeRun(a, store, func() {
		for range 3 {
			store.Dispatch("session.new", nil)
		}
	})
	a.Press("id:mobile-tab-sessions")
	id := readGraph(a, store, func() string { return store.Sessions[0].SessionID })
	enterTwice(t, a, store, "id:mobile-session-close-"+id, func() int { return len(store.Sessions) })
}

func TestSecondEnterKeepsNextMobilePane(t *testing.T) {
	a, store := startPhoneWithKeyboard(t)
	scopeRun(a, store, func() {
		// Closing a pane focuses the next terminal, but a diff pane has none to take the focus from the button.
		for range 3 {
			store.Dispatch("client.diff.open", nil)
		}
	})
	a.Press("id:mobile-tab-terminal")
	a.Press("id:mobile-terminal-tools")
	id := readGraph(a, store, func() string { return store.ActiveBlock().BlockID })
	enterTwice(t, a, store, "id:mobile-tool-close-pane-"+id, func() int { return len(store.Blocks) })
}

func TestSecondEnterLeavesNextAgentBlocked(t *testing.T) {
	for _, button := range []string{"approve", "deny"} {
		t.Run(button, func(t *testing.T) {
			a, store := startDesktopWithKeyboard(t)
			scopeRun(a, store, func() {
				for range 2 {
					store.Dispatch("client.tab.new", nil)
				}
				for _, blk := range store.Blocks {
					blk.Terminal.Feed([]byte("Claude Code v2.1\r\nDo you want to proceed? (y/n)\r\n"))
				}
				store.ActivitySort.Set(state.ActivityByPriority)
				store.SidebarOpen.Set(true)
				store.SidebarTab.Set(state.SidebarActivity)
			})
			blocked := func() int {
				n := 0
				for _, blk := range store.Blocks {
					if blk.Status.State == protocol.ProgramStateBlocked {
						n++
					}
				}
				return n
			}
			a.WaitUntil(2*time.Second, func() bool { return blocked() == 3 })
			id := readGraph(a, store, func() string {
				items := store.ActiveItems()
				return items[0].Block.BlockID
			})
			enterTwice(t, a, store, "id:activity-"+button+"-"+id, blocked)
		})
	}
}
