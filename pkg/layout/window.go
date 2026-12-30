package layout

import (
	"slices"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// DefaultFloatingBounds is used when FloatBlock or NewFloatingLayer receives zero bounds.
var DefaultFloatingBounds = [4]float64{0.15, 0.15, 0.7, 0.7}

// Layer holds either the base tiled split tree or a floating overlay split tree.
type Layer struct {
	LayerID   string
	Kind      string
	Bounds    [4]float64
	Minimized bool
	ZIndex    int
	Tree      *Tree
}

// WindowLayout manages a window's tiled layer, floating layers, focus, and zoom state.
type WindowLayout struct {
	Tiled          *Layer
	Floating       []*Layer
	FocusedBlockID string
	ZoomedBlockID  string
}

// NewWindowLayout creates a WindowLayout with a base tiled layer containing initialBlockID.
func NewWindowLayout(tiledLayerID, initialBlockID string) *WindowLayout {
	if tiledLayerID == "" {
		tiledLayerID = protocol.NewLayerID()
	}
	return &WindowLayout{
		Tiled: &Layer{
			LayerID: tiledLayerID,
			Kind:    protocol.LayerKindTiled,
			Bounds:  [4]float64{0, 0, 1, 1},
			ZIndex:  0,
			Tree:    NewTree(initialBlockID),
		},
		FocusedBlockID: initialBlockID,
	}
}

func validBounds(bounds [4]float64) bool {
	return bounds[2] > 0 && bounds[3] > 0
}

func normalizeBounds(bounds [4]float64) ([4]float64, error) {
	if bounds == ([4]float64{}) {
		return DefaultFloatingBounds, nil
	}
	if !validBounds(bounds) {
		return [4]float64{}, ErrInvalidBounds
	}
	return bounds, nil
}

// FloatBlock extracts blockID from the tiled layer and places it in a new floating layer.
func (w *WindowLayout) FloatBlock(blockID string, bounds [4]float64) (*Layer, error) {
	if w.Tiled == nil || w.Tiled.Tree == nil || !w.Tiled.Tree.Contains(blockID) {
		return nil, ErrBlockNotFound
	}
	b, err := normalizeBounds(bounds)
	if err != nil {
		return nil, err
	}
	if _, _, err := w.Tiled.Tree.Remove(blockID); err != nil {
		return nil, err
	}
	if w.ZoomedBlockID == blockID {
		w.ZoomedBlockID = ""
	}
	layer := w.NewFloatingLayer(protocol.NewLayerID(), blockID, b)
	w.FocusedBlockID = blockID
	return layer, nil
}

// NewFloatingLayer appends a new floating layer above all existing layers.
func (w *WindowLayout) NewFloatingLayer(layerID, blockID string, bounds [4]float64) *Layer {
	if layerID == "" {
		layerID = protocol.NewLayerID()
	}
	b := bounds
	if b == ([4]float64{}) {
		b = DefaultFloatingBounds
	}
	layer := &Layer{
		LayerID: layerID,
		Kind:    protocol.LayerKindFloating,
		Bounds:  b,
		ZIndex:  len(w.Floating) + 1,
		Tree:    NewTree(blockID),
	}
	w.Floating = append(w.Floating, layer)
	w.reindexFloating()
	if blockID != "" {
		w.FocusedBlockID = blockID
	}
	return layer
}

func (w *WindowLayout) findFloatingIndex(layerID string) int {
	for i, l := range w.Floating {
		if l.LayerID == layerID {
			return i
		}
	}
	return -1
}

func (w *WindowLayout) reindexFloating() {
	for i, l := range w.Floating {
		l.ZIndex = i + 1
	}
}

// RaiseLayer raises a floating layer to the top (when aboveID is empty)
// or immediately above aboveID in Z-order.
func (w *WindowLayout) RaiseLayer(layerID, aboveID string) error {
	if w.Tiled != nil && w.Tiled.LayerID == layerID {
		return ErrCannotModifyTiled
	}
	idx := w.findFloatingIndex(layerID)
	if idx < 0 {
		return ErrLayerNotFound
	}
	layer := w.Floating[idx]
	if aboveID == "" {
		w.Floating = append(w.Floating[:idx], w.Floating[idx+1:]...)
		w.Floating = append(w.Floating, layer)
		w.reindexFloating()
		return nil
	}
	if aboveID == layerID {
		return nil
	}
	if w.Tiled != nil && w.Tiled.LayerID == aboveID {
		// Immediately above tiled means bottom of floating stack.
		copy(w.Floating[1:idx+1], w.Floating[:idx])
		w.Floating[0] = layer
		w.reindexFloating()
		return nil
	}
	targetIdx := w.findFloatingIndex(aboveID)
	if targetIdx < 0 {
		return ErrLayerNotFound
	}
	// Remove layer, then insert immediately after aboveID.
	w.Floating = append(w.Floating[:idx], w.Floating[idx+1:]...)
	targetIdx = w.findFloatingIndex(aboveID)
	insertAt := targetIdx + 1
	w.Floating = slices.Insert(w.Floating, insertAt, layer)
	w.reindexFloating()
	return nil
}

// LowerLayer lowers a floating layer to the bottom of the floating stack (when belowID is empty)
// or immediately below belowID in Z-order.
func (w *WindowLayout) LowerLayer(layerID, belowID string) error {
	if w.Tiled != nil && w.Tiled.LayerID == layerID {
		return ErrCannotModifyTiled
	}
	idx := w.findFloatingIndex(layerID)
	if idx < 0 {
		return ErrLayerNotFound
	}
	layer := w.Floating[idx]
	if belowID == "" {
		copy(w.Floating[1:idx+1], w.Floating[:idx])
		w.Floating[0] = layer
		w.reindexFloating()
		return nil
	}
	if belowID == layerID {
		return nil
	}
	targetIdx := w.findFloatingIndex(belowID)
	if targetIdx < 0 {
		return ErrLayerNotFound
	}
	// Remove layer, then insert immediately before belowID.
	w.Floating = append(w.Floating[:idx], w.Floating[idx+1:]...)
	targetIdx = w.findFloatingIndex(belowID)
	w.Floating = slices.Insert(w.Floating, targetIdx, layer)
	w.reindexFloating()
	return nil
}

// ResizeLayer updates the normalized bounds of a floating layer.
func (w *WindowLayout) ResizeLayer(layerID string, bounds [4]float64) error {
	if w.Tiled != nil && w.Tiled.LayerID == layerID {
		return ErrCannotModifyTiled
	}
	idx := w.findFloatingIndex(layerID)
	if idx < 0 {
		return ErrLayerNotFound
	}
	if !validBounds(bounds) {
		return ErrInvalidBounds
	}
	w.Floating[idx].Bounds = bounds
	return nil
}

// SetLayerMinimized sets the minimized state of a floating layer.
func (w *WindowLayout) SetLayerMinimized(layerID string, minimized bool) error {
	if w.Tiled != nil && w.Tiled.LayerID == layerID {
		return ErrCannotModifyTiled
	}
	idx := w.findFloatingIndex(layerID)
	if idx < 0 {
		return ErrLayerNotFound
	}
	layer := w.Floating[idx]
	layer.Minimized = minimized
	if minimized && layer.Tree != nil && layer.Tree.Contains(w.FocusedBlockID) {
		if layer.Tree.Contains(w.ZoomedBlockID) {
			w.ZoomedBlockID = ""
		}
		w.FocusedBlockID = w.pickFallbackFocus()
	}
	return nil
}

// CloseLayer removes a floating layer and returns all block IDs it contained.
func (w *WindowLayout) CloseLayer(layerID string) ([]string, error) {
	if w.Tiled != nil && w.Tiled.LayerID == layerID {
		return nil, ErrCannotModifyTiled
	}
	idx := w.findFloatingIndex(layerID)
	if idx < 0 {
		return nil, ErrLayerNotFound
	}
	layer := w.Floating[idx]
	var removed []string
	if layer.Tree != nil {
		removed = layer.Tree.BlockOrder()
	}
	w.Floating = append(w.Floating[:idx], w.Floating[idx+1:]...)
	w.reindexFloating()

	for _, id := range removed {
		if w.ZoomedBlockID == id {
			w.ZoomedBlockID = ""
		}
		if w.FocusedBlockID == id {
			w.FocusedBlockID = w.pickFallbackFocus()
		}
	}
	return removed, nil
}

// ToggleZoom toggles or explicitly sets zoom state for blockID.
func (w *WindowLayout) ToggleZoom(blockID string, force *bool) (bool, error) {
	if w.FindLayer(blockID) == nil {
		return false, ErrBlockNotFound
	}
	wantZoom := w.ZoomedBlockID != blockID
	if force != nil {
		wantZoom = *force
	}
	if wantZoom {
		w.ZoomedBlockID = blockID
		w.FocusedBlockID = blockID
		return true, nil
	}
	if w.ZoomedBlockID == blockID || force != nil {
		w.ZoomedBlockID = ""
	}
	return false, nil
}

// FindLayer returns the layer containing blockID, or nil if not found.
func (w *WindowLayout) FindLayer(blockID string) *Layer {
	if blockID == "" {
		return nil
	}
	if w.Tiled != nil && w.Tiled.Tree != nil && w.Tiled.Tree.Contains(blockID) {
		return w.Tiled
	}
	for _, l := range w.Floating {
		if l.Tree != nil && l.Tree.Contains(blockID) {
			return l
		}
	}
	return nil
}

// AllLayers returns the tiled layer followed by floating layers in ascending ZIndex order.
func (w *WindowLayout) AllLayers() []*Layer {
	layers := make([]*Layer, 0, 1+len(w.Floating))
	if w.Tiled != nil {
		layers = append(layers, w.Tiled)
	}
	layers = append(layers, w.Floating...)
	return layers
}

// ForEachBlock calls fn for every block ID across tiled and floating layers in ZIndex order
// without allocating. Iteration stops early if fn returns false.
func (w *WindowLayout) ForEachBlock(fn func(blockID string) bool) {
	if w == nil || fn == nil {
		return
	}
	if w.Tiled != nil && w.Tiled.Tree != nil && w.Tiled.Tree.Root != nil {
		if !forEachLeaf(w.Tiled.Tree.Root, fn) {
			return
		}
	}
	for _, l := range w.Floating {
		if l.Tree != nil && l.Tree.Root != nil {
			if !forEachLeaf(l.Tree.Root, fn) {
				return
			}
		}
	}
}

func buildLayerView(
	l *Layer,
	unit Rect,
	nodeArena []protocol.LayoutNodeView,
	nodeIdx *int,
	lookup func(blockID string) (protocol.BlockView, bool),
	blockArena *[]protocol.BlockView,
) protocol.LayerView {
	var layoutView *protocol.LayoutNodeView
	var blocks []protocol.BlockView
	if l.Tree != nil && l.Tree.Root != nil {
		if lookup != nil {
			bStart := len(*blockArena)
			layoutView = toNodeViewAndBlocksArena(l.Tree.Root, unit, nodeArena, nodeIdx, lookup, blockArena)
			if len(*blockArena) > bStart {
				blocks = (*blockArena)[bStart:len(*blockArena):len(*blockArena)]
			} else {
				blocks = []protocol.BlockView{}
			}
		} else {
			layoutView = toNodeViewArena(l.Tree.Root, unit, nodeArena, nodeIdx)
		}
	}
	return protocol.LayerView{
		LayerID:   l.LayerID,
		Kind:      l.Kind,
		Bounds:    l.Bounds,
		Minimized: l.Minimized,
		ZIndex:    l.ZIndex,
		Layout:    layoutView,
		Blocks:    blocks,
	}
}

// ToLayerViews builds protocol.LayerView snapshots for all layers in ZIndex order.
func (w *WindowLayout) ToLayerViews(lookup func(blockID string) (protocol.BlockView, bool)) []protocol.LayerView {
	n := len(w.Floating)
	totalNodes := 0
	totalLeaves := 0
	if w.Tiled != nil {
		n++
		if w.Tiled.Tree != nil {
			cn, cl := countNodesAndLeaves(w.Tiled.Tree.Root)
			totalNodes += cn
			totalLeaves += cl
		}
	}
	for _, l := range w.Floating {
		if l.Tree != nil {
			cn, cl := countNodesAndLeaves(l.Tree.Root)
			totalNodes += cn
			totalLeaves += cl
		}
	}

	views := make([]protocol.LayerView, 0, n)
	var nodeArena []protocol.LayoutNodeView
	if totalNodes > 0 {
		nodeArena = make([]protocol.LayoutNodeView, totalNodes)
	}
	var blockArena []protocol.BlockView
	if lookup != nil && totalLeaves > 0 {
		blockArena = make([]protocol.BlockView, 0, totalLeaves)
	}
	nodeIdx := 0
	unit := Rect{X: 0, Y: 0, W: 1, H: 1}

	if w.Tiled != nil {
		views = append(views, buildLayerView(w.Tiled, unit, nodeArena, &nodeIdx, lookup, &blockArena))
	}
	for _, l := range w.Floating {
		views = append(views, buildLayerView(l, unit, nodeArena, &nodeIdx, lookup, &blockArena))
	}
	return views
}

func (w *WindowLayout) pickFallbackFocus() string {
	for i := len(w.Floating) - 1; i >= 0; i-- {
		l := w.Floating[i]
		if l.Minimized || l.Tree == nil {
			continue
		}
		if id := l.Tree.FirstBlockID(); id != "" {
			return id
		}
	}
	if w.Tiled != nil && w.Tiled.Tree != nil {
		if id := w.Tiled.Tree.FirstBlockID(); id != "" {
			return id
		}
	}
	return ""
}
