//go:build !windows && !js && !ios && !android

package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/cli"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
)

// Start runs its own executable with "server run", so the test binary must act as the server then.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "server" {
		app := &cli.App{Stdout: os.Stdout, Stderr: os.Stderr, Env: os.Getenv, ServerHooks: Build{Version: "test"}.Hooks()}
		os.Exit(app.Run(context.Background(), os.Args[1:]))
	}
	os.Exit(m.Run())
}

func startDaemon(t *testing.T, opts cli.ServerRunOptions) (*client.Client, cli.ServerStartInfo) {
	t.Helper()
	// t.TempDir is too long for a socket path on macOS.
	dir, err := os.MkdirTemp("", "weftd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	opts.SocketPath = filepath.Join(dir, "s.sock")
	opts.ConfigPath = filepath.Join(dir, "init.lua")
	opts.WSAddr = "127.0.0.1:0"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	info, err := Start(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.Dial(ctx, "unix://"+opts.SocketPath, client.DialOptions{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.ServerStop(context.Background())
		_ = c.Close()
	})
	return c, info
}

func TestDaemonKeepsTokenPrivate(t *testing.T) {
	const token = "daemon-secret-42"
	c, info := startDaemon(t, cli.ServerRunOptions{Token: token, AllowedOrigins: []string{"https://weft.example.com"}})
	ctx := context.Background()

	args, err := exec.Command("ps", "-ww", "-o", "command=", "-p", strconv.Itoa(info.PID)).Output()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	if strings.Contains(string(args), token) || !strings.Contains(string(args), "--allow-origin https://weft.example.com") {
		t.Errorf("arguments of the server: %s", args)
	}

	st, err := c.ServerStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ws string
	for _, addr := range st.ListenAddrs {
		if strings.HasPrefix(addr, "ws://") {
			ws = addr
		}
	}
	remote, err := client.Dial(ctx, ws, client.DialOptions{Token: token, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("the server does not know its token: %v", err)
	}
	_ = remote.Close()

	out := filepath.Join(t.TempDir(), "env")
	if _, err := c.CreateSession(ctx, client.CreateSessionParams{Command: []string{"/bin/sh", "-c", "env > " + out + ".tmp && mv " + out + ".tmp " + out + "; sleep 1"}}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if env, err := os.ReadFile(out); err == nil {
			if strings.Contains(string(env), token) {
				t.Error("shells inherit the token")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the shell did not run")
		}
	}
}

func TestDaemonLogsThatOnlyPairedDevicesCanConnect(t *testing.T) {
	_, info := startDaemon(t, cli.ServerRunOptions{})
	log, err := os.ReadFile(info.LogsPath)
	if err != nil || !strings.Contains(string(log), "only paired devices") {
		t.Errorf("server log %q, %v", log, err)
	}
}
