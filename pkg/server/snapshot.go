package server

import (
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	segjson "github.com/segmentio/encoding/json"
)

type workspaceSnapshot struct {
	Version  int               `json:"version"`
	Sessions []sessionSnapshot `json:"sessions"`
}

type sessionSnapshot struct {
	Label       string           `json:"label"`
	ActiveIndex int              `json:"active_index"`
	Windows     []windowSnapshot `json:"windows"`
}

type windowSnapshot struct {
	Label string            `json:"label"`
	Muted bool              `json:"muted,omitempty"`
	Tree  *treeNodeSnapshot `json:"tree,omitempty"`
}

type treeNodeSnapshot struct {
	Axis       layout.Axis       `json:"axis,omitempty"`
	Ratio      float64           `json:"ratio,omitempty"`
	First      *treeNodeSnapshot `json:"first,omitempty"`
	Second     *treeNodeSnapshot `json:"second,omitempty"`
	Label      string            `json:"label,omitempty"`
	Dir        string            `json:"dir,omitempty"`
	Command    []string          `json:"command,omitempty"`
	Scrollback string            `json:"scrollback,omitempty"`
}

func (s *Server) snapshotPath() string {
	if s.stateDir == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "sessions.json")
}

// saveWorkspaceSnapshot persists session labels, windows, split trees, and working
// directories to <stateDir>/sessions.json so they can be restored across restarts.
func (s *Server) saveWorkspaceSnapshot() {
	path := s.snapshotPath()
	if path == "" {
		return
	}

	s.mu.RLock()
	snap := workspaceSnapshot{Version: 1}
	for _, sessID := range s.sessionOrder {
		sess := s.sessions[sessID]
		if sess == nil || len(sess.windows) == 0 {
			continue
		}
		ss := sessionSnapshot{
			Label: sess.label,
		}
		for i, w := range sess.windows {
			if w.id == sess.activeWindowID {
				ss.ActiveIndex = i
			}
			ws := windowSnapshot{
				Label: w.label,
				Muted: w.muted,
			}
			if w.layout != nil && w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
				ws.Tree = s.snapshotTreeLocked(w.layout.Tiled.Tree.Root)
			}
			ss.Windows = append(ss.Windows, ws)
		}
		if len(ss.Windows) > 0 {
			snap.Sessions = append(snap.Sessions, ss)
		}
	}
	s.mu.RUnlock()

	if len(snap.Sessions) == 0 {
		_ = os.Remove(path)
		return
	}
	raw, err := segjson.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func (s *Server) snapshotTreeLocked(n *layout.Node) *treeNodeSnapshot {
	if n == nil {
		return nil
	}
	if n.IsLeaf() {
		leaf := &treeNodeSnapshot{}
		if entry := s.blocks[n.BlockID]; entry != nil {
			leaf.Label = entry.label
			leaf.Dir = entry.dir
			if len(entry.command) > 0 {
				leaf.Command = append([]string(nil), entry.command...)
			}
			if tb, ok := entry.runtime.(*TerminalBlock); ok {
				if pwd := tb.Pwd(); pwd != "" {
					leaf.Dir = pwd
				}
				leaf.Scrollback = tb.ScrollbackTail(150, 24*1024)
			}
		}
		return leaf
	}
	return &treeNodeSnapshot{
		Axis:   n.Axis,
		Ratio:  n.Ratio,
		First:  s.snapshotTreeLocked(n.First),
		Second: s.snapshotTreeLocked(n.Second),
	}
}

// restoreWorkspaceSnapshot recreates saved sessions, tabs, split ratios, and CWDs
// from <stateDir>/sessions.json if present.
func (s *Server) restoreWorkspaceSnapshot() {
	path := s.snapshotPath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var snap workspaceSnapshot
	if err := segjson.Unmarshal(raw, &snap); err != nil || len(snap.Sessions) == 0 {
		return
	}
	for _, ss := range snap.Sessions {
		if len(ss.Windows) == 0 {
			continue
		}
		firstLeaf := leftmostLeaf(ss.Windows[0].Tree)
		firstDir := ""
		if firstLeaf != nil {
			firstDir = firstLeaf.Dir
		}
		sv, err := s.rpcSessionCreate(map[string]any{
			"label": ss.Label,
			"dir":   firstDir,
		}, nil)
		if err != nil || sv == nil {
			continue
		}
		for wIdx, ws := range ss.Windows {
			var winID, rootBlkID string
			if wIdx == 0 {
				if len(sv.Windows) > 0 {
					winID = sv.Windows[0].WindowID
					rootBlkID = sv.Windows[0].FocusedBlockID
					if ws.Label != "" {
						_, _ = s.rpcWindowRename(sv.SessionID, winID, ws.Label, nil)
					}
				}
			} else {
				leaf := leftmostLeaf(ws.Tree)
				dir := ""
				if leaf != nil {
					dir = leaf.Dir
				}
				wv, err := s.rpcWindowNew(sv.SessionID, map[string]any{
					"label": ws.Label,
					"dir":   dir,
				}, nil)
				if err != nil || wv == nil {
					continue
				}
				winID = wv.WindowID
				rootBlkID = wv.FocusedBlockID
			}
			if rootBlkID != "" && ws.Tree != nil {
				if leaf := leftmostLeaf(ws.Tree); leaf != nil && leaf.Scrollback != "" {
					s.feedScrollbackToBlock(rootBlkID, leaf.Scrollback)
				}
				s.restoreSplits(sv.SessionID, rootBlkID, ws.Tree)
			}
			if ws.Muted && winID != "" {
				s.mu.Lock()
				if sess := s.sessions[sv.SessionID]; sess != nil {
					if w, _ := s.findWindowLocked(sess, winID); w != nil {
						w.muted = true
					}
				}
				s.mu.Unlock()
			}
		}
		if ss.ActiveIndex >= 0 {
			s.mu.Lock()
			if sess := s.sessions[sv.SessionID]; sess != nil && ss.ActiveIndex < len(sess.windows) {
				sess.activeWindowID = sess.windows[ss.ActiveIndex].id
			}
			s.mu.Unlock()
		}
	}
}

func leftmostLeaf(n *treeNodeSnapshot) *treeNodeSnapshot {
	if n == nil {
		return nil
	}
	if n.First == nil && n.Second == nil {
		return n
	}
	return leftmostLeaf(n.First)
}

func (s *Server) restoreSplits(sessID, anchorBlockID string, node *treeNodeSnapshot) {
	if node == nil || (node.First == nil && node.Second == nil) {
		return
	}
	dir := "right"
	if node.Axis == layout.AxisVertical {
		dir = "below"
	}
	secondLeaf := leftmostLeaf(node.Second)
	cwd := ""
	label := ""
	if secondLeaf != nil {
		cwd = secondLeaf.Dir
		label = secondLeaf.Label
	}
	params := map[string]any{
		"target_block_id": anchorBlockID,
		"direction":       dir,
		"dir":             cwd,
		"label":           label,
	}
	if node.Ratio > 0.05 && node.Ratio < 0.95 {
		params["ratio"] = node.Ratio
	}
	bv, err := s.rpcSplitNew(sessID, params, nil)
	if err != nil || bv == nil {
		return
	}
	if secondLeaf != nil && secondLeaf.Scrollback != "" {
		s.feedScrollbackToBlock(bv.BlockID, secondLeaf.Scrollback)
	}
	s.restoreSplits(sessID, anchorBlockID, node.First)
	s.restoreSplits(sessID, bv.BlockID, node.Second)
}

func (s *Server) feedScrollbackToBlock(blockID, transcript string) {
	if blockID == "" || transcript == "" {
		return
	}
	s.mu.RLock()
	entry := s.blocks[blockID]
	s.mu.RUnlock()
	if entry != nil {
		if tb, ok := entry.runtime.(*TerminalBlock); ok {
			tb.FeedRecoveryTranscript(transcript)
		}
	}
}
