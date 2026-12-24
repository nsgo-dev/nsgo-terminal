//go:build ios || android

package main

import (
	"os"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
)

func launchOptions() state.Options {
	addr := os.Getenv("WEFT_SERVER")
	token := os.Getenv("WEFT_TOKEN")
	return state.Options{
		ServerAddr:  addr,
		ServerToken: token,
		DemoMode:    addr == "",
	}
}
