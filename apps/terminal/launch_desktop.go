//go:build !js && !ios && !android

package main

import (
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/nsgo-dev/weft-app/apps/terminal/internal/state"
	"github.com/nsgo-dev/weft-app/pkg/cli"
	"github.com/nsgo-dev/weft-app/pkg/client"
	"github.com/nsgo-dev/weft-app/pkg/server"
)

func launchOptions() state.Options {
	socketFlag := flag.String("socket", "", "Weft Unix socket path")
	serverFlag := flag.String("server", "", "Weft server address (unix://, tcp://, ws://, ssh://)")
	tokenFlag := flag.String("token", "", "Bearer token for remote Weft server")
	wsFlag := flag.String("ws", "", "Optional WebSocket listen address for embedded Weft server (e.g. 127.0.0.1:7502)")
	demoFlag := flag.Bool("demo", false, "Run with interactive in-process demo shell")
	standaloneFlag := flag.Bool("standalone", false, "Run with direct local PTYs without connecting to a Weft server")
	flag.Parse()

	addr := *serverFlag
	if addr == "" {
		addr = *socketFlag
	}
	if addr == "" {
		addr = os.Getenv("WEFT_SERVER")
	}
	if addr == "" {
		addr = os.Getenv("WEFT_SOCKET")
	}
	token := *tokenFlag
	if token == "" {
		token = os.Getenv("WEFT_TOKEN")
	}
	wsAddr := *wsFlag
	if wsAddr == "" {
		wsAddr = os.Getenv("WEFT_WS")
	}

	// Default desktop behavior: connect to existing local Weft server or start a persistent one
	// on the local weft socket so GUI and `weft` CLI share live sessions.
	var ensureLocal func() bool
	if addr == "" && !*demoFlag && !*standaloneFlag {
		sockPath := client.DefaultSocketPath()
		if sockPath != "" {
			ensureLocal = func() bool {
				return ensureLocalServer(sockPath, wsAddr, token)
			}
			if ensureLocal() {
				addr = "unix://" + sockPath
			}
		}
	}

	return state.Options{
		ServerAddr:        addr,
		ServerToken:       token,
		DemoMode:          *demoFlag,
		EnsureLocalServer: ensureLocal,
	}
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

func findStandaloneWeftCLI() string {
	if p, err := exec.LookPath("weft"); err == nil && p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, cand := range []string{
			filepath.Join(home, ".local", "bin", "weft"),
			"/opt/homebrew/bin/weft",
			"/usr/local/bin/weft",
		} {
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				return cand
			}
		}
	}
	return ""
}

func ensureLocalServer(sockPath, wsAddr, token string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	if c, err := client.Dial(ctx, "unix://"+sockPath, client.DialOptions{Timeout: 500 * time.Millisecond}); err == nil {
		_ = c.Close()
		return true
	}

	// Prefer spawning an independent detached `weft` CLI daemon when installed so closing
	// or upgrading Weft.app never kills persistent sessions or sibling windows.
	if cliBin := findStandaloneWeftCLI(); cliBin != "" {
		ws := wsAddr
		if ws == "" {
			ws = "0.0.0.0:7502"
		}
		args := []string{"--socket", sockPath, "server", "start", "--ws", ws}
		if token != "" {
			args = append(args, "--token", token)
		}
		startCtx, startCancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(startCtx, cliBin, args...)
		if libPath := bundledGhosttyVT(); libPath != "" {
			cmd.Env = append(os.Environ(), "NSGO_GHOSTTY_VT="+libPath)
		}
		err := cmd.Run()
		startCancel()
		if err == nil {
			dialCtx, dialCancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
			c, derr := client.Dial(dialCtx, "unix://"+sockPath, client.DialOptions{Timeout: 600 * time.Millisecond})
			dialCancel()
			if derr == nil {
				_ = c.Close()
				return true
			}
		}
	}

	stateDir := filepath.Dir(sockPath)
	start := func(ws string) bool {
		srv, err := server.New(server.Options{
			SocketPath:      sockPath,
			WSAddr:          ws,
			Token:           token,
			AllowedOrigins:  cli.SplitOrigins(os.Getenv("WEFT_ALLOW_ORIGIN")),
			StateDir:        stateDir,
			RestoreSessions: true,
			Version:         "0.1.2",
		})
		if err != nil {
			return false
		}
		return srv.Start(context.Background()) == nil
	}

	if wsAddr != "" {
		return start(wsAddr)
	}
	if start("0.0.0.0:7502") {
		return true
	}
	return start("0.0.0.0:0")
}
