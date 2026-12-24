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
	Dir       string `json:"dir,omitempty"`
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
		p.State = PaneState(blk.Link)
	}
	return p
}

func (o OpenOptions) spec() state.BlockSpec {
	spec := state.BlockSpec{SessionID: o.SessionID, Title: o.Title, Dir: o.Dir}
	if o.Kind != "" {
		spec.Flavor = state.HostFlavorPrefix + o.Kind
	}
	return spec
}

// Layout returns the current arrangement.
func (w *Workspace) Layout() Layout {
	w.follow()
	out := Layout{Tabs: []TabLayout{}}
	sess := w.store.ActiveSession()
	if sess == nil {
		return out
	}
	out.Active = sess.ActiveWindowID
	for _, win := range sess.Windows {
		tab := TabLayout{ID: win.WindowID, Title: win.Label, Focused: win.Layout.FocusedBlockID, Zoomed: win.Layout.ZoomedBlockID}
		tab.Root = w.node(win.Layout.Tiled.Tree.Root)
		for _, layer := range win.Layout.Floating {
			tab.Floating = append(tab.Floating, Floating{Root: w.node(layer.Tree.Root), Bounds: layer.Bounds, Minimized: layer.Minimized})
		}
		out.Tabs = append(out.Tabs, tab)
	}
	return out
}

func (w *Workspace) node(n *layout.Node) *Node {
	if n == nil {
		return nil
	}
	if !n.IsLeaf() {
		return &Node{Vertical: n.Axis == layout.AxisVertical, Ratio: n.Ratio, First: w.node(n.First), Second: w.node(n.Second)}
	}
	p, _ := w.Pane(n.BlockID)
	return &Node{Pane: &PaneLayout{ID: n.BlockID, SessionID: p.SessionID, Kind: p.Kind, Title: p.Title, Dir: p.Dir}}
}

// equal ignores titles and directories, which programs change all the time and OnChange reports.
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
		c.Pane = &PaneLayout{ID: n.Pane.ID, SessionID: n.Pane.SessionID, Kind: n.Pane.Kind}
	}
	c.First, c.Second = n.First.arrangement(), n.Second.arrangement()
	return &c
}

// restore opens the panes of a saved layout. It leaves out what is broken in it rather than refusing the rest.
func (l *Layout) restore(s *state.Store) ([]*state.WindowState, string) {
	seen := map[string]bool{}
	var wins []*state.WindowState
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
		wins = append(wins, win)
	}
	active := ""
	for i, win := range wins {
		if i == 0 || win.WindowID == l.Active {
			active = win.WindowID
		}
	}
	return wins, active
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
		s.NewBlockFrom(id, OpenOptions{SessionID: p.SessionID, Kind: p.Kind, Title: p.Title, Dir: p.Dir}.spec())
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
