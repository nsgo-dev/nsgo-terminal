//go:build !js && !ios && !android

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/app"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDesktopAndMobileQRPairingLiveE2E(t *testing.T) {
	dir, err := os.MkdirTemp("", "weftpair-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "w.sock")

	srv, err := server.New(server.Options{
		SocketPath: sock,
		WSAddr:     "127.0.0.1:0",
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

	// 1. Start Desktop app connected to local Unix socket
	var desktopStore *state.Store
	apple := true
	desktopApp := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			ServerAddr: "unix://" + sock,
			AppleKeys:  &apple,
		}, func(s *state.Store) {
			desktopStore = s
		}),
		nsgotest.Idiom(core.IdiomDesktop),
		nsgotest.Size(1280, 800),
		nsgotest.Locale("en-US"),
	)
	if desktopStore == nil {
		t.Fatal("desktop store was not initialized")
	}
	desktopApp.Find("id:weft-root")
	desktopApp.Find("id:terminal-active")

	// Open Desktop QR Pairing Modal via toolbar button
	desktopApp.Press("id:tabbar-pair")
	desktopApp.Find("id:pair-modal")

	// Wait for pairing session + QR URI to arrive from server
	desktopApp.WaitUntil(5*time.Second, func() bool {
		st := desktopStore.PairingStatus.Get()
		return st != nil && st.Session != nil && st.Session.PairingURI != ""
	})
	desktopApp.Find("id:pair-qr")

	st := desktopStore.PairingStatus.Get()
	if st == nil || st.Session == nil {
		t.Fatal("expected active pairing session on desktop")
	}
	pairingURI := st.Session.PairingURI
	parsed, err := protocol.ParsePairingURI(pairingURI)
	if err != nil || parsed.URL == "" || parsed.ChallengeID == "" || parsed.Secret == "" {
		t.Fatalf("expected valid weft://pair URI, got %q (err=%v)", pairingURI, err)
	}

	// 2. Start Mobile app (phone idiom, 390x844) in unpaired demo mode
	var mobileStore *state.Store
	mobileApp := nsgotest.Start(
		t,
		app.NewRoot(state.Options{
			DemoMode: true,
		}, func(s *state.Store) {
			mobileStore = s
		}),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Size(390, 844),
		nsgotest.Locale("en-US"),
	)
	if mobileStore == nil {
		t.Fatal("mobile store was not initialized")
	}
	mobileApp.Find("id:mobile-shell")
	mobileApp.Press("id:mobile-tab-devices")
	mobileApp.Find("id:mobile-pair-link")

	// Paste desktop's weft://pair?... URI and submit pairing request
	mobileApp.Type("id:mobile-pair-link", pairingURI)
	mobileApp.Press("id:mobile-pair-submit")

	// Wait for Desktop modal to receive EventPairingRequested and show Approve button
	desktopApp.WaitUntil(5*time.Second, func() bool {
		cur := desktopStore.PairingStatus.Get()
		return cur != nil && cur.Pending != nil
	})
	desktopApp.Find("id:pair-approve")

	// Approve pairing request on Desktop
	desktopApp.Press("id:pair-approve")

	// Wait for Mobile to receive approved bearer token, connect over WebSocket, and switch to Terminal tab
	mobileApp.WaitUntil(8*time.Second, func() bool {
		return mobileStore.IsRemoteConnected() && mobileStore.MobileTab.Get() == "terminal"
	})
	mobileApp.Find("id:terminal-active")

	// Verify paired host was persisted on Mobile
	if hosts := mobileStore.PairedHosts.Get(); len(hosts) == 0 || hosts[0].Token == "" {
		t.Fatalf("expected saved paired host with bearer token on mobile, got %+v", hosts)
	}

	// Verify desktop paired devices list updated
	desktopApp.WaitUntil(4*time.Second, func() bool {
		cur := desktopStore.PairingStatus.Get()
		return cur != nil && len(cur.Devices) == 1
	})

	// 3. Type into Desktop PTY and verify live output mirrors onto Mobile terminal over WebSocket!
	marker := "WEFT_QR_PAIR_LIVE_MIRROR_OK"
	deskBlk := desktopStore.ActiveBlock()
	if deskBlk == nil || deskBlk.Terminal == nil {
		t.Fatal("expected active desktop terminal block")
	}
	deskBlk.Terminal.Send([]byte("echo " + marker + "\r"))

	var mirrored string
	mobileApp.WaitUntil(6*time.Second, func() bool {
		mobBlk := mobileStore.ActiveBlock()
		if mobBlk == nil || mobBlk.Terminal == nil {
			return false
		}
		mirrored = mobBlk.Terminal.Text()
		return strings.Contains(mirrored, marker)
	})
	if !strings.Contains(mirrored, marker) {
		t.Fatalf("expected mobile mirrored terminal to contain %q, got %q", marker, mirrored)
	}
}

// A new pairing request replaces the pending one, so the focus on the first device's button must not pass to the second's.
func TestEnterDoesNotAnswerNextPairingRequest(t *testing.T) {
	for _, button := range []string{"pair-reject", "pair-approve"} {
		t.Run(button, func(t *testing.T) {
			dir := t.TempDir()
			sockDir, err := os.MkdirTemp("", "weftpair-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
			sock := filepath.Join(sockDir, "w.sock")
			srv, err := server.New(server.Options{SocketPath: sock, WSAddr: "127.0.0.1:0", StateDir: dir, Version: "test"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := srv.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer func() {
				shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer shutCancel()
				_ = srv.Shutdown(shutCtx)
			}()

			var store *state.Store
			a := nsgotest.Start(t,
				app.NewRoot(state.Options{ServerAddr: "unix://" + sock}, func(s *state.Store) { store = s }),
				nsgotest.Environment(core.Environment{OS: core.OSWeb, Idiom: core.IdiomDesktop, Locale: "en-US"}), nsgotest.Size(1280, 800))
			a.Press("id:tabbar-pair")
			a.WaitUntil(5*time.Second, func() bool {
				st := store.PairingStatus.Get()
				return st != nil && st.Session != nil && st.Session.PairingURI != ""
			})
			uri := store.PairingStatus.Get().Session.PairingURI
			pending := func() string {
				if st := store.PairingStatus.Get(); st != nil && st.Pending != nil {
					return st.Pending.DeviceName
				}
				return ""
			}
			request := func(name string) {
				go func() { _, _ = client.PairWithURI(ctx, uri, name, "test", func(protocol.PairRequestResponse) {}) }()
				a.WaitUntil(5*time.Second, func() bool { return pending() == name })
				a.Settle()
			}

			request("first")
			a.Focus("id:" + button)
			request("second")
			a.Key("Enter")
			for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				a.Settle()
				if got := readGraph(a, store, pending); got != "second" {
					t.Fatalf("Enter answered the second device's request; pending is now %q", got)
				}
			}
		})
	}
}
