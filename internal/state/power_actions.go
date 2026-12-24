package state

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// renameTab updates a window's display label.
// RenameWindow names a tab, or names it after its active pane again when label is empty.
func (s *Store) RenameWindow(windowID, label string) {
	if strings.TrimSpace(label) != "" {
		s.renameTab(windowID, label)
		return
	}
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.WindowID == windowID && w.Label != "" {
				w.Label = ""
				s.bump()
			}
		}
	}
}

func (s *Store) renameTab(windowID, label string) {
	label = strings.TrimSpace(label)
	if label == "" {
		return
	}
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.WindowID == windowID {
				if w.Label == "" && label == s.WindowTitle(w) {
					return // The tab goes on following its pane.
				}
				w.Label = label
				s.bump()
				if rs, ok := s.backend.(RemoteSyncer); ok {
					sid := sess.SessionID
					go func() { _ = rs.SyncRenameWindow(context.Background(), sid, windowID, label) }()
				}
				return
			}
		}
	}
}

// duplicateTab creates a new tab modeled after windowID (same title suffix & color tag).
func (s *Store) duplicateTab(windowID string) {
	sess := s.ActiveSession()
	if sess == nil {
		return
	}
	var src *WindowState
	for _, w := range sess.Windows {
		if w.WindowID == windowID {
			src = w
			break
		}
	}
	if src == nil {
		src = s.ActiveWindow()
	}
	label := ""
	colorTag := ""
	if src != nil {
		label = src.Label + " Copy"
		colorTag = src.ColorTag
	}
	s.newTab(label)
	if w := s.ActiveWindow(); w != nil && colorTag != "" {
		w.ColorTag = colorTag
		s.bump()
	}
}

// setTabColor assigns a semantic color tag to a tab.
func (s *Store) setTabColor(windowID, color string) {
	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.WindowID == windowID {
				w.ColorTag = color
				s.bump()
				return
			}
		}
	}
}

// swapPane swaps the focused pane with the next (+1) or previous (-1) pane in the tiled tree.
func (s *Store) swapPane(delta int) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil || win.Layout.Tiled == nil || win.Layout.Tiled.Tree == nil {
		return
	}
	order := win.Layout.Tiled.Tree.BlockOrder()
	if len(order) < 2 {
		return
	}
	cur := win.Layout.FocusedBlockID
	idx := 0
	for i, id := range order {
		if id == cur {
			idx = i
			break
		}
	}
	target := (idx + delta + len(order)) % len(order)
	if target == idx {
		return
	}
	if err := win.Layout.Tiled.Tree.Swap(order[idx], order[target]); err == nil {
		s.bump()
		if rs, ok := s.backend.(RemoteSyncer); ok {
			if sess := s.ActiveSession(); sess != nil {
				sid, b1, b2 := sess.SessionID, order[idx], order[target]
				go func() { _ = rs.SyncSwapBlocks(context.Background(), sid, b1, b2) }()
			}
		}
	}
}

// toggleReadOnly locks or unlocks the target (or focused) pane against accidental input.
func (s *Store) toggleReadOnly(blockID string) {
	var blk *BlockState
	if blockID != "" {
		blk = s.Blocks[blockID]
	} else {
		blk = s.ActiveBlock()
	}
	if blk == nil {
		return
	}
	blk.ReadOnly = !blk.ReadOnly
	s.StatusRev.Update(func(v uint64) uint64 { return v + 1 })
	s.bump()
}

// toggleBroadcast enables or disables multi-pane synchronized input on the active tab.
func (s *Store) toggleBroadcast() {
	win := s.ActiveWindow()
	if win == nil {
		return
	}
	win.Broadcast = !win.Broadcast
	s.bump()
}

// applyLayoutPreset reshapes the active tab into a standard flagship terminal split preset
// ("2-columns", "main-stack", "2x2-grid", "3-columns"), preserving existing panes and spawning
// any additional shells needed.
func (s *Store) applyLayoutPreset(preset string) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	// Preserve existing tiled block IDs in order.
	var existing []string
	if win.Layout.Tiled != nil && win.Layout.Tiled.Tree != nil {
		existing = append(existing, win.Layout.Tiled.Tree.BlockOrder()...)
	}
	need := 2
	switch preset {
	case "main-stack", "3-columns":
		need = 3
	case "2x2-grid":
		need = 4
	default:
		preset = "2-columns"
		need = 2
	}
	for len(existing) < need {
		if rs, ok := s.backend.(RemoteSyncer); ok && len(existing) > 0 {
			sess := s.ActiveSession()
			if sess == nil {
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			bv, err := rs.SyncSplit(ctx, sess.SessionID, existing[len(existing)-1], string(layout.DirRight))
			cancel()
			if err != nil || bv == nil {
				if err != nil {
					s.Notify(err.Error())
				}
				break
			}
			blk := s.createBlockWithID(bv.BlockID, bv.Label)
			existing = append(existing, blk.BlockID)
		} else {
			blk := s.newBlock("zsh")
			existing = append(existing, blk.BlockID)
		}
	}
	if len(existing) < need {
		return
	}
	// Dispose extra panes beyond preset count cleanly so no zombie PTYs leak.
	for i := need; i < len(existing); i++ {
		extraID := existing[i]
		if blk := s.Blocks[extraID]; blk != nil {
			if blk.Terminal != nil {
				_ = blk.Terminal.Close()
			}
			delete(s.Blocks, extraID)
		}
		if rs, ok := s.backend.(RemoteSyncer); ok {
			if sess := s.ActiveSession(); sess != nil {
				sid := sess.SessionID
				go func() { _ = rs.SyncCloseBlock(context.Background(), sid, extraID) }()
			}
		}
	}
	ids := existing[:need]

	var root *layout.Node
	switch preset {
	case "2-columns":
		root = &layout.Node{
			Axis:   layout.AxisHorizontal,
			Ratio:  0.5,
			First:  &layout.Node{BlockID: ids[0]},
			Second: &layout.Node{BlockID: ids[1]},
		}
	case "main-stack":
		root = &layout.Node{
			Axis:  layout.AxisHorizontal,
			Ratio: 0.6,
			First: &layout.Node{BlockID: ids[0]},
			Second: &layout.Node{
				Axis:   layout.AxisVertical,
				Ratio:  0.5,
				First:  &layout.Node{BlockID: ids[1]},
				Second: &layout.Node{BlockID: ids[2]},
			},
		}
	case "3-columns":
		root = &layout.Node{
			Axis:  layout.AxisHorizontal,
			Ratio: 0.333,
			First: &layout.Node{BlockID: ids[0]},
			Second: &layout.Node{
				Axis:   layout.AxisHorizontal,
				Ratio:  0.5,
				First:  &layout.Node{BlockID: ids[1]},
				Second: &layout.Node{BlockID: ids[2]},
			},
		}
	case "2x2-grid":
		root = &layout.Node{
			Axis:  layout.AxisHorizontal,
			Ratio: 0.5,
			First: &layout.Node{
				Axis:   layout.AxisVertical,
				Ratio:  0.5,
				First:  &layout.Node{BlockID: ids[0]},
				Second: &layout.Node{BlockID: ids[2]},
			},
			Second: &layout.Node{
				Axis:   layout.AxisVertical,
				Ratio:  0.5,
				First:  &layout.Node{BlockID: ids[1]},
				Second: &layout.Node{BlockID: ids[3]},
			},
		}
	}

	if win.Layout.Tiled == nil {
		win.Layout.Tiled = &layout.Layer{
			LayerID: protocol.NewLayerID(),
			Kind:    protocol.LayerKindTiled,
			Bounds:  [4]float64{0, 0, 1, 1},
		}
	}
	win.Layout.Tiled.Tree = &layout.Tree{Root: root}
	win.Layout.ZoomedBlockID = ""
	win.Layout.FocusedBlockID = ids[0]
	s.recordFocus(ids[0])
	s.bump()
}

// ActiveScrollbackText returns the active pane's current visible & scrollback text.
func (s *Store) ActiveScrollbackText() string {
	blk := s.ActiveBlock()
	if blk == nil || blk.Terminal == nil {
		return ""
	}
	return blk.Terminal.Text()
}

// ExportActiveScrollback writes the active pane's transcript to a timestamped .txt file
// in ~/Downloads (or temp dir fallback) and returns the written path.
func (s *Store) ExportActiveScrollback() (string, error) {
	text := s.ActiveScrollbackText()
	dir := os.TempDir()
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if st, err := os.Stat(dl); err == nil && st.IsDir() {
			dir = dl
		}
	}
	name := fmt.Sprintf("weft-transcript-%s.txt", time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	return path, nil
}
