//go:build ios || android

package launch

import (
	"os"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
)

// Options reads the environment. Phones without a server show the demo until they are paired with one.
func (a App) Options([]string) state.Options {
	addr := os.Getenv(a.Env("SERVER"))
	token := os.Getenv(a.Env("TOKEN"))
	return state.Options{
		ServerAddr:  addr,
		ServerToken: token,
		DemoMode:    addr == "",
	}
}

// RunServer reports false: no server runs here.
func (a App) RunServer([]string) (int, bool) { return 0, false }
