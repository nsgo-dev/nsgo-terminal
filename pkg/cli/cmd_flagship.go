package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/nsgo-dev/nsgo-terminal/pkg/agent"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/shellint"
)

// cmdExec runs a command synchronously inside an existing shell pane via weft.terminal.exec,
// printing captured output and returning the command's exact exit code.
func (s *runState) cmdExec(ctx context.Context, args []string) error {
	var timeoutSec int
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "timeout-sec", kind: flagInt, onInt: func(v int) { timeoutSec = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		fmt.Fprintln(s.stdout, "Usage: weft exec [-b BLOCK] [--timeout-sec N] [--json] -- <command...>")
		return nil
	}
	var parts []string
	if parsed.hasDashDash {
		parts = parsed.passthrough
	} else {
		parts = parsed.positionals
	}
	if len(parts) == 0 {
		return errUsage("exec requires a command (e.g. 'weft exec -- go test ./...')")
	}
	command := strings.Join(parts, " ")

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	target, err := s.resolveBlock(ctx, c, "")
	if err != nil {
		return err
	}
	params := map[string]any{
		"block_id": target.Block.BlockID,
		"command":  command,
	}
	if timeoutSec > 0 {
		params["timeout_sec"] = timeoutSec
	}
	raw, err := c.RawCall(ctx, "weft.terminal.exec", target.SessionID, params)
	if err != nil {
		return err
	}
	var res struct {
		Output   string `json:"output"`
		ExitCode int    `json:"exit_code"`
	}
	_ = json.Unmarshal(raw, &res)
	if s.global.JSON {
		if err := s.writeJSON(res); err != nil {
			return err
		}
	} else if res.Output != "" {
		fmt.Fprintln(s.stdout, res.Output)
	}
	if res.ExitCode != 0 {
		return &exitError{code: res.ExitCode, err: fmt.Errorf("command exited with status %d", res.ExitCode)}
	}
	return nil
}

// cmdPane provides concise aliases (`weft pane run|exec`) matching Otty/cmux ergonomics.
func (s *runState) cmdPane(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("pane", nil)
		return nil
	}
	switch sub {
	case "run", "exec":
		return s.cmdExec(ctx, rest)
	case "ls", "list":
		return s.cmdBlockList(ctx, rest)
	case "capture":
		return s.cmdCapture(ctx, rest)
	case "split":
		return s.cmdSplit(ctx, rest)
	case "close":
		return s.cmdBlockClose(ctx, rest)
	case "resize":
		return s.cmdResize(ctx, rest)
	default:
		return s.cmdBlock(ctx, append([]string{sub}, rest...))
	}
}

// cmdRecipe manages reusable workspace layout recipes (`list`, `save`, `open`, `delete`).
func (s *runState) cmdRecipe(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		fmt.Fprintln(s.stdout, "Usage: weft recipe <list|save|open|delete> [args...]")
		return nil
	}
	switch sub {
	case "list", "ls":
		if _, err := s.parseCommandFlags(rest, nil); err != nil {
			return err
		}
		recipes, err := config.LoadRecipes("")
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(recipes)
		}
		tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tSOURCE\tTABS\tDESCRIPTION")
		for _, r := range recipes {
			src := "user"
			if r.BuiltIn {
				src = "built-in"
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", r.Name, src, len(r.Windows), r.Description)
		}
		return tw.Flush()

	case "save":
		var desc string
		parsed, err := s.parseCommandFlags(rest, []flagDef{
			{name: "description", kind: flagString, onString: func(v string) { desc = v }},
			{name: "desc", kind: flagString, onString: func(v string) { desc = v }},
		})
		if err != nil {
			return err
		}
		if len(parsed.positionals) < 1 {
			return errUsage("recipe save requires a recipe name")
		}
		c, err := s.dial(ctx)
		if err != nil {
			return err
		}
		defer c.Close()
		sessID, err := s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
		raw, err := c.RawCall(ctx, "recipe.save", sessID, map[string]any{
			"name":        parsed.positionals[0],
			"description": desc,
		})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(json.RawMessage(raw))
		}
		fmt.Fprintf(s.stdout, "Saved recipe %q\n", parsed.positionals[0])
		return nil

	case "open", "apply":
		var dir string
		var newSess bool
		parsed, err := s.parseCommandFlags(rest, []flagDef{
			{name: "dir", kind: flagString, onString: func(v string) { dir = v }},
			{name: "cwd", kind: flagString, onString: func(v string) { dir = v }},
			{name: "new-session", kind: flagBool, onBool: func(v bool) { newSess = v }},
		})
		if err != nil {
			return err
		}
		if len(parsed.positionals) < 1 {
			return errUsage("recipe open requires a recipe name")
		}
		c, err := s.dial(ctx)
		if err != nil {
			return err
		}
		defer c.Close()
		sessID, _ := s.resolveSessionID(ctx, c, "")
		raw, err := c.RawCall(ctx, "recipe.open", sessID, map[string]any{
			"name":        parsed.positionals[0],
			"dir":         dir,
			"new_session": newSess,
		})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(json.RawMessage(raw))
		}
		fmt.Fprintf(s.stdout, "Opened recipe %q\n", parsed.positionals[0])
		return nil

	case "delete", "rm":
		parsed, err := s.parseCommandFlags(rest, nil)
		if err != nil {
			return err
		}
		if len(parsed.positionals) < 1 {
			return errUsage("recipe delete requires a recipe name")
		}
		if err := config.DeleteRecipe("", parsed.positionals[0]); err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(map[string]any{"deleted": parsed.positionals[0]})
		}
		fmt.Fprintf(s.stdout, "Deleted recipe %q\n", parsed.positionals[0])
		return nil

	default:
		return errUsage("unknown recipe subcommand %q (want: list, save, open, delete)", sub)
	}
}

// cmdImport imports terminal settings from Ghostty, Kitty, or Alacritty.
func (s *runState) cmdImport(args []string) error {
	var (
		filePath string
		apply    bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "path", kind: flagString, onString: func(v string) { filePath = v }},
		{name: "file", kind: flagString, onString: func(v string) { filePath = v }},
		{name: "apply", kind: flagBool, onBool: func(v bool) { apply = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		fmt.Fprintln(s.stdout, "Usage: weft import <ghostty|kitty|alacritty> [--path FILE] [--apply] [--json]")
		return nil
	}
	format := "ghostty"
	if len(parsed.positionals) > 0 {
		format = parsed.positionals[0]
	}
	imp, err := config.ImportExternalConfig(format, filePath)
	if err != nil {
		return err
	}
	luaSnippet := imp.RenderLuaSnippet()
	appliedPath := ""
	if apply {
		cfgPath := config.DefaultConfigPath()
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
			return err
		}
		existing, _ := os.ReadFile(cfgPath)
		content := string(existing)
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += "\n" + luaSnippet
		if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
			return err
		}
		appliedPath = cfgPath
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{
			"source":   imp.Source,
			"path":     imp.Path,
			"settings": imp.Settings,
			"lua":      luaSnippet,
			"applied":  appliedPath,
		})
	}
	if apply {
		fmt.Fprintf(s.stdout, "Imported %d settings from %s into %s\n", len(imp.Settings), imp.Path, appliedPath)
		return nil
	}
	fmt.Fprint(s.stdout, luaSnippet)
	return nil
}

// cmdConfigDoctor audits Weft config syntax, keybinding conflicts, server health, shell integration, and agent hooks.
func (s *runState) cmdConfigDoctor(ctx context.Context, args []string) error {
	if _, err := s.parseCommandFlags(args, nil); err != nil {
		return err
	}
	if s.global.Help {
		fmt.Fprintln(s.stdout, "Usage: weft config doctor [--json]")
		return nil
	}
	cfgPath := config.DefaultConfigPath()
	report := map[string]any{
		"config_path": cfgPath,
	}
	mgr := config.NewManager(cfgPath)
	snap, cfgErr := mgr.Reload()
	if cfgErr != nil {
		report["config_ok"] = false
		report["config_error"] = cfgErr.Error()
	} else {
		report["config_ok"] = true
		report["bindings"] = len(snap.Bindings)
		report["settings"] = len(snap.Settings)
	}
	if shDir, err := shellint.ScriptsDir(); err == nil {
		report["shell_integration_dir"] = shDir
	}
	c, dialErr := s.dialNoAutostart(ctx)
	if dialErr == nil {
		st, _ := c.ServerStatus(ctx)
		_ = c.Close()
		report["server_running"] = true
		report["server_status"] = st
	} else {
		report["server_running"] = false
	}
	var hooks []agent.HookStatus
	for _, info := range agent.All() {
		if !info.SupportsHooks {
			continue
		}
		hooks = append(hooks, agent.InspectHooks(info.Kind, agent.InstallOptions{}))
	}
	report["agent_hooks"] = hooks

	if s.global.JSON {
		return s.writeJSON(report)
	}
	fmt.Fprintf(s.stdout, "Config:            %s (ok=%v)\n", cfgPath, cfgErr == nil)
	if cfgErr != nil {
		fmt.Fprintf(s.stdout, "  error:           %v\n", cfgErr)
	}
	fmt.Fprintf(s.stdout, "Server running:    %v\n", dialErr == nil)
	if shDir, ok := report["shell_integration_dir"].(string); ok {
		fmt.Fprintf(s.stdout, "Shell integration: ready (%s)\n", shDir)
	}
	fmt.Fprintln(s.stdout, "Agent hooks:")
	for _, h := range hooks {
		state := "not installed"
		if h.Installed {
			state = "installed"
		}
		fmt.Fprintf(s.stdout, "  - %-12s %s (%s)\n", h.Agent, state, h.Path)
	}
	return nil
}

// cmdServerInstall installs/starts the Weft server on a remote host via SSH and registers it in hosts.
func (s *runState) cmdServerInstall(ctx context.Context, args []string) error {
	var (
		label  string
		binary string
		dryRun bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "label", kind: flagString, onString: func(v string) { label = v }},
		{name: "binary", kind: flagString, onString: func(v string) { binary = v }},
		{name: "dry-run", kind: flagBool, onBool: func(v bool) { dryRun = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		fmt.Fprintln(s.stdout, "Usage: weft server install <ssh://user@host> [--label NAME] [--binary PATH] [--dry-run]")
		return nil
	}
	if len(parsed.positionals) < 1 {
		return errUsage("server install requires an SSH target (e.g. 'weft server install ssh://user@host')")
	}
	rawTarget := strings.TrimSpace(parsed.positionals[0])
	sshHost := strings.TrimPrefix(rawTarget, "ssh://")
	if label == "" {
		label = sshHost
		if _, hostPart, ok := strings.Cut(sshHost, "@"); ok {
			label = hostPart
		}
	}
	if dryRun {
		plan := map[string]any{
			"target":  "ssh://" + sshHost,
			"label":   label,
			"steps":   []string{"ssh probe uname -sm", "upload weft binary to ~/.local/bin/weft", "run weft server start --daemon", "register host"},
			"dry_run": true,
		}
		if s.global.JSON {
			return s.writeJSON(plan)
		}
		fmt.Fprintf(s.stdout, "Dry run: would install Weft server on ssh://%s (label %q)\n", sshHost, label)
		return nil
	}

	probe := exec.CommandContext(ctx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", sshHost, "uname -s -m")
	out, err := probe.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ssh probe %s failed: %w (%s)", sshHost, err, strings.TrimSpace(string(out)))
	}
	remotePlatform := strings.TrimSpace(string(out))

	if binary == "" {
		if exe, err := os.Executable(); err == nil {
			binary = exe
		}
	}
	if binary != "" {
		mkCmd := exec.CommandContext(ctx, "ssh", sshHost, "mkdir -p ~/.local/bin")
		_ = mkCmd.Run()
		scpCmd := exec.CommandContext(ctx, "scp", "-q", binary, sshHost+":~/.local/bin/weft")
		if scpOut, scpErr := scpCmd.CombinedOutput(); scpErr != nil {
			return fmt.Errorf("upload weft binary to %s failed: %w (%s)", sshHost, scpErr, strings.TrimSpace(string(scpOut)))
		}
	}

	startCmd := exec.CommandContext(ctx, "ssh", sshHost, "chmod +x ~/.local/bin/weft && ~/.local/bin/weft server start --daemon")
	if startOut, startErr := startCmd.CombinedOutput(); startErr != nil {
		return fmt.Errorf("start remote weft server on %s failed: %w (%s)", sshHost, startErr, strings.TrimSpace(string(startOut)))
	}

	// Register host on local server if reachable.
	if c, dialErr := s.dialNoAutostart(ctx); dialErr == nil {
		_, _ = c.RawCall(ctx, client.MethodHostPut, "", protocol.HostConfig{
			HostID:  label,
			Name:    label,
			Kind:    "ssh",
			Address: "ssh://" + sshHost,
		})
		_ = c.Close()
	}

	res := map[string]any{
		"installed": true,
		"target":    "ssh://" + sshHost,
		"label":     label,
		"platform":  remotePlatform,
	}
	if s.global.JSON {
		return s.writeJSON(res)
	}
	fmt.Fprintf(s.stdout, "Installed and started Weft server on ssh://%s (%s)\n", sshHost, remotePlatform)
	return nil
}

// cmdBrowser opens a built-in WebView browser pane (`weft browser open <url> [--split right|down]`).
func (s *runState) cmdBrowser(ctx context.Context, args []string) error {
	var splitDir string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "split", kind: flagString, onString: func(v string) { splitDir = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("browser", nil)
		return nil
	}
	pos := parsed.positionals
	if len(pos) > 0 && (pos[0] == "open" || pos[0] == "open-split" || pos[0] == "goto") {
		if pos[0] == "open-split" && splitDir == "" {
			splitDir = "right"
		}
		pos = pos[1:]
	}
	url := "http://127.0.0.1:3000"
	if len(pos) > 0 {
		url = pos[0]
	}
	if splitDir == "" {
		splitDir = "right"
	}
	return s.spawnSpecialPane(ctx, "browser", "Browser", splitDir, "", map[string]any{"url": url})
}

// cmdDiff opens a built-in Git Diff viewer split pane (`weft diff [DIR] [--staged|--branch]`).
func (s *runState) cmdDiff(ctx context.Context, args []string) error {
	var (
		staged   bool
		branch   bool
		splitDir string
		dir      string
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "staged", kind: flagBool, onBool: func(v bool) { staged = v }},
		{name: "branch", kind: flagBool, onBool: func(v bool) { branch = v }},
		{name: "split", kind: flagString, onString: func(v string) { splitDir = v }},
		{name: "dir", kind: flagString, onString: func(v string) { dir = v }},
		{name: "cwd", kind: flagString, onString: func(v string) { dir = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("diff", nil)
		return nil
	}
	if dir == "" && len(parsed.positionals) > 0 {
		dir = parsed.positionals[0]
	}
	src := "unstaged"
	if staged {
		src = "staged"
	} else if branch {
		src = "branch"
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if splitDir == "" {
		splitDir = "right"
	}
	return s.spawnSpecialPane(ctx, "diff", "Diff ("+src+")", splitDir, dir, map[string]any{"source": src})
}

// cmdView opens a built-in read-only file or Markdown viewer split pane (`weft view <file>`, `weft markdown <file>`).
func (s *runState) cmdView(ctx context.Context, flavor string, args []string) error {
	var splitDir string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "split", kind: flagString, onString: func(v string) { splitDir = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		if flavor == "markdown" {
			s.printCommandHelp("markdown", nil)
		} else {
			s.printCommandHelp("view", nil)
		}
		return nil
	}
	pos := parsed.positionals
	if len(pos) > 0 && pos[0] == "open" {
		pos = pos[1:]
	}
	if len(pos) == 0 {
		return errUsage("%s requires a file path", flavor)
	}
	p, err := filepath.Abs(pos[0])
	if err != nil {
		p = pos[0]
	}
	if flavor == "file" && (strings.HasSuffix(strings.ToLower(p), ".md") || strings.HasSuffix(strings.ToLower(p), ".markdown")) {
		flavor = "markdown"
	}
	if splitDir == "" {
		splitDir = "right"
	}
	return s.spawnSpecialPane(ctx, flavor, filepath.Base(p), splitDir, filepath.Dir(p), map[string]any{"path": p})
}

func (s *runState) spawnSpecialPane(ctx context.Context, flavor, label, splitDir, dir string, blockArgs map[string]any) error {
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	sessID, err := s.resolveSessionID(ctx, c, "")
	if err != nil {
		return err
	}
	bv, err := c.NewSplit(ctx, sessID, client.NewSplitParams{
		Direction: splitDir,
		Label:     label,
		Flavor:    flavor,
		Dir:       dir,
		Args:      blockArgs,
	})
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(bv)
	}
	fmt.Fprintf(s.stdout, "Opened %s pane %s (%s)\n", flavor, bv.BlockID, label)
	return nil
}

func (s *runState) cmdAgentMessage(ctx context.Context, args []string) error {
	var (
		from    string
		replyTo string
		submit  bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "from", kind: flagString, onString: func(v string) { from = v }},
		{name: "reply-to", kind: flagString, onString: func(v string) { replyTo = v }},
		{name: "submit", kind: flagBool, onBool: func(v bool) { submit = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		fmt.Fprintln(s.stdout, "Usage: weft agent message [-b TARGET] [--from NAME] [--reply-to ID] [--submit] [TARGET] <message...>")
		return nil
	}
	var target, text string
	if s.global.Block != "" && len(parsed.positionals) >= 1 {
		target = s.global.Block
		text = strings.Join(parsed.positionals, " ")
	} else if len(parsed.positionals) >= 2 {
		target = parsed.positionals[0]
		text = strings.Join(parsed.positionals[1:], " ")
	} else {
		return errUsage("agent message requires <target-block> <message...> (or -b TARGET <message...>)")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	sessID, _ := s.resolveSessionID(ctx, c, "")
	raw, err := c.RawCall(ctx, "agent.message", sessID, map[string]any{
		"target_id": target,
		"from":      from,
		"reply_to":  replyTo,
		"text":      text,
		"submit":    submit,
	})
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(json.RawMessage(raw))
	}
	fmt.Fprintf(s.stdout, "Sent agent message to %s\n", target)
	return nil
}

func (s *runState) cmdAgentInbox(ctx context.Context, args []string) error {
	var (
		blockID    string
		unreadOnly bool
		markRead   bool
	)
	_, err := s.parseCommandFlags(args, []flagDef{
		{name: "block", kind: flagString, onString: func(v string) { blockID = v }},
		{name: "unread", kind: flagBool, onBool: func(v bool) { unreadOnly = v }},
		{name: "mark-read", kind: flagBool, onBool: func(v bool) { markRead = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		fmt.Fprintln(s.stdout, "Usage: weft agent inbox [-b BLOCK] [--unread] [--mark-read] [--json]")
		return nil
	}
	if blockID == "" {
		blockID = s.global.Block
	}
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	raw, err := c.RawCall(ctx, "agent.inbox", "", map[string]any{
		"block_id":    blockID,
		"unread_only": unreadOnly,
		"mark_read":   markRead,
	})
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(json.RawMessage(raw))
	}
	var res struct {
		Messages []protocol.AgentMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &res)
	if len(res.Messages) == 0 {
		fmt.Fprintln(s.stdout, "No agent messages in inbox.")
		return nil
	}
	tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tFROM\tTARGET\tREAD\tMESSAGE")
	for _, m := range res.Messages {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%s\n", m.ID, m.From, m.TargetID, m.Read, m.Text)
	}
	return tw.Flush()
}

// cmdPorts lists TCP listening ports owned by Weft terminal blocks on the connected host,
// or scoped to a single block when -b / positional target is provided.
func (s *runState) cmdPorts(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("ports", nil)
		return nil
	}
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	var ports []protocol.PortInfo
	targetArg := ""
	if len(parsed.positionals) > 0 {
		targetArg = parsed.positionals[0]
	}
	if targetArg != "" || s.global.Block != "" {
		resolved, err := s.resolveBlock(ctx, c, targetArg)
		if err != nil {
			return err
		}
		ports, err = c.TerminalPorts(ctx, resolved.SessionID, resolved.Block.BlockID)
		if err != nil {
			return err
		}
	} else {
		sessID := ""
		if s.global.Session != "" {
			sessID, err = s.resolveSessionID(ctx, c, s.global.Session)
			if err != nil {
				return err
			}
		}
		ports, err = c.ServerPorts(ctx, sessID)
		if err != nil {
			return err
		}
	}
	if s.global.JSON {
		if ports == nil {
			ports = []protocol.PortInfo{}
		}
		return s.writeJSON(ports)
	}
	if len(ports) == 0 {
		fmt.Fprintln(s.stdout, "No listening ports owned by Weft terminal panes.")
		return nil
	}
	tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "PORT\tPROTO\tADDRESS\tPID\tPROCESS\tBLOCK")
	for _, pt := range ports {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\t%s\n", pt.Port, pt.Protocol, pt.Address, pt.PID, pt.Process, pt.BlockID)
	}
	return tw.Flush()
}

// cmdProcess lists running processes in a terminal block's PTY process tree.
func (s *runState) cmdProcess(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("process", nil)
		return nil
	}
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	targetArg := ""
	if len(parsed.positionals) > 0 {
		targetArg = parsed.positionals[0]
	}
	resolved, err := s.resolveBlock(ctx, c, targetArg)
	if err != nil {
		return err
	}
	procs, err := c.TerminalProcess(ctx, resolved.SessionID, resolved.Block.BlockID)
	if err != nil {
		return err
	}
	if s.global.JSON {
		if procs == nil {
			procs = []protocol.ProcessInfo{}
		}
		return s.writeJSON(procs)
	}
	if len(procs) == 0 {
		fmt.Fprintln(s.stdout, "No running processes found in block.")
		return nil
	}
	tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "PID\tPPID\tSTATE\tNAME\tCWD")
	for _, p := range procs {
		fmt.Fprintf(tw, "%d\t%d\t%s\t%s\t%s\n", p.PID, p.PPID, p.State, p.Name, p.Cwd)
	}
	return tw.Flush()
}

// cmdQueue inspects or manages a terminal pane's FIFO prompt queue (`list`, `clear`, `add`).
func (s *runState) cmdQueue(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("queue", nil)
		return nil
	}
	var submitNow bool
	var source string
	parsed, err := s.parseCommandFlags(rest, []flagDef{
		{name: "now", kind: flagBool, onBool: func(v bool) { submitNow = v }},
		{name: "submit-now", kind: flagBool, onBool: func(v bool) { submitNow = v }},
		{name: "source", kind: flagString, onString: func(v string) { source = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("queue", nil)
		return nil
	}
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveBlock(ctx, c, "")
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		raw, err := c.RawCall(ctx, "weft.terminal.queue_list", resolved.SessionID, map[string]any{"block_id": resolved.Block.BlockID})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(json.RawMessage(raw))
		}
		var res struct {
			Prompts []protocol.QueuedPrompt `json:"prompts"`
		}
		_ = json.Unmarshal(raw, &res)
		if len(res.Prompts) == 0 {
			fmt.Fprintln(s.stdout, "Prompt queue is empty.")
			return nil
		}
		tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tSOURCE\tTEXT")
		for _, qp := range res.Prompts {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", qp.ID, qp.Source, qp.Text)
		}
		return tw.Flush()
	case "clear":
		raw, err := c.RawCall(ctx, "weft.terminal.queue_clear", resolved.SessionID, map[string]any{"block_id": resolved.Block.BlockID})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(json.RawMessage(raw))
		}
		fmt.Fprintln(s.stdout, "Cleared prompt queue.")
		return nil
	case "add", "push":
		text := strings.TrimSpace(strings.Join(parsed.positionals, " "))
		if text == "" {
			return errUsage("queue add requires prompt text")
		}
		if source == "" {
			source = "cli"
		}
		raw, err := c.RawCall(ctx, "weft.terminal.queue_prompt", resolved.SessionID, map[string]any{
			"block_id": resolved.Block.BlockID,
			"text":     text,
			"source":   source,
			"now":      submitNow,
		})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(json.RawMessage(raw))
		}
		var res struct {
			Status string `json:"status"`
			Queued int    `json:"queued"`
		}
		_ = json.Unmarshal(raw, &res)
		fmt.Fprintf(s.stdout, "Prompt %s (queued=%d)\n", res.Status, res.Queued)
		return nil
	default:
		return errUsage("unknown queue subcommand %q (want: list, clear, add)", sub)
	}
}
