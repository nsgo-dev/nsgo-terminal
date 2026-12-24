package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/app"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestMinimalIsAWholeTerminal(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	a := nsgotest.Start(t, app.Root(options), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1280, 800), nsgotest.Locale("en-US"))
	a.Find("id:sidebar")
	a.Find("id:terminal-active")
	a.Press("id:toolbar-palette")
	a.Type("id:palette-input", "Split Right")
	a.Key("enter")
	a.Settle()
	if n := len(a.Query("id:terminal-active")); n != 1 {
		t.Fatalf("%d active terminals", n)
	}
}
