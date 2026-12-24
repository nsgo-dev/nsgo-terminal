package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func (s *runState) cmdEvents(ctx context.Context, args []string) error {
	var rawTypes []string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "type", kind: flagStringSlice, onSlice: func(v string) { rawTypes = append(rawTypes, v) }},
		{name: "filter", kind: flagStringSlice, onSlice: func(v string) { rawTypes = append(rawTypes, v) }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("events", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("events takes no positional arguments")
	}

	typeFilter := make(map[string]bool)
	for _, entry := range rawTypes {
		for _, part := range strings.Split(entry, ",") {
			p := strings.TrimSpace(part)
			if p != "" {
				typeFilter[p] = true
			}
		}
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	evCh, unsub := c.SubscribeEvents()
	defer unsub()

	var filterSessID string
	if s.global.Session != "" || s.getenv("WEFT_SESSION") != "" {
		filterSessID, err = s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
		_, _ = c.AttachSession(ctx, filterSessID)
	} else {
		_, _ = c.AttachAll(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-evCh:
			if !ok {
				return nil
			}
			if filterSessID != "" && ev.SessionID != "" && ev.SessionID != filterSessID {
				continue
			}
			if len(typeFilter) > 0 && !typeFilter[ev.Type] {
				continue
			}
			if s.global.JSON {
				if err := s.writeNDJSON(ev); err != nil {
					return err
				}
				continue
			}
			ts := ev.Timestamp
			if ts.IsZero() {
				ts = time.Now()
			}
			scope := shortID(ev.BlockID)
			if scope == "" {
				scope = shortID(ev.WindowID)
			}
			if scope == "" {
				scope = shortID(ev.SessionID)
			}
			if scope == "" {
				scope = "-"
			}
			dataStr := strings.TrimSpace(string(ev.Data))
			if dataStr != "" {
				fmt.Fprintf(s.stdout, "%s  %-24s  %-16s  %s\n", ts.Format(time.RFC3339), ev.Type, scope, dataStr)
			} else {
				fmt.Fprintf(s.stdout, "%s  %-24s  %s\n", ts.Format(time.RFC3339), ev.Type, scope)
			}
		}
	}
}

func (s *runState) cmdWait(ctx context.Context, args []string) error {
	var (
		waitTimeout time.Duration
		statusSpec  string
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "timeout", kind: flagDuration, onDur: func(v time.Duration) { waitTimeout = v }},
		{name: "status", kind: flagString, onString: func(v string) { statusSpec = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("wait", nil)
		return nil
	}

	var posTarget string
	if len(parsed.positionals) > 1 {
		return errUsage("wait accepts at most one positional target argument")
	}
	if len(parsed.positionals) == 1 {
		posTarget = parsed.positionals[0]
	}

	waitCtx := ctx
	var cancel context.CancelFunc
	if waitTimeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, waitTimeout)
		defer cancel()
	}

	c, err := s.dial(waitCtx)
	if err != nil {
		return err
	}
	defer c.Close()

	evCh, unsub := c.SubscribeEvents()
	defer unsub()

	desiredStatuses := make(map[string]bool)
	for _, st := range strings.Split(statusSpec, ",") {
		st = strings.ToLower(strings.TrimSpace(st))
		if st != "" {
			desiredStatuses[st] = true
		}
	}

	// Determine target kind: block, window, or session.
	targetKind := "block"
	if s.global.Block != "" || strings.HasPrefix(posTarget, protocol.PrefixBlock) {
		targetKind = "block"
	} else if s.global.Window != "" || strings.HasPrefix(posTarget, protocol.PrefixWindow) {
		targetKind = "window"
	} else if s.global.Session != "" || strings.HasPrefix(posTarget, protocol.PrefixSession) {
		if posTarget == "" && s.getenv("WEFT_BLOCK") == "" {
			targetKind = "session"
		} else if strings.HasPrefix(posTarget, protocol.PrefixSession) {
			targetKind = "session"
		}
	}

	switch targetKind {
	case "session":
		sessID, err := s.resolveSessionID(waitCtx, c, posTarget)
		if err != nil {
			return err
		}
		_, _ = c.AttachSession(waitCtx, sessID)
		return s.waitForSessionEnd(waitCtx, c, evCh, sessID)

	case "window":
		sessID, err := s.resolveSessionID(waitCtx, c, "")
		if err != nil {
			return err
		}
		_, win, err := s.resolveWindow(waitCtx, c, sessID, posTarget)
		if err != nil {
			return err
		}
		_, _ = c.AttachSession(waitCtx, sessID)
		return s.waitForWindowEnd(waitCtx, c, evCh, sessID, win.WindowID)

	default:
		blk, err := s.resolveBlock(waitCtx, c, posTarget)
		if err != nil {
			return err
		}
		_, _ = c.AttachSession(waitCtx, blk.SessionID)
		return s.waitForBlockTarget(waitCtx, c, evCh, blk.SessionID, blk.Block.BlockID, desiredStatuses)
	}
}

func (s *runState) waitForBlockTarget(ctx context.Context, c *client.Client, evCh <-chan protocol.Event, sessID, blkID string, statuses map[string]bool) error {
	checkNow := func() (done bool, result map[string]any, err error) {
		blk, err := c.DescribeBlock(ctx, sessID, blkID)
		if err != nil {
			var rpcErr *protocol.RPCError
			if errors.As(err, &rpcErr) && rpcErr.Code == protocol.ErrCodeNotFound {
				return true, map[string]any{"block_id": blkID, "closed": true}, nil
			}
			return false, nil, nil
		}
		if blk == nil {
			return false, nil, nil
		}
		if len(statuses) > 0 && blk.Status != nil && statuses[strings.ToLower(blk.Status.State)] {
			return true, map[string]any{
				"block_id": blkID,
				"status":   blk.Status.State,
				"message":  blk.Status.Message,
			}, nil
		}
		if blk.Exited {
			code := 0
			if blk.ExitCode != nil {
				code = *blk.ExitCode
			}
			return true, map[string]any{
				"block_id":  blkID,
				"exited":    true,
				"exit_code": code,
			}, nil
		}
		return false, nil, nil
	}

	if done, res, err := checkNow(); err != nil {
		return err
	} else if done {
		return s.outputWaitResult(res)
	}

	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-evCh:
			if !ok {
				return client.ErrClientClosed
			}
			if ev.BlockID != "" && ev.BlockID != blkID {
				continue
			}
			if len(statuses) > 0 && (ev.Type == "block.status_changed" || ev.Type == "program.status" || ev.Type == "terminal.program_status" || ev.Type == "block.status") {
				var st protocol.ProgramStatus
				if json.Unmarshal(ev.Data, &st) == nil && statuses[strings.ToLower(st.State)] {
					return s.outputWaitResult(map[string]any{
						"block_id": blkID,
						"status":   st.State,
						"message":  st.Message,
					})
				}
			}
			if ev.Type == "block.exited" || ev.Type == "block.closed" || ev.Type == "terminal.exited" {
				res := map[string]any{"block_id": blkID, "exited": true}
				if len(ev.Data) > 0 {
					var payload struct {
						ExitCode *int `json:"exit_code"`
					}
					if json.Unmarshal(ev.Data, &payload) == nil && payload.ExitCode != nil {
						res["exit_code"] = *payload.ExitCode
					}
				}
				return s.outputWaitResult(res)
			}
		case <-poll.C:
			if done, res, err := checkNow(); err != nil {
				return err
			} else if done {
				return s.outputWaitResult(res)
			}
		}
	}
}

func (s *runState) waitForWindowEnd(ctx context.Context, c *client.Client, evCh <-chan protocol.Event, sessID, winID string) error {
	checkClosed := func() bool {
		view, err := c.ViewSession(ctx, sessID)
		if err != nil {
			var rpcErr *protocol.RPCError
			return errors.As(err, &rpcErr) && rpcErr.Code == protocol.ErrCodeNotFound
		}
		for _, w := range view.Windows {
			if w.WindowID == winID {
				return false
			}
		}
		return true
	}

	if checkClosed() {
		return s.outputWaitResult(map[string]any{"window_id": winID, "closed": true})
	}

	poll := time.NewTicker(150 * time.Millisecond)
	defer poll.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-evCh:
			if !ok {
				return client.ErrClientClosed
			}
			if (ev.Type == "window.closed" && ev.WindowID == winID) || (ev.Type == "session.destroyed" && ev.SessionID == sessID) {
				return s.outputWaitResult(map[string]any{"window_id": winID, "closed": true})
			}
		case <-poll.C:
			if checkClosed() {
				return s.outputWaitResult(map[string]any{"window_id": winID, "closed": true})
			}
		}
	}
}

func (s *runState) waitForSessionEnd(ctx context.Context, c *client.Client, evCh <-chan protocol.Event, sessID string) error {
	checkDestroyed := func() bool {
		_, err := c.ViewSession(ctx, sessID)
		if err != nil {
			var rpcErr *protocol.RPCError
			return errors.As(err, &rpcErr) && rpcErr.Code == protocol.ErrCodeNotFound
		}
		return false
	}

	if checkDestroyed() {
		return s.outputWaitResult(map[string]any{"session_id": sessID, "destroyed": true})
	}

	poll := time.NewTicker(150 * time.Millisecond)
	defer poll.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-evCh:
			if !ok {
				return client.ErrClientClosed
			}
			if ev.Type == "session.destroyed" && ev.SessionID == sessID {
				return s.outputWaitResult(map[string]any{"session_id": sessID, "destroyed": true})
			}
		case <-poll.C:
			if checkDestroyed() {
				return s.outputWaitResult(map[string]any{"session_id": sessID, "destroyed": true})
			}
		}
	}
}

func (s *runState) outputWaitResult(res map[string]any) error {
	if s.global.JSON {
		return s.writeJSON(res)
	}
	if blk, ok := res["block_id"].(string); ok {
		if st, ok := res["status"].(string); ok {
			fmt.Fprintf(s.stdout, "block %s reached status %s\n", shortID(blk), st)
			return nil
		}
		if code, ok := res["exit_code"].(int); ok {
			fmt.Fprintf(s.stdout, "block %s exited (code %d)\n", shortID(blk), code)
			return nil
		}
		fmt.Fprintf(s.stdout, "block %s ended\n", shortID(blk))
		return nil
	}
	if win, ok := res["window_id"].(string); ok {
		fmt.Fprintf(s.stdout, "window %s closed\n", shortID(win))
		return nil
	}
	if sess, ok := res["session_id"].(string); ok {
		fmt.Fprintf(s.stdout, "session %s ended\n", shortID(sess))
		return nil
	}
	fmt.Fprintln(s.stdout, "done")
	return nil
}

// --- weft api ---

func (s *runState) cmdAPI(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("api", nil)
		return nil
	}

	switch sub {
	case "list", "ls":
		return s.cmdAPIList(ctx, rest)
	case "describe":
		return s.cmdAPIDescribe(ctx, rest)
	case "call":
		return s.cmdAPICall(ctx, rest)
	default:
		// Support shorthand `weft api session.list '{}'` when sub looks like a dotted RPC method.
		if strings.Contains(sub, ".") {
			return s.cmdAPICall(ctx, append([]string{sub}, rest...))
		}
		return errUsage("unknown api subcommand %q (expected list, describe, call)", sub)
	}
}

func (s *runState) cmdAPIList(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("api", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("api list takes no positional arguments")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	methods, err := c.APIList(ctx)
	if err != nil {
		return err
	}
	if methods == nil {
		methods = []protocol.MethodDoc{}
	}
	sort.Slice(methods, func(i, j int) bool { return methods[i].Name < methods[j].Name })

	if s.global.JSON {
		return s.writeJSON(methods)
	}
	if len(methods) == 0 {
		fmt.Fprintln(s.stdout, "No RPC methods reported.")
		return nil
	}
	rows := make([][]string, 0, len(methods))
	for _, m := range methods {
		cat := m.Category
		if cat == "" {
			cat = "-"
		}
		summary := m.Summary
		if summary == "" {
			summary = m.Description
		}
		if summary == "" {
			summary = "-"
		}
		rows = append(rows, []string{m.Name, cat, summary})
	}
	return s.writeTable([]string{"METHOD", "CATEGORY", "SUMMARY"}, rows)
}

func (s *runState) cmdAPIDescribe(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("api", nil)
		return nil
	}
	if len(parsed.positionals) != 1 {
		return errUsage("api describe requires a METHOD name")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	doc, err := c.APIDescribe(ctx, parsed.positionals[0])
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(doc)
	}

	fmt.Fprintf(s.stdout, "Method:      %s\n", doc.Name)
	if doc.Category != "" {
		fmt.Fprintf(s.stdout, "Category:    %s\n", doc.Category)
	}
	if doc.Summary != "" {
		fmt.Fprintf(s.stdout, "Summary:     %s\n", doc.Summary)
	}
	if doc.Description != "" && doc.Description != doc.Summary {
		fmt.Fprintf(s.stdout, "Description: %s\n", doc.Description)
	}
	if doc.Streaming {
		fmt.Fprintln(s.stdout, "Streaming:   true")
	}
	if len(doc.ParamsSchema) > 0 {
		raw, _ := json.MarshalIndent(doc.ParamsSchema, "  ", "  ")
		fmt.Fprintf(s.stdout, "Params:\n  %s\n", string(raw))
	}
	if len(doc.ResultSchema) > 0 {
		raw, _ := json.MarshalIndent(doc.ResultSchema, "  ", "  ")
		fmt.Fprintf(s.stdout, "Result:\n  %s\n", string(raw))
	}
	return nil
}

func (s *runState) cmdAPICall(ctx context.Context, args []string) error {
	var jsonParams string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "json-params", kind: flagString, onString: func(v string) { jsonParams = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("api", nil)
		return nil
	}
	if len(parsed.positionals) == 0 {
		return errUsage("api call requires a METHOD name")
	}

	method := parsed.positionals[0]
	params, err := parseKeyValueArgs(parsed.positionals[1:], jsonParams)
	if err != nil {
		return err
	}
	var payload any
	if len(params) > 0 {
		payload = params
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	var sessID string
	if s.global.Session != "" || s.getenv("WEFT_SESSION") != "" {
		sessID, err = s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
	}

	raw, err := c.RawCall(ctx, method, sessID, payload)
	if err != nil {
		return err
	}
	return s.printRawResult(raw, "ok")
}

// --- weft actions ---

type actionEntry struct {
	Name        string         `json:"name"`
	Scope       string         `json:"scope"`
	Description string         `json:"description,omitempty"`
	Source      string         `json:"source,omitempty"`
	Args        map[string]any `json:"args,omitempty"`
}

var builtinActions = []actionEntry{
	{Name: "tab.create", Scope: "server", Description: "Create a new window tab"},
	{Name: "tab.close", Scope: "server", Description: "Close the active window tab"},
	{Name: "tab.next", Scope: "server", Description: "Focus next window tab"},
	{Name: "tab.prev", Scope: "server", Description: "Focus previous window tab"},
	{Name: "tab.select", Scope: "server", Description: "Select window tab by 1-based index"},
	{Name: "pane.split", Scope: "server", Description: "Split the focused pane"},
	{Name: "pane.close", Scope: "server", Description: "Close the focused pane"},
	{Name: "pane.focus", Scope: "server", Description: "Move focus to another pane"},
	{Name: "pane.zoom", Scope: "server", Description: "Toggle zoom on the focused pane"},
	{Name: "pane.resize", Scope: "server", Description: "Resize the focused pane"},
	{Name: "pane.undo_close", Scope: "server", Description: "Restore the most recently closed pane"},
	{Name: "pane.find", Scope: "client", Description: "Open terminal find bar in the focused pane"},
	{Name: "window.create", Scope: "client", Description: "Open a new native application window"},
	{Name: "client.url.open", Scope: "client", Description: "Open a URL or file on the connected client"},
	{Name: "ui.sidebar.toggle", Scope: "client", Description: "Toggle the session/tab sidebar"},
	{Name: "ui.palette.toggle", Scope: "client", Description: "Toggle the command palette"},
	{Name: "ui.settings.open", Scope: "client", Description: "Open settings view"},
	{Name: "ui.font.increase", Scope: "client", Description: "Increase terminal font size"},
	{Name: "ui.font.decrease", Scope: "client", Description: "Decrease terminal font size"},
	{Name: "ui.font.reset", Scope: "client", Description: "Reset terminal font size to default"},
}

func (s *runState) cmdActions(ctx context.Context, args []string) error {
	var configPath string
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "config", kind: flagString, onString: func(v string) { configPath = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("actions", nil)
		return nil
	}
	if len(parsed.positionals) > 0 {
		return errUsage("actions takes no positional arguments")
	}

	byName := make(map[string]actionEntry)
	if s.global.Client == "" {
		for _, a := range builtinActions {
			byName[a.Name] = a
		}
		for _, sp := range protocol.DesktopWindowActions() {
			byName[sp.Name] = actionEntry{Name: sp.Name, Scope: "client", Description: sp.Description}
		}
		for _, sp := range protocol.LayoutActions() {
			byName[sp.Name] = actionEntry{Name: sp.Name, Scope: "server", Description: sp.Description, Args: sp.Args}
		}

		cfgPath := configPath
		if cfgPath == "" {
			cfgPath = s.defaultConfigPath()
		}
		if snap, err := config.Check(cfgPath); err == nil && snap != nil {
			for _, a := range snap.Actions {
				byName[a.Name] = actionEntry{
					Name:        a.Name,
					Scope:       "lua",
					Description: a.Description,
					Source:      a.Source,
				}
			}
		}
	}

	// Enrich from live server (block types & server/client actions if available).
	if c, dialErr := s.dialNoAutostart(ctx); dialErr == nil {
		defer c.Close()

		if s.global.Client != "" {
			cl, clErr := s.resolveClient(ctx, c, s.global.Client)
			if clErr != nil {
				return clErr
			}
			specs, err := clientActions(ctx, c, cl)
			if err != nil {
				return err
			}
			for _, sp := range specs {
				byName[sp.Name] = actionEntry{Name: sp.Name, Scope: "client", Description: sp.Description, Args: sp.Args}
			}
		} else {
			if raw, err := c.RawCall(ctx, "actions.list", "", nil); err == nil && len(raw) > 0 {
				var specs []protocol.ActionSpec
				if json.Unmarshal(raw, &specs) == nil {
					for _, sp := range specs {
						byName[sp.Name] = actionEntry{
							Name:        sp.Name,
							Scope:       "server",
							Description: sp.Description,
							Args:        sp.Args,
						}
					}
				}
			}
			if types, err := c.BlockTypes(ctx); err == nil {
				for _, bt := range types {
					name := "block.new:" + bt.Name
					byName[name] = actionEntry{
						Name:        name,
						Scope:       "block",
						Description: bt.Description,
					}
				}
			}
		}
	} else if s.global.Client != "" {
		return dialErr
	}

	entries := make([]actionEntry, 0, len(byName))
	for _, e := range byName {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Scope != entries[j].Scope {
			return entries[i].Scope < entries[j].Scope
		}
		return entries[i].Name < entries[j].Name
	})

	if s.global.JSON {
		return s.writeJSON(entries)
	}
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		desc := e.Description
		if desc == "" {
			desc = "-"
		}
		rows = append(rows, []string{e.Name, e.Scope, desc})
	}
	return s.writeTable([]string{"ACTION", "SCOPE", "DESCRIPTION"}, rows)
}
