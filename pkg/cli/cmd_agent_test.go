package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/agent"
)

func TestCLIAgentListAndHooksInstall(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{Stdout: &stdout, Stderr: &stderr}

	// weft agent list --json
	if code := app.Run(context.Background(), []string{"agent", "list", "--json"}); code != ExitOK {
		t.Fatalf("agent list exit=%d stderr=%s", code, stderr.String())
	}
	var listed []agent.Info
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		t.Fatalf("unmarshal agent list: %v (%s)", err, stdout.String())
	}
	if len(listed) < 5 {
		t.Fatalf("expected at least 5 supported agents, got %d", len(listed))
	}

	// weft agent hooks print claude
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"agent", "hooks", "print", "claude"}); code != ExitOK {
		t.Fatalf("agent hooks print exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "weft status blocked --agent claude") {
		t.Fatalf("unexpected claude hook snippet:\n%s", stdout.String())
	}

	// weft agent hooks install claude --path <tmp>
	tmpCfg := filepath.Join(t.TempDir(), "settings.json")
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"agent", "hooks", "install", "claude", "--path", tmpCfg, "--json"}); code != ExitOK {
		t.Fatalf("agent hooks install exit=%d stderr=%s", code, stderr.String())
	}
	raw, err := os.ReadFile(tmpCfg)
	if err != nil {
		t.Fatalf("read installed hook file: %v", err)
	}
	if !strings.Contains(string(raw), "UserPromptSubmit") || !strings.Contains(string(raw), "weft status done --agent claude") {
		t.Fatalf("unexpected installed config:\n%s", string(raw))
	}
}

func TestCLIStatusEmitOSC(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{
		Stdout: &stdout,
		Stderr: &stderr,
		Env:    func(string) string { return "" },
	}
	if code := app.Run(context.Background(), []string{"status", "--osc", "--agent", "claude", "--progress", "60", "working", "Running", "tests"}); code != ExitOK {
		t.Fatalf("status --osc exit=%d stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.HasPrefix(out, "\x1b]7501;") || !strings.HasSuffix(out, "\x07") {
		t.Fatalf("expected OSC 7501 envelope, got %q", out)
	}
	if !strings.Contains(out, `"id":"claude"`) || !strings.Contains(out, `"label":"Claude Code"`) || !strings.Contains(out, `"message":"Running tests"`) {
		t.Fatalf("unexpected OSC 7501 payload: %q", out)
	}
}

func TestCLIAgentHooksStatusUninstallAndConfigInitGet(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{Stdout: &stdout, Stderr: &stderr}
	tmpDir := t.TempDir()
	claudeCfg := filepath.Join(tmpDir, "claude.json")

	// Install -> status -> uninstall
	if code := app.Run(context.Background(), []string{"agent", "hooks", "install", "claude", "--path", claudeCfg}); code != ExitOK {
		t.Fatalf("hooks install exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"agent", "hooks", "status", "claude", "--path", claudeCfg, "--json"}); code != ExitOK {
		t.Fatalf("hooks status exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"installed": true`) {
		t.Fatalf("expected installed=true in hooks status: %s", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"agent", "hooks", "uninstall", "claude", "--path", claudeCfg}); code != ExitOK {
		t.Fatalf("hooks uninstall exit=%d stderr=%s", code, stderr.String())
	}

	// weft config init + weft config get
	luaCfg := filepath.Join(tmpDir, "init.lua")
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"config", "init", luaCfg}); code != ExitOK {
		t.Fatalf("config init exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"config", "get", "--config", luaCfg, "cursor_style"}); code != ExitOK {
		t.Fatalf("config get exit=%d stderr=%s", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "bar" {
		t.Fatalf("expected cursor_style=bar, got %q", stdout.String())
	}
}
