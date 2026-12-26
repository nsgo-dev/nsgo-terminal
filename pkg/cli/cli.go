package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// APIRevision identifies the Weft control protocol revision spoken by this CLI.
const APIRevision = "weft.v1"

// Exit codes returned by App.Run.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

// ServerRunOptions configures foreground or background Weft daemon execution.
type ServerRunOptions struct {
	SocketPath string
	TCPAddr    string
	WSAddr     string
	Token      string
	// AllowedOrigins are the origins of web pages that may connect over WebSocket.
	AllowedOrigins []string
	ConfigPath     string
	Verbose        bool
}

// Notice tells the user who can reach a server with these options over the network when that is not obvious, or is empty.
func (o ServerRunOptions) Notice() string {
	if o.Token != "" || (o.TCPAddr == "" && o.WSAddr == "") {
		return ""
	}
	return "no token is set, so only paired devices can connect over the network. Pair one, or set a token with --token or WEFT_TOKEN. This computer connects through the Unix socket without a token."
}

// ServerStartInfo describes a background daemon started via ServerHooks.StartDaemon.
type ServerStartInfo struct {
	PID        int    `json:"pid,omitempty"`
	SocketPath string `json:"socket_path,omitempty"`
	LogsPath   string `json:"logs_path,omitempty"`
	Started    bool   `json:"started"`
}

// ServerHooks decouples the CLI from the concrete server package so pkg/cli
// stays lightweight, testable, and free of circular dependencies.
type ServerHooks struct {
	RunForeground func(ctx context.Context, opts ServerRunOptions) error
	StartDaemon   func(ctx context.Context, opts ServerRunOptions) (ServerStartInfo, error)
	RunStdio      func(ctx context.Context, socket string) error
	LogsPath      func(socket string) string
}

// App is the top-level Weft CLI application.
type App struct {
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	Env         func(string) string
	ServerHooks ServerHooks
	Version     string
	Commit      string
	BuiltAt     string
	// Name is the program the server's messages name: weft when empty.
	Name string

	// DialFunc optionally overrides client.Dial (primarily for testing).
	DialFunc func(ctx context.Context, addr string, opts client.DialOptions) (*client.Client, error)
}

// GlobalFlags holds global options accepted before or after subcommands.
type GlobalFlags struct {
	Server    string
	Socket    string
	Client    string
	Session   string
	Block     string
	Window    string
	Token     string
	JSON      bool
	Autostart bool
	Timeout   time.Duration
	Color     string
	Verbose   bool
	Help      bool
}

type usageError struct {
	msg string
}

func (e *usageError) Error() string { return e.msg }

func errUsage(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("exit status %d", e.code)
}

func (e *exitError) Unwrap() error { return e.err }

// runState holds normalized I/O, environment, and parsed global flags for a single Run invocation.
type runState struct {
	app    *App
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	env    func(string) string
	global GlobalFlags
}

func (s *runState) getenv(key string) string {
	if s.env == nil {
		return ""
	}
	return strings.TrimSpace(s.env(key))
}

func (s *runState) version() string {
	if s.app.Version != "" {
		return s.app.Version
	}
	return "dev"
}

func (s *runState) commit() string {
	if s.app.Commit != "" {
		return s.app.Commit
	}
	return "unknown"
}

func (s *runState) builtAt() string {
	if s.app.BuiltAt != "" {
		return s.app.BuiltAt
	}
	return "unknown"
}

func (s *runState) defaultSocketPath() string {
	if s.global.Socket != "" {
		return s.global.Socket
	}
	if envSock := s.getenv("WEFT_SOCKET"); envSock != "" {
		return envSock
	}
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "weft", "server.sock")
	}
	return filepath.Join(os.TempDir(), "weft", "server.sock")
}

func (s *runState) token() string {
	if s.global.Token != "" {
		return s.global.Token
	}
	return s.getenv("WEFT_TOKEN")
}

// resolveDialTarget determines the address to dial and whether it targets a local Unix socket.
func (s *runState) resolveDialTarget() (addr string, socketPath string, isLocalUnix bool, err error) {
	if s.global.Socket != "" {
		return "unix://" + s.global.Socket, s.global.Socket, true, nil
	}

	serverSpec := s.global.Server
	if serverSpec == "" {
		serverSpec = s.getenv("WEFT_SERVER")
	}
	if serverSpec == "" {
		serverSpec = s.getenv("WEFT_HOST")
	}

	if serverSpec != "" {
		resolved, lookupErr := s.resolveHostSpec(serverSpec)
		if lookupErr != nil {
			return "", "", false, lookupErr
		}
		parsed, parseErr := client.ParseAddress(resolved)
		if parseErr != nil {
			return "", "", false, parseErr
		}
		if parsed.Scheme == client.SchemeUnix {
			return parsed.Raw, parsed.Path, true, nil
		}
		return resolved, "", false, nil
	}

	sock := s.defaultSocketPath()
	return "unix://" + sock, sock, true, nil
}

// dial connects to the configured Weft server, auto-starting the local daemon if enabled.
func (s *runState) dial(ctx context.Context) (*client.Client, error) {
	return s.dialWithAutostart(ctx, s.global.Autostart)
}

func (s *runState) dialNoAutostart(ctx context.Context) (*client.Client, error) {
	return s.dialWithAutostart(ctx, false)
}

func (s *runState) dialWithAutostart(ctx context.Context, autostart bool) (*client.Client, error) {
	addr, sockPath, isLocalUnix, err := s.resolveDialTarget()
	if err != nil {
		return nil, err
	}
	return s.dialAddr(ctx, addr, sockPath, isLocalUnix, autostart)
}

func (s *runState) dialAddr(ctx context.Context, addr, sockPath string, isLocalUnix, autostart bool) (*client.Client, error) {
	dialFn := s.app.DialFunc
	if dialFn == nil {
		dialFn = client.Dial
	}

	timeout := s.global.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	opts := client.DialOptions{
		ClientInfo: protocol.ClientInfo{
			Name:     "weft-cli",
			Version:  s.version(),
			Platform: runtime.GOOS + "/" + runtime.GOARCH,
			Kind:     "cli",
		},
		Timeout: timeout,
		Token:   s.token(),
	}

	c, err := dialFn(ctx, addr, opts)
	if err == nil {
		return c, nil
	}

	if !autostart || !isLocalUnix || s.app.ServerHooks.StartDaemon == nil {
		return nil, fmt.Errorf("connect to weft server (%s): %w", addr, err)
	}

	if s.global.Verbose {
		fmt.Fprintf(s.stderr, "weft: starting local server at %s...\n", sockPath)
	}

	if _, startErr := s.app.ServerHooks.StartDaemon(ctx, ServerRunOptions{
		SocketPath: sockPath,
		Verbose:    s.global.Verbose,
	}); startErr != nil {
		return nil, fmt.Errorf("connect to weft server (%s): %v (autostart failed: %w)", addr, err, startErr)
	}

	// Retry dialing briefly while the newly started daemon binds its Unix socket.
	deadline := time.Now().Add(minDuration(timeout, 3*time.Second))
	var lastErr error
	for attempt := 0; time.Now().Before(deadline); attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c, lastErr = dialFn(ctx, addr, opts)
		if lastErr == nil {
			return c, nil
		}
		wait := 50 * time.Millisecond
		if attempt > 5 {
			wait = 100 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	if lastErr == nil {
		lastErr = err
	}
	return nil, fmt.Errorf("connect to weft server (%s) after autostart: %w", addr, lastErr)
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

// --- Output helpers ---

func (s *runState) useColor() bool {
	switch strings.ToLower(s.global.Color) {
	case "always":
		return true
	case "never":
		return false
	default:
		if s.getenv("NO_COLOR") != "" {
			return false
		}
		if f, ok := s.stdout.(*os.File); ok {
			fi, err := f.Stat()
			if err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
				return true
			}
		}
		return false
	}
}

func (s *runState) writeJSON(v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := s.stdout.Write(buf.Bytes())
	return err
}

func (s *runState) writeNDJSON(v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := s.stdout.Write(buf.Bytes())
	return err
}

func (s *runState) writeTable(headers []string, rows [][]string) error {
	tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
	if len(headers) > 0 {
		if s.useColor() {
			colored := make([]string, len(headers))
			for i, h := range headers {
				colored[i] = "\x1b[1m" + h + "\x1b[0m"
			}
			fmt.Fprintln(tw, strings.Join(colored, "\t"))
		} else {
			fmt.Fprintln(tw, strings.Join(headers, "\t"))
		}
	}
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	return tw.Flush()
}

func (s *runState) writeError(err error) {
	if s.global.JSON {
		code := "error"
		msg := err.Error()
		var rpcErr *protocol.RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code != "" {
			code = rpcErr.Code
			msg = rpcErr.Message
		} else {
			var uErr *usageError
			if errors.As(err, &uErr) {
				code = "invalid_argument"
			}
		}
		payload := map[string]any{
			"error": map[string]any{
				"code":    code,
				"message": msg,
			},
		}
		raw, _ := json.Marshal(payload)
		fmt.Fprintln(s.stderr, string(raw))
		return
	}
	fmt.Fprintf(s.stderr, "weft: %v\n", err)
}

// --- Flag & Argument Parsing ---

type flagKind int

const (
	flagBool flagKind = iota
	flagString
	flagInt
	flagFloat
	flagDuration
	flagStringSlice
)

type flagDef struct {
	name      string
	short     string
	kind      flagKind
	onBool    func(bool)
	onString  func(string)
	onInt     func(int)
	onFloat   func(float64)
	onDur     func(time.Duration)
	onSlice   func(string)
	negatable bool // allows --no-<name> for bool flags
}

type parsedFlags struct {
	positionals []string
	passthrough []string // arguments appearing after "--"
	hasDashDash bool
}

func (s *runState) globalFlagDefs() []flagDef {
	return []flagDef{
		{name: "server", short: "S", kind: flagString, onString: func(v string) { s.global.Server = v }},
		{name: "host", kind: flagString, onString: func(v string) { s.global.Server = v }},
		{name: "socket", kind: flagString, onString: func(v string) { s.global.Socket = v }},
		{name: "client", short: "C", kind: flagString, onString: func(v string) { s.global.Client = v }},
		{name: "session", short: "s", kind: flagString, onString: func(v string) { s.global.Session = v }},
		{name: "block", short: "b", kind: flagString, onString: func(v string) { s.global.Block = v }},
		{name: "window", short: "w", kind: flagString, onString: func(v string) { s.global.Window = v }},
		{name: "token", kind: flagString, onString: func(v string) { s.global.Token = v }},
		{name: "json", kind: flagBool, onBool: func(v bool) { s.global.JSON = v }},
		{name: "autostart", kind: flagBool, negatable: true, onBool: func(v bool) { s.global.Autostart = v }},
		{name: "timeout", kind: flagDuration, onDur: func(v time.Duration) { s.global.Timeout = v }},
		{name: "color", kind: flagString, onString: func(v string) { s.global.Color = v }},
		{name: "verbose", short: "v", kind: flagBool, onBool: func(v bool) { s.global.Verbose = v }},
		{name: "help", short: "h", kind: flagBool, onBool: func(v bool) { s.global.Help = v }},
	}
}

// parseCommandFlags parses both global flags and command-specific flags in any order
// before "--". Command-specific flags take precedence over global flags if a short name overlaps.
func (s *runState) parseCommandFlags(args []string, cmdDefs []flagDef) (parsedFlags, error) {
	byLong := make(map[string]flagDef)
	byShort := make(map[string]flagDef)

	for _, d := range s.globalFlagDefs() {
		byLong[d.name] = d
		if d.short != "" {
			byShort[d.short] = d
		}
	}
	for _, d := range cmdDefs {
		byLong[d.name] = d
		if d.short != "" {
			byShort[d.short] = d
		}
	}

	var out parsedFlags
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			out.hasDashDash = true
			out.passthrough = append(out.passthrough, args[i+1:]...)
			break
		}

		// Long flag: --name or --name=value or --no-name
		if strings.HasPrefix(arg, "--") && len(arg) > 2 {
			body := arg[2:]
			name := body
			hasEq := false
			eqVal := ""
			if idx := strings.IndexByte(body, '='); idx >= 0 {
				name = body[:idx]
				eqVal = body[idx+1:]
				hasEq = true
			}

			def, ok := byLong[name]
			if !ok && strings.HasPrefix(name, "no-") && !hasEq {
				base := strings.TrimPrefix(name, "no-")
				if bd, exists := byLong[base]; exists && bd.kind == flagBool && bd.negatable {
					bd.onBool(false)
					continue
				}
			}
			if !ok {
				return out, errUsage("unknown flag: --%s", name)
			}

			consumed, err := applyFlag(def, "--"+name, hasEq, eqVal, args, i)
			if err != nil {
				return out, err
			}
			i += consumed
			continue
		}

		// Short flag: -f, -f=val, -f val (not lone "-" and not negative numbers like "-5")
		if strings.HasPrefix(arg, "-") && len(arg) > 1 && !isNegativeNumber(arg) {
			body := arg[1:]
			name := body
			hasEq := false
			eqVal := ""
			if idx := strings.IndexByte(body, '='); idx >= 0 {
				name = body[:idx]
				eqVal = body[idx+1:]
				hasEq = true
			}

			// Exact single short flag match.
			if def, ok := byShort[name]; ok {
				consumed, err := applyFlag(def, "-"+name, hasEq, eqVal, args, i)
				if err != nil {
					return out, err
				}
				i += consumed
				continue
			}

			// Attached value form like -L8080:127.0.0.1:80 or -n20 or -sdev.
			if !hasEq && len(body) > 1 {
				first := body[:1]
				if def, ok := byShort[first]; ok {
					if def.kind != flagBool {
						if _, err := applyFlag(def, "-"+first, true, body[1:], args, i); err != nil {
							return out, err
						}
						continue
					}
					// Bundled bool short flags like -vh.
					allBool := true
					for _, ch := range body {
						d, ok := byShort[string(ch)]
						if !ok || d.kind != flagBool {
							allBool = false
							break
						}
					}
					if allBool {
						for _, ch := range body {
							byShort[string(ch)].onBool(true)
						}
						continue
					}
				}
			}

			return out, errUsage("unknown flag: -%s", name)
		}

		out.positionals = append(out.positionals, arg)
	}

	if s.global.Color != "" {
		switch strings.ToLower(s.global.Color) {
		case "auto", "always", "never":
		default:
			return out, errUsage("invalid --color %q (expected auto, always, or never)", s.global.Color)
		}
	}
	return out, nil
}

func isNegativeNumber(s string) bool {
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

func applyFlag(def flagDef, label string, hasEq bool, eqVal string, args []string, idx int) (int, error) {
	if def.kind == flagBool {
		if hasEq {
			v, err := strconv.ParseBool(eqVal)
			if err != nil {
				return 0, errUsage("invalid boolean value %q for %s", eqVal, label)
			}
			def.onBool(v)
			return 0, nil
		}
		def.onBool(true)
		return 0, nil
	}

	var raw string
	consumed := 0
	if hasEq {
		raw = eqVal
	} else {
		if idx+1 >= len(args) {
			return 0, errUsage("flag %s requires a value", label)
		}
		raw = args[idx+1]
		consumed = 1
	}

	switch def.kind {
	case flagString:
		def.onString(raw)
	case flagStringSlice:
		def.onSlice(raw)
	case flagInt:
		v, err := strconv.Atoi(raw)
		if err != nil {
			return 0, errUsage("invalid integer value %q for %s", raw, label)
		}
		def.onInt(v)
	case flagFloat:
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return 0, errUsage("invalid number %q for %s", raw, label)
		}
		def.onFloat(v)
	case flagDuration:
		v, err := time.ParseDuration(raw)
		if err != nil {
			return 0, errUsage("invalid duration %q for %s", raw, label)
		}
		if v <= 0 {
			return 0, errUsage("duration for %s must be positive", label)
		}
		def.onDur(v)
	}
	return consumed, nil
}

// extractLeadingCommand splits out any leading global flags before the command name
// so we know which command is being invoked, while preserving remaining args for full parsing.
func (s *runState) extractLeadingCommand(args []string) (cmd string, rest []string, err error) {
	globalByLong := make(map[string]flagDef)
	globalByShort := make(map[string]flagDef)
	for _, d := range s.globalFlagDefs() {
		globalByLong[d.name] = d
		if d.short != "" {
			globalByShort[d.short] = d
		}
	}

	i := 0
	for i < len(args) {
		arg := args[i]
		if arg == "--" {
			return "", args[i+1:], nil
		}
		if strings.HasPrefix(arg, "--") && len(arg) > 2 {
			body := arg[2:]
			name := body
			hasEq := false
			eqVal := ""
			if eq := strings.IndexByte(body, '='); eq >= 0 {
				name = body[:eq]
				eqVal = body[eq+1:]
				hasEq = true
			}
			def, ok := globalByLong[name]
			if !ok && strings.HasPrefix(name, "no-") && !hasEq {
				base := strings.TrimPrefix(name, "no-")
				if bd, exists := globalByLong[base]; exists && bd.kind == flagBool && bd.negatable {
					bd.onBool(false)
					i++
					continue
				}
			}
			if !ok {
				return "", nil, errUsage("unknown flag: --%s", name)
			}
			consumed, err := applyFlag(def, "--"+name, hasEq, eqVal, args, i)
			if err != nil {
				return "", nil, err
			}
			i += 1 + consumed
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			body := arg[1:]
			name := body
			hasEq := false
			eqVal := ""
			if eq := strings.IndexByte(body, '='); eq >= 0 {
				name = body[:eq]
				eqVal = body[eq+1:]
				hasEq = true
			}
			if def, ok := globalByShort[name]; ok {
				consumed, err := applyFlag(def, "-"+name, hasEq, eqVal, args, i)
				if err != nil {
					return "", nil, err
				}
				i += 1 + consumed
				continue
			}
			if !hasEq && len(body) > 1 {
				first := body[:1]
				if def, ok := globalByShort[first]; ok && def.kind != flagBool {
					if _, err := applyFlag(def, "-"+first, true, body[1:], args, i); err != nil {
						return "", nil, err
					}
					i++
					continue
				}
			}
			return "", nil, errUsage("unknown flag: -%s", name)
		}
		return arg, args[i+1:], nil
	}
	return "", nil, nil
}

// Run executes the Weft CLI with the provided arguments and returns a process exit code.
// It never calls os.Exit directly.
func (a *App) Run(ctx context.Context, args []string) int {
	if ctx == nil {
		ctx = context.Background()
	}
	stdin := a.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := a.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := a.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	envFn := a.Env
	if envFn == nil {
		envFn = os.Getenv
	}

	s := &runState{
		app:    a,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		env:    envFn,
		global: GlobalFlags{
			Autostart: true,
			Timeout:   10 * time.Second,
			Color:     "auto",
		},
	}

	cmd, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		s.writeError(err)
		return ExitUsage
	}

	if cmd == "" {
		if s.global.Help || len(args) == 0 {
			s.printRootHelp()
			return ExitOK
		}
		s.printRootHelp()
		return ExitOK
	}

	if s.global.Help && cmd != "help" {
		s.printCommandHelp(cmd, rest)
		return ExitOK
	}

	err = s.dispatch(ctx, cmd, rest)
	if err == nil {
		return ExitOK
	}

	var exErr *exitError
	if errors.As(err, &exErr) {
		if exErr.err != nil {
			s.writeError(exErr.err)
		}
		return exErr.code
	}

	var uErr *usageError
	if errors.As(err, &uErr) {
		s.writeError(err)
		return ExitUsage
	}

	s.writeError(err)
	return ExitError
}

func (s *runState) dispatch(ctx context.Context, cmd string, args []string) error {
	switch cmd {
	// Common commands
	case "new":
		return s.cmdNew(ctx, args)
	case "ls", "list":
		return s.cmdListSessions(ctx, args)
	case "run":
		return s.cmdRun(ctx, args)
	case "exec":
		return s.cmdExec(ctx, args)
	case "pane":
		return s.cmdPane(ctx, args)
	case "split":
		return s.cmdSplit(ctx, args)
	case "recipe":
		return s.cmdRecipe(ctx, args)
	case "import":
		return s.cmdImport(args)
	case "browser":
		return s.cmdBrowser(ctx, args)
	case "diff":
		return s.cmdDiff(ctx, args)
	case "view":
		return s.cmdView(ctx, "file", args)
	case "markdown":
		return s.cmdView(ctx, "markdown", args)
	case "do":
		return s.cmdDo(ctx, args)
	case "send":
		return s.cmdSend(ctx, args)
	case "send-key":
		return s.cmdSendKey(ctx, args)
	case "capture":
		return s.cmdCapture(ctx, args)
	case "ports":
		return s.cmdPorts(ctx, args)
	case "process", "ps":
		return s.cmdProcess(ctx, args)
	case "queue":
		return s.cmdQueue(ctx, args)
	case "close":
		return s.cmdBlockClose(ctx, args)
	case "kill":
		return s.cmdKill(ctx, args)
	case "open":
		return s.cmdOpen(ctx, args)
	case "cp":
		return s.cmdCopy(ctx, args)
	case "forward", "fwd":
		return s.cmdForward(ctx, args)

	// Layout commands
	case "focus":
		return s.cmdFocus(ctx, args)
	case "zoom":
		return s.cmdZoom(ctx, args)
	case "move":
		return s.cmdMove(ctx, args)
	case "swap":
		return s.cmdSwap(ctx, args)
	case "resize":
		return s.cmdResize(ctx, args)

	// Resource commands
	case "session":
		return s.cmdSession(ctx, args)
	case "window", "tab":
		return s.cmdWindow(ctx, args)
	case "app":
		return s.cmdApp(ctx, args)
	case "rename":
		resource, rest, err := s.extractLeadingCommand(args)
		if err != nil {
			return err
		}
		if s.global.Help && resource == "" {
			s.printCommandHelp("rename", nil)
			return nil
		}
		switch resource {
		case "tab", "window":
			return s.cmdWindowRename(ctx, rest)
		case "pane", "block":
			return s.cmdBlockRename(ctx, rest)
		case "session":
			return s.cmdSessionRename(ctx, rest)
		case "client":
			return s.cmdClientRename(ctx, rest)
		default:
			return errUsage("rename requires tab, pane, session, or client followed by [TARGET] LABEL")
		}
	case "block":
		return s.cmdBlock(ctx, args)
	case "client":
		return s.cmdClient(ctx, args)

	// Automation commands
	case "events":
		return s.cmdEvents(ctx, args)
	case "wait":
		return s.cmdWait(ctx, args)
	case "status":
		return s.cmdStatus(ctx, args)
	case "agent":
		return s.cmdAgent(ctx, args)
	case "api":
		return s.cmdAPI(ctx, args)
	case "actions":
		return s.cmdActions(ctx, args)

	// Server, config & utility commands
	case "server":
		return s.cmdServer(ctx, args)
	case "pair":
		return s.cmdPair(ctx, args)
	case "config":
		return s.cmdConfig(ctx, args)
	case "keymap":
		return s.cmdKeymap(ctx, args)
	case "hosts":
		return s.cmdHosts(ctx, args)
	case "whoami":
		return s.cmdWhoAmI(ctx, args)
	case "terminfo":
		return s.cmdTerminfo(ctx, args)
	case "completion":
		return s.cmdCompletion(ctx, args)
	case "skill":
		return s.cmdSkill(ctx, args)
	case "__internal":
		return s.cmdInternal(ctx, args)
	case "version":
		return s.cmdVersion(ctx, args)
	case "help":
		return s.cmdHelp(args)
	default:
		return errUsage("unknown command %q (run 'weft help' for usage)", cmd)
	}
}

func (s *runState) cmdHelp(args []string) error {
	if len(args) == 0 {
		s.printRootHelp()
		return nil
	}
	s.printCommandHelp(args[0], args[1:])
	return nil
}

func (s *runState) printRootHelp() {
	fmt.Fprint(s.stdout, `weft — terminal multiplexer and persistent workspace CLI

Usage:
  weft [global flags] <command> [args...]

Common Commands:
  new [NAME] [-- CMD...]        Create a new session
  ls, list                      List sessions
  run [--wait] -- CMD...        Run a command in a new window/block
  exec [--timeout-sec N] -- CMD Run a command inside an existing shell pane
  pane <run|exec|ls|split|...>  Shorthand aliases for pane operations
  split [--split=DIR] [-- CMD]  Split the focused or target block
  browser [URL]                 Open a built-in WebView browser split pane
  diff [--staged|--branch]      Open a live Git Diff split pane
  view, markdown <FILE>         Open a read-only file or Markdown split pane
  recipe <list|save|open|del>   Manage reusable multi-pane workspace recipes
  import <app> [--apply]        Import Ghostty/Kitty/Alacritty config to Lua
  do ACTION [k=v...] | --lua    Perform a server, client, or Lua action
  send [--newline|--submit] TXT Send text or queue a follow-up prompt
  send-key KEY...               Send named keys (ctrl+c, enter, up, ...)
  capture [--lines N]           Capture terminal screen or scrollback
  ports [-b BLOCK]              List TCP listening ports owned by Weft panes
  process, ps [-b BLOCK]        Inspect running process tree in a terminal block
  queue <list|clear|add>        Inspect or manage a pane's FIFO prompt queue
  close [BLOCK]                 Close a pane/block (alias of 'block close')
  kill SESSION...               Destroy one or more sessions
  open TARGET...                Open a URL or file on a client
  cp [-r] SRC DST               Copy files to/from a remote Weft server
  forward, fwd -L/-R SPEC       Forward TCP or Unix ports through Weft

Layout Commands:
  focus [TARGET | --direction]  Focus a block, window, or direction
  zoom [BLOCK] [--on|--off]     Toggle or set block zoom
  move BLOCK --beside TARGET    Move a block beside another block
  swap BLOCK_A BLOCK_B          Swap two blocks in the split tree
  resize --direction DIR        Resize a pane along a direction

Resource Commands:
  session <subcommand>          Manage sessions (new, ls, inspect, rename, move, kill)
  tab, window <subcommand>      Manage tabs (new, ls, inspect, focus, next, previous, move, rename, close)
  rename TYPE [TARGET] LABEL    Rename a tab, pane, session, or client
  app <subcommand>              Control a native desktop window (maximize, restore, minimize, fullscreen, new, close)
  block <subcommand>            Manage blocks (new, ls, inspect, focus, types, send, capture, ...)
  client <subcommand>           Manage connected clients (ls, inspect, rename)

Automation Commands:
  events [--type TYPE]          Stream live server events (NDJSON with --json)
  wait [-b|-w|-s TARGET]        Wait until a block, window, or session ends
  status STATE [MSG...]         Report explicit agent/program status (working/blocked/done/error/idle)
  agent <list|status|hooks>     Inspect coding agents or install Claude/Codex/Gemini status hooks
  api <list|describe|call>      Inspect and invoke raw Weft JSON-RPC methods
  actions [-C CLIENT]           List server, Lua, block, and client actions

Server, Config & Utility Commands:
  server <subcommand>           Manage Weft daemon (run, start, status, logs, stop, stdio, pair)
  pair <subcommand>             Pair mobile/remote devices via QR code (open, status, confirm, reject, close, ls, remove)
  config <check|reload|path>    Validate or reload Lua configuration
  keymap                        Show active keybindings, modes, and config hash
  hosts <ls|add|edit|check|remove>  Manage remote host shortcuts
  whoami                        Show caller identity, server info, and context
  terminfo <status|show|setup|install>       Inspect or install terminal info
  completion <bash|zsh|fish>    Generate shell completion script
  skill <status|show|setup|remove>  Manage agent skills and SessionStart hooks
  version                       Print CLI version and API revision
  help [COMMAND]                Show help for a command

Global Flags:
  -S, --server SERVER           Host label or address (unix://, tcp://, ws://, ssh://)
      --socket PATH             Explicit Unix socket path (overrides WEFT_SOCKET)
      --token TOKEN             Token for tcp:// and ws:// servers (or WEFT_TOKEN)
  -C, --client CLIENT           Target client ID or label
  -s, --session SESSION         Target session ID, label, or 1-based index
  -b, --block BLOCK             Target block ID, label, or 1-based index (default: $WEFT_BLOCK)
  -w, --window WINDOW           Target window ID, label, or 1-based index
      --json                    Emit structured JSON output
      --autostart               Auto-start local daemon if needed (default true; --no-autostart)
      --timeout DURATION        RPC timeout (default 10s)
      --color MODE              Color output: auto, always, never (default auto)
  -v, --verbose                 Enable verbose diagnostic output
  -h, --help                    Show help
`)
}

var commandHelpText = map[string]string{
	"rename": `Usage: weft rename <tab|pane|session|client> [TARGET] LABEL
`,
	"app": `Usage: weft [-C CLIENT] app <new|close|minimize|maximize|restore|fullscreen>

Control the native desktop window of the sole GUI client, or select one with -C or WEFT_CLIENT.
  maximize [--on|--off|--toggle]  Maximize in place (default: on)
  restore                         Undo maximization
  fullscreen [--on|--off|--toggle] Enter or exit full screen (default: toggle)
Use "weft zoom" for a pane and "weft tab" for a tab.
`,
	"new": `Usage: weft new [NAME] [--dir DIR] [--host HOST] [-- COMMAND...]

Create a new Weft session (alias of 'weft session new').

Flags:
  --label, --name NAME   Session label
  --dir, --cwd DIR       Initial working directory
  --host HOST            Host ID for initial block
  --creator NAME         Block creator name
  --cols N               Initial terminal columns
  --rows N               Initial terminal rows
`,
	"ls": `Usage: weft ls [flags]

List active Weft sessions (alias: list).
`,
	"list": `Usage: weft list [flags]

List active Weft sessions (alias: ls).
`,
	"exec": `Usage: weft exec [-b BLOCK] [--timeout-sec N] [--json] -- <command...>

Run a command synchronously inside an existing interactive shell pane and return its output and exact exit code.
`,
	"pane": `Usage: weft pane <run|exec|list|capture|split|focus|resize|rename|zoom|close|BLOCK_COMMAND> [args...]

Concise aliases for operating on terminal panes.
`,
	"ports": `Usage: weft ports [-b BLOCK] [-s SESSION] [--json]

List TCP listening ports owned by terminal block process trees on the connected Weft host.
Pass -b BLOCK (or a positional BLOCK target) to inspect only a single block.
`,
	"process": `Usage: weft process [-b BLOCK] [--json]

Inspect the live process tree running inside a terminal block (alias: ps).
`,
	"ps": `Usage: weft ps [-b BLOCK] [--json]

Alias of 'weft process'. Inspect the live process tree running inside a terminal block.
`,
	"queue": `Usage: weft queue <list|clear|add> [-b BLOCK] [TEXT...] [--now] [--json]

List, clear, or enqueue follow-up prompts on a terminal pane's FIFO prompt queue.
`,
	"close": `Usage: weft close [BLOCK]

Close a block/pane (alias of 'weft block close'). Automatically prunes the owning window when its last block closes.
`,
	"browser": `Usage: weft browser [open] [URL] [--split right|down]

Open a built-in WebView browser split pane beside the active pane.
`,
	"diff": `Usage: weft diff [DIR] [--staged|--branch] [--dir DIR] [--split right|down]

Open a live Git Diff viewer split pane beside the active pane.
`,
	"view": `Usage: weft view [open] <FILE> [--split right|down]

Open a built-in read-only file viewer split pane (auto-detects Markdown).
`,
	"markdown": `Usage: weft markdown [open] <FILE> [--split right|down]

Open a built-in Markdown preview split pane.
`,
	"recipe": `Usage: weft recipe <list|save|open|delete> [args...]

Manage reusable multi-pane workspace layout recipes.
`,
	"import": `Usage: weft import <ghostty|kitty|alacritty> [--path FILE] [--apply] [--json]

Convert an external terminal configuration into Weft Lua settings.
`,
	"run": `Usage: weft run [--wait] [--dir DIR] [--label NAME] -- COMMAND...

Run a command in a new window/block. With --wait, waits until the process exits
and returns its exit status (or JSON summary with --json).

Flags:
  --wait                 Wait for command exit and report exit status
  --dir, --cwd DIR       Working directory for the command
  --label, --name NAME   Window/block label
  --host HOST            Target host ID
  --creator NAME         Block creator name
`,
	"split": `Usage: weft split [--split=right|left|above|below|auto] [-b BLOCK] [--dir DIR] [-- COMMAND...]

Split the target or focused block.

Flags:
  --split, -d DIR        Split direction: right, left, above, below, up, down, auto (default: right)
  --ratio FLOAT          Split ratio (0.1 - 0.9)
  --dir, --cwd DIR       Working directory
  --label, --name NAME   New block label
  --host HOST            Host ID
  --creator NAME         Block creator name
  --float                Create as a floating layer instead of a tiled split
`,
	"do": `Usage: weft do ACTION [key=val ...]
       weft do --lua SCRIPT [key=val ...]

Perform an action on the server, on a connected client (-C), or run a sandboxed Lua snippet.

Flags:
  --lua SCRIPT           Execute a Lua snippet with weft.call / weft.client.queue
`,
	"send": `Usage: weft send [-b BLOCK] [--newline] [--paste] TEXT...

Write text or bracketed paste input to a terminal block. Reads stdin if no text is provided.

Flags:
  --newline              Append newline (\n) after text
  --enter                Append carriage return (\r) after text
  --paste                Wrap text in bracketed paste escape sequences
`,
	"send-key": `Usage: weft send-key [-b BLOCK] KEY...

Send one or more named keys (e.g. ctrl+c, enter, escape, up, ctrl+a) to a terminal block.
`,
	"capture": `Usage: weft capture [-b BLOCK] [--trim] [--format text|ansi|html] [--scrollback] [--lines N]

Capture terminal screen or scrollback output from a block.

Flags:
  --format FMT           Output format: text, plain, ansi, html, vt, json (default: text)
  --ansi                 Shorthand for --format ansi
  --scrollback           Include scrollback history
  --lines N              Maximum number of lines to capture
  --trim                 Trim trailing empty lines and whitespace
`,
	"kill": `Usage: weft kill SESSION...

Destroy one or more Weft sessions.
`,
	"open": `Usage: weft open TARGET...

Open one or more URLs or file paths via a connected Weft client (or locally with --local).

Flags:
  --local                Open directly on the local machine instead of via a connected client
`,
	"cp": `Usage: weft cp [-r] SRC DST

Copy files or directories between the local machine and a remote Weft server.
Remote paths use HOST:PATH (where HOST is a configured host label or server address).

Flags:
  -r, --recursive        Copy directories recursively
`,
	"forward": `Usage: weft forward (-L [bind:]port:target | -R [bind:]port:target)...

Forward local (-L) or remote (-R) TCP/Unix ports over a Weft connection (alias: fwd).

Flags:
  -L SPEC                Local forward: [bind_host:]local_port:remote_host:remote_port
  -R SPEC                Remote forward: [bind_host:]remote_port:local_host:local_port
`,
	"fwd": `Usage: weft fwd (-L [bind:]port:target | -R [bind:]port:target)...

Alias of 'weft forward'.
`,
	"focus": `Usage: weft focus [TARGET | --direction left|right|up|down|next|prev | --back]

Focus a specific block or window, move focus in a direction, or step back in focus history.

Flags:
  --direction, -d DIR    Directional focus: left, right, up, down, next, prev
  --back                 Focus previous entry in focus history
`,
	"zoom": `Usage: weft zoom [BLOCK] [--on | --off | --toggle]

Toggle or explicitly enable/disable zoom on a block.

Flags:
  --on                   Ensure block is zoomed
  --off                  Ensure block is unzoomed
  --toggle               Toggle zoom state (default)
`,
	"move": `Usage: weft move BLOCK --beside TARGET --split=right|left|above|below

Move a block beside another block, to another window, or to a floating layer.

Flags:
  --beside TARGET        Target block to place beside
  --split DIR            Placement relative to target: right, left, above, below
  --window WINDOW        Target window ID or label
  --float                Convert block to a floating layer
`,
	"swap": `Usage: weft swap BLOCK_A BLOCK_B

Swap the layout positions of two blocks.
`,
	"resize": `Usage: weft resize [-b BLOCK] --direction left|right|up|down [--amount N | --delta F | --ratio F]

Resize a pane in the split tree.

Flags:
  --direction, -d DIR    Resize direction: left, right, up, down
  --amount N             Adjustment step in percentage points (default: 5)
  --delta FLOAT          Explicit normalized delta (-0.5 to 0.5)
  --ratio FLOAT          Explicit split ratio (0.1 to 0.9)
`,
	"session": `Usage: weft session <subcommand> [args...]

Subcommands:
  new [NAME] [-- CMD...]   Create a new session
  ls, list                 List sessions
  inspect [SESSION]        Show full session view
  rename [SESSION] LABEL   Rename a session
  move [SESSION] --index N | --before SESSION | --after SESSION
                           Reorder a session. The first index is 1.
  kill SESSION...          Destroy one or more sessions
  undo-close               Undo the last closed block/window in the session
`,
	"window": `Usage: weft window <subcommand> [args...]  (alias: weft tab)

Subcommands:
  new [NAME] [-- CMD...]   Create a tab (-c DIR, --env NAME=VALUE, --focus or --no-focus)
  ls, list                 List windows in the session
  inspect [WINDOW]         Inspect a window
  focus [WINDOW]           Focus a window (--next / --prev supported)
  move [WINDOW] [--to SESSION [--focus]] [--index N | --before TAB | --after TAB]
                           Move a tab. The first index is 1.
  rename [WINDOW] LABEL    Rename a tab (default: caller's tab, then active tab)
  next, previous           Cycle through tabs
  close [WINDOW]           Close a window
`,
	"block": `Usage: weft block <subcommand> [args...]

Subcommands:
  new [--creator TYPE]     Create a new block
  ls, list                 List blocks in the session
  inspect [BLOCK]          Inspect a block
  focus [BLOCK]            Focus a block
  types                    List available block creator types
  send [flags] TEXT...     Send text to a block
  send-key [flags] KEY...  Send named keys to a block
  capture [flags]          Capture block terminal output
  zoom [BLOCK] [flags]     Zoom or unzoom a block
  move BLOCK [flags]       Move a block
  swap BLOCK_A BLOCK_B     Swap two blocks
  stream [BLOCK]           Stream live terminal mirror output
  call [BLOCK] METHOD ...  Call a block-scoped RPC method
  rename [BLOCK] LABEL     Rename a block
  close [BLOCK]            Close a block
`,
	"client": `Usage: weft client <subcommand> [args...]

Subcommands:
  ls, list [-q] [--short]  List clients or print just their IDs with -q
  inspect [CLIENT]         Inspect a connected client
  rename [CLIENT] LABEL    Set a client's label
`,
	"events": `Usage: weft events [-s SESSION] [--type TYPE] [--json]

Stream live server events. Emits NDJSON lines when --json is set.

Flags:
  --type, --filter TYPE    Filter events by type (repeatable or comma-separated)
`,
	"wait": `Usage: weft wait [-b BLOCK | -w WINDOW | -s SESSION] [--status STATE] [--timeout DUR]

Wait until a target block exits, a window/session closes, or a block reaches a program status.

Flags:
  --status STATE           Wait for OSC 7501 status (e.g. done,blocked,error,idle)
`,
	"status": `Usage: weft status <working|blocked|done|error|idle|clear> [message...] [flags]

Report explicit agent/program status to the current Weft terminal block.
Uses server RPC when WEFT_SOCKET and WEFT_BLOCK are set; otherwise emits OSC 7501.

Flags:
  -a, --agent NAME         Agent identifier (claude, codex, gemini, opencode, aider, goose, amp, cursor)
  -l, --label LABEL        Display label override
  -p, --progress VALUE     Progress percentage (0..100 or 0..1)
      --osc                Always emit raw OSC 7501 sequence to stdout
`,
	"agent": `Usage: weft agent <subcommand> [args...]

Inspect supported AI coding agents, list live agent statuses, or manage native hooks.

Subcommands:
  list, ls                                       List all supported coding agents
  status                                         Show active coding agents across all sessions
  hooks print <claude|codex|gemini>              Print hook config snippet for an agent
  hooks install <claude|codex|gemini|all>        Idempotently merge Weft hooks into agent config
  hooks uninstall <claude|codex|gemini|all>      Remove Weft hooks without touching user hooks
  hooks status|doctor [claude|codex|gemini|all]  Verify hook installation and weft PATH
`,
	"api": `Usage: weft api <subcommand> [args...]

Subcommands:
  list, ls                                 List server JSON-RPC methods
  describe METHOD                          Describe a JSON-RPC method and its schemas
  call [-s SESSION] METHOD [k=v... | JSON] Invoke a raw JSON-RPC method
`,
	"actions": `Usage: weft actions [-C CLIENT]

List server, Lua config, block, and client actions.
`,
	"server": `Usage: weft server <subcommand> [args...]

Subcommands:
  run [flags]              Run the Weft server in the foreground
  start [flags]            Start the Weft server daemon in the background
  status                   Check server health and counters
  logs [-n N]              Display recent server log lines
  stop [--if-idle]         Stop the running Weft server
  stdio                    Bridge control/data traffic over stdin/stdout
  pair <subcommand>        Alias of 'weft pair'

Flags of run and start:
  --ws ADDRESS             Listen for WebSocket clients, such as 0.0.0.0:7502
  --tcp ADDRESS            Listen for TCP clients
  --token TOKEN            Token those clients may use (or WEFT_TOKEN). Without it, only paired devices can connect.
  --allow-origin ORIGIN    Let web pages from ORIGIN connect, such as https://weft.example.com
                           (repeatable, or WEFT_ALLOW_ORIGIN with commas between origins)
  --config PATH            Configuration file
`,
	"pair": `Usage: weft pair <subcommand> [args...]

Subcommands:
  open [--ttl 5m]          Open a pairing window and display a scannable QR code
  status                   Show pairing window state, pending request, and paired count
  confirm [REQUEST_ID]     Approve a pending device pairing request
  reject [REQUEST_ID]      Reject a pending device pairing request
  close                    Close any open pairing window
  ls, list                 List paired devices
  remove, rm DEVICE_ID     Revoke a paired device token and disconnect its sessions
`,
	"config": `Usage: weft config <subcommand> [args...]

Subcommands:
  init [--force] [PATH]    Write a starter init.lua configuration file
  get [KEY]                Print evaluated Lua settings (all or one key)
  check [PATH]             Validate Lua configuration file (alias: validate)
  reload                   Reload configuration on the running Weft server
  path                     Print the active configuration file path
`,
	"keymap": `Usage: weft keymap [--config PATH] [--mode MODE]

Display active keybindings, modes, config path, existence, generation, and SHA-256 hash.

Flags:
  --config PATH            Path to init.lua (default: standard Weft config path)
  --mode MODE              Filter bindings to a specific mode
`,
	"hosts": `Usage: weft hosts <subcommand> [args...]

Subcommands:
  ls, list                 List saved remote hosts
  add LABEL ADDRESS        Add or update a host shortcut in hosts.list
  edit LABEL [--label NEW] [--endpoint ADDRESS]  Update a saved host
  check [LABEL...]         Check selected or all hosts without starting a local daemon
  remove LABEL_OR_ID       Remove a host shortcut from hosts.list
`,
	"whoami": `Usage: weft whoami [flags]

Display caller identity, server endpoint, PID, version, and current session/window/block context.
`,
	"terminfo": `Usage: weft terminfo <status|show|setup|install>

Inspect or install the Weft terminal type definition (xterm-256color).
`,
	"completion": `Usage: weft completion <bash|zsh|fish>

Generate shell completion scripts for bash, zsh, or fish.
`,
	"skill": `Usage: weft skill <status|show|setup|remove> [flags]

Install the guide for detected agents and add a SessionStart hook for Claude Code and Codex.
OpenCode, Pi and Codex share one skill file. Removing it affects all three.
Use "weft skill show" to read the guide shipped with this CLI.

  --agent NAME          Select claude, codex, opencode or pi (repeatable)
  --dry-run             Preview changes without writing files
  --project             Use project skills and Claude settings.local.json (Codex hooks are user-only)
  --session-naming      Suggest naming sessions on startup (setup only, default off, use =false to disable)
  --force               Replace a conflicting skill on setup
  --dir DIR             Manage only DIR/SKILL.md (also WEFT_SKILL_DIR), without hooks
`,
	"version": `Usage: weft version [flags]

Print CLI version, commit, build timestamp, API revision, and Go runtime version.
`,
}

func (s *runState) printCommandHelp(cmd string, _ []string) {
	if cmd == "tab" {
		cmd = "window"
	}
	if txt, ok := commandHelpText[cmd]; ok {
		fmt.Fprint(s.stdout, txt)
		return
	}
	s.printRootHelp()
}

// parseKeyValueArgs parses CLI key=value pairs (or a single JSON object) into a map[string]any.
func parseKeyValueArgs(args []string, jsonParams string) (map[string]any, error) {
	out := make(map[string]any)
	if strings.TrimSpace(jsonParams) != "" {
		if err := json.Unmarshal([]byte(jsonParams), &out); err != nil {
			return nil, errUsage("invalid --json-params JSON: %v", err)
		}
	}
	for _, arg := range args {
		trimmed := strings.TrimSpace(arg)
		if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") && !strings.Contains(trimmed, "=") {
			var obj map[string]any
			if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
				return nil, errUsage("invalid JSON params %q: %v", arg, err)
			}
			for k, v := range obj {
				out[k] = v
			}
			continue
		}
		eq := strings.IndexByte(arg, '=')
		if eq <= 0 {
			return nil, errUsage("expected key=value argument, got %q", arg)
		}
		key := arg[:eq]
		rawVal := arg[eq+1:]
		out[key] = parseTypedValue(rawVal)
	}
	return out, nil
}

func parseTypedValue(raw string) any {
	if raw == "" {
		return ""
	}
	if raw == "true" {
		return true
	}
	if raw == "false" {
		return false
	}
	if raw == "null" {
		return nil
	}
	if i, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return int(i)
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return f
	}
	if (strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}")) ||
		(strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]")) ||
		(strings.HasPrefix(raw, "\"") && strings.HasSuffix(raw, "\"")) {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err == nil {
			return v
		}
	}
	return raw
}
