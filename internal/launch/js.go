//go:build js

package launch

import (
	"net/url"
	"syscall/js"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
)

// Options reads the query of the page: ?server=wss://…&token=…
func (a App) Options([]string) state.Options {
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

// RunServer reports false: no server runs here.
func (a App) RunServer([]string) (int, bool) { return 0, false }
