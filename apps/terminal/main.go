package main

import "github.com/nsgo-dev/nsgo-terminal/pkg/app"

const version = "0.1.1"

func main() {
	app.Run(app.Options{
		Name:          "Weft",
		ID:            "weft",
		Version:       version,
		ServerCommand: "weft",
		Listen:        "0.0.0.0:7502",
	})
}
