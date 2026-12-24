package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func (s *runState) cmdFocus(ctx context.Context, args []string) error {
	var (
		direction string
		back      bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "direction", short: "d", kind: flagString, onString: func(v string) { direction = v }},
		{name: "back", kind: flagBool, onBool: func(v bool) { back = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("focus", nil)
		return nil
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	if back {
		sessID, err := s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
		view, err := c.FocusHistoryReverse(ctx, sessID)
		if err != nil {
			return err
		}
		return s.outputSessionFocus(view)
	}

	target := ""
	if len(parsed.positionals) > 1 {
		return errUsage("focus accepts at most one positional argument")
	}
	if len(parsed.positionals) == 1 {
		arg := parsed.positionals[0]
		if direction == "" && isFocusDirection(arg) {
			direction = arg
		} else {
			target = arg
		}
	}

	if direction != "" {
		sessID, err := s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
		var view *protocol.SessionView
		switch strings.ToLower(direction) {
		case "left", "right", "up", "down":
			view, err = c.FocusDirection(ctx, sessID, strings.ToLower(direction))
		case "next":
			view, err = c.FocusNextPane(ctx, sessID)
		case "prev", "previous":
			view, err = c.FocusPrevPane(ctx, sessID)
		default:
			return errUsage("invalid focus direction %q (expected left, right, up, down, next, or prev)", direction)
		}
		if err != nil {
			return err
		}
		return s.outputSessionFocus(view)
	}

	if target == "" && s.global.Window != "" && s.global.Block == "" {
		sessID, err := s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
		_, win, err := s.resolveWindow(ctx, c, sessID, s.global.Window)
		if err != nil {
			return err
		}
		view, err := c.FocusWindow(ctx, sessID, win.WindowID)
		if err != nil {
			return err
		}
		return s.outputSessionFocus(view)
	}

	if strings.HasPrefix(target, protocol.PrefixWindow) {
		sessID, err := s.resolveSessionID(ctx, c, "")
		if err != nil {
			return err
		}
		_, win, err := s.resolveWindow(ctx, c, sessID, target)
		if err != nil {
			return err
		}
		view, err := c.FocusWindow(ctx, sessID, win.WindowID)
		if err != nil {
			return err
		}
		return s.outputSessionFocus(view)
	}

	blk, err := s.resolveBlock(ctx, c, target)
	if err != nil {
		return err
	}
	view, err := c.FocusBlock(ctx, blk.SessionID, blk.Block.BlockID)
	if err != nil {
		return err
	}
	return s.outputSessionFocus(view)
}

func isFocusDirection(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "left", "right", "up", "down", "next", "prev", "previous":
		return true
	default:
		return false
	}
}

func (s *runState) outputSessionFocus(view *protocol.SessionView) error {
	if s.global.JSON {
		return s.writeJSON(view)
	}
	if view == nil {
		return nil
	}
	for _, w := range view.Windows {
		if w.WindowID == view.ActiveWindowID {
			if w.FocusedBlockID != "" {
				fmt.Fprintln(s.stdout, w.FocusedBlockID)
				return nil
			}
			fmt.Fprintln(s.stdout, w.WindowID)
			return nil
		}
	}
	fmt.Fprintln(s.stdout, view.SessionID)
	return nil
}

func (s *runState) cmdZoom(ctx context.Context, args []string) error {
	var (
		onFlag     bool
		offFlag    bool
		toggleFlag bool
		stateStr   string
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "on", kind: flagBool, onBool: func(v bool) { onFlag = v }},
		{name: "off", kind: flagBool, onBool: func(v bool) { offFlag = v }},
		{name: "toggle", kind: flagBool, onBool: func(v bool) { toggleFlag = v }},
		{name: "state", kind: flagString, onString: func(v string) { stateStr = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("zoom", nil)
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(stateStr)) {
	case "on", "true":
		onFlag = true
	case "off", "false":
		offFlag = true
	case "toggle":
		toggleFlag = true
	case "":
	default:
		return errUsage("invalid --state %q (expected on, off, or toggle)", stateStr)
	}
	if (onFlag && offFlag) || (onFlag && toggleFlag) || (offFlag && toggleFlag) {
		return errUsage("zoom flags --on, --off, and --toggle are mutually exclusive")
	}

	var blkArg string
	if len(parsed.positionals) > 1 {
		return errUsage("zoom accepts at most one BLOCK argument")
	}
	if len(parsed.positionals) == 1 {
		blkArg = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	blk, err := s.resolveBlock(ctx, c, blkArg)
	if err != nil {
		return err
	}

	view, err := c.ViewSession(ctx, blk.SessionID)
	if err != nil {
		return err
	}

	var currentlyZoomed string
	for _, w := range view.Windows {
		if w.WindowID == blk.WindowID {
			currentlyZoomed = w.ZoomedBlockID
			break
		}
	}

	needCall := true
	if onFlag && currentlyZoomed == blk.Block.BlockID {
		needCall = false
	} else if offFlag && currentlyZoomed == "" {
		needCall = false
	}

	if needCall {
		targetID := blk.Block.BlockID
		if offFlag && currentlyZoomed != "" {
			targetID = currentlyZoomed
		}
		view, err = c.ZoomBlock(ctx, blk.SessionID, targetID)
		if err != nil {
			return err
		}
	}

	if s.global.JSON {
		return s.writeJSON(view)
	}
	zoomedID := ""
	if view != nil {
		for _, w := range view.Windows {
			if w.WindowID == blk.WindowID {
				zoomedID = w.ZoomedBlockID
				break
			}
		}
	}
	if zoomedID != "" {
		fmt.Fprintf(s.stdout, "zoomed %s\n", zoomedID)
	} else {
		fmt.Fprintln(s.stdout, "unzoomed")
	}
	return nil
}

func (s *runState) cmdMove(ctx context.Context, args []string) error {
	var (
		beside     string
		splitDir   string
		targetWin  string
		floatFlag  bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "beside", kind: flagString, onString: func(v string) { beside = v }},
		{name: "split", kind: flagString, onString: func(v string) { splitDir = v }},
		{name: "to", kind: flagString, onString: func(v string) { splitDir = v }},
		{name: "target-window", kind: flagString, onString: func(v string) { targetWin = v }},
		{name: "float", kind: flagBool, onBool: func(v bool) { floatFlag = v }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("move", nil)
		return nil
	}

	var blkArg string
	if len(parsed.positionals) > 1 {
		return errUsage("move accepts at most one BLOCK positional argument")
	}
	if len(parsed.positionals) == 1 {
		blkArg = parsed.positionals[0]
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	src, err := s.resolveBlock(ctx, c, blkArg)
	if err != nil {
		return err
	}

	if floatFlag {
		layer, err := c.FloatBlock(ctx, src.SessionID, client.FloatBlockParams{
			BlockID: src.Block.BlockID,
		})
		if err != nil {
			return err
		}
		if s.global.JSON {
			return s.writeJSON(layer)
		}
		fmt.Fprintf(s.stdout, "floated %s in %s\n", src.Block.BlockID, layer.LayerID)
		return nil
	}

	params := client.MoveBlockParams{
		BlockID: src.Block.BlockID,
	}

	if beside != "" {
		dst, err := s.resolveBlockInSession(ctx, c, src.SessionID, beside)
		if err != nil {
			return err
		}
		axis, direction, before, err := mapSplitDirection(splitDir)
		if err != nil {
			return err
		}
		params.TargetBlockID = dst.Block.BlockID
		params.TargetWindowID = dst.WindowID
		params.Axis = axis
		params.Direction = direction
		params.Before = before
	} else if targetWin != "" || s.global.Window != "" {
		winSpec := targetWin
		if winSpec == "" {
			winSpec = s.global.Window
		}
		_, win, err := s.resolveWindow(ctx, c, src.SessionID, winSpec)
		if err != nil {
			return err
		}
		params.TargetWindowID = win.WindowID
	} else if splitDir != "" {
		axis, direction, before, err := mapSplitDirection(splitDir)
		if err != nil {
			return err
		}
		params.Axis = axis
		params.Direction = direction
		params.Before = before
	} else {
		return errUsage("move requires --beside TARGET, --target-window WINDOW, --split DIR, or --float")
	}

	view, err := c.MoveBlock(ctx, src.SessionID, params)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintf(s.stdout, "moved %s\n", src.Block.BlockID)
	return nil
}

func (s *runState) cmdSwap(ctx context.Context, args []string) error {
	parsed, err := s.parseCommandFlags(args, nil)
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("swap", nil)
		return nil
	}
	if len(parsed.positionals) != 2 {
		return errUsage("swap requires two block arguments: BLOCK_A BLOCK_B")
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	blkA, err := s.resolveBlock(ctx, c, parsed.positionals[0])
	if err != nil {
		return err
	}
	blkB, err := s.resolveBlockInSession(ctx, c, blkA.SessionID, parsed.positionals[1])
	if err != nil {
		return err
	}

	view, err := c.SwapBlocks(ctx, blkA.SessionID, blkA.Block.BlockID, blkB.Block.BlockID)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintf(s.stdout, "swapped %s <-> %s\n", shortID(blkA.Block.BlockID), shortID(blkB.Block.BlockID))
	return nil
}

func (s *runState) cmdResize(ctx context.Context, args []string) error {
	var (
		direction string
		amount    int
		hasAmount bool
		delta     float64
		hasDelta  bool
		ratio     float64
		hasRatio  bool
	)
	parsed, err := s.parseCommandFlags(args, []flagDef{
		{name: "direction", short: "d", kind: flagString, onString: func(v string) { direction = v }},
		{name: "amount", kind: flagInt, onInt: func(v int) { amount = v; hasAmount = true }},
		{name: "delta", kind: flagFloat, onFloat: func(v float64) { delta = v; hasDelta = true }},
		{name: "ratio", kind: flagFloat, onFloat: func(v float64) { ratio = v; hasRatio = true }},
	})
	if err != nil {
		return err
	}
	if s.global.Help {
		s.printCommandHelp("resize", nil)
		return nil
	}
	if len(parsed.positionals) > 1 {
		return errUsage("resize accepts at most one positional direction argument")
	}
	if len(parsed.positionals) == 1 && direction == "" {
		direction = parsed.positionals[0]
	}

	if direction == "" && !hasRatio {
		return errUsage("resize requires --direction left|right|up|down (or --ratio)")
	}
	if direction != "" {
		switch strings.ToLower(direction) {
		case "left", "right", "up", "down":
			direction = strings.ToLower(direction)
		default:
			return errUsage("invalid resize direction %q (expected left, right, up, or down)", direction)
		}
	}

	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	blk, err := s.resolveBlock(ctx, c, "")
	if err != nil {
		return err
	}

	params := client.ResizePaneParams{
		WindowID:  blk.WindowID,
		BlockID:   blk.Block.BlockID,
		Direction: direction,
	}
	if hasRatio {
		r := ratio
		params.Ratio = &r
	} else if hasDelta {
		params.Delta = delta
	} else if hasAmount {
		params.Delta = float64(amount) / 100.0
	} else {
		params.Delta = 0.05
	}

	view, err := c.ResizePane(ctx, blk.SessionID, params)
	if err != nil {
		return err
	}
	if s.global.JSON {
		return s.writeJSON(view)
	}
	fmt.Fprintf(s.stdout, "resized %s\n", shortID(blk.Block.BlockID))
	return nil
}
