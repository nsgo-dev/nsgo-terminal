package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo-terminal/internal/app"
)

func main() {
	opts := launchOptions()
	nsgo.Run(
		app.NewRoot(opts, nil),
		nsgo.WindowSize(1280, 800),
		nsgo.Appearance(core.AppearanceDark),
		nsgo.WindowMaterial(core.WindowMaterialSidebar),
	)
}
