package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// SessionStart runs in every terminal. Do not dial or start a daemon, or include arbitrary environment values in model context.
func (s *runState) cmdSessionStart(args []string) error {
	var agent string
	var naming bool
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "agent", kind: flagString, onString: func(v string) { agent = v }},
		{name: "feature-session-naming", kind: flagBool, onBool: func(v bool) { naming = v }},
	})
	if err != nil {
		return err
	}
	if (agent != "codex" && agent != "claude") || len(parsed.positionals) != 0 || parsed.hasDashDash {
		return errUsage("session-start requires --agent codex or claude")
	}
	block := s.getenv("WEFT_BLOCK")
	if !validWeftID(block, protocol.PrefixBlock) {
		return nil
	}
	text := "Weft terminal context (inherited hints only): WEFT_BLOCK=" + block
	for _, item := range []struct{ key, prefix string }{{"WEFT_SESSION", protocol.PrefixSession}, {"WEFT_WINDOW", protocol.PrefixWindow}} {
		if id := s.getenv(item.key); validWeftID(id, item.prefix) {
			text += " " + item.key + "=" + id
		}
	}
	text += "\nA shared background process can inherit another pane's IDs. In that case neither the environment nor weft whoami identifies your pane. Check weft ls --json and weft session inspect SESSION --json, use explicit -s SESSION and -b BLOCK, and ask if the target is ambiguous."
	text += "\nUse weft to control terminals. A tab is a window and a pane is a block. Use weft split to split a pane, weft tab rename to name a tab, weft zoom for a pane, weft app maximize for the desktop window, and weft capture for output. Load the weft skill or run weft skill show for the installed guide."
	if naming {
		text += "\nOnce the task and owning session are clear, use weft session rename SESSION LABEL to give a generic session a short task name. Keep existing descriptive names."
	}
	return s.writeJSON(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": text}})
}

func validWeftID(id, prefix string) bool {
	raw, ok := strings.CutPrefix(id, prefix)
	return ok && len(raw) == 36 && uuid.Validate(raw) == nil
}

type skillOptions struct {
	agents                 []string
	dir                    string
	dryRun, force, project bool
	naming                 *bool
}

type skillItem struct {
	Agents        []string `json:"agents"`
	Kind          string   `json:"kind"`
	Path          string   `json:"path,omitempty"`
	Status        string   `json:"status"`
	Naming        bool     `json:"session_naming,omitempty"`
	before, after []byte
}

func (s *runState) cmdSkill(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	opts := skillOptions{dir: s.getenv("WEFT_SKILL_DIR")}
	parsed, err := s.parseCommandFlags(rest, []flagDef{
		{name: "dir", kind: flagString, onString: func(v string) { opts.dir = v }},
		{name: "agent", kind: flagStringSlice, onSlice: func(v string) { opts.agents = append(opts.agents, v) }},
		{name: "dry-run", kind: flagBool, onBool: func(v bool) { opts.dryRun = v }},
		{name: "force", kind: flagBool, onBool: func(v bool) { opts.force = v }},
		{name: "project", kind: flagBool, onBool: func(v bool) { opts.project = v }},
		{name: "session-naming", kind: flagBool, negatable: true, onBool: func(v bool) { opts.naming = &v }},
	})
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("skill", nil)
		return nil
	}
	if len(parsed.positionals) > 0 || parsed.hasDashDash {
		return errUsage("skill %s takes no positional arguments", sub)
	}
	switch sub {
	case "show":
		if s.global.JSON {
			return s.writeJSON(map[string]any{"guide": weftAgentSkillGuide})
		}
		fmt.Fprint(s.stdout, weftAgentSkillGuide)
		return nil
	case "rm":
		sub = "remove"
	case "setup", "status", "remove":
	default:
		return errUsage("unknown skill subcommand %q (expected status, show, setup, remove)", sub)
	}
	if sub != "setup" && (opts.force || opts.naming != nil) {
		return errUsage("--force and --session-naming apply only to skill setup")
	}
	items, err := s.skillTargets(ctx, opts, sub)
	if err != nil {
		return err
	}
	// Validate the entire selection before changing any file.
	for i := range items {
		item := &items[i]
		if item.Path == "" {
			continue
		}
		if err := item.plan(sub, opts); err != nil {
			return fmt.Errorf("%s: %w", item.Path, err)
		}
	}
	if sub != "status" && !opts.dryRun {
		for _, item := range items {
			if bytes.Equal(item.before, item.after) {
				continue
			}
			if err := item.apply(); err != nil {
				return fmt.Errorf("%s: %w", item.Path, err)
			}
		}
	}
	if s.global.JSON {
		report := map[string]any{"items": items, "dry_run": opts.dryRun}
		if len(items) == 1 && items[0].Kind == "skill" {
			item := items[0]
			report["path"], report["status"] = item.Path, item.Status
			if sub == "setup" {
				report["installed"] = !opts.dryRun || item.Status == "current"
			}
			if sub == "remove" {
				report["removed"] = !opts.dryRun && item.Status == "removed"
			}
		}
		return s.writeJSON(report)
	}
	if opts.dryRun {
		fmt.Fprintln(s.stdout, "Dry run. No files changed.")
	}
	for _, item := range items {
		fmt.Fprintf(s.stdout, "%-20s %-6s %-12s %s\n", strings.Join(item.Agents, ","), item.Kind, item.Status, item.Path)
		if item.Kind == "hook" && item.Agents[0] == "codex" && sub == "setup" && !opts.dryRun && item.Path != "" {
			fmt.Fprintln(s.stdout, "Review and trust the Weft SessionStart command in Codex /hooks.")
		}
	}
	return nil
}

func (s *runState) skillTargets(ctx context.Context, opts skillOptions, sub string) ([]skillItem, error) {
	if opts.dir != "" {
		if len(opts.agents) > 0 || opts.project || opts.naming != nil {
			return nil, errUsage("--dir or WEFT_SKILL_DIR selects only a skill directory and cannot be combined with agent, project or hook options")
		}
		return []skillItem{{Agents: []string{"custom"}, Kind: "skill", Path: filepath.Join(opts.dir, "SKILL.md")}}, nil
	}
	home := s.getenv("HOME")
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	}
	claude := firstNonEmpty(s.getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude"))
	codex := firstNonEmpty(s.getenv("CODEX_HOME"), filepath.Join(home, ".codex"))
	root := home
	claudeSettings := "settings.json"
	if opts.project {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return nil, err
		}
		if out, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output(); err == nil {
			root = strings.TrimSpace(string(out))
		}
		claudeSettings = "settings.local.json"
	}
	claudeRoot := claude
	codexHook := filepath.Join(codex, "hooks.json")
	if opts.project {
		claudeRoot = filepath.Join(root, ".claude")
		codexHook = ""
	}
	shared := filepath.Join(root, ".agents", "skills", "weft", "SKILL.md")
	targets := []struct{ id, config, skill, hook string }{
		{"claude", claude, filepath.Join(claudeRoot, "skills", "weft", "SKILL.md"), filepath.Join(claudeRoot, claudeSettings)},
		{"codex", codex, shared, codexHook},
		{"opencode", filepath.Join(firstNonEmpty(s.getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config")), "opencode"), shared, ""},
		{"pi", firstNonEmpty(s.getenv("PI_CODING_AGENT_DIR"), filepath.Join(home, ".pi", "agent")), shared, ""},
	}
	for _, a := range opts.agents {
		switch a {
		case "claude", "codex", "opencode", "pi":
		default:
			return nil, errUsage("unknown agent %q (expected claude, codex, opencode or pi)", a)
		}
	}
	var items []skillItem
	for _, target := range targets {
		if len(opts.agents) > 0 {
			if !slices.Contains(opts.agents, target.id) {
				continue
			}
		} else if sub == "setup" {
			_, lookErr := exec.LookPath(target.id)
			st, statErr := os.Stat(target.config)
			if lookErr != nil && (statErr != nil || !st.IsDir()) {
				continue
			}
		}
		idx := slices.IndexFunc(items, func(i skillItem) bool { return i.Path == target.skill })
		if idx < 0 {
			items = append(items, skillItem{Agents: []string{target.id}, Kind: "skill", Path: target.skill})
		} else {
			items[idx].Agents = append(items[idx].Agents, target.id)
		}
		hook := skillItem{Agents: []string{target.id}, Kind: "hook", Path: target.hook}
		if hook.Path == "" {
			hook.Status = "unsupported"
			if target.id == "codex" {
				hook.Status = "user-only"
			}
		}
		items = append(items, hook)
	}
	if len(items) == 0 {
		items = append(items, skillItem{Agents: []string{"shared"}, Kind: "skill", Path: shared})
	}
	return items, nil
}

func (i *skillItem) plan(sub string, opts skillOptions) error {
	data, err := os.ReadFile(i.Path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	i.before, i.after = data, data
	if i.Kind == "hook" {
		return i.planHook(sub, opts.naming)
	}
	switch {
	case os.IsNotExist(err):
		i.Status = "missing"
	case string(data) == weftSkillStub:
		i.Status = "current"
	case bytes.Contains(data, []byte("<!-- Installed by \"weft skill setup\". Remove it with \"weft skill remove\". -->")):
		i.Status = "outdated"
	default:
		i.Status = "conflict"
		if sub != "setup" {
			return nil
		}
		if !opts.force {
			return fmt.Errorf("existing skill is not managed by Weft, use --force to replace it")
		}
	}
	if sub == "setup" && i.Status != "current" {
		i.Status = "updated"
		if os.IsNotExist(err) {
			i.Status = "created"
		}
		i.after = []byte(weftSkillStub)
	} else if sub == "remove" && i.Status != "missing" {
		i.Status = "removed"
		i.after = nil
	}
	return nil
}

func sessionStartCommand(agent string, naming bool) string {
	cmd := "weft __internal session-start --agent " + agent
	if naming {
		cmd += " --feature-session-naming"
	}
	if runtime.GOOS == "windows" {
		return cmd
	}
	return "/bin/sh -c '" + cmd + " 2>/dev/null || true'"
}

// Only touch exact Weft commands. Other groups, sibling handlers and numeric settings must survive a round trip.
func (i *skillItem) planHook(sub string, naming *bool) error {
	doc := map[string]any{}
	if len(bytes.TrimSpace(i.before)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(i.before))
		dec.UseNumber()
		if !json.Valid(i.before) || dec.Decode(&doc) != nil || doc == nil {
			return fmt.Errorf("expected a JSON settings object")
		}
	}
	hooks := map[string]any{}
	if raw, exists := doc["hooks"]; exists {
		var ok bool
		hooks, ok = raw.(map[string]any)
		if !ok {
			return fmt.Errorf("expected hooks to be an object")
		}
	}
	var groups []any
	if raw, exists := hooks["SessionStart"]; exists {
		var ok bool
		groups, ok = raw.([]any)
		if !ok {
			return fmt.Errorf("expected hooks.SessionStart to be an array")
		}
	}
	agent := i.Agents[0]
	plain, named := sessionStartCommand(agent, false), sessionStartCommand(agent, true)
	i.Status = "missing"
	kept := make([]any, 0, len(groups))
	for _, group := range groups {
		entry, _ := group.(map[string]any)
		handlers, ok := entry["hooks"].([]any)
		if !ok {
			return fmt.Errorf("expected a SessionStart group with a hooks array")
		}
		remaining := make([]any, 0, len(handlers))
		for _, handler := range handlers {
			h, _ := handler.(map[string]any)
			cmd, _ := h["command"].(string)
			if h["type"] != "command" || (cmd != plain && cmd != named) {
				remaining = append(remaining, handler)
				continue
			}
			if sub == "remove" {
				i.Status = "removed"
				continue
			}
			if i.Status != "missing" && sub == "setup" {
				i.Status = "updated"
				continue
			}
			i.Status = "current"
			i.Naming = cmd == named
			if naming != nil && *naming != i.Naming {
				i.Naming = *naming
				h["command"] = sessionStartCommand(agent, i.Naming)
				i.Status = "updated"
			}
			remaining = append(remaining, handler)
		}
		if len(remaining) > 0 || len(handlers) == 0 {
			entry["hooks"] = remaining
			kept = append(kept, entry)
		}
	}
	if sub == "setup" && i.Status == "missing" {
		i.Status = "created"
		i.Naming = naming != nil && *naming
		handler := map[string]any{"type": "command", "command": sessionStartCommand(agent, i.Naming), "timeout": 5}
		kept = append(kept, map[string]any{"hooks": []any{handler}})
	}
	if i.Status == "missing" || i.Status == "current" {
		return nil
	}
	if len(kept) == 0 {
		delete(hooks, "SessionStart")
	} else {
		hooks["SessionStart"] = kept
	}
	if len(hooks) == 0 {
		delete(doc, "hooks")
	} else {
		doc["hooks"] = hooks
	}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	i.after = append(encoded, '\n')
	return nil
}

func (i skillItem) apply() error {
	path := i.Path
	mode := os.FileMode(0600)
	if i.Kind == "skill" {
		mode = 0644
	}
	if i.before != nil {
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, i.before) {
			return fmt.Errorf("file changed during setup, retry")
		}
		if i.after == nil {
			if err := os.Remove(path); err != nil {
				return err
			}
			_ = os.Remove(filepath.Dir(path))
			return nil
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		mode = st.Mode().Perm()
	} else if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return fmt.Errorf("refusing to replace unexpected file")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".weft-skill-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(i.after)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
