//go:build js

package main

import (
	"net/url"
	"syscall/js"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
)

func launchOptions() state.Options {
	var addr, token string
	if loc := js.Global().Get("location"); !loc.IsUndefined() && !loc.IsNull() {
		search := loc.Get("search").String()
		if q, err := url.ParseQuery(search[min(len(search), 1):]); err == nil {
			addr = q.Get("server")
			token = q.Get("token")
		}
	}
	return state.Options{
		ServerAddr:  addr,
		ServerToken: token,
	}
}
