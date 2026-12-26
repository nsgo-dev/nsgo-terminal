//go:build !js && !ios && !android

package launch

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/daemon"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/cli"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
)

// Options reads the command line, without the name of the program, and connects to the persistent server of the app, starting it when needed.
func (a App) Options(args []string) state.Options {
	flags := flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	socketFlag := flags.String("socket", "", "Server Unix socket path")
	serverFlag := flags.String("server", "", "Server address (unix://, tcp://, ws://, ssh://)")
	tokenFlag := flags.String("token", "", "Bearer token for a remote server")
	wsFlag := flags.String("ws", "", "WebSocket listen address of the server the app starts (e.g. 127.0.0.1:7502)")
	demoFlag := flags.Bool("demo", false, "Run with interactive in-process demo shell")
	standaloneFlag := flags.Bool("standalone", a.Standalone, "Run with direct local PTYs without connecting to a server")
	_ = flags.Parse(args)

	addr := *serverFlag
	if addr == "" {
		addr = *socketFlag
	}
	if addr == "" {
		addr = os.Getenv(a.Env("SERVER"))
	}
	if addr == "" {
		addr = os.Getenv(a.Env("SOCKET"))
	}
	token := *tokenFlag
	if token == "" {
		token = os.Getenv(a.Env("TOKEN"))
	}
	wsAddr := *wsFlag
	if wsAddr == "" {
		wsAddr = os.Getenv(a.Env("WS"))
	}

	// Default desktop behavior: connect to the running local server or start a persistent one,
	// so that every window, and the CLI, share live sessions.
	var ensureLocal func() bool
	if addr == "" && !*demoFlag && !*standaloneFlag {
		sockPath := a.socketPath()
		if sockPath != "" {
			ensureLocal = func() bool {
				return a.EnsureServer(sockPath, wsAddr, token)
			}
			if ensureLocal() {
				addr = "unix://" + sockPath
			}
		}
	}

	return state.Options{
		ServerAddr:        addr,
		ServerToken:       token,
		ConfigPath:        a.configPath(),
		DemoMode:          *demoFlag,
		EnsureLocalServer: ensureLocal,
	}
}

func (a App) socketPath() string {
	if a.ID == "weft" {
		return client.DefaultSocketPath()
	}
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, a.ID, "server.sock")
}

// configPath is empty for Weft, whose configuration is in the default place.
func (a App) configPath() string {
	if a.ID == "weft" {
		return ""
	}
	if path := os.Getenv(a.Env("CONFIG")); path != "" {
		return path
	}
	return config.AppConfigPath(a.ID)
}

// RunServer runs the persistent server when the app was started as one, and reports whether it did.
func (a App) RunServer(args []string) (code int, ran bool) {
	if a.ServerCommand != "" || len(args) == 0 || args[0] != "server" {
		return 0, false
	}
	app := &cli.App{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		// The CLI asks for Weft's variables. An app started in one of Weft's panes must not act on them.
		Env: func(name string) string {
			own, ok := strings.CutPrefix(name, "WEFT_")
			switch {
			case !ok:
				return os.Getenv(name)
			case own == "CONFIG":
				return a.configPath()
			case own == "SOCKET" && os.Getenv(a.Env(own)) == "":
				return a.socketPath()
			}
			return os.Getenv(a.Env(own))
		},
		Name:        a.ID,
		Version:     a.Version,
		ServerHooks: daemon.Build{Version: a.Version}.Hooks(),
	}
	return app.Run(context.Background(), args), true
}

func bundledGhosttyVT() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	dir := filepath.Dir(exe)
	for _, cand := range []string{
		filepath.Join(dir, "..", "Frameworks", "libghostty-vt.dylib"),
		filepath.Join(dir, "libghostty-vt.dylib"),
		filepath.Join(dir, "libghostty-vt.so"),
	} {
		if fi, err := os.Stat(cand); err == nil && fi.Mode().IsRegular() {
			return cand
		}
	}
	return ""
}

func findServerCommand(name string) string {
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, cand := range []string{
			filepath.Join(home, ".local", "bin", name),
			"/opt/homebrew/bin/" + name,
			"/usr/local/bin/" + name,
		} {
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				return cand
			}
		}
	}
	return ""
}

// EnsureServer makes sure that a server listens on sockPath: one that runs already, one in the background, or else one in this process.
func (a App) EnsureServer(sockPath, wsAddr, token string) bool {
	if a.reaches(sockPath, 600*time.Millisecond) {
		return true
	}
	err := a.startInBackground(sockPath, wsAddr, token)
	if err == nil {
		return true
	}
	log.Printf("%s: no server in the background, so terminals end with this app: %v", a.ID, err)

	stateDir := filepath.Dir(sockPath)
	start := func(ws string) bool {
		srv, err := server.New(server.Options{
			SocketPath:      sockPath,
			WSAddr:          ws,
			Token:           token,
			AllowedOrigins:  a.allowedOrigins(),
			ConfigPath:      a.configPath(),
			StateDir:        stateDir,
			RestoreSessions: true,
			Version:         a.Version,
		})
		if err != nil {
			return false
		}
		return srv.Start(context.Background()) == nil
	}

	if wsAddr != "" {
		return start(wsAddr)
	}
	if start(a.Listen) {
		return true
	}
	return a.Listen != "" && start("0.0.0.0:0")
}

func (a App) allowedOrigins() []string {
	return cli.SplitOrigins(os.Getenv(a.Env("ALLOW_ORIGIN")))
}

func (a App) reaches(sockPath string, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c, err := client.Dial(ctx, "unix://"+sockPath, client.DialOptions{Timeout: timeout})
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// startInBackground starts a server that goes on when the app is closed or updated.
func (a App) startInBackground(sockPath, wsAddr, token string) error {
	if wsAddr == "" {
		wsAddr = a.Listen
	}
	if a.ServerCommand == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		_, err := daemon.Start(ctx, cli.ServerRunOptions{SocketPath: sockPath, WSAddr: wsAddr, Token: token, AllowedOrigins: a.allowedOrigins(), ConfigPath: a.configPath()})
		if err != nil {
			return err
		}
		return a.reached(sockPath)
	}
	bin := findServerCommand(a.ServerCommand)
	if bin == "" {
		return fmt.Errorf("%s is not installed", a.ServerCommand)
	}
	args := []string{"--socket", sockPath, "server", "start"}
	if wsAddr != "" {
		args = append(args, "--ws", wsAddr)
	}
	if token != "" {
		args = append(args, "--token", token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	if libPath := bundledGhosttyVT(); libPath != "" {
		cmd.Env = append(os.Environ(), "NSGO_GHOSTTY_VT="+libPath)
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s server start: %w", bin, err)
	}
	return a.reached(sockPath)
}

func (a App) reached(sockPath string) error {
	if !a.reaches(sockPath, 800*time.Millisecond) {
		return fmt.Errorf("no answer on %s", sockPath)
	}
	return nil
}
