// Minimal is a complete terminal app: tabs, splits, themes, command palette and settings under a name of its own.
package main

import "github.com/nsgo-dev/nsgo-terminal/pkg/app"

var options = app.Options{Name: "Minimal", ID: "nsgo-terminal-minimal", Mode: app.Standalone}

func main() { app.Run(options) }
