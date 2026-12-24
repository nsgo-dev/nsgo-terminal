package main

import (
	"context"
	"os"

	"github.com/nsgo-dev/nsgo-terminal/internal/daemon"
	"github.com/nsgo-dev/nsgo-terminal/pkg/cli"
)

var (
	version = "dev"
	commit  = "unknown"
	builtAt = "unknown"
)

func newCLIApp() *cli.App {
	return &cli.App{
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Env:         os.Getenv,
		Version:     version,
		Commit:      commit,
		BuiltAt:     builtAt,
		ServerHooks: daemon.Build{Version: version, Commit: commit, BuiltAt: builtAt}.Hooks(),
	}
}

func main() {
	app := newCLIApp()
	os.Exit(app.Run(context.Background(), os.Args[1:]))
}
