package cli

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func (s *runState) cmdNew(ctx context.Context, args []string) error {
	var params client.CreateSessionParams
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "label", kind: flagString, onString: func(v string) { params.Label = v }},
		{name: "name", kind: flagString, onString: func(v string) { params.Label = v }},
		{name: "dir", kind: flagString, onString: func(v string) { params.Dir = v }},
		{name: "cwd", kind: flagString, onString: func(v string) { params.Dir = v }},
		{name: "host", kind: flagString, onString: func(v string) { params.HostID = v }},
		{name: "creator", kind: flagString, onString: func(v string) { params.Creator = v }},
		{name: "cols", kind: flagInt, onInt: func(v int) { params.Cols = v }},
		{name: "rows", kind: flagInt, onInt: func(v int) { params.Rows = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("new", nil)
		return nil
	}
	if len(parsed.positionals) > 0 && params.Label == "" {
		params.Label = parsed.positionals[0]
		if len(parsed.positionals) > 1 {
			return errUsage("unexpected extra argument %q (use '--' before command arguments)", parsed.positionals[1])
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

	view, err := c.CreateSession(ctx, params)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	if view.Label != "" {
		fmt.Fprintf(s.stdout, "%s\t%s\n", view.SessionID, view.Label)
	} else {
		fmt.Fprintln(s.stdout, view.SessionID)
	}
	return nil
}

func (s *runState) cmdListSessions(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("ls", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("ls takes no positional arguments")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	sessions, err := c.ListSessions(ctx)
	if err != nil {
		return err
	}
	if sessions == nil {
		sessions = []protocol.SessionSummary{}
	}
	if s.global.JSON {
		return s.writeJSON(sessions)
	}
	if len(sessions) == 0 {
		fmt.Fprintln(s.stdout, "No active sessions.")
		return nil
	}

	rows := make([][]string, 0, len(sessions))
	for _, sess := range sessions {
		label := sess.Label
		if label == "" {
			label = "-"
		}
		updated := "-"
		if !sess.UpdatedAt.IsZero() {
			updated = sess.UpdatedAt.Format(time.RFC3339)
		} else if !sess.CreatedAt.IsZero() {
			updated = sess.CreatedAt.Format(time.RFC3339)
		}
		rows = append(rows, []string{
			shortID(sess.SessionID),
			label,
			strconv.Itoa(sess.WindowCount),
			strconv.Itoa(sess.BlockCount),
			strconv.Itoa(sess.ClientCount),
			updated,
		})
	}
	return s.writeTable([]string{"ID", "LABEL", "WINDOWS", "BLOCKS", "CLIENTS", "UPDATED"}, rows)
}

func (s *runState) cmdRun(ctx context.Context, args []string) error {
	var (
		waitFlag bool
		keepOpen bool
		dir      string
		label    string
		hostID   string
		creator  string
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "wait", kind: flagBool, onBool: func(v bool) { waitFlag = v }},
		{name: "keep-open", kind: flagBool, onBool: func(v bool) { keepOpen = v }},
		{name: "dir", kind: flagString, onString: func(v string) { dir = v }},
		{name: "cwd", kind: flagString, onString: func(v string) { dir = v }},
		{name: "label", kind: flagString, onString: func(v string) { label = v }},
		{name: "name", kind: flagString, onString: func(v string) { label = v }},
		{name: "host", kind: flagString, onString: func(v string) { hostID = v }},
		{name: "creator", kind: flagString, onString: func(v string) { creator = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("run", nil)
		return nil
	}

	var command []string
	if parsed.hasDashDash {
		command = parsed.passthrough
	} else {
		command = parsed.positionals
	}
	if len(command) == 0 {
		return errUsage("run requires a command (e.g. 'weft run -- echo hello')")
	}
	if keepOpen {
		quoted := make([]string, len(command))
		for i, a := range command {
			quoted[i] = "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
		}
		script := strings.Join(quoted, " ") + `; __ec=$?; printf '\n[process exited %d — press Enter to close]\n' "$__ec"; read _; exit "$__ec"`
		command = []string{"/bin/sh", "-c", script}
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	var evCh <-chan protocol.Event
	var unsub func()
	if waitFlag {
		evCh, unsub = c.SubscribeEvents()
		defer unsub()
	}

	sessID, err := s.resolveSessionID(ctx, c, "")
	if err != nil {
		// If no session exists yet and user didn't specify a missing one, create one.
		if s.global.Session == "" && s.getenv("WEFT_SESSION") == "" && strings.Contains(err.Error(), "no sessions found") {
			view, createErr := c.CreateSession(ctx, client.CreateSessionParams{
				Label:   label,
				Command: command,
				Dir:     dir,
				HostID:  hostID,
				Creator: creator,
			})
			if createErr != nil {
				return createErr
			}
			var winID, blkID string
			if len(view.Windows) > 0 {
				winID = view.Windows[0].WindowID
				if blks := blocksInWindow(&view.Windows[0]); len(blks) > 0 {
					blkID = blks[0].BlockID
				}
			}
			return s.finishRun(ctx, c, evCh, waitFlag, view.SessionID, winID, blkID)
		}
		return err
	}

	if waitFlag {
		_, _ = c.AttachSession(ctx, sessID)
	}

	win, err := c.NewWindow(ctx, sessID, client.NewWindowParams{
		Label:   label,
		Command: command,
		Dir:     dir,
		HostID:  hostID,
		Creator: creator,
	})
	if err != nil {
		return err
	}

	blkID := win.FocusedBlockID
	if blkID == "" {
		if blks := blocksInWindow(win); len(blks) > 0 {
			blkID = blks[0].BlockID
		}
	}
	return s.finishRun(ctx, c, evCh, waitFlag, sessID, win.WindowID, blkID)
}

func (s *runState) finishRun(ctx context.Context, c *client.Client, evCh <-chan protocol.Event, waitFlag bool, sessID, winID, blkID string) error {
	if !waitFlag {
		out := map[string]any{
			"session_id": sessID,
			"window_id":  winID,
			"block_id":   blkID,
		}
		if s.global.JSON {
			return s.writeJSON(out)
		}
		if blkID != "" {
			fmt.Fprintln(s.stdout, blkID)
		} else {
			fmt.Fprintln(s.stdout, winID)
		}
		return nil
	}

	if blkID == "" {
		return fmt.Errorf("cannot wait: created window %s has no block_id", winID)
	}

	exitCode, exited, err := waitForBlockExit(ctx, c, evCh, sessID, blkID)
	if err != nil {
		return err
	}

	out := map[string]any{
		"session_id": sessID,
		"window_id":  winID,
		"block_id":   blkID,
		"exited":     exited,
		"exit_code":  exitCode,
	}
	if s.global.JSON {
		if err := s.writeJSON(out); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(s.stdout, "block %s exited with status %d\n", shortID(blkID), exitCode)
	}
	if exitCode != 0 {
		return &exitError{code: exitCode}
	}
	return nil
}

func waitForBlockExit(ctx context.Context, c *client.Client, evCh <-chan protocol.Event, sessID, blkID string) (int, bool, error) {
	// Check immediately in case the process already exited.
	if blk, err := c.DescribeBlock(ctx, sessID, blkID); err == nil && blk != nil && blk.Exited {
		code := 0
		if blk.ExitCode != nil {
			code = *blk.ExitCode
		}
		return code, true, nil
	}

	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()

	for {
		select {
		case <-ctx.Done():
			return 0, false, ctx.Err()
		case ev, ok := <-evCh:
			if !ok {
				return 0, false, client.ErrClientClosed
			}
			if ev.BlockID != "" && ev.BlockID != blkID {
				continue
			}
			if ev.Type == "block.exited" || ev.Type == "block.closed" || ev.Type == "terminal.exited" {
				code := 0
				if len(ev.Data) > 0 {
					var payload struct {
						ExitCode *int `json:"exit_code"`
					}
					if json.Unmarshal(ev.Data, &payload) == nil && payload.ExitCode != nil {
						code = *payload.ExitCode
					}
				}
				return code, true, nil
			}
		case <-poll.C:
			blk, err := c.DescribeBlock(ctx, sessID, blkID)
			if err != nil {
				var rpcErr *protocol.RPCError
				if errors.As(err, &rpcErr) && rpcErr.Code == protocol.ErrCodeNotFound {
					return 0, true, nil
				}
				continue
			}
			if blk != nil && blk.Exited {
				code := 0
				if blk.ExitCode != nil {
					code = *blk.ExitCode
				}
				return code, true, nil
			}
		}
	}
}

func mapSplitDirection(splitDir string) (axis, direction string, before bool, err error) {
	switch strings.ToLower(strings.TrimSpace(splitDir)) {
	case "", "right":
		return protocol.AxisHorizontal, "right", false, nil
	case "left":
		return protocol.AxisHorizontal, "left", true, nil
	case "below", "down":
		return protocol.AxisVertical, "down", false, nil
	case "above", "up":
		return protocol.AxisVertical, "up", true, nil
	case "auto":
		return "", "auto", false, nil
	default:
		return "", "", false, errUsage("invalid --split direction %q (expected right, left, above, below, or auto)", splitDir)
	}
}

func (s *runState) cmdSplit(ctx context.Context, args []string) error {
	var (
		splitDir string
		ratio    float64
		dir      string
		label    string
		hostID   string
		creator  string
		floating bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "split", short: "d", kind: flagString, onString: func(v string) { splitDir = v }},
		{name: "direction", kind: flagString, onString: func(v string) { splitDir = v }},
		{name: "ratio", kind: flagFloat, onFloat: func(v float64) { ratio = v }},
		{name: "dir", kind: flagString, onString: func(v string) { dir = v }},
		{name: "cwd", kind: flagString, onString: func(v string) { dir = v }},
		{name: "label", kind: flagString, onString: func(v string) { label = v }},
		{name: "name", kind: flagString, onString: func(v string) { label = v }},
		{name: "host", kind: flagString, onString: func(v string) { hostID = v }},
		{name: "creator", kind: flagString, onString: func(v string) { creator = v }},
		{name: "float", kind: flagBool, onBool: func(v bool) { floating = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("split", nil)
		return nil
	}

	var command []string
	if parsed.hasDashDash {
		command = parsed.passthrough
	} else if len(parsed.positionals) > 0 {
		command = parsed.positionals
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	if floating {
		sessID, err := s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
		_, win, err := s.resolveWindow(ctx, c, sessID, "")
		if err != nil {
			return err
		}
		layer, err := c.NewLayer(ctx, sessID, client.NewLayerParams{
			WindowID: win.WindowID,
			Kind:     protocol.LayerKindFloating,
			Label:    label,
			Command:  command,
			Dir:      dir,
			Creator:  creator,
		})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(layer)
		}
		fmt.Fprintln(s.stdout, layer.LayerID)
		return nil
	}

	axis, direction, before, err := mapSplitDirection(splitDir)
	if err != nil {
		return err
	}

	target, err := s.resolveBlock(ctx, c, "")
	if err != nil {
		return err
	}

	blk, err := c.NewSplit(ctx, target.SessionID, client.NewSplitParams{
		WindowID:      target.WindowID,
		TargetBlockID: target.Block.BlockID,
		Axis:          axis,
		Direction:     direction,
		Ratio:         ratio,
		Before:        before,
		Label:         label,
		Command:       command,
		Dir:           dir,
		HostID:        hostID,
		Creator:       creator,
	})
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(blk)
	}
	fmt.Fprintln(s.stdout, blk.BlockID)
	return nil
}

func (s *runState) cmdDo(ctx context.Context, args []string) error {
	var luaScript string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "lua", kind: flagString, onString: func(v string) { luaScript = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("do", nil)
		return nil
	}

	if luaScript != "" {
		actionArgs, err := parseKeyValueArgs(parsed.positionals, "")
		if err != nil {
			return err
		}
		return s.runLuaSnippet(ctx, luaScript, actionArgs)
	}

	if len(parsed.positionals) == 0 {
		return errUsage("do requires an ACTION name or --lua SCRIPT")
	}
	action := parsed.positionals[0]
	actionArgs, err := parseKeyValueArgs(parsed.positionals[1:], "")
	if err != nil {
		return err
	}
	if len(actionArgs) == 0 {
		actionArgs = nil
	}
	if strings.HasPrefix(action, "client.window.") {
		return s.performWindowAction(ctx, action, actionArgs)
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	sessID, resolveErr := s.resolveSessionID(ctx, c, "")
	isTabAction := strings.HasPrefix(action, "client.tab.") || strings.HasPrefix(action, "tab.") || action == "window.rename"
	if resolveErr != nil && (s.global.Session != "" || s.global.Client == "" && (isTabAction || strings.HasPrefix(action, "pane."))) {
		return resolveErr
	}
	switch action {
	case "client.tab.rename", "tab.rename", "window.rename":
		if actionArgs == nil {
			actionArgs = make(map[string]any)
		}
		for _, arg := range parsed.positionals[1:] {
			if label, ok := strings.CutPrefix(arg, "label="); ok {
				actionArgs["label"] = label
			}
		}
		if _, explicit := actionArgs["window_id"]; !explicit && (s.global.Window != "" || s.global.Block != "" || s.global.Client == "" && s.getenv("WEFT_BLOCK") != "") {
			_, win, err := s.resolveWindow(ctx, c, sessID, "")
			if err != nil {
				return err
			}
			actionArgs["window_id"] = win.WindowID
		}
	}

	var raw json.RawMessage
	if s.global.Client != "" {
		cl, err := s.resolveClient(ctx, c, s.global.Client)
		if err != nil {
			return err
		}
		raw, err = c.ClientPerform(ctx, cl.ClientID, sessID, action, actionArgs)
		if err != nil {
			return err
		}
	} else {
		raw, err = c.ClientAction(ctx, sessID, action, actionArgs)
		if err != nil {
			return err
		}
	}

	return s.printRawResult(raw, fmt.Sprintf("performed %s", action))
}

func (s *runState) runLuaSnippet(ctx context.Context, script string, actionArgs map[string]any) error {
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	sessID, _ := s.resolveSessionID(ctx, c, "")
	var winID, blkID string
	if sessID != "" {
		if _, win, err := s.resolveWindow(ctx, c, sessID, ""); err == nil && win != nil {
			winID = win.WindowID
			blkID = win.FocusedBlockID
		}
	}
	if s.global.Block != "" {
		blkID = s.global.Block
	} else if envBlk := s.getenv("WEFT_BLOCK"); envBlk != "" {
		blkID = envBlk
	}

	wrapped := "weft.action({ name = \"__cli_eval\", run = function(ctx, args)\n" + script + "\nend })\n"
	mgr, _, err := config.LoadString(wrapped, "<cli>", config.WithDefaults(false), config.WithEvalTimeout(s.global.Timeout))
	if err != nil {
		return fmt.Errorf("lua compile error: %w", err)
	}
	defer mgr.Close()

	var queued []map[string]any
	bridge := config.HostBridge{
		Call: func(method string, params map[string]any) (any, error) {
			raw, err := c.RawCall(ctx, method, sessID, params)
			if err != nil {
				return nil, err
			}
			if len(raw) == 0 {
				return nil, nil
			}
			var decoded any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				return string(raw), nil
			}
			return decoded, nil
		},
		Queue: func(action string, args map[string]any) {
			queued = append(queued, map[string]any{"action": action, "args": args})
		},
	}

	actionCtx := config.ActionContext{
		SessionID: sessID,
		TabID:     winID,
		PaneID:    blkID,
		ClientID:  s.global.Client,
	}
	if err := mgr.ExecuteLuaAction("__cli_eval", actionCtx, actionArgs, bridge); err != nil {
		return err
	}

	// Dispatch any client-queued actions if a client target exists.
	if len(queued) > 0 {
		var targetClientID string
		if s.global.Client != "" {
			if cl, err := s.resolveClient(ctx, c, s.global.Client); err == nil {
				targetClientID = cl.ClientID
			}
		}
		for _, q := range queued {
			act, _ := q["action"].(string)
			qArgs, _ := q["args"].(map[string]any)
			if targetClientID != "" {
				if _, err := c.ClientPerform(ctx, targetClientID, sessID, act, qArgs); err != nil {
					return err
				}
			} else {
				if _, err := c.ClientAction(ctx, sessID, act, qArgs); err != nil {
					return err
				}
			}
		}
	}

	if s.global.JSON {
		return s.writeJSON(map[string]any{"ok": true, "queued": len(queued)})
	}
	fmt.Fprintln(s.stdout, "ok")
	return nil
}

func (s *runState) printRawResult(raw json.RawMessage, fallback string) error {
	trimmed := strings.TrimSpace(string(raw))
	if s.global.JSON {
		if trimmed == "" || trimmed == "null" {
			return s.writeJSON(map[string]any{"ok": true})
		}
		var v any
		if err := json.Unmarshal(raw, &v); err == nil {
			return s.writeJSON(v)
		}
		return s.writeJSON(map[string]any{"raw": trimmed})
	}
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		if fallback != "" {
			fmt.Fprintln(s.stdout, fallback)
		}
		return nil
	}
	var pretty any
	if err := json.Unmarshal(raw, &pretty); err == nil {
		return s.writeJSON(pretty)
	}
	fmt.Fprintln(s.stdout, trimmed)
	return nil
}

func (s *runState) cmdSend(ctx context.Context, args []string) error {
	var (
		newline   bool
		enter     bool
		paste     bool
		submit    bool
		submitNow bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "newline", kind: flagBool, onBool: func(v bool) { newline = v }},
		{name: "enter", kind: flagBool, onBool: func(v bool) { enter = v }},
		{name: "paste", kind: flagBool, onBool: func(v bool) { paste = v }},
		{name: "submit", kind: flagBool, onBool: func(v bool) { submit = v }},
		{name: "submit-now", kind: flagBool, onBool: func(v bool) { submitNow = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("send", nil)
		return nil
	}

	allText := append([]string(nil), parsed.positionals...)
	if parsed.hasDashDash {
		allText = append(allText, parsed.passthrough...)
	}

	var payload []byte
	if len(allText) > 0 {
		payload = []byte(strings.Join(allText, " "))
	} else {
		data, err := io.ReadAll(s.stdin)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		if len(data) == 0 && !newline && !enter {
			return errUsage("send requires text arguments or stdin input")
		}
		payload = data
	}

	if submit || submitNow {
		c, err := s.dial(ctx)
		if err != nil {
			return err
		}
		defer c.Close()
		target, err := s.resolveBlock(ctx, c, "")
		if err != nil {
			return err
		}
		raw, err := c.RawCall(ctx, "weft.terminal.queue_prompt", target.SessionID, map[string]any{
			"block_id": target.Block.BlockID,
			"text":     string(payload),
			"now":      submitNow,
			"source":   "cli",
		})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(json.RawMessage(raw))
		}
		return nil
	}

	if paste {
		wrapped := make([]byte, 0, len(payload)+12)
		wrapped = append(wrapped, "\x1b[200~"...)
		wrapped = append(wrapped, payload...)
		wrapped = append(wrapped, "\x1b[201~"...)
		payload = wrapped
	}
	if enter {
		payload = append(payload, '\r')
	} else if newline {
		payload = append(payload, '\n')
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	target, err := s.resolveBlock(ctx, c, "")
	if err != nil {
		return err
	}

	if err := c.TerminalWrite(ctx, target.SessionID, target.Block.BlockID, payload); err != nil {
		return err
	}

	if s.global.JSON {
		return s.writeJSON(map[string]any{
			"session_id": target.SessionID,
			"block_id":   target.Block.BlockID,
			"bytes":      len(payload),
		})
	}
	return nil
}

func (s *runState) cmdSendKey(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("send-key", nil)
		return nil
	}

	keys := append([]string(nil), parsed.positionals...)
	if parsed.hasDashDash {
		keys = append(keys, parsed.passthrough...)
	}
	if len(keys) == 0 {
		return errUsage("send-key requires at least one KEY argument (e.g. ctrl+c, enter, up)")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	target, err := s.resolveBlock(ctx, c, "")
	if err != nil {
		return err
	}

	for _, k := range keys {
		if err := c.TerminalSendKey(ctx, target.SessionID, target.Block.BlockID, k); err != nil {
			return err
		}
	}

	if s.global.JSON {
		return s.writeJSON(map[string]any{
			"session_id": target.SessionID,
			"block_id":   target.Block.BlockID,
			"keys":       keys,
		})
	}
	return nil
}

func (s *runState) cmdCapture(ctx context.Context, args []string) error {
	var (
		params   client.TerminalFormatParams
		ansiFlag bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "trim", kind: flagBool, onBool: func(v bool) { params.Trim = v }},
		{name: "format", kind: flagString, onString: func(v string) { params.Format = v }},
		{name: "ansi", kind: flagBool, onBool: func(v bool) { ansiFlag = v }},
		{name: "scrollback", kind: flagBool, onBool: func(v bool) { params.Scrollback = v }},
		{name: "lines", kind: flagInt, onInt: func(v int) { params.Lines = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("capture", nil)
		return nil
	}
	if ansiFlag && params.Format == "" {
		params.Format = "ansi"
	}
	if params.Format != "" {
		switch strings.ToLower(params.Format) {
		case "text", "plain", "ansi", "html", "vt", "json":
			params.Format = strings.ToLower(params.Format)
		default:
			return errUsage("invalid --format %q (expected text, ansi, or html)", params.Format)
		}
	}

	var blkArg string
	if len(parsed.positionals) > 1 {
		return errUsage("capture accepts at most one positional block target")
	}
	if len(parsed.positionals) == 1 {
		blkArg = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	target, err := s.resolveBlock(ctx, c, blkArg)
	if err != nil {
		return err
	}

	res, err := c.TerminalFormat(ctx, target.SessionID, target.Block.BlockID, params)
	if err != nil {
		return err
	}
	if res.BlockID == "" {
		res.BlockID = target.Block.BlockID
	}

	if s.global.JSON {
		return s.writeJSON(res)
	}
	content := res.Content
	if params.Trim {
		content = strings.TrimRight(content, " \t\r\n")
	}
	if content != "" {
		fmt.Fprint(s.stdout, content)
		if !strings.HasSuffix(content, "\n") {
			fmt.Fprintln(s.stdout)
		}
	}
	return nil
}

func (s *runState) cmdKill(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("kill", nil)
		return nil
	}
	targets := parsed.positionals
	if len(targets) == 0 && s.global.Session != "" {
		targets = []string{s.global.Session}
	}
	if len(targets) == 0 {
		return errUsage("kill requires at least one SESSION argument")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	killed := make([]string, 0, len(targets))
	for _, t := range targets {
		sessID, err := s.resolveSessionID(ctx, c, t)
		if err != nil {
			return err
		}
		if err := c.DestroySession(ctx, sessID); err != nil {
			return err
		}
		killed = append(killed, sessID)
	}

	if s.global.JSON {
		return s.writeJSON(map[string]any{"killed": killed})
	}
	for _, id := range killed {
		fmt.Fprintf(s.stdout, "killed %s\n", id)
	}
	return nil
}

func (s *runState) cmdOpen(ctx context.Context, args []string) error {
	var localOnly bool
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "local", kind: flagBool, onBool: func(v bool) { localOnly = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("open", nil)
		return nil
	}
	if len(parsed.positionals) == 0 {
		return errUsage("open requires at least one TARGET (URL or file path)")
	}

	opened := make([]map[string]any, 0, len(parsed.positionals))
	if !localOnly {
		c, dialErr := s.dialNoAutostart(ctx)
		if dialErr == nil {
			defer c.Close()
			if cl, clErr := s.resolveClient(ctx, c, s.global.Client); clErr == nil {
				sessID, _ := s.resolveSessionID(ctx, c, "")
				allOK := true
				for _, target := range parsed.positionals {
					if _, err := c.ClientPerform(ctx, cl.ClientID, sessID, "client.url.open", map[string]any{"url": target}); err != nil {
						if s.global.Client != "" {
							return err
						}
						allOK = false
						break
					}
					opened = append(opened, map[string]any{"target": target, "via": "client", "client_id": cl.ClientID})
				}
				if allOK {
					if s.global.JSON {
						return s.writeJSON(map[string]any{"opened": opened})
					}
					return nil
				}
				opened = opened[:0]
			} else if s.global.Client != "" {
				return clErr
			}
		} else if s.global.Client != "" {
			return dialErr
		}
	}

	for _, target := range parsed.positionals {
		if err := openLocalTarget(ctx, target); err != nil {
			return err
		}
		opened = append(opened, map[string]any{"target": target, "via": "local"})
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{"opened": opened})
	}
	return nil
}

func openLocalTarget(ctx context.Context, target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", target)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %q: %w", target, err)
	}
	return nil
}

// --- weft cp ---

type copyEndpoint struct {
	isRemote bool
	host     string
	path     string
}

func parseCopyEndpoint(spec string) copyEndpoint {
	// Windows drive letter (e.g. C:\foo or C:/foo) is always local.
	if len(spec) >= 2 && ((spec[0] >= 'a' && spec[0] <= 'z') || (spec[0] >= 'A' && spec[0] <= 'Z')) && spec[1] == ':' {
		if len(spec) == 2 || spec[2] == '\\' || spec[2] == '/' {
			return copyEndpoint{isRemote: false, path: spec}
		}
	}
	// Explicit URI prefix followed by remote path: e.g. ssh://ops@prod:/var/log/app.log
	for _, scheme := range []string{"ssh://", "tcp://", "unix://", "ws://", "wss://"} {
		if strings.HasPrefix(spec, scheme) {
			rest := spec[len(scheme):]
			if idx := strings.LastIndexByte(rest, ':'); idx >= 0 {
				after := rest[idx+1:]
				// Distinguish host:port from host:path (path starts with / or ~ or .)
				if strings.HasPrefix(after, "/") || strings.HasPrefix(after, "~") || strings.HasPrefix(after, ".") {
					return copyEndpoint{
						isRemote: true,
						host:     spec[:len(scheme)+idx],
						path:     after,
					}
				}
			}
			return copyEndpoint{isRemote: false, path: spec}
		}
	}
	// Plain HOST:PATH where HOST has no path separator before ':'.
	if idx := strings.IndexByte(spec, ':'); idx > 0 {
		hostPart := spec[:idx]
		if !strings.ContainsAny(hostPart, `/\`) {
			return copyEndpoint{
				isRemote: true,
				host:     hostPart,
				path:     spec[idx+1:],
			}
		}
	}
	return copyEndpoint{isRemote: false, path: spec}
}

func (s *runState) cmdCopy(ctx context.Context, args []string) error {
	var recursive bool
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "recursive", short: "r", kind: flagBool, onBool: func(v bool) { recursive = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("cp", nil)
		return nil
	}
	if len(parsed.positionals) != 2 {
		return errUsage("cp requires SRC and DST arguments (e.g. 'weft cp host:/path ./local')")
	}

	src := parseCopyEndpoint(parsed.positionals[0])
	dst := parseCopyEndpoint(parsed.positionals[1])

	if src.isRemote == dst.isRemote {
		return errUsage("cp requires exactly one remote endpoint (HOST:PATH) and one local path")
	}

	var hostSpec string
	if src.isRemote {
		hostSpec = src.host
	} else {
		hostSpec = dst.host
	}

	resolvedAddr, err := s.resolveHostSpec(hostSpec)
	if err != nil {
		return err
	}
	parsedAddr, err := client.ParseAddress(resolvedAddr)
	if err != nil {
		return err
	}

	c, err := s.dialAddr(ctx, resolvedAddr, parsedAddr.Path, parsedAddr.Scheme == client.SchemeUnix, s.global.Autostart)
	if err != nil {
		return err
	}
	defer c.Close()

	if src.isRemote {
		nFiles, nBytes, err := downloadTar(ctx, c, src.path, dst.path, recursive)
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(map[string]any{
				"direction": "download",
				"src":       parsed.positionals[0],
				"dst":       dst.path,
				"files":     nFiles,
				"bytes":     nBytes,
			})
		}
		fmt.Fprintf(s.stdout, "downloaded %d file(s) (%d bytes) to %s\n", nFiles, nBytes, dst.path)
		return nil
	}

	nFiles, nBytes, err := uploadTar(ctx, c, src.path, dst.path, recursive)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(map[string]any{
			"direction": "upload",
			"src":       src.path,
			"dst":       parsed.positionals[1],
			"files":     nFiles,
			"bytes":     nBytes,
		})
	}
	fmt.Fprintf(s.stdout, "uploaded %d file(s) (%d bytes) to %s\n", nFiles, nBytes, parsed.positionals[1])
	return nil
}

func extractTicket(raw json.RawMessage) (string, error) {
	var resp struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode stream ticket: %w", err)
	}
	if resp.Ticket == "" {
		return "", errors.New("server returned empty stream ticket")
	}
	return resp.Ticket, nil
}

func downloadTar(ctx context.Context, c *client.Client, remotePath, localDst string, recursive bool) (int, int64, error) {
	raw, err := c.RawCall(ctx, "weft.fs.download_begin", "", map[string]any{
		"path":      remotePath,
		"recursive": recursive,
	})
	if err != nil {
		return 0, 0, err
	}
	ticket, err := extractTicket(raw)
	if err != nil {
		return 0, 0, err
	}
	bs, err := c.OpenByteStream(ctx, ticket)
	if err != nil {
		return 0, 0, err
	}
	defer bs.Close()

	dstInfo, statErr := os.Stat(localDst)
	dstIsDir := statErr == nil && dstInfo.IsDir()

	tr := tar.NewReader(bs)
	var files int
	var totalBytes int64
	cleanDst := filepath.Clean(localDst)

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return files, totalBytes, fmt.Errorf("read download tar: %w", err)
		}

		cleanName := filepath.Clean(filepath.FromSlash(hdr.Name))
		if cleanName == "." || cleanName == "" {
			continue
		}
		if filepath.IsAbs(cleanName) || strings.HasPrefix(cleanName, "..") {
			return files, totalBytes, fmt.Errorf("unsafe tar path %q", hdr.Name)
		}

		var outPath string
		if !recursive && !dstIsDir && hdr.Typeflag == tar.TypeReg && files == 0 && !strings.Contains(cleanName, string(filepath.Separator)) {
			outPath = cleanDst
		} else {
			outPath = filepath.Join(cleanDst, cleanName)
			rel, relErr := filepath.Rel(cleanDst, outPath)
			if relErr != nil || strings.HasPrefix(rel, "..") {
				return files, totalBytes, fmt.Errorf("unsafe tar destination %q", hdr.Name)
			}
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(outPath, os.FileMode(hdr.Mode)&0o777|0o700); err != nil {
				return files, totalBytes, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				return files, totalBytes, err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return files, totalBytes, err
			}
			n, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return files, totalBytes, copyErr
			}
			if closeErr != nil {
				return files, totalBytes, closeErr
			}
			files++
			totalBytes += n
		}
	}
	return files, totalBytes, nil
}

func uploadTar(ctx context.Context, c *client.Client, localSrc, remotePath string, recursive bool) (int, int64, error) {
	info, err := os.Stat(localSrc)
	if err != nil {
		return 0, 0, err
	}
	if info.IsDir() && !recursive {
		return 0, 0, fmt.Errorf("%q is a directory (use -r to copy recursively)", localSrc)
	}

	raw, err := c.RawCall(ctx, "weft.fs.upload_begin", "", map[string]any{
		"path":      remotePath,
		"recursive": recursive,
	})
	if err != nil {
		return 0, 0, err
	}
	ticket, err := extractTicket(raw)
	if err != nil {
		return 0, 0, err
	}
	bs, err := c.OpenByteStream(ctx, ticket)
	if err != nil {
		return 0, 0, err
	}
	defer bs.Close()

	tw := tar.NewWriter(bs)
	var files int
	var totalBytes int64

	writeFileEntry := func(diskPath, tarName string, fi os.FileInfo) error {
		hdr, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(tarName)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if fi.IsDir() {
			return nil
		}
		f, err := os.Open(diskPath)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(tw, f)
		_ = f.Close()
		if copyErr != nil {
			return copyErr
		}
		files++
		totalBytes += n
		return nil
	}

	if !info.IsDir() {
		if err := writeFileEntry(localSrc, filepath.Base(localSrc), info); err != nil {
			return files, totalBytes, err
		}
	} else {
		base := filepath.Clean(localSrc)
		err := filepath.Walk(base, func(p string, fi os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(base, p)
			if err != nil {
				return err
			}
			if rel == "." {
				return nil
			}
			if !fi.Mode().IsRegular() && !fi.IsDir() {
				return nil
			}
			return writeFileEntry(p, rel, fi)
		})
		if err != nil {
			return files, totalBytes, err
		}
	}

	if err := tw.Close(); err != nil {
		return files, totalBytes, err
	}
	if err := bs.SendEOF(); err != nil {
		return files, totalBytes, err
	}
	// Drain server acknowledgement / trailing error frame.
	_, readErr := io.Copy(io.Discard, bs)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return files, totalBytes, readErr
	}
	return files, totalBytes, nil
}

// --- weft forward / fwd ---

type forwardSpec struct {
	BindNetwork   string `json:"bind_network"`
	BindAddress   string `json:"bind_address"`
	TargetNetwork string `json:"target_network"`
	TargetAddress string `json:"target_address"`
}

func parseForwardSpec(spec string) (forwardSpec, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return forwardSpec{}, errUsage("empty port forward spec")
	}

	// Support unix sockets via unix:/path:host:port or localport:unix:/path.
	if strings.HasPrefix(spec, "unix:") {
		rest := strings.TrimPrefix(spec, "unix:")
		idx := strings.IndexByte(rest, ':')
		if idx <= 0 || idx+1 >= len(rest) {
			return forwardSpec{}, errUsage("invalid unix forward spec %q", spec)
		}
		bindPath := rest[:idx]
		target := rest[idx+1:]
		tNet, tAddr := splitNetTarget(target)
		return forwardSpec{
			BindNetwork:   "unix",
			BindAddress:   bindPath,
			TargetNetwork: tNet,
			TargetAddress: tAddr,
		}, nil
	}

	// Check for target being unix:/path after first or second colon.
	if idx := strings.Index(spec, ":unix:"); idx > 0 {
		bindPart := spec[:idx]
		targetPath := spec[idx+len(":unix:"):]
		bindAddr := normalizeBindAddr(bindPart)
		return forwardSpec{
			BindNetwork:   "tcp",
			BindAddress:   bindAddr,
			TargetNetwork: "unix",
			TargetAddress: targetPath,
		}, nil
	}

	parts := strings.Split(spec, ":")
	switch len(parts) {
	case 3:
		// port:target_host:target_port
		return forwardSpec{
			BindNetwork:   "tcp",
			BindAddress:   net.JoinHostPort("127.0.0.1", parts[0]),
			TargetNetwork: "tcp",
			TargetAddress: net.JoinHostPort(parts[1], parts[2]),
		}, nil
	case 4:
		// bind_host:port:target_host:target_port
		bindHost := parts[0]
		if bindHost == "" {
			bindHost = "127.0.0.1"
		}
		return forwardSpec{
			BindNetwork:   "tcp",
			BindAddress:   net.JoinHostPort(bindHost, parts[1]),
			TargetNetwork: "tcp",
			TargetAddress: net.JoinHostPort(parts[2], parts[3]),
		}, nil
	default:
		return forwardSpec{}, errUsage("invalid forward spec %q (expected [bind:]port:target_host:target_port)", spec)
	}
}

func splitNetTarget(target string) (string, string) {
	if strings.HasPrefix(target, "unix:") {
		return "unix", strings.TrimPrefix(target, "unix:")
	}
	return "tcp", target
}

func normalizeBindAddr(part string) string {
	if strings.Contains(part, ":") {
		return part
	}
	return net.JoinHostPort("127.0.0.1", part)
}

func (s *runState) cmdForward(ctx context.Context, args []string) error {
	var localSpecs []string
	var remoteSpecs []string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "local", short: "L", kind: flagStringSlice, onSlice: func(v string) { localSpecs = append(localSpecs, v) }},
		{name: "remote", short: "R", kind: flagStringSlice, onSlice: func(v string) { remoteSpecs = append(remoteSpecs, v) }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("forward", nil)
		return nil
	}
	for _, pos := range parsed.positionals {
		localSpecs = append(localSpecs, pos)
	}
	if len(localSpecs) == 0 && len(remoteSpecs) == 0 {
		return errUsage("forward requires at least one -L or -R specification")
	}

	var parsedLocals []forwardSpec
	for _, raw := range localSpecs {
		fs, err := parseForwardSpec(raw)
		if err != nil {
			return err
		}
		parsedLocals = append(parsedLocals, fs)
	}
	var parsedRemotes []forwardSpec
	for _, raw := range remoteSpecs {
		fs, err := parseForwardSpec(raw)
		if err != nil {
			return err
		}
		parsedRemotes = append(parsedRemotes, fs)
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	fwdCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, len(parsedLocals)+len(parsedRemotes))
	var boundInfos []map[string]any

	for _, spec := range parsedLocals {
		if spec.BindNetwork == "unix" {
			_ = os.Remove(spec.BindAddress)
		}
		ln, err := net.Listen(spec.BindNetwork, spec.BindAddress)
		if err != nil {
			return fmt.Errorf("listen %s %s: %w", spec.BindNetwork, spec.BindAddress, err)
		}
		boundInfos = append(boundInfos, map[string]any{
			"direction": "local",
			"listen":    ln.Addr().String(),
			"target":    spec.TargetAddress,
		})

		wg.Add(1)
		go func(l net.Listener, fs forwardSpec) {
			defer wg.Done()
			defer l.Close()
			go func() {
				<-fwdCtx.Done()
				_ = l.Close()
			}()
			for {
				conn, err := l.Accept()
				if err != nil {
					if fwdCtx.Err() != nil {
						return
					}
					errCh <- err
					return
				}
				go bridgeLocalForward(fwdCtx, c, conn, fs)
			}
		}(ln, spec)
	}

	if len(parsedRemotes) > 0 {
		evCh, unsub := c.SubscribeEvents()
		defer unsub()

		remoteByID := make(map[string]forwardSpec)
		for _, spec := range parsedRemotes {
			raw, err := c.RawCall(fwdCtx, "weft.tunnel.listen", "", map[string]any{
				"network": spec.BindNetwork,
				"address": spec.BindAddress,
			})
			if err != nil {
				return err
			}
			var resp struct {
				ListenerID string `json:"listener_id"`
				Address    string `json:"address"`
			}
			_ = json.Unmarshal(raw, &resp)
			if resp.ListenerID != "" {
				remoteByID[resp.ListenerID] = spec
			}
			addr := resp.Address
			if addr == "" {
				addr = spec.BindAddress
			}
			boundInfos = append(boundInfos, map[string]any{
				"direction":   "remote",
				"listener_id": resp.ListenerID,
				"listen":      addr,
				"target":      spec.TargetAddress,
			})
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-fwdCtx.Done():
					return
				case ev, ok := <-evCh:
					if !ok {
						return
					}
					if ev.Type != "weft.tunnel.accept" && ev.Type != "tunnel.accept" {
						continue
					}
					var acceptPayload struct {
						ListenerID string `json:"listener_id"`
						Ticket     string `json:"ticket"`
					}
					if err := json.Unmarshal(ev.Data, &acceptPayload); err != nil || acceptPayload.Ticket == "" {
						continue
					}
					spec, ok := remoteByID[acceptPayload.ListenerID]
					if !ok && len(parsedRemotes) == 1 {
						spec = parsedRemotes[0]
					}
					go bridgeRemoteForward(fwdCtx, c, acceptPayload.Ticket, spec)
				}
			}
		}()
	}

	if s.global.JSON {
		if err := s.writeJSON(map[string]any{"forwards": boundInfos}); err != nil {
			return err
		}
	} else {
		for _, info := range boundInfos {
			fmt.Fprintf(s.stdout, "forwarding (%s) %s -> %s\n", info["direction"], info["listen"], info["target"])
		}
	}

	select {
	case <-fwdCtx.Done():
		cancel()
		wg.Wait()
		return nil
	case <-c.Done():
		cancel()
		wg.Wait()
		return c.Err()
	case err := <-errCh:
		cancel()
		wg.Wait()
		return err
	}
}

func bridgeLocalForward(ctx context.Context, c *client.Client, localConn net.Conn, spec forwardSpec) {
	defer localConn.Close()
	raw, err := c.RawCall(ctx, "weft.tunnel.dial", "", map[string]any{
		"network": spec.TargetNetwork,
		"address": spec.TargetAddress,
	})
	if err != nil {
		return
	}
	ticket, err := extractTicket(raw)
	if err != nil {
		return
	}
	bs, err := c.OpenByteStream(ctx, ticket)
	if err != nil {
		return
	}
	defer bs.Close()
	pipeBidirectional(localConn, bs)
}

func bridgeRemoteForward(ctx context.Context, c *client.Client, ticket string, spec forwardSpec) {
	bs, err := c.OpenByteStream(ctx, ticket)
	if err != nil {
		return
	}
	defer bs.Close()

	localConn, err := (&net.Dialer{}).DialContext(ctx, spec.TargetNetwork, spec.TargetAddress)
	if err != nil {
		return
	}
	defer localConn.Close()
	pipeBidirectional(localConn, bs)
}

func pipeBidirectional(conn net.Conn, bs *client.ByteStream) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(bs, conn)
		_ = bs.SendEOF()
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(conn, bs)
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
}
