package workspace

import (
	"reflect"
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

func layoutOf(s *state.Store) Layout {
	out := Layout{Tabs: []TabLayout{}}
	if sess := s.ActiveSession(); sess != nil {
		out.Active = sess.ActiveWindowID
	}
	for _, sess := range s.Sessions {
		for _, win := range sess.Windows {
			tab := TabLayout{ID: win.WindowID, Title: win.Label, Group: sess.Label, Focused: win.Layout.FocusedBlockID, Zoomed: win.Layout.ZoomedBlockID}
			tab.Root = nodeOf(s, win.Layout.Tiled.Tree.Root)
			for _, layer := range win.Layout.Floating {
				if root := nodeOf(s, layer.Tree.Root); root != nil {
					tab.Floating = append(tab.Floating, Floating{Root: root, Bounds: layer.Bounds, Minimized: layer.Minimized})
				}
			}
			if tab.Root != nil {
				out.Tabs = append(out.Tabs, tab)
			}
		}
	}
	return out
}

// nodeOf leaves out the built-in viewers of pkg/app, for whose content a Layout has no place.
func nodeOf(s *state.Store, n *layout.Node) *Node {
	if n == nil {
		return nil
	}
	if !n.IsLeaf() {
		first, second := nodeOf(s, n.First), nodeOf(s, n.Second)
		if first == nil {
			return second
		}
		if second == nil {
			return first
		}
		return &Node{Vertical: n.Axis == layout.AxisVertical, Ratio: n.Ratio, First: first, Second: second}
	}
	blk := s.Blocks[n.BlockID]
	if blk != nil && blk.Flavor != "" && !strings.HasPrefix(blk.Flavor, state.HostFlavorPrefix) {
		return nil
	}
	p := paneOf(blk)
	return &Node{Pane: &PaneLayout{ID: n.BlockID, SessionID: p.SessionID, Kind: p.Kind, Title: p.Title, Named: blk != nil && blk.Named, Dir: p.Dir}}
}

// equal ignores the titles and directories that programs change all the time and OnChange reports.
func (l Layout) equal(other Layout) bool {
	return reflect.DeepEqual(l.arrangement(), other.arrangement())
}

func (l Layout) arrangement() Layout {
	tabs := make([]TabLayout, len(l.Tabs))
	for i, tab := range l.Tabs {
		tab.Root = tab.Root.arrangement()
		floating := make([]Floating, len(tab.Floating))
		for j, f := range tab.Floating {
			f.Root = f.Root.arrangement()
			floating[j] = f
		}
		tab.Floating = floating
		tabs[i] = tab
	}
	l.Tabs = tabs
	return l
}

func (n *Node) arrangement() *Node {
	if n == nil {
		return nil
	}
	c := *n
	if n.Pane != nil {
		c.Pane = &PaneLayout{ID: n.Pane.ID, SessionID: n.Pane.SessionID, Kind: n.Pane.Kind, Named: n.Pane.Named}
		if n.Pane.Named {
			c.Pane.Title = n.Pane.Title
		}
	}
	c.First, c.Second = n.First.arrangement(), n.Second.arrangement()
	return &c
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
		first := tree.BlockOrder()[0]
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
			layer := win.Layout.NewFloatingLayer(protocol.NewLayerID(), tree.BlockOrder()[0], f.Bounds)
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
