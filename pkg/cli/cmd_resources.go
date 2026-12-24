package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// --- weft session ---

func (s *runState) cmdSession(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("session", nil)
		return nil
	}

	switch sub {
	case "new":
		return s.cmdNew(ctx, rest)
	case "ls", "list":
		return s.cmdListSessions(ctx, rest)
	case "inspect":
		return s.cmdSessionInspect(ctx, rest)
	case "rename":
		return s.cmdSessionRename(ctx, rest)
	case "move":
		return s.cmdSessionMove(ctx, rest)
	case "kill":
		return s.cmdKill(ctx, rest)
	case "undo-close":
		return s.cmdSessionUndoClose(ctx, rest)
	default:
		return errUsage("unknown session subcommand %q (expected new, ls, inspect, rename, move, kill)", sub)
	}
}

func (s *runState) cmdSessionInspect(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("session", nil)
		return nil
	}
	target := ""
	if len(parsed.positionals) > 1 {
		return errUsage("session inspect accepts at most one SESSION argument")
	}
	if len(parsed.positionals) == 1 {
		target = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	sessID, err := s.resolveSessionID(ctx, c, target)
	if err != nil {
		return err
	}
	view, err := c.ViewSession(ctx, sessID)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}

	label := view.Label
	if label == "" {
		label = "-"
	}
	fmt.Fprintf(s.stdout, "Session:  %s\n", view.SessionID)
	fmt.Fprintf(s.stdout, "Label:    %s\n", label)
	fmt.Fprintf(s.stdout, "Revision: %d\n", view.Revision)
	fmt.Fprintf(s.stdout, "Windows:  %d\n", len(view.Windows))
	if len(view.Windows) > 0 {
		fmt.Fprintln(s.stdout)
		rows := make([][]string, 0, len(view.Windows))
		for i, w := range view.Windows {
			active := ""
			if w.WindowID == view.ActiveWindowID {
				active = "*"
			}
			wLabel := w.Label
			if wLabel == "" {
				wLabel = "-"
			}
			rows = append(rows, []string{
				strconv.Itoa(i + 1),
				active,
				shortID(w.WindowID),
				wLabel,
				strconv.Itoa(len(blocksInWindow(&w))),
				shortID(w.FocusedBlockID),
			})
		}
		return s.writeTable([]string{"#", "ACTIVE", "WINDOW", "LABEL", "BLOCKS", "FOCUSED"}, rows)
	}
	return nil
}

func (s *runState) cmdSessionRename(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("session", nil)
		return nil
	}
	var target, label string
	switch len(parsed.positionals) {
	case 1:
		label = parsed.positionals[0]
	case 2:
		target = parsed.positionals[0]
		label = parsed.positionals[1]
	default:
		return errUsage("session rename requires [SESSION] NEW_LABEL")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	sessID, err := s.resolveSessionID(ctx, c, target)
	if err != nil {
		return err
	}
	view, err := c.RenameSession(ctx, sessID, label)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintf(s.stdout, "renamed %s -> %s\n", shortID(sessID), label)
	return nil
}

// Named positions use one-based indexes. Legacy positional indexes remain zero-based.
type movePosition struct {
	kind, value string
}

func (s *runState) parseMove(args []string, window bool) (target string, pos movePosition, dest string, focus bool, err error) {
	var count, destCount int
	var flags []flagDef
	for _, name := range []string{"before", "after", "index"} {
		flags = append(flags, flagDef{name: name, kind: flagString, onString: func(v string) { count++; pos = movePosition{name, v} }})
	}
	if window {
		for _, name := range []string{"to", "to-session"} {
			flags = append(flags, flagDef{name: name, kind: flagString, onString: func(v string) { destCount++; dest = v; focus = name == "to-session" || focus }})
		}
		flags = append(flags, flagDef{name: "focus", kind: flagBool, onBool: func(v bool) { focus = v }})
	}
	parsed, err := s.parseCommandFlags(args, flags)
	if err != nil || s.global.Help {
		return
	}
	values := parsed.positionals
	if count == 0 && dest == "" && len(values) > 0 {
		pos = movePosition{"legacy", values[len(values)-1]}
		values = values[:len(values)-1]
	}
	switch {
	case destCount > 1 || (destCount == 1 && dest == ""):
		err = errUsage("specify exactly one destination session")
	case focus && dest == "":
		err = errUsage("--focus requires a destination session")
	case count > 1 || (count == 1 && pos.value == "") || (dest == "" && pos.kind == ""):
		err = errUsage("specify one position with --index N, --before TARGET or --after TARGET")
	case len(values) > 1 || parsed.hasDashDash:
		err = errUsage("move accepts at most one target")
	case pos.kind == "legacy" || pos.kind == "index":
		_, err = pos.parseIndex()
	}
	if len(values) == 1 {
		target = values[0]
	}
	return
}

func (p movePosition) parseIndex() (int, error) {
	n, err := strconv.Atoi(p.value)
	if err != nil || n < 0 || (p.kind == "index" && n == 0) {
		return 0, errUsage("invalid index %q", p.value)
	}
	if p.kind == "index" {
		n--
	}
	return n, nil
}

func (p movePosition) index(ids []string, moving string, match func(string) (string, error)) (int, error) {
	switch p.kind {
	case "":
		return len(ids), nil
	case "legacy", "index":
		return p.parseIndex()
	default:
		anchor, err := match(p.value)
		if err != nil {
			return 0, err
		}
		if anchor == moving {
			return 0, errUsage("cannot position a target relative to itself")
		}
		i := 0
		for _, id := range ids {
			if id == anchor {
				if p.kind == "after" {
					i++
				}
				return i, nil
			}
			if id != moving {
				i++
			}
		}
		return 0, fmt.Errorf("unknown position %q", p.value)
	}
}

func (s *runState) cmdSessionMove(ctx context.Context, args []string) error {
	target, pos, _, _, err := s.parseMove(args, false)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("session", nil)
		return nil
	}
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	sessID, err := s.resolveSessionID(ctx, c, target)
	if err != nil {
		return err
	}
	sessions, err := c.ListSessions(ctx)
	if err != nil {
		return err
	}
	ids := make([]string, len(sessions))
	for i, sess := range sessions {
		ids[i] = sess.SessionID
	}
	index, err := pos.index(ids, sessID, func(query string) (string, error) { return matchSessionSummary(sessions, query) })
	if err != nil {
		return err
	}
	view, err := c.MoveSession(ctx, sessID, index)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintf(s.stdout, "moved %s to index %d\n", shortID(sessID), index)
	return nil
}

func (s *runState) cmdSessionUndoClose(ctx context.Context, args []string) error {
	if _, err := s.parseCommandFlags(args, nil); err != nil {
		return err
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
	view, err := c.UndoClose(ctx, sessID)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintf(s.stdout, "restored in %s\n", shortID(sessID))
	return nil
}

// --- weft window ---

func (s *runState) cmdWindow(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
	}

	switch sub {
	case "new":
		return s.cmdWindowNew(ctx, rest)
	case "ls", "list":
		return s.cmdWindowList(ctx, rest)
	case "inspect":
		return s.cmdWindowInspect(ctx, rest)
	case "focus", "goto":
		return s.cmdWindowFocus(ctx, rest)
	case "next":
		return s.cmdWindowFocus(ctx, append([]string{"--next"}, rest...))
	case "previous", "prev":
		return s.cmdWindowFocus(ctx, append([]string{"--prev"}, rest...))
	case "move":
		return s.cmdWindowMove(ctx, rest)
	case "rename":
		return s.cmdWindowRename(ctx, rest)
	case "close", "kill":
		return s.cmdWindowClose(ctx, rest)
	default:
		return errUsage("unknown window subcommand %q (expected new, ls, inspect, focus, move, rename, close)", sub)
	}
}

func (s *runState) cmdWindowNew(ctx context.Context, args []string) error {
	var params client.NewWindowParams
	var noFocus bool
	var env []string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "label", kind: flagString, onString: func(v string) { params.Label = v }},
		{name: "name", kind: flagString, onString: func(v string) { params.Label = v }},
		{name: "dir", kind: flagString, onString: func(v string) { params.Dir = v }},
		{name: "cwd", short: "c", kind: flagString, onString: func(v string) { params.Dir = v }},
		{name: "focus", kind: flagBool, onBool: func(v bool) { noFocus = !v }},
		{name: "env", kind: flagString, onString: func(v string) { env = append(env, v) }},
		{name: "host", kind: flagString, onString: func(v string) { params.HostID = v }},
		{name: "creator", kind: flagString, onString: func(v string) { params.Creator = v }},
		{name: "no-focus", kind: flagBool, onBool: func(v bool) { noFocus = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
	}
	for _, pair := range env {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return errUsage("--env requires NAME=VALUE")
		}
		if params.Env == nil {
			params.Env = make(map[string]string)
		}
		params.Env[key] = value
	}
	if noFocus {
		f := false
		params.Focus = &f
	}
	if len(parsed.positionals) > 0 && params.Label == "" {
		params.Label = parsed.positionals[0]
		if len(parsed.positionals) > 1 {
			return errUsage("unexpected extra argument %q (use '--' before command)", parsed.positionals[1])
		}
	} else if len(parsed.positionals) > 0 {
		return errUsage("unexpected positional argument %q", parsed.positionals[0])
	}
	if len(parsed.passthrough) > 0 {
		params.Command = parsed.passthrough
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
	win, err := c.NewWindow(ctx, sessID, params)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(win)
	}
	fmt.Fprintln(s.stdout, win.WindowID)
	return nil
}

func (s *runState) cmdWindowList(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("window ls takes no positional arguments")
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
	view, err := c.ViewSession(ctx, sessID)
	if err != nil {
		return err
	}
	windows := view.Windows
	if windows == nil {
		windows = []protocol.WindowView{}
	}
	if s.global.JSON {
		return s.writeJSON(windows)
	}
	if len(windows) == 0 {
		fmt.Fprintln(s.stdout, "No windows.")
		return nil
	}
	rows := make([][]string, 0, len(windows))
	for i, w := range windows {
		active := ""
		if w.WindowID == view.ActiveWindowID {
			active = "*"
		}
		label := w.Label
		if label == "" {
			label = "-"
		}
		rows = append(rows, []string{
			strconv.Itoa(i + 1),
			active,
			shortID(w.WindowID),
			label,
			strconv.Itoa(len(blocksInWindow(&w))),
			shortID(w.FocusedBlockID),
		})
	}
	return s.writeTable([]string{"#", "ACTIVE", "ID", "LABEL", "BLOCKS", "FOCUSED"}, rows)
}

func (s *runState) cmdWindowInspect(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
	}
	target := ""
	if len(parsed.positionals) > 1 {
		return errUsage("window inspect accepts at most one WINDOW argument")
	}
	if len(parsed.positionals) == 1 {
		target = parsed.positionals[0]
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
	_, win, err := s.resolveWindow(ctx, c, sessID, target)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(win)
	}
	label := win.Label
	if label == "" {
		label = "-"
	}
	fmt.Fprintf(s.stdout, "Window:  %s\n", win.WindowID)
	fmt.Fprintf(s.stdout, "Label:   %s\n", label)
	fmt.Fprintf(s.stdout, "Focused: %s\n", win.FocusedBlockID)
	if win.ZoomedBlockID != "" {
		fmt.Fprintf(s.stdout, "Zoomed:  %s\n", win.ZoomedBlockID)
	}
	fmt.Fprintf(s.stdout, "Layers:  %d\n", len(win.Layers))
	fmt.Fprintf(s.stdout, "Blocks:  %d\n", len(blocksInWindow(win)))
	return nil
}

func (s *runState) cmdWindowFocus(ctx context.Context, args []string) error {
	var nextFlag, prevFlag bool
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "next", kind: flagBool, onBool: func(v bool) { nextFlag = v }},
		{name: "prev", kind: flagBool, onBool: func(v bool) { prevFlag = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
	}
	if nextFlag && prevFlag || (nextFlag || prevFlag) && len(parsed.positionals) != 0 {
		return errUsage("choose one window or one direction")
	}
	if !nextFlag && !prevFlag && len(parsed.positionals) > 1 {
		return errUsage("window focus accepts at most one WINDOW argument")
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

	var view *protocol.SessionView
	if nextFlag {
		view, err = c.FocusNextWindow(ctx, sessID)
	} else if prevFlag {
		view, err = c.FocusPrevWindow(ctx, sessID)
	} else {
		target := ""
		if len(parsed.positionals) == 1 {
			target = parsed.positionals[0]
		}
		_, win, wErr := s.resolveWindow(ctx, c, sessID, target)
		if wErr != nil {
			return wErr
		}
		view, err = c.FocusWindow(ctx, sessID, win.WindowID)
	}
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintln(s.stdout, view.ActiveWindowID)
	return nil
}

func (s *runState) cmdWindowMove(ctx context.Context, args []string) error {
	target, pos, dest, focus, err := s.parseMove(args, true)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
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
	order, win, err := s.resolveWindow(ctx, c, sessID, target)
	if err != nil {
		return err
	}
	if dest != "" {
		dst, err := s.resolveSessionID(ctx, c, dest)
		if err != nil {
			return err
		}
		if dst == sessID {
			return errUsage("destination is the current session")
		}
		order, err = c.ViewSession(ctx, dst)
		if err != nil {
			return err
		}
	}
	ids := make([]string, len(order.Windows))
	for i, w := range order.Windows {
		ids[i] = w.WindowID
	}
	index, err := pos.index(ids, win.WindowID, func(query string) (string, error) {
		w, err := matchWindowInView(order, query)
		if err != nil {
			return "", err
		}
		return w.WindowID, nil
	})
	if err != nil {
		return err
	}
	if dest != "" {
		view, err := c.TransferWindowAt(ctx, sessID, win.WindowID, order.SessionID, index, focus)
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(view)
		}
		fmt.Fprintf(s.stdout, "transferred %s -> %s\n", shortID(win.WindowID), shortID(order.SessionID))
		return nil
	}
	view, err := c.MoveWindow(ctx, sessID, win.WindowID, index)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintf(s.stdout, "moved %s to index %d\n", shortID(win.WindowID), index)
	return nil
}

func (s *runState) cmdWindowRename(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
	}
	var targetWin, label string
	switch len(parsed.positionals) {
	case 1:
		label = parsed.positionals[0]
	case 2:
		targetWin = parsed.positionals[0]
		label = parsed.positionals[1]
	default:
		return errUsage("window rename requires [WINDOW] NEW_LABEL")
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
	_, win, err := s.resolveWindow(ctx, c, sessID, targetWin)
	if err != nil {
		return err
	}
	updated, err := c.RenameWindow(ctx, sessID, win.WindowID, label)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(updated)
	}
	fmt.Fprintf(s.stdout, "renamed %s -> %s\n", shortID(win.WindowID), label)
	return nil
}

func (s *runState) cmdWindowClose(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("window", nil)
		return nil
	}
	targetWin := ""
	if len(parsed.positionals) > 1 {
		return errUsage("window close accepts at most one WINDOW argument")
	}
	if len(parsed.positionals) == 1 {
		targetWin = parsed.positionals[0]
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
	_, win, err := s.resolveWindow(ctx, c, sessID, targetWin)
	if err != nil {
		return err
	}
	if err := c.CloseWindow(ctx, sessID, win.WindowID); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"closed": win.WindowID})
	}
	fmt.Fprintf(s.stdout, "closed %s\n", win.WindowID)
	return nil
}

// --- weft block ---

func (s *runState) cmdBlock(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}

	switch sub {
	case "new":
		return s.cmdBlockNew(ctx, rest)
	case "ls", "list":
		return s.cmdBlockList(ctx, rest)
	case "inspect", "info":
		return s.cmdBlockInspect(ctx, rest)
	case "focus":
		return s.cmdFocus(ctx, rest)
	case "types":
		return s.cmdBlockTypes(ctx, rest)
	case "send":
		return s.cmdSend(ctx, rest)
	case "send-key":
		return s.cmdSendKey(ctx, rest)
	case "capture":
		return s.cmdCapture(ctx, rest)
	case "zoom":
		return s.cmdZoom(ctx, rest)
	case "move":
		return s.cmdMove(ctx, rest)
	case "swap":
		return s.cmdSwap(ctx, rest)
	case "stream":
		return s.cmdBlockStream(ctx, rest)
	case "call":
		return s.cmdBlockCall(ctx, rest)
	case "rename":
		return s.cmdBlockRename(ctx, rest)
	case "close", "kill":
		return s.cmdBlockClose(ctx, rest)
	default:
		return errUsage("unknown block subcommand %q", sub)
	}
}

func (s *runState) cmdBlockNew(ctx context.Context, args []string) error {
	var params client.NewBlockParams
	var jsonArgs string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "creator", kind: flagString, onString: func(v string) { params.Creator = v }},
		{name: "type", kind: flagString, onString: func(v string) { params.Creator = v }},
		{name: "flavor", kind: flagString, onString: func(v string) { params.Flavor = v }},
		{name: "label", kind: flagString, onString: func(v string) { params.Label = v }},
		{name: "name", kind: flagString, onString: func(v string) { params.Label = v }},
		{name: "dir", kind: flagString, onString: func(v string) { params.Dir = v }},
		{name: "cwd", kind: flagString, onString: func(v string) { params.Dir = v }},
		{name: "host", kind: flagString, onString: func(v string) { params.HostID = v }},
		{name: "axis", kind: flagString, onString: func(v string) { params.Axis = v }},
		{name: "cols", kind: flagInt, onInt: func(v int) { params.Cols = v }},
		{name: "rows", kind: flagInt, onInt: func(v int) { params.Rows = v }},
		{name: "json-params", kind: flagString, onString: func(v string) { jsonArgs = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	if jsonArgs != "" || len(parsed.positionals) > 0 {
		kv, err := parseKeyValueArgs(parsed.positionals, jsonArgs)
		if err != nil {
			return err
		}
		if len(kv) > 0 {
			params.Args = kv
		}
	}
	if len(parsed.passthrough) > 0 {
		params.Command = parsed.passthrough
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
	if s.global.Window != "" {
		if _, win, err := s.resolveWindow(ctx, c, sessID, s.global.Window); err == nil && win != nil {
			params.WindowID = win.WindowID
		}
	}
	if s.global.Block != "" {
		if blk, err := s.resolveBlockInSession(ctx, c, sessID, s.global.Block); err == nil && blk != nil {
			params.TargetBlockID = blk.Block.BlockID
			if params.WindowID == "" {
				params.WindowID = blk.WindowID
			}
		}
	}

	blk, err := c.NewBlock(ctx, sessID, params)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(blk)
	}
	fmt.Fprintln(s.stdout, blk.BlockID)
	return nil
}

func (s *runState) cmdBlockList(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("block ls takes no positional arguments")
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
	blocks, err := c.ListBlocks(ctx, sessID)
	if err != nil {
		return err
	}
	if blocks == nil {
		blocks = []protocol.BlockView{}
	}
	if s.global.JSON {
		return s.writeJSON(blocks)
	}
	if len(blocks) == 0 {
		fmt.Fprintln(s.stdout, "No blocks.")
		return nil
	}
	rows := make([][]string, 0, len(blocks))
	for _, b := range blocks {
		label := b.Label
		if label == "" {
			label = "-"
		}
		flavor := b.Flavor
		if flavor == "" {
			flavor = b.CreatorName
		}
		if flavor == "" {
			flavor = "terminal"
		}
		status := "running"
		if b.Exited {
			if b.ExitCode != nil {
				status = fmt.Sprintf("exited(%d)", *b.ExitCode)
			} else {
				status = "exited"
			}
		} else if b.Status != nil && b.Status.State != "" {
			status = b.Status.State
		}
		title := b.Title
		if title == "" {
			title = b.Pwd
		}
		if title == "" {
			title = "-"
		}
		rows = append(rows, []string{
			shortID(b.BlockID),
			label,
			flavor,
			status,
			title,
		})
	}
	return s.writeTable([]string{"ID", "LABEL", "TYPE", "STATUS", "TITLE/PWD"}, rows)
}

func (s *runState) cmdBlockInspect(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	target := ""
	if len(parsed.positionals) > 1 {
		return errUsage("block inspect accepts at most one BLOCK argument")
	}
	if len(parsed.positionals) == 1 {
		target = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveBlock(ctx, c, target)
	if err != nil {
		return err
	}
	blk, err := c.DescribeBlock(ctx, resolved.SessionID, resolved.Block.BlockID)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(blk)
	}
	fmt.Fprintf(s.stdout, "Block:   %s\n", blk.BlockID)
	if blk.Label != "" {
		fmt.Fprintf(s.stdout, "Label:   %s\n", blk.Label)
	}
	if blk.Flavor != "" {
		fmt.Fprintf(s.stdout, "Flavor:  %s\n", blk.Flavor)
	}
	if blk.Title != "" {
		fmt.Fprintf(s.stdout, "Title:   %s\n", blk.Title)
	}
	if blk.Pwd != "" {
		fmt.Fprintf(s.stdout, "Pwd:     %s\n", blk.Pwd)
	}
	if blk.Cols > 0 || blk.Rows > 0 {
		fmt.Fprintf(s.stdout, "Size:    %dx%d\n", blk.Cols, blk.Rows)
	}
	if blk.Exited {
		if blk.ExitCode != nil {
			fmt.Fprintf(s.stdout, "Exited:  true (code %d)\n", *blk.ExitCode)
		} else {
			fmt.Fprintln(s.stdout, "Exited:  true")
		}
	}
	if blk.Status != nil && blk.Status.State != "" {
		fmt.Fprintf(s.stdout, "Status:  %s", blk.Status.State)
		if blk.Status.Message != "" {
			fmt.Fprintf(s.stdout, " (%s)", blk.Status.Message)
		}
		fmt.Fprintln(s.stdout)
	}
	return nil
}

func (s *runState) cmdBlockTypes(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("block types takes no positional arguments")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	types, err := c.BlockTypes(ctx)
	if err != nil {
		return err
	}
	if types == nil {
		types = []protocol.BlockCreatorInfo{}
	}
	if s.global.JSON {
		return s.writeJSON(types)
	}
	if len(types) == 0 {
		fmt.Fprintln(s.stdout, "No block types registered.")
		return nil
	}
	rows := make([][]string, 0, len(types))
	for _, t := range types {
		flavor := t.Flavor
		if flavor == "" {
			flavor = "-"
		}
		desc := t.Description
		if desc == "" {
			desc = "-"
		}
		rows = append(rows, []string{t.Name, flavor, desc})
	}
	return s.writeTable([]string{"NAME", "FLAVOR", "DESCRIPTION"}, rows)
}

func (s *runState) cmdBlockStream(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	target := ""
	if len(parsed.positionals) > 1 {
		return errUsage("block stream accepts at most one BLOCK argument")
	}
	if len(parsed.positionals) == 1 {
		target = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveBlock(ctx, c, target)
	if err != nil {
		return err
	}
	mirror, err := c.OpenMirror(ctx, resolved.Block.BlockID)
	if err != nil {
		return err
	}
	defer mirror.Close()

	go func() {
		<-ctx.Done()
		_ = mirror.Close()
	}()

	_, err = io.Copy(s.stdout, mirror)
	if err != nil && !errors.Is(err, io.EOF) && ctx.Err() == nil {
		return err
	}
	return nil
}

func (s *runState) cmdBlockCall(ctx context.Context, args []string) error {
	var jsonParams string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "json-params", kind: flagString, onString: func(v string) { jsonParams = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	if len(parsed.positionals) == 0 {
		return errUsage("block call requires [BLOCK] METHOD [key=val ...]")
	}

	var blkTarget, method string
	var paramArgs []string
	// If -b is set or first arg contains '.' (RPC method name like terminal.pwd), treat first arg as method.
	if s.global.Block != "" || (strings.Contains(parsed.positionals[0], ".") && !strings.HasPrefix(parsed.positionals[0], protocol.PrefixBlock)) {
		method = parsed.positionals[0]
		paramArgs = parsed.positionals[1:]
	} else if len(parsed.positionals) >= 2 {
		blkTarget = parsed.positionals[0]
		method = parsed.positionals[1]
		paramArgs = parsed.positionals[2:]
	} else {
		method = parsed.positionals[0]
	}

	params, err := parseKeyValueArgs(paramArgs, jsonParams)
	if err != nil {
		return err
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveBlock(ctx, c, blkTarget)
	if err != nil {
		return err
	}
	params["block_id"] = resolved.Block.BlockID

	raw, err := c.RawCall(ctx, method, resolved.SessionID, params)
	if err != nil {
		return err
	}
	return s.printRawResult(raw, "ok")
}

func (s *runState) cmdBlockRename(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	var target, label string
	switch len(parsed.positionals) {
	case 1:
		label = parsed.positionals[0]
	case 2:
		target = parsed.positionals[0]
		label = parsed.positionals[1]
	default:
		return errUsage("block rename requires [BLOCK] NEW_LABEL")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveBlock(ctx, c, target)
	if err != nil {
		return err
	}
	blk, err := c.RenameBlock(ctx, resolved.SessionID, resolved.Block.BlockID, label)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(blk)
	}
	fmt.Fprintf(s.stdout, "renamed %s -> %s\n", shortID(resolved.Block.BlockID), label)
	return nil
}

func (s *runState) cmdBlockClose(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("block", nil)
		return nil
	}
	target := ""
	if len(parsed.positionals) > 1 {
		return errUsage("block close accepts at most one BLOCK argument")
	}
	if len(parsed.positionals) == 1 {
		target = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveBlock(ctx, c, target)
	if err != nil {
		return err
	}
	if err := c.CloseBlock(ctx, resolved.SessionID, resolved.Block.BlockID); err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"closed": resolved.Block.BlockID})
	}
	fmt.Fprintf(s.stdout, "closed %s\n", resolved.Block.BlockID)
	return nil
}

// --- weft client ---

func (s *runState) cmdClient(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("client", nil)
		return nil
	}

	switch sub {
	case "ls", "list":
		return s.cmdClientList(ctx, rest)
	case "inspect", "info":
		return s.cmdClientInspect(ctx, rest)
	case "rename":
		return s.cmdClientRename(ctx, rest)
	default:
		return errUsage("unknown client subcommand %q (expected ls, inspect, rename)", sub)
	}
}

func (s *runState) cmdClientList(ctx context.Context, args []string) error {
	var quiet, short bool
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "quiet", short: "q", kind: flagBool, onBool: func(v bool) { quiet = v }},
		{name: "short", kind: flagBool, onBool: func(v bool) { short = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("client", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("client ls takes no positional arguments")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	clients, err := c.ListClients(ctx)
	if err != nil {
		return err
	}
	if clients == nil {
		clients = []protocol.ClientRecord{}
	}
	if s.global.JSON {
		return s.writeJSON(clients)
	}
	if quiet {
		for _, cl := range clients {
			id := cl.ClientID
			if short {
				id = shortID(id)
			}
			fmt.Fprintln(s.stdout, id)
		}
		return nil
	}
	if len(clients) == 0 {
		fmt.Fprintln(s.stdout, "No connected clients.")
		return nil
	}
	rows := make([][]string, 0, len(clients))
	for _, cl := range clients {
		name := cl.Info.Name
		if name == "" {
			name = "-"
		}
		kind := cl.Info.Kind
		if kind == "" {
			kind = "-"
		}
		sess := shortID(cl.SessionID)
		if sess == "" {
			sess = "-"
		}
		connected := "-"
		if !cl.ConnectedAt.IsZero() {
			connected = cl.ConnectedAt.Format(time.RFC3339)
		}
		id := cl.ClientID
		if short {
			id = shortID(id)
		}
		rows = append(rows, []string{id, name, kind, sess, connected})
	}
	return s.writeTable([]string{"ID", "LABEL", "KIND", "SESSION", "CONNECTED"}, rows)
}

func (s *runState) cmdClientInspect(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("client", nil)
		return nil
	}
	target := ""
	if len(parsed.positionals) > 1 {
		return errUsage("client inspect accepts at most one CLIENT argument")
	}
	if len(parsed.positionals) == 1 {
		target = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveClient(ctx, c, target)
	if err != nil {
		return err
	}
	rec, err := c.InspectClient(ctx, resolved.ClientID)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(rec)
	}
	fmt.Fprintf(s.stdout, "Client:    %s\n", rec.ClientID)
	if rec.Info.Name != "" {
		fmt.Fprintf(s.stdout, "Label:     %s\n", rec.Info.Name)
	}
	if rec.Info.Kind != "" {
		fmt.Fprintf(s.stdout, "Kind:      %s\n", rec.Info.Kind)
	}
	if rec.Info.Platform != "" {
		fmt.Fprintf(s.stdout, "Platform:  %s\n", rec.Info.Platform)
	}
	if rec.SessionID != "" {
		fmt.Fprintf(s.stdout, "Session:   %s\n", rec.SessionID)
	}
	if rec.Transport != "" {
		fmt.Fprintf(s.stdout, "Transport: %s\n", rec.Transport)
	}
	return nil
}

func (s *runState) cmdClientRename(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("client", nil)
		return nil
	}
	var target, label string
	switch len(parsed.positionals) {
	case 1:
		label = parsed.positionals[0]
	case 2:
		target = parsed.positionals[0]
		label = parsed.positionals[1]
	default:
		return errUsage("client rename requires [CLIENT] NEW_LABEL")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	resolved, err := s.resolveClient(ctx, c, target)
	if err != nil {
		return err
	}
	rec, err := c.SetClientLabel(ctx, resolved.ClientID, label)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(rec)
	}
	fmt.Fprintf(s.stdout, "renamed %s -> %s\n", shortID(resolved.ClientID), label)
	return nil
}
