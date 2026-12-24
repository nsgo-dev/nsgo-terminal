package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/cli"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
)

func TestCLIAgentStatusAndStatusRPCLiveServer(t *testing.T) {
	dir := t.TempDir()
	sockDir, err := os.MkdirTemp("", "weft-cli-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s.sock")
	srv, err := server.New(server.Options{
		SocketPath: sock,
		StateDir:   dir,
		ConfigPath: filepath.Join(dir, "init.lua"),
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Start(ctx); err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	t.Cleanup(func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	})

	// Wait for socket listener.
	var c *client.Client
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, err = client.Dial(ctx, "unix://"+sock, client.DialOptions{Timeout: 2 * time.Second})
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer c.Close()

	boot, err := c.Bootstrap(ctx, client.BootstrapParams{
		CreateIfMissing: true,
		Command:         []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	sessID := boot.Session.SessionID
	blkID := boot.Session.Windows[0].FocusedBlockID

	// Invoke `weft status working --agent claude --progress 75 "Refactoring"` using WEFT_SOCKET + WEFT_BLOCK.
	envMap := map[string]string{
		"WEFT_SOCKET":  sock,
		"WEFT_SESSION": sessID,
		"WEFT_BLOCK":   blkID,
	}
	var stdout, stderr bytes.Buffer
	app := &cli.App{
		Stdout: &stdout,
		Stderr: &stderr,
		Env:    func(k string) string { return envMap[k] },
	}

	code := app.Run(ctx, []string{"status", "--json", "--agent", "claude", "--progress", "75", "working", "Refactoring"})
	if code != cli.ExitOK {
		t.Fatalf("weft status failed code=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	var statusResp map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &statusResp); err != nil {
		t.Fatalf("unmarshal status resp: %v (%s)", err, stdout.String())
	}
	if statusResp["transport"] != "rpc" {
		t.Fatalf("expected rpc transport, got %+v", statusResp)
	}

	// Verify `weft agent status --json` sees the live Claude Code block on the server.
	stdout.Reset()
	stderr.Reset()
	code = app.Run(ctx, []string{"agent", "status", "--json", "--socket", sock})
	if code != cli.ExitOK {
		t.Fatalf("weft agent status failed code=%d stderr=%s", code, stderr.String())
	}
	var rows []struct {
		BlockID string `json:"block_id"`
		Agent   string `json:"agent"`
		State   string `json:"state"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &rows); err != nil {
		t.Fatalf("unmarshal agent status: %v (%s)", err, stdout.String())
	}
	if len(rows) != 1 || rows[0].BlockID != blkID || rows[0].Agent != "Claude Code" || rows[0].State != protocol.ProgramStateWorking || rows[0].Message != "Refactoring" {
		t.Fatalf("unexpected agent status rows: %+v", rows)
	}
}
