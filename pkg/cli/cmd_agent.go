package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/nsgo-dev/nsgo-terminal/pkg/agent"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// cmdStatus reports explicit OSC 7501 program/agent status to the current Weft
// block (via server RPC when WEFT_SOCKET + WEFT_BLOCK are present, or via raw
// OSC 7501 output for embedded local Weft GUI terminals).
//
// Usage:
//
//	weft status <working|blocked|done|error|idle|clear> [message...] [--agent NAME] [--progress N]
func (s *runState) cmdStatus(ctx context.Context, args []string) error {
	var (
		agentName   string
		label       string
		progressRaw string
		emitOSC     bool
	)
	pf, err := s.parseCommandFlags(args, []flagDef{
		{name: "agent", short: "a", kind: flagString, onString: func(v string) { agentName = v }},
		{name: "label", short: "l", kind: flagString, onString: func(v string) { label = v }},
		{name: "progress", short: "p", kind: flagString, onString: func(v string) { progressRaw = v }},
		{name: "osc", kind: flagBool, onBool: func(v bool) { emitOSC = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("status", nil)
		return nil
	}
	if len(pf.positionals) == 0 {
		return errUsage("usage: weft status <working|blocked|done|error|idle|clear> [message...]")
	}

	stateNorm, ok := normalizeCLIStatusState(pf.positionals[0])
	if !ok {
		return errUsage("invalid status %q (want working, blocked, done, error, idle, or clear)", pf.positionals[0])
	}
	msg := strings.TrimSpace(strings.Join(pf.positionals[1:], " "))

	payload := protocol.ProgramStatus{
		State:   stateNorm,
		Message: msg,
	}
	if agentName != "" {
		if info, found := agent.Lookup(agentName); found {
			payload.ID = string(info.Kind)
			if label == "" {
				label = info.Name
			}
		} else {
			payload.ID = strings.ToLower(strings.TrimSpace(agentName))
			if label == "" {
				label = strings.TrimSpace(agentName)
			}
		}
	}
	if label != "" {
		payload.Label = label
	}
	if progressRaw != "" {
		raw := strings.TrimSuffix(strings.TrimSpace(progressRaw), "%")
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || v < 0 || v > 100 {
			return errUsage("invalid --progress %q (want 0..100 or 0..1)", progressRaw)
		}
		if v > 1 {
			v = v / 100.0
		}
		payload.Progress = &v
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	oscSeq := "\x1b]7501;" + string(encoded) + "\x07"

	// Prefer direct RPC when targeting a Weft server block (via flags or WEFT_SOCKET + WEFT_BLOCK).
	blockID := s.global.Block
	if blockID == "" {
		blockID = s.getenv("WEFT_BLOCK")
	}
	sessID := s.global.Session
	if sessID == "" {
		sessID = s.getenv("WEFT_SESSION")
	}
	hasServerTarget := s.global.Socket != "" || s.global.Server != "" ||
		s.getenv("WEFT_SOCKET") != "" || s.getenv("WEFT_SERVER") != "" || s.getenv("WEFT_HOST") != ""

	if !emitOSC && blockID != "" && hasServerTarget {
		c, dialErr := s.dialNoAutostart(ctx)
		if dialErr == nil {
			defer c.Close()
			if _, rpcErr := c.RawCall(ctx, "block.event", sessID, map[string]any{
				"block_id": blockID,
				"event":    "osc",
				"data":     map[string]any{"data": oscSeq},
			}); rpcErr == nil {
				if s.global.JSON {
					return s.writeJSON(map[string]any{"ok": true, "transport": "rpc", "block_id": blockID, "status": payload})
				}
				return nil
			}
		}
	}

	// Fallback / local embedded Weft GUI terminal: emit OSC 7501 directly to TTY or stdout.
	if s.global.JSON {
		return s.writeJSON(map[string]any{"ok": true, "transport": "osc", "osc": oscSeq, "status": payload})
	}
	if !emitOSC {
		if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
			_, _ = tty.WriteString(oscSeq)
			_ = tty.Close()
			return nil
		}
	}
	_, err = fmt.Fprint(s.stdout, oscSeq)
	return err
}

func normalizeCLIStatusState(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "working", "running", "busy":
		return protocol.ProgramStateWorking, true
	case "blocked", "waiting", "approval", "attention":
		return protocol.ProgramStateBlocked, true
	case "done", "complete", "completed", "success":
		return protocol.ProgramStateDone, true
	case "error", "failed", "fail":
		return protocol.ProgramStateError, true
	case "idle", "clear", "none":
		return protocol.ProgramStateIdle, true
	default:
		return "", false
	}
}

// cmdAgent manages AI coding agent status inspection and hook installation.
func (s *runState) cmdAgent(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		s.printCommandHelp("agent", nil)
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return s.cmdAgentList(rest)
	case "status":
		return s.cmdAgentStatus(ctx, rest)
	case "hooks":
		return s.cmdAgentHooks(rest)
	case "message", "msg":
		return s.cmdAgentMessage(ctx, rest)
	case "inbox":
		return s.cmdAgentInbox(ctx, rest)
	default:
		return errUsage("unknown agent subcommand %q (want: list, status, hooks, message, inbox)", sub)
	}
}

func (s *runState) cmdAgentList(args []string) error {
	if _, err := s.parseCommandFlags(args, nil); err != nil {
		return err
	}
	all := agent.All()
	if s.global.JSON {
		return s.writeJSON(all)
	}
	tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "AGENT\tNAME\tDETECTION\tCOMMANDS")
	for _, info := range all {
		mode := "zero-config"
		if info.SupportsHooks {
			mode = "zero-config + hooks"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", info.Kind, info.Name, mode, strings.Join(info.Commands, ", "))
	}
	return tw.Flush()
}

type agentBlockStatus struct {
	SessionID string `json:"session_id"`
	Session   string `json:"session"`
	WindowID  string `json:"window_id"`
	Window    string `json:"window"`
	BlockID   string `json:"block_id"`
	Agent     string `json:"agent,omitempty"`
	State     string `json:"state"`
	Message   string `json:"message,omitempty"`
	Pwd       string `json:"pwd,omitempty"`
}

func (s *runState) cmdAgentStatus(ctx context.Context, args []string) error {
	if _, err := s.parseCommandFlags(args, nil); err != nil {
		return err
	}
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	summaries, err := c.ListSessions(ctx)
	if err != nil {
		return err
	}
	var rows []agentBlockStatus
	for _, sum := range summaries {
		sv, viewErr := c.ViewSession(ctx, sum.SessionID)
		if viewErr != nil || sv == nil {
			continue
		}
		for _, wv := range sv.Windows {
			for _, lv := range wv.Layers {
				for _, bv := range lv.Blocks {
					if bv.Status == nil || bv.Status.State == "" || bv.Status.State == protocol.ProgramStateIdle {
						continue
					}
					agentName := bv.Status.Label
					if agentName == "" {
						agentName = bv.Status.ID
					}
					rows = append(rows, agentBlockStatus{
						SessionID: sv.SessionID,
						Session:   sv.Label,
						WindowID:  wv.WindowID,
						Window:    wv.Label,
						BlockID:   bv.BlockID,
						Agent:     agentName,
						State:     bv.Status.State,
						Message:   bv.Status.Message,
						Pwd:       bv.Pwd,
					})
				}
			}
		}
	}
	if s.global.JSON {
		if rows == nil {
			rows = []agentBlockStatus{}
		}
		return s.writeJSON(rows)
	}
	if len(rows) == 0 {
		fmt.Fprintln(s.stdout, "No active agents or program statuses.")
		return nil
	}
	tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tTAB\tAGENT\tSTATE\tMESSAGE\tBLOCK")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Session, r.Window, r.Agent, r.State, r.Message, r.BlockID)
	}
	return tw.Flush()
}

func (s *runState) cmdAgentHooks(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		s.printCommandHelp("agent", nil)
		return nil
	}
	action := args[0]
	rest := args[1:]

	var (
		dryRun  bool
		cfgPath string
		weftBin string
	)
	pf, err := s.parseCommandFlags(rest, []flagDef{
		{name: "dry-run", kind: flagBool, onBool: func(v bool) { dryRun = v }},
		{name: "path", kind: flagString, onString: func(v string) { cfgPath = v }},
		{name: "bin", kind: flagString, onString: func(v string) { weftBin = v }},
	})
	if err != nil {
		return err
	}

	switch action {
	case "status", "doctor":
		targets := []agent.Kind{agent.KindClaude, agent.KindCodex, agent.KindGemini}
		if len(pf.positionals) > 0 && strings.ToLower(strings.TrimSpace(pf.positionals[0])) != "all" {
			info, ok := agent.Lookup(pf.positionals[0])
			if !ok {
				return errUsage("unknown agent %q (want: claude, codex, gemini, or all)", pf.positionals[0])
			}
			targets = []agent.Kind{info.Kind}
		}
		var statuses []agent.HookStatus
		for _, kind := range targets {
			p := ""
			if len(targets) == 1 {
				p = cfgPath
			}
			statuses = append(statuses, agent.InspectHooks(kind, agent.InstallOptions{
				WeftBin: weftBin,
				Path:    p,
			}))
		}
		if s.global.JSON {
			return s.writeJSON(statuses)
		}
		tw := tabwriter.NewWriter(s.stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "AGENT\tHOOKS\tWEFT BIN\tCONFIG")
		for _, st := range statuses {
			hookState := "not installed"
			if st.Installed {
				hookState = "installed"
			} else if !st.SupportsHooks {
				hookState = "zero-config"
			}
			binState := "missing from PATH"
			if st.WeftInPath {
				binState = st.WeftPath
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", st.Name, hookState, binState, st.Path)
		}
		return tw.Flush()
	}

	if len(pf.positionals) == 0 {
		return errUsage("usage: weft agent hooks <print|install|uninstall|status|doctor> <claude|codex|gemini|all>")
	}
	target := strings.ToLower(strings.TrimSpace(pf.positionals[0]))

	switch action {
	case "print":
		info, ok := agent.Lookup(target)
		if !ok {
			return errUsage("unknown agent %q (want: claude, codex, gemini)", target)
		}
		out, err := agent.RenderHookConfig(info.Kind, weftBin)
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(s.stdout, out)
		return err

	case "install", "uninstall", "remove":
		removing := action == "uninstall" || action == "remove"
		var targets []agent.Kind
		if target == "all" {
			targets = []agent.Kind{agent.KindClaude, agent.KindCodex, agent.KindGemini}
		} else {
			info, ok := agent.Lookup(target)
			if !ok {
				return errUsage("unknown agent %q (want: claude, codex, gemini, or all)", target)
			}
			targets = []agent.Kind{info.Kind}
		}
		var results []agent.InstallResult
		for _, kind := range targets {
			p := ""
			if len(targets) == 1 {
				p = cfgPath
			}
			opts := agent.InstallOptions{
				WeftBin: weftBin,
				Path:    p,
				DryRun:  dryRun,
			}
			var (
				res agent.InstallResult
				err error
			)
			if removing {
				res, err = agent.UninstallHooks(kind, opts)
			} else {
				res, err = agent.InstallHooks(kind, opts)
			}
			if err != nil {
				return err
			}
			results = append(results, res)
		}
		if s.global.JSON {
			return s.writeJSON(results)
		}
		for _, r := range results {
			verb := "unchanged"
			if r.Changed {
				if r.DryRun {
					verb = "would update"
				} else if removing {
					verb = "removed"
				} else {
					verb = "installed"
				}
			}
			if r.Note != "" {
				fmt.Fprintf(s.stdout, "%s (%s): %s — %s\n", r.Name, r.Path, verb, r.Note)
			} else {
				fmt.Fprintf(s.stdout, "%s (%s): %s\n", r.Name, r.Path, verb)
			}
		}
		return nil

	default:
		return errUsage("unknown hooks action %q (want: print, install, uninstall, status, doctor)", action)
	}
}
