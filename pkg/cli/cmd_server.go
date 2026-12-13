package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/weft-app/pkg/client"
	"github.com/nsgo-dev/weft-app/pkg/config"
	"github.com/nsgo-dev/weft-app/pkg/protocol"
)

func (s *runState) defaultConfigPath() string {
	if env := s.getenv("WEFT_CONFIG"); env != "" {
		return env
	}
	if runtime.GOOS == "windows" {
		if appData := s.getenv("AppData"); appData != "" {
			return filepath.Join(appData, "weft", "init.lua")
		}
		return config.DefaultConfigPath()
	}
	if xdg := s.getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "weft", "init.lua")
	}
	return config.DefaultConfigPath()
}

func (s *runState) defaultLogsPath(socketPath string) string {
	if s.app.ServerHooks.LogsPath != nil {
		if p := s.app.ServerHooks.LogsPath(socketPath); p != "" {
			return p
		}
	}
	if socketPath != "" {
		return filepath.Join(filepath.Dir(socketPath), "server.log")
	}
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "weft", "server.log")
	}
	return filepath.Join(os.TempDir(), "weft", "server.log")
}

// --- weft server ---

func (s *runState) cmdServer(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("server", nil)
		return nil
	}

	switch sub {
	case "run":
		return s.cmdServerRun(ctx, rest)
	case "start":
		return s.cmdServerStart(ctx, rest)
	case "status":
		return s.cmdServerStatus(ctx, rest)
	case "logs":
		return s.cmdServerLogs(ctx, rest)
	case "stop":
		return s.cmdServerStop(ctx, rest)
	case "stdio":
		return s.cmdServerStdio(ctx, rest)
	case "pair":
		return s.cmdPair(ctx, rest)
	case "install":
		return s.cmdServerInstall(ctx, rest)
	default:
		return errUsage("unknown server subcommand %q (expected run, start, status, logs, stop, stdio, pair, install)", sub)
	}
}

func (s *runState) parseServerRunOpts(args []string) (ServerRunOptions, error) {
	opts := ServerRunOptions{
		SocketPath: s.defaultSocketPath(),
		Token:      s.token(),
		ConfigPath: s.defaultConfigPath(),
		Verbose:    s.global.Verbose,
	}
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "tcp", kind: flagString, onString: func(v string) { opts.TCPAddr = v }},
		{name: "ws", kind: flagString, onString: func(v string) { opts.WSAddr = v }},
		{name: "config", kind: flagString, onString: func(v string) { opts.ConfigPath = v }},
	})
	if err != nil {
		return opts, err
	}
	if s.global.Socket != "" {
		opts.SocketPath = s.global.Socket
	}
	if s.global.Token != "" {
		opts.Token = s.global.Token
	}
	opts.Verbose = s.global.Verbose
	if !s.global.Help && len(parsed.positionals) > 0 {
		return opts, errUsage("unexpected positional argument %q", parsed.positionals[0])
	}
	return opts, nil
}

func (s *runState) cmdServerRun(ctx context.Context, args []string) error {
	opts, err := s.parseServerRunOpts(args)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("server", nil)
		return nil
	}
	if s.app.ServerHooks.RunForeground == nil {
		return errors.New("server foreground hook is not configured in this build")
	}
	return s.app.ServerHooks.RunForeground(ctx, opts)
}

func (s *runState) cmdServerStart(ctx context.Context, args []string) error {
	opts, err := s.parseServerRunOpts(args)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("server", nil)
		return nil
	}
	if s.app.ServerHooks.StartDaemon == nil {
		return errors.New("server daemon start hook is not configured in this build")
	}
	info, err := s.app.ServerHooks.StartDaemon(ctx, opts)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(info)
	}
	if info.PID > 0 {
		fmt.Fprintf(s.stdout, "weft server started (pid %d, socket %s)\n", info.PID, info.SocketPath)
	} else {
		fmt.Fprintf(s.stdout, "weft server started (%s)\n", info.SocketPath)
	}
	return nil
}

func (s *runState) cmdServerStatus(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("server", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("server status takes no positional arguments")
	}

	addr, sockPath, _, err := s.resolveDialTarget()
	if err != nil {
		return err
	}

	c, err := s.dialNoAutostart(ctx)
	if err != nil {
		if s.global.JSON {
			_ = s.writeJSON(protocol.ServerStatus{
				Running:    false,
				SocketPath: sockPath,
			})
		} else {
			fmt.Fprintf(s.stdout, "Status:  stopped\nAddress: %s\n", addr)
		}
		return &exitError{code: ExitError}
	}
	defer c.Close()

	st, err := c.ServerStatus(ctx)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(st)
	}
	state := "stopped"
	if st.Running {
		state = "running"
	}
	fmt.Fprintf(s.stdout, "Status:   %s\n", state)
	if st.PID > 0 {
		fmt.Fprintf(s.stdout, "PID:      %d\n", st.PID)
	}
	if st.SocketPath != "" {
		fmt.Fprintf(s.stdout, "Socket:   %s\n", st.SocketPath)
	} else {
		fmt.Fprintf(s.stdout, "Address:  %s\n", addr)
	}
	if len(st.ListenAddrs) > 0 {
		fmt.Fprintf(s.stdout, "Listen:   %s\n", strings.Join(st.ListenAddrs, ", "))
	}
	if st.UptimeSeconds > 0 {
		fmt.Fprintf(s.stdout, "Uptime:   %s\n", (time.Duration(st.UptimeSeconds) * time.Second).String())
	}
	fmt.Fprintf(s.stdout, "Sessions: %d\n", st.SessionCount)
	fmt.Fprintf(s.stdout, "Blocks:   %d\n", st.BlockCount)
	fmt.Fprintf(s.stdout, "Clients:  %d\n", st.ClientCount)
	if st.Version.Version != "" {
		fmt.Fprintf(s.stdout, "Version:  %s\n", st.Version.Version)
	}
	return nil
}

func (s *runState) cmdServerLogs(_ context.Context, args []string) error {
	lines := 50
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "lines", short: "n", kind: flagInt, onInt: func(v int) { lines = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("server", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("server logs takes no positional arguments")
	}
	if lines < 0 {
		return errUsage("--lines/-n must be non-negative")
	}

	logPath := s.defaultLogsPath(s.defaultSocketPath())
	data, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			if s.global.JSON {
				return s.writeJSON(map[string]any{"path": logPath, "exists": false, "lines": []string{}})
			}
			fmt.Fprintf(s.stdout, "No server log found at %s\n", logPath)
			return nil
		}
		return fmt.Errorf("read server logs %q: %w", logPath, err)
	}

	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(all) == 1 && all[0] == "" {
		all = nil
	}
	if lines > 0 && len(all) > lines {
		all = all[len(all)-lines:]
	}

	if s.global.JSON {
		return s.writeJSON(map[string]any{
			"path":   logPath,
			"exists": true,
			"lines":  all,
		})
	}
	for _, line := range all {
		fmt.Fprintln(s.stdout, line)
	}
	return nil
}

func (s *runState) cmdServerStop(ctx context.Context, args []string) error {
	var ifIdle bool
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "if-idle", kind: flagBool, onBool: func(v bool) { ifIdle = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("server", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("server stop takes no positional arguments")
	}

	c, err := s.dialNoAutostart(ctx)
	if err != nil {
		if s.global.JSON {
			return s.writeJSON(map[string]any{"stopped": false, "reason": "not_running"})
		}
		fmt.Fprintln(s.stdout, "weft server is not running")
		return nil
	}
	defer c.Close()

	if ifIdle {
		st, err := c.ServerStatus(ctx)
		if err != nil {
			return err
		}
		if st.SessionCount > 0 || st.BlockCount > 0 {
			if s.global.JSON {
				return s.writeJSON(map[string]any{
					"stopped":       false,
					"reason":        "busy",
					"session_count": st.SessionCount,
					"block_count":   st.BlockCount,
				})
			}
			fmt.Fprintf(s.stdout, "weft server busy (%d sessions, %d blocks); not stopped\n", st.SessionCount, st.BlockCount)
			return nil
		}
	}

	if err := c.ServerStop(ctx); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"stopped": true})
	}
	fmt.Fprintln(s.stdout, "weft server stopped")
	return nil
}

func (s *runState) cmdServerStdio(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("server", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("server stdio takes no positional arguments")
	}
	if s.app.ServerHooks.RunStdio == nil {
		return errors.New("server stdio hook is not configured in this build")
	}
	return s.app.ServerHooks.RunStdio(ctx, s.defaultSocketPath())
}

// --- weft config ---

func (s *runState) cmdConfig(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("config", nil)
		return nil
	}

	switch sub {
	case "init":
		return s.cmdConfigInit(rest)
	case "get":
		return s.cmdConfigGet(rest)
	case "check", "validate":
		return s.cmdConfigCheck(rest)
	case "doctor":
		return s.cmdConfigDoctor(ctx, rest)
	case "reload":
		return s.cmdConfigReload(ctx, rest)
	case "path":
		return s.cmdConfigPath(rest)
	default:
		return errUsage("unknown config subcommand %q (expected init, get, check, doctor, reload, path)", sub)
	}
}

const starterInitLua = `-- Weft Lua configuration (~/.config/weft/init.lua)
-- Validate with: weft config check
-- Reload live:   weft config reload

-- Appearance & terminal settings
weft.setting("color_scheme", "dark")
weft.setting("dark_theme", "GitHub Dark Default")
weft.setting("light_theme", "GitHub Light Default")
weft.setting("font_size", 13)
weft.setting("cursor_style", "bar")
weft.setting("cursor_blink", true)
weft.setting("pane_headers", "auto")
weft.setting("scrollback_mb", 10)

-- Example custom keybindings
-- weft.bind("ctrl+a>|", "pane.split", { direction = "right" })
-- weft.bind("ctrl+a>-", "pane.split", { direction = "below" })
-- weft.bind("ctrl+a>z", "pane.zoom")

-- Example custom Lua action (appears in Command Palette)
-- weft.action({
--   name = "workspace.dev",
--   description = "Open side-by-side editor and test runner split",
--   run = function(ctx)
--     weft.client.queue("pane.split", { direction = "right" })
--   end,
-- })
`

func (s *runState) cmdConfigInit(args []string) error {
	var force bool
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "force", short: "f", kind: flagBool, onBool: func(v bool) { force = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("config", nil)
		return nil
	}
	if len(parsed.positionals) > 1 {
		return errUsage("config init accepts at most one PATH argument")
	}
	path := s.defaultConfigPath()
	if len(parsed.positionals) == 1 {
		path = parsed.positionals[0]
	}
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("config already exists at %s (pass --force to overwrite)", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(starterInitLua), 0o644); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"path": path, "created": true})
	}
	fmt.Fprintf(s.stdout, "created starter config at %s\n", path)
	return nil
}

func (s *runState) cmdConfigGet(args []string) error {
	var cfgPath string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "config", kind: flagString, onString: func(v string) { cfgPath = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("config", nil)
		return nil
	}
	if cfgPath == "" {
		cfgPath = s.defaultConfigPath()
	}
	snap, err := config.Check(cfgPath)
	if err != nil {
		return err
	}
	if len(parsed.positionals) == 1 {
		key := parsed.positionals[0]
		val, ok := snap.Settings[key]
		if !ok {
			return fmt.Errorf("setting %q is not set in %s", key, snap.Path)
		}
		if s.global.JSON {
			return s.writeJSON(map[string]any{"key": key, "value": val})
		}
		fmt.Fprintln(s.stdout, val)
		return nil
	}
	if s.global.JSON {
		return s.writeJSON(snap.Settings)
	}
	if len(snap.Settings) == 0 {
		fmt.Fprintf(s.stdout, "No settings configured in %s.\n", snap.Path)
		return nil
	}
	keys := make([]string, 0, len(snap.Settings))
	for k := range snap.Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(s.stdout, "%s = %v\n", k, snap.Settings[k])
	}
	return nil
}

func (s *runState) cmdConfigPath(args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("config", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("config path takes no positional arguments")
	}
	p := s.defaultConfigPath()
	_, statErr := os.Stat(p)
	exists := statErr == nil
	if s.global.JSON {
		return s.writeJSON(map[string]any{"path": p, "exists": exists})
	}
	fmt.Fprintln(s.stdout, p)
	return nil
}

func (s *runState) cmdConfigCheck(args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("config", nil)
		return nil
	}
	if len(parsed.positionals) > 1 {
		return errUsage("config check accepts at most one PATH argument")
	}
	path := s.defaultConfigPath()
	if len(parsed.positionals) == 1 {
		path = parsed.positionals[0]
	}

	snap, err := config.Check(path)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(snap)
	}

	existsLabel := "not found (using defaults)"
	if snap.Exists {
		existsLabel = "exists"
	}
	fmt.Fprintf(s.stdout, "Config:   %s (%s)\n", snap.Path, existsLabel)
	fmt.Fprintf(s.stdout, "SHA-256:  %s\n", snap.Hash)
	fmt.Fprintf(s.stdout, "Bindings: %d\n", len(snap.Bindings))
	fmt.Fprintf(s.stdout, "Modes:    %d\n", len(snap.Modes))
	fmt.Fprintf(s.stdout, "Actions:  %d\n", len(snap.Actions))
	for _, w := range snap.Warnings {
		fmt.Fprintf(s.stdout, "Warning:  %s\n", w)
	}
	fmt.Fprintln(s.stdout, "Status:   ok")
	return nil
}

func (s *runState) cmdConfigReload(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("config", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("config reload takes no positional arguments")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	if err := c.ConfigReload(ctx); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"reloaded": true})
	}
	fmt.Fprintln(s.stdout, "config reloaded")
	return nil
}

// --- weft keymap ---

func (s *runState) cmdKeymap(_ context.Context, args []string) error {
	var (
		configPath string
		modeFilter string
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "config", kind: flagString, onString: func(v string) { configPath = v }},
		{name: "mode", kind: flagString, onString: func(v string) { modeFilter = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("keymap", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("keymap takes no positional arguments")
	}

	if configPath == "" {
		configPath = s.defaultConfigPath()
	}

	snap, err := config.Check(configPath)
	if err != nil {
		return err
	}

	bindings := snap.Bindings
	if modeFilter != "" {
		filtered := make([]config.Binding, 0, len(bindings))
		for _, b := range bindings {
			if strings.EqualFold(b.Mode, modeFilter) {
				filtered = append(filtered, b)
			}
		}
		bindings = filtered
	}

	if s.global.JSON {
		return s.writeJSON(map[string]any{
			"path":       snap.Path,
			"exists":     snap.Exists,
			"generation": snap.Generation,
			"hash":       snap.Hash,
			"modes":      snap.Modes,
			"bindings":   bindings,
			"warnings":   snap.Warnings,
		})
	}

	existsLabel := "not found"
	if snap.Exists {
		existsLabel = "exists"
	}
	fmt.Fprintf(s.stdout, "Config:     %s (%s)\n", snap.Path, existsLabel)
	fmt.Fprintf(s.stdout, "Generation: %d\n", snap.Generation)
	fmt.Fprintf(s.stdout, "SHA-256:    %s\n", snap.Hash)

	if len(snap.Modes) > 0 {
		fmt.Fprintln(s.stdout, "\nModes:")
		modeNames := make([]string, 0, len(snap.Modes))
		for name := range snap.Modes {
			modeNames = append(modeNames, name)
		}
		sort.Strings(modeNames)
		modeRows := make([][]string, 0, len(modeNames))
		for _, name := range modeNames {
			m := snap.Modes[name]
			blocked := "-"
			if len(m.Blocked) > 0 {
				blocked = strings.Join(m.Blocked, ", ")
			}
			src := m.Source
			if src == "" {
				src = "-"
			}
			modeRows = append(modeRows, []string{
				m.Name,
				strconv.FormatBool(m.Exclusive),
				blocked,
				src,
			})
		}
		if err := s.writeTable([]string{"MODE", "EXCLUSIVE", "BLOCKED", "SOURCE"}, modeRows); err != nil {
			return err
		}
	}

	fmt.Fprintln(s.stdout, "\nBindings:")
	rows := make([][]string, 0, len(bindings))
	for _, b := range bindings {
		mode := b.Mode
		if mode == "" {
			mode = "default"
		}
		argsStr := "-"
		if len(b.Args) > 0 {
			if raw, err := json.Marshal(b.Args); err == nil {
				argsStr = string(raw)
			}
		}
		src := b.Source
		if src == "" {
			src = "-"
		}
		keyLabel := b.Display
		if keyLabel == "" {
			keyLabel = b.Key
		}
		rows = append(rows, []string{keyLabel, mode, b.Action, argsStr, src})
	}
	return s.writeTable([]string{"KEY", "MODE", "ACTION", "ARGS", "SOURCE"}, rows)
}

// --- weft hosts ---

func (s *runState) cmdHosts(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("hosts", nil)
		return nil
	}

	switch sub {
	case "ls", "list":
		return s.cmdHostsList(rest)
	case "add":
		return s.cmdHostsAdd(rest)
	case "edit":
		return s.cmdHostsEdit(rest)
	case "check":
		return s.cmdHostsCheck(ctx, rest)
	case "remove", "rm":
		return s.cmdHostsRemove(rest)
	default:
		return errUsage("unknown hosts subcommand %q (expected ls, add, edit, check, remove)", sub)
	}
}

func (s *runState) cmdHostsList(args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("hosts", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("hosts ls takes no positional arguments")
	}

	hosts, err := s.loadHosts()
	if err != nil {
		return err
	}
	if hosts == nil {
		hosts = []hostEntry{}
	}
	if s.global.JSON {
		return s.writeJSON(hosts)
	}
	if len(hosts) == 0 {
		fmt.Fprintln(s.stdout, "No hosts configured.")
		return nil
	}
	rows := make([][]string, 0, len(hosts))
	for _, h := range hosts {
		scheme := h.Scheme
		if scheme == "" {
			scheme = "-"
		}
		rows = append(rows, []string{shortID(h.ID), h.Label, scheme, h.Address})
	}
	return s.writeTable([]string{"ID", "LABEL", "SCHEME", "ADDRESS"}, rows)
}

func (s *runState) cmdHostsAdd(args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("hosts", nil)
		return nil
	}
	if len(parsed.positionals) != 2 {
		return errUsage("hosts add requires LABEL and ADDRESS")
	}

	label := strings.TrimSpace(parsed.positionals[0])
	address := strings.TrimSpace(parsed.positionals[1])
	if label == "" || strings.ContainsAny(label, " \t\n\r") {
		return errUsage("invalid host label %q", label)
	}
	parsedAddr, err := client.ParseAddress(address)
	if err != nil {
		return errUsage("invalid host address %q: %v", address, err)
	}

	hosts, err := s.loadHosts()
	if err != nil {
		return err
	}

	updated := false
	var saved hostEntry
	for i := range hosts {
		if hosts[i].Label == label {
			hosts[i].Address = address
			hosts[i].Scheme = string(parsedAddr.Scheme)
			saved = hosts[i]
			updated = true
			break
		}
	}
	if !updated {
		saved = hostEntry{
			ID:      protocol.NewHostID(),
			Label:   label,
			Address: address,
			Scheme:  string(parsedAddr.Scheme),
		}
		hosts = append(hosts, saved)
	}

	if err := s.saveHosts(hosts); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(saved)
	}
	fmt.Fprintf(s.stdout, "saved host %s (%s)\n", saved.Label, saved.Address)
	return nil
}

func (s *runState) cmdHostsEdit(args []string) error {
	var labels, endpoints []string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "label", kind: flagString, onString: func(v string) { labels = append(labels, v) }},
		{name: "endpoint", kind: flagString, onString: func(v string) { endpoints = append(endpoints, v) }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("hosts", nil)
		return nil
	}
	if len(parsed.positionals) != 1 || len(labels) > 1 || len(endpoints) > 1 || len(labels)+len(endpoints) == 0 {
		return errUsage("hosts edit LABEL [--label NEW] [--endpoint ADDRESS] accepts one endpoint per host")
	}
	hosts, err := s.loadHosts()
	if err != nil {
		return err
	}
	var match *hostEntry
	for i, h := range hosts {
		if strings.EqualFold(h.Label, parsed.positionals[0]) {
			if match != nil {
				return fmt.Errorf("ambiguous host %q", h.Label)
			}
			match = &hosts[i]
		}
	}
	if match == nil {
		return fmt.Errorf("unknown host %q", parsed.positionals[0])
	}
	if len(labels) > 0 {
		label := labels[0]
		if label == "" || strings.ContainsAny(label, " \t\n\r") || strings.HasPrefix(label, "#") {
			return errUsage("invalid host label %q", label)
		}
		for i, h := range hosts {
			if &hosts[i] != match && strings.EqualFold(h.Label, label) {
				return fmt.Errorf("host %q already exists", label)
			}
		}
		match.Label = label
	}
	if len(endpoints) > 0 {
		address := endpoints[0]
		addr, err := client.ParseAddress(address)
		if err != nil || strings.ContainsAny(address, " \n\r\t") {
			return errUsage("invalid host endpoint")
		}
		match.Address, match.Scheme = address, string(addr.Scheme)
	}
	if err := s.saveHosts(hosts); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(match)
	}
	fmt.Fprintf(s.stdout, "updated host %s\n", match.Label)
	return nil
}

func (s *runState) cmdHostsCheck(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("hosts", nil)
		return nil
	}
	hosts, err := s.loadHosts()
	if err != nil {
		return err
	}
	if len(parsed.positionals) > 0 {
		var selected []hostEntry
		for _, label := range parsed.positionals {
			found := false
			for _, h := range hosts {
				if strings.EqualFold(h.Label, label) {
					selected = append(selected, h)
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("unknown host %q", label)
			}
		}
		hosts = selected
	}
	type result struct {
		Label  string `json:"label"`
		Status string `json:"status"`
	}
	results := make([]result, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Go(func() {
			// Never broadcast credentials from the current session to all saved hosts.
			opts := client.DialOptions{Timeout: s.global.Timeout, ClientInfo: protocol.ClientInfo{Name: "weft-cli", Kind: "cli"}}
			if len(parsed.positionals) == 1 {
				opts.Token = s.token()
			}
			checkCtx, cancel := context.WithTimeout(ctx, s.global.Timeout)
			defer cancel()
			status := "unreachable"
			if c, err := client.Dial(checkCtx, h.Address, opts); err == nil {
				defer c.Close()
				if _, err := c.WhoAmI(checkCtx); err == nil {
					status = "reachable"
				}
			}
			results[i] = result{h.Label, status}
		})
	}
	wg.Wait()
	if s.global.JSON {
		return s.writeJSON(results)
	}
	var rows [][]string
	for _, r := range results {
		rows = append(rows, []string{r.Label, r.Status})
	}
	return s.writeTable([]string{"LABEL", "STATUS"}, rows)
}

func (s *runState) cmdHostsRemove(args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("hosts", nil)
		return nil
	}
	if len(parsed.positionals) != 1 {
		return errUsage("hosts remove requires LABEL_OR_ID")
	}
	query := strings.TrimSpace(parsed.positionals[0])

	hosts, err := s.loadHosts()
	if err != nil {
		return err
	}

	var kept []hostEntry
	var removed *hostEntry
	for _, h := range hosts {
		if removed == nil && (h.Label == query || h.ID == query || matchIDOrSuffix(h.ID, protocol.PrefixHost, query)) {
			cp := h
			removed = &cp
			continue
		}
		kept = append(kept, h)
	}
	if removed == nil {
		return fmt.Errorf("host %q not found", query)
	}
	if err := s.saveHosts(kept); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"removed": removed})
	}
	fmt.Fprintf(s.stdout, "removed host %s\n", removed.Label)
	return nil
}

// --- weft whoami ---

type whoamiReport struct {
	Principal  *protocol.Principal `json:"principal,omitempty"`
	ClientID   string              `json:"client_id,omitempty"`
	Endpoint   string              `json:"endpoint"`
	PID        int                 `json:"pid,omitempty"`
	InstanceID string              `json:"instance_id,omitempty"`
	HostID     string              `json:"host_id,omitempty"`
	Version    string              `json:"version,omitempty"`
	SessionID  string              `json:"session_id,omitempty"`
	WindowID   string              `json:"window_id,omitempty"`
	BlockID    string              `json:"block_id,omitempty"`
}

func (s *runState) cmdWhoAmI(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("whoami", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("whoami takes no positional arguments")
	}

	endpoint, _, _, err := s.resolveDialTarget()
	if err != nil {
		return err
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	who, err := c.WhoAmI(ctx)
	if err != nil {
		return err
	}

	report := whoamiReport{
		Principal: who.Principal,
		ClientID:  who.ClientID,
		Endpoint:  endpoint,
		Version:   s.version(),
		SessionID: firstNonEmpty(s.global.Session, s.getenv("WEFT_SESSION"), who.SessionID),
		WindowID:  firstNonEmpty(s.global.Window, s.getenv("WEFT_WINDOW")),
		BlockID:   firstNonEmpty(s.global.Block, s.getenv("WEFT_BLOCK")),
	}
	if who.Info.Metadata != nil {
		report.InstanceID = who.Info.Metadata["instance_id"]
		report.HostID = who.Info.Metadata["host_id"]
	}
	if hostname, err := os.Hostname(); err == nil && report.HostID == "" {
		report.HostID = hostname
	}

	if st, stErr := c.ServerStatus(ctx); stErr == nil && st != nil {
		report.PID = st.PID
		if st.Version.Version != "" {
			report.Version = st.Version.Version
		}
		if report.InstanceID == "" && st.PID > 0 {
			report.InstanceID = fmt.Sprintf("pid:%d", st.PID)
		}
	}

	if s.global.JSON {
		return s.writeJSON(report)
	}

	principalStr := "-"
	if report.Principal != nil {
		if report.Principal.Name != "" && report.Principal.ID != "" {
			principalStr = fmt.Sprintf("%s (%s)", report.Principal.Name, report.Principal.ID)
		} else if report.Principal.ID != "" {
			principalStr = report.Principal.ID
		} else if report.Principal.Name != "" {
			principalStr = report.Principal.Name
		}
	}

	fmt.Fprintf(s.stdout, "Principal:   %s\n", principalStr)
	if report.ClientID != "" {
		fmt.Fprintf(s.stdout, "Client ID:   %s\n", report.ClientID)
	}
	fmt.Fprintf(s.stdout, "Endpoint:    %s\n", report.Endpoint)
	if report.PID > 0 {
		fmt.Fprintf(s.stdout, "PID:         %d\n", report.PID)
	}
	if report.InstanceID != "" {
		fmt.Fprintf(s.stdout, "Instance ID: %s\n", report.InstanceID)
	}
	if report.HostID != "" {
		fmt.Fprintf(s.stdout, "Host ID:     %s\n", report.HostID)
	}
	fmt.Fprintf(s.stdout, "Version:     %s\n", report.Version)
	if report.SessionID != "" {
		fmt.Fprintf(s.stdout, "Session:     %s\n", report.SessionID)
	}
	if report.WindowID != "" {
		fmt.Fprintf(s.stdout, "Window:      %s\n", report.WindowID)
	}
	if report.BlockID != "" {
		fmt.Fprintf(s.stdout, "Block:       %s\n", report.BlockID)
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// --- weft terminfo ---

const weftTerminfoSource = `# Weft terminal description (xterm-256color compatible)
xterm-256color|weft|Weft terminal emulator (256 colors + truecolor),
	use=xterm-256color,
`

func (s *runState) cmdTerminfo(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("terminfo", nil)
		return nil
	}
	if _, err := s.parseCommandFlags(rest, nil); err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("terminfo", nil)
		return nil
	}

	switch sub {
	case "show":
		if s.global.JSON {
			return s.writeJSON(map[string]any{
				"term":        "xterm-256color",
				"truecolor":   true,
				"description": weftTerminfoSource,
			})
		}
		fmt.Fprintf(s.stdout, "TERM=xterm-256color\n%s", weftTerminfoSource)
		return nil

	case "status":
		available := runtime.GOOS == "windows" || exec.CommandContext(ctx, "infocmp", "xterm-256color").Run() == nil
		if s.global.JSON {
			return s.writeJSON(map[string]any{"term": "xterm-256color", "available": available})
		}
		fmt.Fprintf(s.stdout, "xterm-256color available: %t\n", available)
		return nil
	case "install", "setup":
		if runtime.GOOS == "windows" {
			if s.global.JSON {
				return s.writeJSON(map[string]any{"term": "xterm-256color", "installed": true, "note": "windows uses native VT sequences"})
			}
			fmt.Fprintln(s.stdout, "xterm-256color is built-in on Windows (no terminfo installation required).")
			return nil
		}
		// Check if xterm-256color is already available via infocmp.
		if _, err := exec.LookPath("infocmp"); err == nil {
			if err := exec.CommandContext(ctx, "infocmp", "xterm-256color").Run(); err == nil {
				if s.global.JSON {
					return s.writeJSON(map[string]any{"term": "xterm-256color", "installed": true, "already_present": true})
				}
				fmt.Fprintln(s.stdout, "terminfo for xterm-256color is already installed.")
				return nil
			}
		}
		ticPath, err := exec.LookPath("tic")
		if err != nil {
			return fmt.Errorf("tic not found in PATH; install ncurses or use standard TERM=xterm-256color")
		}
		cmd := exec.CommandContext(ctx, ticPath, "-x", "-")
		cmd.Stdin = strings.NewReader(weftTerminfoSource)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("tic failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
		if s.global.JSON {
			return s.writeJSON(map[string]any{"term": "xterm-256color", "installed": true})
		}
		fmt.Fprintln(s.stdout, "installed terminfo for xterm-256color")
		return nil

	default:
		return errUsage("unknown terminfo subcommand %q (expected status, show, setup, install)", sub)
	}
}

// --- weft completion ---

var topLevelCommands = []string{
	"new", "ls", "list", "run", "exec", "pane", "split", "recipe", "import",
	"browser", "diff", "view", "markdown",
	"do", "send", "send-key", "capture", "ports", "process", "ps", "queue", "close",
	"kill", "open", "cp", "forward", "fwd",
	"focus", "zoom", "move", "swap", "resize",
	"session", "window", "tab", "app", "rename", "block", "client",
	"events", "wait", "status", "agent", "api", "actions",
	"server", "pair", "config", "keymap", "hosts", "whoami", "terminfo", "completion", "skill", "version", "help",
}

func (s *runState) cmdCompletion(_ context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help || len(parsed.positionals) == 0 {
		s.printCommandHelp("completion", nil)
		return nil
	}
	if len(parsed.positionals) > 1 {
		return errUsage("completion accepts exactly one shell name (bash, zsh, or fish)")
	}

	shell := strings.ToLower(parsed.positionals[0])
	var script string
	switch shell {
	case "bash":
		script = generateBashCompletion()
	case "zsh":
		script = generateZshCompletion()
	case "fish":
		script = generateFishCompletion()
	default:
		return errUsage("unsupported shell %q (expected bash, zsh, or fish)", shell)
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"shell": shell, "script": script})
	}
	fmt.Fprint(s.stdout, script)
	return nil
}

func generateBashCompletion() string {
	cmds := strings.Join(topLevelCommands, " ")
	return fmt.Sprintf(`# bash completion for weft
_weft_completions() {
    local cur prev words cword
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    local global_flags="-S --server --socket -C --client -s --session -b --block -w --window --json --autostart --no-autostart --timeout --color -v --verbose -h --help"
    local commands="%s"

    if [[ ${COMP_CWORD} -eq 1 ]]; then
        COMPREPLY=( $(compgen -W "${commands} ${global_flags}" -- "${cur}") )
        return 0
    fi

    local cmd="${COMP_WORDS[1]}"
    case "${cmd}" in
        pane)
            COMPREPLY=( $(compgen -W "run exec ls list capture split close new inspect focus types send send-key zoom move swap stream call rename resize ${global_flags}" -- "${cur}") )
            ;;
        recipe)
            COMPREPLY=( $(compgen -W "list ls save open apply delete rm ${global_flags}" -- "${cur}") )
            ;;
        import)
            COMPREPLY=( $(compgen -W "ghostty kitty alacritty ${global_flags}" -- "${cur}") )
            ;;
        session)
            COMPREPLY=( $(compgen -W "new ls list inspect rename move kill undo-close ${global_flags}" -- "${cur}") )
            ;;
        app)
            COMPREPLY=( $(compgen -W "new close maximize minimize restore fullscreen ${global_flags}" -- "${cur}") )
            ;;
        rename)
            COMPREPLY=( $(compgen -W "tab window pane block session client ${global_flags}" -- "${cur}") )
            ;;
        window|tab)
            COMPREPLY=( $(compgen -W "new ls list inspect focus goto next previous prev move rename close ${global_flags}" -- "${cur}") )
            ;;
        block)
            COMPREPLY=( $(compgen -W "new ls list inspect focus types send send-key capture zoom move swap stream call rename close ${global_flags}" -- "${cur}") )
            ;;
        client)
            COMPREPLY=( $(compgen -W "ls list inspect rename ${global_flags}" -- "${cur}") )
            ;;
        agent)
            COMPREPLY=( $(compgen -W "list ls status hooks message msg inbox ${global_flags}" -- "${cur}") )
            ;;
        api)
            COMPREPLY=( $(compgen -W "list ls describe call ${global_flags}" -- "${cur}") )
            ;;
        server)
            COMPREPLY=( $(compgen -W "run start status logs stop stdio pair install ${global_flags}" -- "${cur}") )
            ;;
        pair)
            COMPREPLY=( $(compgen -W "open status confirm reject close ls list remove rm ${global_flags}" -- "${cur}") )
            ;;
        config)
            COMPREPLY=( $(compgen -W "init get check validate doctor reload path ${global_flags}" -- "${cur}") )
            ;;
        hosts)
            COMPREPLY=( $(compgen -W "ls list add edit check remove ${global_flags}" -- "${cur}") )
            ;;
        terminfo)
            COMPREPLY=( $(compgen -W "status show setup install ${global_flags}" -- "${cur}") )
            ;;
        completion)
            COMPREPLY=( $(compgen -W "bash zsh fish" -- "${cur}") )
            ;;
        skill)
            COMPREPLY=( $(compgen -W "status show setup remove ${global_flags}" -- "${cur}") )
            ;;
        *)
            COMPREPLY=( $(compgen -W "${global_flags}" -- "${cur}") )
            ;;
    esac
}
complete -F _weft_completions weft
`, cmds)
}

func generateZshCompletion() string {
	return `#compdef weft

_weft() {
    local -a commands
    commands=(
        'new:Create a new session'
        'ls:List sessions'
        'list:List sessions'
        'run:Run a command in a new window/block'
        'exec:Run a command inside an existing shell pane and capture output'
        'pane:Inspect, split, run commands in, or close panes'
        'split:Split the target or focused block'
        'recipe:List, save, open, or delete workspace layout recipes'
        'import:Import settings from Ghostty, Kitty, or Alacritty'
        'browser:Open a built-in Browser split pane'
        'diff:Open a built-in live Git Diff split pane'
        'view:Open a built-in File Viewer split pane'
        'markdown:Open a built-in Markdown preview split pane'
        'do:Perform an action or run Lua snippet'
        'send:Send text or paste to a terminal block'
        'send-key:Send named keys to a terminal block'
        'capture:Capture terminal screen or scrollback'
        'kill:Destroy session(s)'
        'open:Open URL or file on client'
        'cp:Copy files to/from a remote Weft server'
        'forward:Forward TCP or Unix ports'
        'fwd:Forward TCP or Unix ports'
        'focus:Focus a block, window, or direction'
        'zoom:Toggle or set block zoom'
        'move:Move a block beside another block'
        'swap:Swap two blocks'
        'resize:Resize a pane'
        'session:Manage sessions'
        'window:Manage tabs'
        'tab:Manage tabs'
        'app:Control the native desktop window'
        'rename:Rename a resource'
        'block:Manage blocks'
        'client:Manage connected clients'
        'events:Stream live server events'
        'wait:Wait until target ends/exits'
        'status:Report explicit agent or program status'
        'agent:Inspect coding agents or manage hooks'
        'api:Inspect and invoke RPC methods'
        'actions:List available actions'
        'server:Manage Weft server daemon'
        'pair:Pair mobile and remote devices via QR code'
        'config:Check or reload configuration'
        'keymap:Display active keybindings and modes'
        'hosts:Manage remote host shortcuts'
        'whoami:Display caller and server identity'
        'terminfo:Show or install terminfo'
        'completion:Generate shell completions'
        'skill:Manage AI coding agent guide'
        'version:Print CLI version and API revision'
        'help:Show help'
    )

    _arguments -C \
        '(-S --server)'{-S,--server}'[Target server host label or address]:server:' \
        '--socket[Unix socket path]:file:_files' \
        '(-C --client)'{-C,--client}'[Target client ID or label]:client:' \
        '(-s --session)'{-s,--session}'[Target session ID or label]:session:' \
        '(-b --block)'{-b,--block}'[Target block ID or label]:block:' \
        '(-w --window)'{-w,--window}'[Target window ID or label]:window:' \
        '--json[Emit structured JSON output]' \
        '--autostart[Auto-start local server]' \
        '--no-autostart[Disable local server auto-start]' \
        '--timeout[RPC timeout]:duration:' \
        '--color[Color output]:mode:(auto always never)' \
        '(-v --verbose)'{-v,--verbose}'[Enable verbose output]' \
        '(-h --help)'{-h,--help}'[Show help]' \
        '1:command:->cmd' \
        '*::arg:->args'

    case $state in
        cmd)
            _describe -t commands 'weft command' commands
            ;;
        args)
            case $words[1] in
                pane) _values 'subcommand' run exec ls list capture split close new inspect focus types send send-key zoom move swap stream call rename resize ;;
                recipe) _values 'subcommand' list ls save open apply delete rm ;;
                import) _values 'source' ghostty kitty alacritty ;;
                session) _values 'subcommand' new ls list inspect rename move kill undo-close ;;
                app) _values 'subcommand' new close maximize minimize restore fullscreen ;;
                rename) _values 'subcommand' tab window pane block session client ;;
                window|tab) _values 'subcommand' new ls list inspect focus goto next previous prev move rename close ;;
                block) _values 'subcommand' new ls list inspect focus types send send-key capture zoom move swap stream call rename close ;;
                client) _values 'subcommand' ls list inspect rename ;;
                api) _values 'subcommand' list ls describe call ;;
                server) _values 'subcommand' run start status logs stop stdio pair install ;;
                pair) _values 'subcommand' open status confirm reject close ls list remove rm ;;
                agent) _values 'subcommand' list ls status hooks message msg inbox ;;
                config) _values 'subcommand' init get check validate doctor reload path ;;
                hosts) _values 'subcommand' ls list add edit check remove ;;
                terminfo) _values 'subcommand' status show setup install ;;
                completion) _values 'shell' bash zsh fish ;;
                skill) _values 'subcommand' status show setup remove ;;
            esac
            ;;
    esac
}

_weft "$@"
`
}

func generateFishCompletion() string {
	var b strings.Builder
	b.WriteString("# fish completion for weft\n")
	b.WriteString("complete -c weft -f\n")
	b.WriteString("complete -c weft -s S -l server -r -d 'Target server host label or address'\n")
	b.WriteString("complete -c weft -l socket -r -F -d 'Explicit Unix socket path'\n")
	b.WriteString("complete -c weft -s C -l client -r -d 'Target client ID or label'\n")
	b.WriteString("complete -c weft -s s -l session -r -d 'Target session ID or label'\n")
	b.WriteString("complete -c weft -s b -l block -r -d 'Target block ID or label'\n")
	b.WriteString("complete -c weft -s w -l window -r -d 'Target window ID or label'\n")
	b.WriteString("complete -c weft -l json -d 'Emit structured JSON output'\n")
	b.WriteString("complete -c weft -l autostart -d 'Auto-start local server'\n")
	b.WriteString("complete -c weft -l no-autostart -d 'Disable auto-start'\n")
	b.WriteString("complete -c weft -l timeout -r -d 'RPC timeout duration'\n")
	b.WriteString("complete -c weft -l color -r -a 'auto always never' -d 'Color output mode'\n")
	b.WriteString("complete -c weft -s v -l verbose -d 'Verbose output'\n")
	b.WriteString("complete -c weft -s h -l help -d 'Show help'\n")
	for _, cmd := range topLevelCommands {
		fmt.Fprintf(&b, "complete -c weft -n '__fish_use_subcommand' -a '%s'\n", cmd)
	}
	subMap := map[string][]string{
		"pane":       {"run", "exec", "ls", "list", "capture", "split", "close", "new", "inspect", "focus", "types", "send", "send-key", "zoom", "move", "swap", "stream", "call", "rename", "resize"},
		"recipe":     {"list", "ls", "save", "open", "apply", "delete", "rm"},
		"import":     {"ghostty", "kitty", "alacritty"},
		"session":    {"new", "ls", "list", "inspect", "rename", "move", "kill", "undo-close"},
		"app":        {"new", "close", "maximize", "minimize", "restore", "fullscreen"},
		"rename":     {"tab", "window", "pane", "block", "session", "client"},
		"window":     {"new", "ls", "list", "inspect", "focus", "goto", "next", "previous", "prev", "move", "rename", "close"},
		"block":      {"new", "ls", "list", "inspect", "focus", "types", "send", "send-key", "capture", "zoom", "move", "swap", "stream", "call", "rename", "close"},
		"client":     {"ls", "list", "inspect", "rename"},
		"api":        {"list", "ls", "describe", "call"},
		"server":     {"run", "start", "status", "logs", "stop", "stdio", "pair", "install"},
		"pair":       {"open", "status", "confirm", "reject", "close", "ls", "list", "remove", "rm"},
		"agent":      {"list", "ls", "status", "hooks", "message", "msg", "inbox"},
		"config":     {"init", "get", "check", "validate", "doctor", "reload", "path"},
		"hosts":      {"ls", "list", "add", "edit", "check", "remove"},
		"terminfo":   {"status", "show", "setup", "install"},
		"completion": {"bash", "zsh", "fish"},
		"skill":      {"status", "show", "setup", "remove"},
	}
	subMap["tab"] = subMap["window"]
	keys := make([]string, 0, len(subMap))
	for k := range subMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, sub := range subMap[k] {
			fmt.Fprintf(&b, "complete -c weft -n '__fish_seen_subcommand_from %s' -a '%s'\n", k, sub)
		}
	}
	return b.String()
}

// --- weft skill & __internal skill ---

const weftAgentSkillGuide = `# Weft CLI Guide for AI Coding Agents

Use the ` + "`weft`" + ` CLI to manage persistent Weft sessions, tabs (windows), split panes (blocks), run commands, inspect terminal output, and control connected Weft apps.

## Core Principles

1. Always pass ` + "`--json`" + ` when parsing output programmatically.
2. Start by inspecting context with ` + "`weft whoami --json`" + ` and listing workspaces with ` + "`weft ls --json`" + `.
3. Target resources explicitly via ` + "`-s/--session`" + `, ` + "`-w/--window`" + `, ` + "`-b/--block`" + `, or ` + "`-C/--client`" + `. Inside a Weft PTY, ` + "`$WEFT_BLOCK`" + ` is automatically used as the default target.
4. Prefer ` + "`weft run --wait --json -- <cmd>`" + ` for non-interactive commands so you get deterministic exit status.
5. For interactive tools (servers, REPLs, TUI debuggers), launch in a split or window and inspect with ` + "`weft capture`" + `, ` + "`weft send`" + `, and ` + "`weft send-key`" + `.

## Essential Commands

### Sessions, Windows & Blocks
- ` + "`weft new [NAME] -- <cmd>`" + ` — create a session
- ` + "`weft ls --json`" + ` — list sessions
- ` + "`weft session inspect [SESSION] --json`" + ` — full window/layer/block tree
- ` + "`weft window new [NAME] -- <cmd>`" + ` — open a new tab
- ` + "`weft tab rename [TAB] LABEL`" + ` — rename a tab (also weft window rename)
- ` + "`weft [-C CLIENT] app maximize|restore|fullscreen`" + ` — control a desktop window, separate from pane zoom
- ` + "`weft split --split=right|left|above|below [-b BLOCK] [--dir DIR] -- <cmd>`" + ` — split a pane
- ` + "`weft block ls --json`" + ` / ` + "`weft block inspect [BLOCK] --json`" + ` — list or inspect panes

### Running & Controlling Terminals
- ` + "`weft run --wait [--keep-open] [--dir DIR] [--label NAME] -- <cmd>`" + ` — run in a new block and wait for exit code (` + "`--keep-open`" + ` retains scrollback after exit)
- ` + "`weft exec [-b BLOCK] [--timeout-sec 30] -- <cmd>`" + ` / ` + "`weft pane exec ...`" + ` — run a command inside an existing interactive shell pane and return structured output + exit code
- ` + "`weft send [-b BLOCK] [--newline | --submit | --submit-now] \"text\"`" + ` — type input or queue a FIFO follow-up prompt safely (` + "`--submit`" + ` waits if the agent is working or awaiting approval)
- ` + "`weft queue <list|clear|add> [-b BLOCK] [TEXT]`" + ` — inspect, clear, or add queued follow-up prompts
- ` + "`weft ports [-b BLOCK] --json`" + ` / ` + "`weft process [-b BLOCK] --json`" + ` — inspect listening TCP ports and process trees owned by Weft terminal panes
- ` + "`weft close [BLOCK]`" + ` — close a block/pane (auto-pruning empty windows)
- ` + "`weft send-key [-b BLOCK] ctrl+c`" + ` — send control or navigation keys
- ` + "`weft capture [-b BLOCK] [--lines N] [--scrollback] [--trim] [--format text|ansi|html]`" + ` — read terminal screen
- ` + "`weft wait [-b BLOCK] [--status done,blocked,error] [--timeout 5m]`" + ` — wait for exit or OSC 7501 status
- ` + "`weft events [-s SESSION] [--type TYPE] --json`" + ` — stream NDJSON server events

### Built-in Panes, Recipes & Config Import
- ` + "`weft browser <URL>`" + ` / ` + "`weft diff [DIR] [--staged|--branch]`" + ` / ` + "`weft markdown <FILE>`" + ` / ` + "`weft view <FILE>`" + ` — open native Browser, live Git Diff, Markdown, or File Viewer split panes
- ` + "`weft recipe list|save|open|delete`" + ` — save and instantiate multi-pane workspace layout recipes
- ` + "`weft import <ghostty|kitty|alacritty> [--path FILE] [--apply]`" + ` — convert existing terminal config to Weft Lua

### Layout, Actions & Remote Operations
- ` + "`weft focus [TARGET | --direction left|right|up|down|next|prev]`" + `
- ` + "`weft zoom [BLOCK] [--on | --off | --toggle]`" + `
- ` + "`weft move BLOCK --beside TARGET --split=right|left|above|below`" + `
- ` + "`weft swap BLOCK_A BLOCK_B`" + `
- ` + "`weft resize [-b BLOCK] --direction right --amount 10`" + `
- ` + "`weft do ACTION [key=val...]`" + ` / ` + "`weft do --lua \"weft.call('session.list')\"`" + `
- ` + "`weft cp [-r] HOST:/remote/path ./local`" + ` — copy files over Weft binary streams
- ` + "`weft forward -L 8080:127.0.0.1:8080`" + ` — tunnel TCP/Unix ports
- ` + "`weft server install ssh://user@host`" + ` — bootstrap and verify remote Weft daemon over SSH
- ` + "`weft api list --json`" + ` / ` + "`weft api describe METHOD`" + ` / ` + "`weft api call METHOD k=v`" + `

### AI Coding Agents, Multi-Agent Inbox & Pairing
- ` + "`weft status <working|blocked|done|error|idle> [MSG] [--agent NAME] [--progress N]`" + ` — report live agent/program status
- ` + "`weft agent list --json`" + ` / ` + "`weft agent status --json`" + ` — inspect supported and active coding agents
- ` + "`weft agent hooks <print|install|uninstall|status|doctor> <claude|codex|gemini|all>`" + ` — manage native agent hooks
- ` + "`weft agent message [-b TARGET] [--from NAME] \"msg\"`" + ` / ` + "`weft agent inbox [-b BLOCK] --json`" + ` — pass structured peer messages between agent panes
- ` + "`weft pair open|status|confirm|reject|close|ls|remove`" + ` — pair mobile and remote Weft clients via QR code

### Configuration & Daemon
- ` + "`weft config init`" + ` / ` + "`weft config get [KEY]`" + ` / ` + "`weft config check --json`" + ` / ` + "`weft config doctor --json`" + ` / ` + "`weft config reload`" + `
- ` + "`weft keymap --json`" + `
- ` + "`weft server status --json`" + ` / ` + "`weft server logs -n 100`" + `
`

const weftSkillStub = `---
name: weft
description: Use the weft CLI to manage Weft sessions, open tabs, arrange panes, run commands, inspect terminal output, and control connected Weft apps.
metadata:
  weft-stub: "2"
---
<!-- Installed by "weft skill setup". Remove it with "weft skill remove". -->

Run ` + "`weft __internal skill`" + ` and follow the guide it prints. The guide comes from
the installed Weft CLI, so it describes the commands available in that version.

If the command fails, the installed Weft version predates the guide. Start with
` + "`weft whoami --json`" + `, then use ` + "`weft --help`" + ` and ` + "`weft COMMAND --help`" + `.
`

func (s *runState) defaultSkillDir() string {
	if env := s.getenv("WEFT_SKILL_DIR"); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".agents", "skills", "weft")
	}
	return filepath.Join(".agents", "skills", "weft")
}

func (s *runState) cmdSkill(_ context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("skill", nil)
		return nil
	}

	var dirOverride string
	parsed, err := s.parseCommandFlags(rest, []flagDef{
		{name: "dir", kind: flagString, onString: func(v string) { dirOverride = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("skill", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("skill %s takes no positional arguments", sub)
	}

	switch sub {
	case "show":
		if s.global.JSON {
			return s.writeJSON(map[string]any{"guide": weftAgentSkillGuide})
		}
		fmt.Fprint(s.stdout, weftAgentSkillGuide)
		return nil

	case "status":
		dir := dirOverride
		if dir == "" {
			dir = s.defaultSkillDir()
		}
		path := filepath.Join(dir, "SKILL.md")
		content, err := os.ReadFile(path)
		status := "current"
		switch {
		case os.IsNotExist(err):
			status = "missing"
		case err != nil:
			return err
		case string(content) != weftSkillStub:
			status = "outdated"
		}
		if s.global.JSON {
			return s.writeJSON(map[string]any{"path": path, "status": status})
		}
		fmt.Fprintf(s.stdout, "%s  %s\n", status, path)
		return nil

	case "setup":
		dir := dirOverride
		if dir == "" {
			dir = s.defaultSkillDir()
		}
		skillFile := filepath.Join(dir, "SKILL.md")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create skill directory %q: %w", dir, err)
		}
		if err := os.WriteFile(skillFile, []byte(weftSkillStub), 0o644); err != nil {
			return fmt.Errorf("write skill file %q: %w", skillFile, err)
		}
		if s.global.JSON {
			return s.writeJSON(map[string]any{"installed": true, "path": skillFile})
		}
		fmt.Fprintf(s.stdout, "installed Weft skill stub at %s\n", skillFile)
		return nil

	case "remove", "rm":
		dir := dirOverride
		if dir == "" {
			dir = s.defaultSkillDir()
		}
		skillFile := filepath.Join(dir, "SKILL.md")
		existed := true
		if err := os.Remove(skillFile); err != nil {
			if os.IsNotExist(err) {
				existed = false
			} else {
				return fmt.Errorf("remove skill file %q: %w", skillFile, err)
			}
		}
		// Remove directory if empty.
		_ = os.Remove(dir)
		if s.global.JSON {
			return s.writeJSON(map[string]any{"removed": existed, "path": skillFile})
		}
		if existed {
			fmt.Fprintf(s.stdout, "removed Weft skill stub at %s\n", skillFile)
		} else {
			fmt.Fprintf(s.stdout, "no Weft skill stub found at %s\n", skillFile)
		}
		return nil

	default:
		return errUsage("unknown skill subcommand %q (expected status, show, setup, remove)", sub)
	}
}

func (s *runState) cmdInternal(_ context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if _, err := s.parseCommandFlags(rest, nil); err != nil {
		return err
	}
	switch sub {
	case "skill":
		if s.global.JSON {
			return s.writeJSON(map[string]any{"guide": weftAgentSkillGuide})
		}
		fmt.Fprint(s.stdout, weftAgentSkillGuide)
		return nil
	default:
		return errUsage("unknown __internal subcommand %q", sub)
	}
}

// --- weft version ---

func (s *runState) cmdVersion(_ context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("version", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("version takes no positional arguments")
	}

	info := map[string]any{
		"version":      s.version(),
		"commit":       s.commit(),
		"built_at":     s.builtAt(),
		"api_revision": APIRevision,
		"go_version":   runtime.Version(),
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
	}
	if s.global.JSON {
		return s.writeJSON(info)
	}
	fmt.Fprintf(s.stdout, "weft %s (commit %s, built %s, api %s, %s %s/%s)\n",
		s.version(), s.commit(), s.builtAt(), APIRevision, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return nil
}
