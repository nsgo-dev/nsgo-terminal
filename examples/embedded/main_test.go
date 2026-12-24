package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestSessionsBesideOtherUI(t *testing.T) {
	srv := newServer()
	screen := func(id string) string {
		srv.mu.Lock()
		sess := srv.sessions[id]
		srv.mu.Unlock()
		if sess == nil {
			return ""
		}
		sess.mu.Lock()
		defer sess.mu.Unlock()
		return sess.screen
	}
	a := nsgotest.Start(t, root(srv), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1100, 700), nsgotest.Locale("en-US"))
	const wait = 5 * time.Second
	status := func(want string) {
		t.Helper()
		a.WaitFor("text:Showing "+want, wait)
	}
	status("api")
	a.Press("id:open-worker")
	status("worker")
	a.Press("id:open-api")
	status("api")
	a.Press("id:new-session")
	status("shell-1")

	for _, key := range []string{"h", "i", "enter"} {
		a.Key(key)
	}
	a.WaitUntil(wait, func() bool { return strings.Contains(screen("shell-1"), "you said: hi") })
	if strings.Contains(screen("api"), "hi") {
		t.Fatal("another session got the keys")
	}
}
