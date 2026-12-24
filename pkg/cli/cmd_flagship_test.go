package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
)

func TestCLIRecipeImportDoctorAndServerInstallDryRun(t *testing.T) {
	dir := t.TempDir()
	ghosttyCfg := filepath.Join(dir, "ghostty")
	if err := os.WriteFile(ghosttyCfg, []byte("font-family = JetBrains Mono\nfont-size = 15\ntheme = TokyoNight\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("WEFT_SOCKET", filepath.Join(dir, "nonexistent.sock"))

	run := func(args ...string) (string, int) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		code := app.Run(context.Background(), args)
		return out.String() + errBuf.String(), code
	}

	// import ghostty
	out, code := run("import", "ghostty", "--path", ghosttyCfg)
	if code != 0 || !strings.Contains(out, `weft.setting("font_family", "JetBrains Mono")`) {
		t.Fatalf("import ghostty failed (code=%d): %s", code, out)
	}

	// recipe list includes built-in starter recipes
	out, code = run("recipe", "list")
	if code != 0 || !strings.Contains(out, "agent-dev") || !strings.Contains(out, "web-preview") {
		t.Fatalf("recipe list failed (code=%d): %s", code, out)
	}

	// config doctor runs cleanly even when server is stopped
	out, code = run("config", "doctor")
	if code != 0 || !strings.Contains(out, "Shell integration:") || !strings.Contains(out, "Agent hooks:") {
		t.Fatalf("config doctor failed (code=%d): %s", code, out)
	}

	// server install --dry-run
	out, code = run("server", "install", "--dry-run", "ssh://dev@buildbox")
	if code != 0 || !strings.Contains(out, "ssh://dev@buildbox") {
		t.Fatalf("server install --dry-run failed (code=%d): %s", code, out)
	}
}

func TestCLIHelpNeverExecutesSideEffects(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WEFT_SOCKET", filepath.Join(dir, "missing.sock"))

	cmds := [][]string{
		{"--no-autostart", "browser", "--help"},
		{"--no-autostart", "diff", "--help"},
		{"--no-autostart", "view", "--help"},
		{"--no-autostart", "markdown", "--help"},
		{"--no-autostart", "pane", "--help"},
		{"--no-autostart", "ports", "--help"},
		{"--no-autostart", "process", "--help"},
		{"--no-autostart", "queue", "--help"},
		{"--no-autostart", "close", "--help"},
		{"--no-autostart", "config", "doctor", "--help"},
		{"--no-autostart", "server", "install", "--help"},
		{"--no-autostart", "agent", "message", "--help"},
		{"--no-autostart", "agent", "inbox", "--help"},
	}
	for _, argv := range cmds {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		code := app.Run(context.Background(), argv)
		if code != 0 {
			t.Fatalf("expected %v to exit 0 with help text, got code=%d out=%q err=%q", argv, code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("expected %v to print Usage:, got %q", argv, out.String())
		}
	}
}

func TestCLIPortsProcessQueueCloseAndAgentMessage(t *testing.T) {
	sockDir, err := os.MkdirTemp("", "weft-cli-f-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s.sock")
	stateDir := t.TempDir()

	srv, err := server.New(server.Options{
		SocketPath: sock,
		StateDir:   stateDir,
		ConfigPath: filepath.Join(stateDir, "init.lua"),
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("srv.Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	run := func(args ...string) (string, int) {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf}
		full := append([]string{"--socket", sock, "--no-autostart"}, args...)
		code := app.Run(ctx, full)
		return out.String() + errBuf.String(), code
	}

	// Create session + block running sleep so it stays alive.
	out, code := run("new", "--json", "Work", "--", "/bin/sh", "-c", "sleep 30")
	if code != 0 {
		t.Fatalf("weft new failed (code=%d): %s", code, out)
	}
	var sv protocol.SessionView
	if err := json.Unmarshal([]byte(out), &sv); err != nil || len(sv.Windows) == 0 {
		t.Fatalf("decode session view: %v (%s)", err, out)
	}
	blkID := sv.Windows[0].FocusedBlockID

	// 1. weft ports --json returns valid empty array (never leaks host ports).
	out, code = run("ports", "--json")
	if code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatalf("expected idle weft ports --json == [], got code=%d out=%q", code, out)
	}

	// 2. weft process -b <blk> --json returns running process metadata.
	out, code = run("-b", blkID, "process", "--json")
	if code != 0 || !strings.Contains(out, `"pid"`) {
		t.Fatalf("weft process failed (code=%d): %s", code, out)
	}

	// 3. Mark block working, then test weft queue add / list / clear.
	_, code = run("-b", blkID, "status", "working", "Building")
	if code != 0 {
		t.Fatalf("weft status working failed")
	}
	out, code = run("-b", blkID, "queue", "add", "run", "tests", "next")
	if code != 0 || !strings.Contains(out, "queued") {
		t.Fatalf("weft queue add failed (code=%d): %s", code, out)
	}
	out, code = run("-b", blkID, "queue", "list", "--json")
	if code != 0 || !strings.Contains(out, "run tests next") {
		t.Fatalf("weft queue list failed (code=%d): %s", code, out)
	}
	out, code = run("-b", blkID, "queue", "clear")
	if code != 0 || !strings.Contains(out, "Cleared") {
		t.Fatalf("weft queue clear failed (code=%d): %s", code, out)
	}

	// 4. weft agent message -b <blk> works with -b flag as documented in skill guide.
	out, code = run("-b", blkID, "agent", "message", "--from", "reviewer", "looks good")
	if code != 0 || !strings.Contains(out, blkID) {
		t.Fatalf("weft agent message -b failed (code=%d): %s", code, out)
	}
	out, code = run("-b", blkID, "agent", "inbox", "--json")
	if code != 0 || !strings.Contains(out, "looks good") {
		t.Fatalf("weft agent inbox failed (code=%d): %s", code, out)
	}

	// 5. weft close <blk> closes the block cleanly.
	out, code = run("close", blkID)
	if code != 0 {
		t.Fatalf("weft close failed (code=%d): %s", code, out)
	}
}
