//go:build !js && !ios && !android

// Package daemon runs the persistent server of an app in the background.
package daemon

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/cli"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
)

// Build identifies the program a server belongs to.
type Build struct{ Version, Commit, BuiltAt string }

// Hooks let pkg/cli run the server in this process and start it as a background process of the same executable.
func (b Build) Hooks() cli.ServerHooks {
	return cli.ServerHooks{
		RunForeground: b.runForeground,
		StartDaemon:   Start,
		RunStdio:      runStdio,
		LogsPath:      logsPath,
	}
}

func logsPath(socket string) string {
	if socket != "" {
		return filepath.Join(filepath.Dir(socket), "server.log")
	}
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "weft", "server.log")
	}
	return filepath.Join(os.TempDir(), "weft", "server.log")
}

// tokenEnv hands the token to the background process. Every user of the computer can read the arguments of a process, but not its environment.
const tokenEnv = "NSGO_TERMINAL_SERVER_TOKEN"

func (b Build) runForeground(ctx context.Context, opts cli.ServerRunOptions) error {
	if token := os.Getenv(tokenEnv); token != "" {
		// Shells in the panes must not inherit it.
		_ = os.Unsetenv(tokenEnv)
		if opts.Token == "" {
			opts.Token = token
		}
	}
	if notice := opts.Notice(); notice != "" {
		fmt.Fprintln(os.Stderr, notice)
	}
	srv, err := server.New(server.Options{
		SocketPath:     opts.SocketPath,
		TCPAddr:        opts.TCPAddr,
		WSAddr:         opts.WSAddr,
		Token:          opts.Token,
		AllowedOrigins: opts.AllowedOrigins,
		ConfigPath:     opts.ConfigPath,
		Version:        b.Version,
		Commit:         b.Commit,
		BuiltAt:        b.BuiltAt,
	})
	if err != nil {
		return err
	}

	sigCtx, stop := signal.NotifyContext(ctx, shutdownSignals()...)
	defer stop()

	return srv.Serve(sigCtx)
}

// Start runs "server run" of this executable detached from it and waits until the server listens.
func Start(ctx context.Context, opts cli.ServerRunOptions) (cli.ServerStartInfo, error) {
	sock := opts.SocketPath
	lp := logsPath(sock)

	// If server is already listening on the socket, treat as already started.
	if sock != "" {
		if conn, err := net.DialTimeout("unix", sock, 150*time.Millisecond); err == nil {
			_ = conn.Close()
			return cli.ServerStartInfo{
				SocketPath: sock,
				LogsPath:   lp,
				Started:    false,
			}, nil
		}
	}

	exe, err := os.Executable()
	if err != nil {
		return cli.ServerStartInfo{}, fmt.Errorf("locate weft executable: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(lp), 0o700); err != nil {
		return cli.ServerStartInfo{}, fmt.Errorf("create log dir: %w", err)
	}
	logFile, err := os.OpenFile(lp, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return cli.ServerStartInfo{}, fmt.Errorf("open server log %q: %w", lp, err)
	}
	defer logFile.Close()

	args := []string{"server", "run"}
	if sock != "" {
		args = append(args, "--socket", sock)
	}
	if opts.TCPAddr != "" {
		args = append(args, "--tcp", opts.TCPAddr)
	}
	if opts.WSAddr != "" {
		args = append(args, "--ws", opts.WSAddr)
	}
	for _, origin := range opts.AllowedOrigins {
		args = append(args, "--allow-origin", origin)
	}
	if opts.ConfigPath != "" {
		args = append(args, "--config", opts.ConfigPath)
	}
	if opts.Verbose {
		args = append(args, "--verbose")
	}

	cmd := exec.Command(exe, args...)
	if opts.Token != "" {
		cmd.Env = append(os.Environ(), tokenEnv+"="+opts.Token)
	}
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	setDetachedProcAttr(cmd)

	if err := cmd.Start(); err != nil {
		return cli.ServerStartInfo{}, fmt.Errorf("start weft daemon: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()

	if sock != "" {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if ctx.Err() != nil {
				return cli.ServerStartInfo{}, ctx.Err()
			}
			conn, dialErr := net.DialTimeout("unix", sock, 100*time.Millisecond)
			if dialErr == nil {
				_ = conn.Close()
				return cli.ServerStartInfo{
					PID:        pid,
					SocketPath: sock,
					LogsPath:   lp,
					Started:    true,
				}, nil
			}
			time.Sleep(50 * time.Millisecond)
		}
		return cli.ServerStartInfo{}, fmt.Errorf("timed out waiting for weft daemon socket %q (check %s)", sock, lp)
	}

	return cli.ServerStartInfo{
		PID:        pid,
		SocketPath: sock,
		LogsPath:   lp,
		Started:    true,
	}, nil
}

func runStdio(ctx context.Context, socket string) error {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		if _, startErr := Start(ctx, cli.ServerRunOptions{SocketPath: socket}); startErr != nil {
			return fmt.Errorf("connect to weft daemon (%s): %v (autostart failed: %w)", socket, err, startErr)
		}
		conn, err = dialer.DialContext(ctx, "unix", socket)
		if err != nil {
			return fmt.Errorf("connect to weft daemon (%s) after autostart: %w", socket, err)
		}
	}
	defer conn.Close()

	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(conn, os.Stdin)
		if uc, ok := conn.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(os.Stdout, conn)
	}()
	wg.Wait()
	return nil
}
