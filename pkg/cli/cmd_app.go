package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func (s *runState) cmdApp(ctx context.Context, args []string) error {
	sub, rest, err := s.extractLeadingCommand(args)
	if err != nil {
		return err
	}
	var on, off, toggle bool
	parsed, err := s.parseCommandFlags(rest, []flagDef{
		{name: "on", kind: flagBool, onBool: func(v bool) { on = v }},
		{name: "off", kind: flagBool, onBool: func(v bool) { off = v }},
		{name: "toggle", kind: flagBool, onBool: func(v bool) { toggle = v }},
	})
	if err != nil {
		return err
	}
	if sub == "" || s.global.Help {
		s.printCommandHelp("app", nil)
		return nil
	}
	if len(parsed.positionals) != 0 || len(parsed.passthrough) != 0 {
		return errUsage("app %s takes no arguments", sub)
	}
	if (on && off) || (toggle && (on || off)) {
		return errUsage("choose one of --on, --off or --toggle")
	}
	switch sub {
	case "fullscreen":
		switch {
		case on:
			sub += ".on"
		case off:
			sub += ".off"
		default:
			sub += ".toggle"
		}
	case "maximize":
		if toggle {
			sub += ".toggle"
		} else if off {
			sub = "restore"
		}
	case "new", "close", "minimize", "restore":
		if on || off || toggle {
			return errUsage("app %s takes no state flags", sub)
		}
	default:
		return errUsage("unknown app command %q", sub)
	}
	return s.performWindowAction(ctx, "client.window."+sub, nil)
}

func clientActions(ctx context.Context, c *client.Client, cl *protocol.ClientRecord) ([]protocol.ActionSpec, error) {
	raw, err := c.ClientPerform(ctx, cl.ClientID, cl.SessionID, "client.actions.list", nil)
	if err != nil {
		return nil, err
	}
	var actions []protocol.ActionSpec
	if err := json.Unmarshal(raw, &actions); err != nil || actions == nil {
		return nil, fmt.Errorf("client %s does not report supported actions, update the Weft app", cl.ClientID)
	}
	return actions, nil
}

func (s *runState) performWindowAction(ctx context.Context, action string, args map[string]any) error {
	c, err := s.dialNoAutostart(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	target := s.global.Client
	if target == "" {
		target = s.getenv("WEFT_CLIENT")
	}
	var cl *protocol.ClientRecord
	if target != "" {
		cl, err = s.resolveClient(ctx, c, target)
		if err != nil {
			return err
		}
	} else {
		clients, err := c.ListClients(ctx)
		if err != nil {
			return err
		}
		for _, candidate := range clients {
			if candidate.Info.Kind != "gui" {
				continue
			}
			if cl != nil {
				return fmt.Errorf("multiple Weft windows connected, specify one with -C CLIENT")
			}
			cl = &candidate
		}
		if cl == nil {
			return fmt.Errorf("no Weft GUI client connected")
		}
	}
	if cl.Info.Kind != "gui" {
		return fmt.Errorf("client %s is not a GUI client", cl.ClientID)
	}
	// Older clients acknowledge unknown actions without performing them.
	actions, err := clientActions(ctx, c, cl)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(actions, func(a protocol.ActionSpec) bool { return a.Name == action }) {
		return fmt.Errorf("client %s does not support %q", cl.ClientID, action)
	}
	raw, err := c.ClientPerform(ctx, cl.ClientID, cl.SessionID, action, args)
	if err != nil {
		return err
	}
	return s.printRawResult(raw, "requested "+action)
}
