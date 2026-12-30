package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// Layout is the arrangement of a workspace, to save as JSON and give back in Options.Layout.
type Layout struct {
	// Active is the ID of the active tab.
	Active string      `json:"active,omitempty"`
	Tabs   []TabLayout `json:"tabs"`
}

// TabLayout is the arrangement of a tab.
type TabLayout struct {
	ID string `json:"id"`
	// Title is empty while the tab is named after its active pane.
	Title    string     `json:"title,omitempty"`
	Root     *Node      `json:"root"`
	Floating []Floating `json:"floating,omitempty"`
	// Group is the name of the session in the sidebar that a tab of a pkg/app app belongs to. A workspace has none.
	Group string `json:"group,omitempty"`
	// Focused and Zoomed are IDs of panes.
	Focused string `json:"focused,omitempty"`
	Zoomed  string `json:"zoomed,omitempty"`
}

// Node is a pane, or a split between two nodes.
type Node struct {
	Pane *PaneLayout `json:"pane,omitempty"`

	// Vertical puts First above Second rather than to its left.
	Vertical bool `json:"vertical,omitempty"`
	// Ratio is the part of the space First takes.
	Ratio  float64 `json:"ratio,omitempty"`
	First  *Node   `json:"first,omitempty"`
	Second *Node   `json:"second,omitempty"`
}

// Floating is a pane over the others.
type Floating struct {
	Root *Node `json:"root"`
	// Bounds are x, y, width and height as parts of the workspace.
	Bounds    [4]float64 `json:"bounds"`
	Minimized bool       `json:"minimized,omitempty"`
}

// PaneLayout is what a pane shows.
type PaneLayout struct {
	ID        string `json:"id"`
	SessionID string `json:"session,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Title     string `json:"title,omitempty"`
	// Named says the title was given with Workspace.RenamePane.
	Named bool   `json:"named,omitempty"`
	Dir   string `json:"dir,omitempty"`
}

func paneOf(blk *state.BlockState) Pane {
	if blk == nil {
		return Pane{}
	}
	p := Pane{
		ID: blk.BlockID, SessionID: blk.SessionID, Kind: strings.TrimPrefix(blk.Flavor, state.HostFlavorPrefix),
		Title: blk.Title, Dir: blk.Pwd, State: PaneLive,
	}
	switch {
	case blk.Exited:
		p.State, p.ExitCode = PaneExited, blk.ExitCode
	case blk.Flavor == "" && blk.Terminal == nil:
		p.State = PaneFailed
	case blk.Conn != nil:
		p.State, p.Error = PaneState(blk.Link), blk.LinkError
	}
	return p
}

func (o OpenOptions) spec() state.BlockSpec {
	spec := state.BlockSpec{SessionID: o.SessionID, Title: o.Title, Dir: o.Dir, Background: o.Background}
	if o.Kind != "" {
		spec.Flavor = state.HostFlavorPrefix + o.Kind
	}
	return spec
}

// Layout returns the current arrangement.
func (w *Workspace) Layout() Layout {
	w.follow()
	return layoutOf(w.store)
}

func countLayoutTree(n *layout.Node) (nodes, leaves int) {
	if n == nil {
		return 0, 0
	}
	if n.IsLeaf() {
		return 1, 1
	}
	n1, l1 := countLayoutTree(n.First)
	n2, l2 := countLayoutTree(n.Second)
	return 1 + n1 + n2, l1 + l2
}

func layoutOf(s *state.Store) Layout {
	tabCap := 0
	totalNodes := 0
	totalLeaves := 0
	for _, sess := range s.Sessions {
		tabCap += len(sess.Windows)
		for _, win := range sess.Windows {
			cn, cl := countLayoutTree(win.Layout.Tiled.Tree.Root)
			totalNodes += cn
			totalLeaves += cl
			for _, layer := range win.Layout.Floating {
				fn, fl := countLayoutTree(layer.Tree.Root)
				totalNodes += fn
				totalLeaves += fl
			}
		}
	}
	out := Layout{Tabs: make([]TabLayout, 0, tabCap)}
	if sess := s.ActiveSession(); sess != nil {
		out.Active = sess.ActiveWindowID
	}
	var nodeArena []Node
	if totalNodes > 0 {
		nodeArena = make([]Node, totalNodes)
	}
	var paneArena []PaneLayout
	if totalLeaves > 0 {
		paneArena = make([]PaneLayout, totalLeaves)
	}
	nodeIdx, paneIdx := 0, 0
	for _, sess := range s.Sessions {
		for _, win := range sess.Windows {
			tab := TabLayout{ID: win.WindowID, Title: win.Label, Group: sess.Label, Focused: win.Layout.FocusedBlockID, Zoomed: win.Layout.ZoomedBlockID}
			tab.Root = nodeOfArena(s, win.Layout.Tiled.Tree.Root, nodeArena, &nodeIdx, paneArena, &paneIdx)
			if len(win.Layout.Floating) > 0 {
				tab.Floating = make([]Floating, 0, len(win.Layout.Floating))
				for _, layer := range win.Layout.Floating {
					if root := nodeOfArena(s, layer.Tree.Root, nodeArena, &nodeIdx, paneArena, &paneIdx); root != nil {
						tab.Floating = append(tab.Floating, Floating{Root: root, Bounds: layer.Bounds, Minimized: layer.Minimized})
					}
				}
			}
			if tab.Root != nil {
				out.Tabs = append(out.Tabs, tab)
			}
		}
	}
	return out
}

// nodeOfArena leaves out the built-in viewers of pkg/app, for whose content a Layout has no place.
func nodeOfArena(s *state.Store, n *layout.Node, nodeArena []Node, nodeIdx *int, paneArena []PaneLayout, paneIdx *int) *Node {
	if n == nil {
		return nil
	}
	if !n.IsLeaf() {
		first := nodeOfArena(s, n.First, nodeArena, nodeIdx, paneArena, paneIdx)
		second := nodeOfArena(s, n.Second, nodeArena, nodeIdx, paneArena, paneIdx)
		if first == nil {
			return second
		}
		if second == nil {
			return first
		}
		node := &nodeArena[*nodeIdx]
		*nodeIdx++
		*node = Node{Vertical: n.Axis == layout.AxisVertical, Ratio: n.Ratio, First: first, Second: second}
		return node
	}
	blk := s.Blocks[n.BlockID]
	if blk != nil && blk.Flavor != "" && !strings.HasPrefix(blk.Flavor, state.HostFlavorPrefix) {
		return nil
	}
	p := paneOf(blk)
	pane := &paneArena[*paneIdx]
	*paneIdx++
	*pane = PaneLayout{ID: n.BlockID, SessionID: p.SessionID, Kind: p.Kind, Title: p.Title, Named: blk != nil && blk.Named, Dir: p.Dir}
	node := &nodeArena[*nodeIdx]
	*nodeIdx++
	node.Pane = pane
	return node
}

// equal ignores the titles and directories that programs change all the time and OnChange reports.
func (l Layout) equal(other Layout) bool {
	if l.Active != other.Active || len(l.Tabs) != len(other.Tabs) {
		return false
	}
	for i := range l.Tabs {
		a, b := &l.Tabs[i], &other.Tabs[i]
		if a.ID != b.ID || a.Title != b.Title || a.Group != b.Group || a.Focused != b.Focused || a.Zoomed != b.Zoomed {
			return false
		}
		if !nodeEqual(a.Root, b.Root) {
			return false
		}
		if len(a.Floating) != len(b.Floating) {
			return false
		}
		for j := range a.Floating {
			fa, fb := &a.Floating[j], &b.Floating[j]
			if fa.Bounds != fb.Bounds || fa.Minimized != fb.Minimized || !nodeEqual(fa.Root, fb.Root) {
				return false
			}
		}
	}
	return true
}

func nodeEqual(a, b *Node) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.First == nil && a.Second == nil && b.First == nil && b.Second == nil {
		return a.Vertical == b.Vertical && a.Ratio == b.Ratio && paneLayoutEqual(a.Pane, b.Pane)
	}
	if a.Vertical != b.Vertical || a.Ratio != b.Ratio {
		return false
	}
	if !paneLayoutEqual(a.Pane, b.Pane) {
		return false
	}
	if a.First == b.First && a.Second == b.Second {
		return true
	}
	return nodeEqual(a.First, b.First) && nodeEqual(a.Second, b.Second)
}

func paneLayoutEqual(a, b *PaneLayout) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.ID != b.ID || a.SessionID != b.SessionID || a.Kind != b.Kind || a.Named != b.Named {
		return false
	}
	if a.Named && a.Title != b.Title {
		return false
	}
	return true
}

// restore opens the panes of a saved layout. It leaves out what is broken in it rather than refusing the rest, and returns nothing when nothing is left of it.
func (l *Layout) restore(s *state.Store) []*state.SessionState {
	var sessions []*state.SessionState
	if len(l.Tabs) == 0 && s.Embedded() {
		return []*state.SessionState{{SessionID: protocol.NewSessionID()}}
	}
	active := 0
	seen := map[string]bool{}
	for _, tab := range l.Tabs {
		root := restoreNode(s, tab.Root, seen)
		if root == nil {
			continue
		}
		tree := &layout.Tree{Root: root}
		first := tree.FirstBlockID()
		win := &state.WindowState{WindowID: tab.ID, Label: tab.Title, Layout: layout.NewWindowLayout(protocol.NewLayerID(), first)}
		if win.WindowID == "" || seen[win.WindowID] {
			win.WindowID = protocol.NewWindowID()
		}
		seen[win.WindowID] = true
		win.Layout.Tiled.Tree = tree
		for _, f := range tab.Floating {
			root := restoreNode(s, f.Root, seen)
			if root == nil {
				continue
			}
			tree := &layout.Tree{Root: root}
			layer := win.Layout.NewFloatingLayer(protocol.NewLayerID(), tree.FirstBlockID(), f.Bounds)
			layer.Tree = tree
			layer.Minimized = f.Minimized
		}
		win.Layout.FocusedBlockID = first
		if win.Layout.FindLayer(tab.Focused) != nil {
			win.Layout.FocusedBlockID = tab.Focused
		}
		if tree.Contains(tab.Zoomed) {
			win.Layout.ZoomedBlockID = tab.Zoomed
		}
		group := tab.Group
		if s.Embedded() {
			group = ""
		}
		if n := len(sessions); n == 0 || sessions[n-1].Label != group {
			sessions = append(sessions, &state.SessionState{SessionID: protocol.NewSessionID(), Label: group, ActiveWindowID: win.WindowID})
		}
		sess := sessions[len(sessions)-1]
		sess.Windows = append(sess.Windows, win)
		if win.WindowID == l.Active {
			sess.ActiveWindowID = win.WindowID
			active = len(sessions) - 1
		}
	}
	if active < len(sessions) {
		s.ActiveSessionID.Set(sessions[active].SessionID)
	}
	return sessions
}

func restoreNode(s *state.Store, n *Node, seen map[string]bool) *layout.Node {
	if n == nil {
		return nil
	}
	if p := n.Pane; p != nil {
		id := p.ID
		if id == "" || seen[id] {
			id = protocol.NewBlockID()
		}
		seen[id] = true
		spec := OpenOptions{SessionID: p.SessionID, Kind: p.Kind, Title: p.Title, Dir: p.Dir}.spec()
		spec.Named = p.Named
		s.NewBlockFrom(id, spec)
		return &layout.Node{BlockID: id}
	}
	first, second := restoreNode(s, n.First, seen), restoreNode(s, n.Second, seen)
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	axis := layout.AxisHorizontal
	if n.Vertical {
		axis = layout.AxisVertical
	}
	ratio := n.Ratio
	if ratio < layout.MinRatio || ratio > layout.MaxRatio {
		ratio = layout.DefaultRatio
	}
	return &layout.Node{Axis: axis, Ratio: ratio, First: first, Second: second}
}
