package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/app"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/state"
	"github.com/nsgo-dev/weft-app/pkg/server"
)

// The app opens a local shell when it cannot connect, which the user must not take for the server's.
func TestAppShowsWhyServerRefusedIt(t *testing.T) {
	dir, err := os.MkdirTemp("", "weftref-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	srv, err := server.New(server.Options{SocketPath: filepath.Join(dir, "w.sock"), WSAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0", Token: "secret-token", StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	for _, idiom := range []core.Idiom{core.IdiomDesktop, core.IdiomPhone} {
		size := nsgotest.Size(1280, 800)
		if idiom == core.IdiomPhone {
			size = nsgotest.Size(390, 844)
		}
		for _, addr := range []string{"ws://" + srv.WSAddr(), "tcp://" + srv.TCPAddr()} {
			var store *state.Store
			ui := nsgotest.Start(t, app.NewRoot(state.Options{ServerAddr: addr, DemoMode: true}, func(s *state.Store) { store = s }), nsgotest.Idiom(idiom), size)
			ui.Find("id:weft-toast")
			if msg := store.ToastMessage.Get(); !strings.Contains(msg, addr) || !strings.Contains(msg, "authentication required") {
				t.Errorf("%s: message %q", addr, msg)
			}

			ui = nsgotest.Start(t, app.NewRoot(state.Options{ServerAddr: addr, ServerToken: "secret-token"}, func(s *state.Store) { store = s }), nsgotest.Idiom(idiom), size)
			ui.WaitUntil(5*time.Second, store.IsRemoteConnected)
			if msg := store.ToastMessage.Get(); msg != "" {
				t.Errorf("%s with a token: message %q", addr, msg)
			}
		}
	}
}
