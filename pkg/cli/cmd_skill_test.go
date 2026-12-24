package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func runSkillCLI(t *testing.T, env map[string]string, success bool, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	app := App{Stdout: &stdout, Stderr: &stderr, Env: func(k string) string { return env[k] }}
	code := app.Run(t.Context(), args)
	if (code == ExitOK) != success {
		t.Fatalf("weft %v exit %d: %s %s", args, code, stderr.String(), stdout.String())
	}
	return stdout.String()
}

func TestSkillSessionStart(t *testing.T) {
	env := map[string]string{"WEFT_TOKEN": "hidden-token", "WEFT_SERVER": "ssh://private-host"}
	for _, agent := range []string{"codex", "claude"} {
		delete(env, "WEFT_BLOCK")
		args := []string{"__internal", "session-start", "--agent", agent}
		if got := runSkillCLI(t, env, true, args...); got != "" {
			t.Fatalf("outside Weft: %q", got)
		}
		env["WEFT_BLOCK"] = "block:bad\ninjected"
		if got := runSkillCLI(t, env, true, args...); got != "" {
			t.Fatalf("unsafe block: %q", got)
		}
		env["WEFT_BLOCK"] = protocol.NewBlockID()
		env["WEFT_SESSION"] = protocol.NewSessionID()
		env["WEFT_WINDOW"] = protocol.NewWindowID()
		var output struct {
			HookSpecificOutput struct{ HookEventName, AdditionalContext string }
		}
		got := runSkillCLI(t, env, true, args...)
		if err := json.Unmarshal([]byte(got), &output); err != nil {
			t.Fatal(err)
		}
		context := output.HookSpecificOutput.AdditionalContext
		if output.HookSpecificOutput.HookEventName != "SessionStart" || strings.Contains(got, "hidden-token") || strings.Contains(got, "private-host") || strings.Contains(context, "session rename") {
			t.Fatal(got)
		}
		for _, part := range []string{env["WEFT_BLOCK"], "weft skill show", "weft split", "weft tab rename", "weft app maximize", "-s", "-b", "shared"} {
			if !strings.Contains(context, part) {
				t.Errorf("missing %s in %s", part, context)
			}
		}
		if !strings.Contains(runSkillCLI(t, env, true, append(args, "--feature-session-naming")...), "session rename") {
			t.Fatal("missing naming hint")
		}
	}
}

func TestSkillSetupLifecycle(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"HOME": home, "CODEX_HOME": filepath.Join(home, "custom-codex"), "CLAUDE_CONFIG_DIR": filepath.Join(home, "custom-claude")}
	codex := filepath.Join(env["CODEX_HOME"], "hooks.json")
	claude := filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json")
	original := `{"number":9223372036854775807,"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"other-agent"}]}],"Stop":[{"hooks":[{"type":"command","command":"other-stop"}]}]}}`
	for _, path := range []string{codex, claude} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	run := func(sub string, flags ...string) string {
		t.Helper()
		args := []string{"skill", sub, "--agent", "claude", "--agent", "codex", "--agent", "opencode", "--agent", "pi", "--json"}
		out := runSkillCLI(t, env, true, append(args, flags...)...)
		if !json.Valid([]byte(out)) || strings.Contains(out, "other-stop") {
			t.Fatal(out)
		}
		return out
	}
	shared := filepath.Join(home, ".agents", "skills", "weft", "SKILL.md")
	local := filepath.Join(env["CLAUDE_CONFIG_DIR"], "skills", "weft", "SKILL.md")
	if out := run("setup", "--dry-run"); strings.Count(out, shared) > 1 || read(codex) != original || read(claude) != original {
		t.Fatal(out)
	}
	if _, err := os.Stat(shared); !os.IsNotExist(err) {
		t.Fatal("dry run wrote skill")
	}
	run("setup", "--session-naming")
	if read(shared) != weftSkillStub || read(local) != weftSkillStub {
		t.Fatal("wrong skill")
	}
	before := read(codex)
	run("setup")
	if read(codex) != before || !strings.Contains(run("status"), "current") {
		t.Fatal("setup not idempotent")
	}
	for id, path := range map[string]string{"codex": codex, "claude": claude} {
		body := read(path)
		if strings.Count(body, "weft __internal session-start --agent "+id) != 1 || !strings.Contains(body, "--feature-session-naming") || !strings.Contains(body, "other-agent") || !strings.Contains(body, "9223372036854775807") {
			t.Fatal(body)
		}
		if st, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
			t.Fatalf("permissions: %v %v", st, err)
		}
	}
	run("setup", "--session-naming=false")
	run("remove", "--dry-run")
	if strings.Contains(read(codex), "--feature-session-naming") || !strings.Contains(read(codex), "session-start") {
		t.Fatal(read(codex))
	}
	run("remove")
	run("remove")
	for _, path := range []string{codex, claude} {
		body := read(path)
		if strings.Contains(body, "weft") || !strings.Contains(body, "other-agent") || !strings.Contains(body, "other-stop") {
			t.Fatal(body)
		}
	}
	for _, path := range []string{local, shared} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("left %s", path)
		}
	}
}

func TestSkillSetupProtectsExistingFiles(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"HOME": home, "CODEX_HOME": home}
	cfg := filepath.Join(home, "hooks.json")
	for _, bad := range []string{"{", "null", `{"hooks":"bad"}`, `{"hooks":{"SessionStart":{}}}`} {
		if err := os.WriteFile(cfg, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		runSkillCLI(t, env, false, "skill", "setup", "--agent", "codex")
		if b, _ := os.ReadFile(cfg); string(b) != bad {
			t.Fatal("clobbered settings")
		}
		if _, err := os.Stat(filepath.Join(home, ".agents")); !os.IsNotExist(err) {
			t.Fatal("partial installation")
		}
	}
	foreign := filepath.Join(home, "SKILL.md")
	if err := os.WriteFile(foreign, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	runSkillCLI(t, env, false, "skill", "setup", "--dir", home)
	runSkillCLI(t, env, true, "skill", "remove", "--dir", home)
	if b, _ := os.ReadFile(foreign); string(b) != "custom" {
		t.Fatal("clobbered custom skill")
	}
	runSkillCLI(t, env, true, "skill", "setup", "--force", "--dir", home)
}

func TestSkillDefaultDiscoveryAndProject(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"HOME": home}
	emptyPath := t.TempDir()
	t.Setenv("PATH", emptyPath)
	runSkillCLI(t, env, true, "skill", "setup")
	shared := filepath.Join(home, ".agents", "skills", "weft", "SKILL.md")
	if _, err := os.Stat(shared); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatal("created an undetected agent")
	}
	for _, dir := range []string{".codex", ".claude"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	runSkillCLI(t, env, true, "skill", "setup")
	for _, f := range []string{".codex/hooks.json", ".claude/settings.json"} {
		b, err := os.ReadFile(filepath.Join(home, f))
		if err != nil || !bytes.Contains(b, []byte("SessionStart")) {
			t.Fatalf("%s: %s %v", f, b, err)
		}
	}
	project := t.TempDir()
	t.Chdir(project)
	runSkillCLI(t, env, true, "skill", "setup", "--project")
	for _, f := range []string{".agents/skills/weft/SKILL.md", ".claude/skills/weft/SKILL.md", ".claude/settings.local.json"} {
		if _, err := os.Stat(filepath.Join(project, f)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(project, ".codex")); !os.IsNotExist(err) {
		t.Fatal("created project hook for Codex")
	}
	runSkillCLI(t, env, true, "skill", "remove", "--project")
	if _, err := os.Stat(shared); err != nil {
		t.Fatal("project removal touched user settings")
	}
}

func TestSkillRemovePreservesSiblingHandlers(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"HOME": home, "CODEX_HOME": home}
	cmd := sessionStartCommand("codex", false)
	other := "echo weft __internal session-start --agent codex"
	doc := map[string]any{"hooks": map[string]any{"SessionStart": []any{
		map[string]any{"matcher": "startup", "hooks": []any{
			map[string]string{"type": "command", "command": other},
			map[string]string{"type": "command", "command": cmd},
		}},
	}}}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "hooks.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	runSkillCLI(t, env, true, "skill", "remove", "--agent", "codex")
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(got, []byte(other)) || !bytes.Contains(got, []byte("startup")) || bytes.Count(got, []byte("session-start")) != 1 {
		t.Fatalf("unexpected removal: %s %v", got, err)
	}
}
