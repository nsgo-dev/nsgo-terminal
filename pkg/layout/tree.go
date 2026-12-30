package layout

import (
	"errors"
	"math"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// Axis identifies how a split node divides its rectangle.
type Axis string

const (
	// AxisHorizontal splits a region left (First) and right (Second).
	AxisHorizontal Axis = protocol.AxisHorizontal
	// AxisVertical splits a region top (First) and bottom (Second).
	AxisVertical Axis = protocol.AxisVertical
)

// Direction specifies spatial intent for splits, moves, resizes, and focus navigation.
type Direction string

const (
	DirLeft  Direction = "left"
	DirRight Direction = "right"
	DirUp    Direction = "up"
	DirDown  Direction = "down"
	DirAuto  Direction = "auto"
)

const (
	MinRatio     = 0.1
	MaxRatio     = 0.9
	DefaultRatio = 0.5
)

const geomEps = 1e-9

var (
	ErrBlockNotFound     = errors.New("layout: block not found")
	ErrDuplicateBlock    = errors.New("layout: block already exists in tree")
	ErrInvalidBlockID    = errors.New("layout: invalid empty block id")
	ErrInvalidDirection  = errors.New("layout: invalid direction")
	ErrInvalidPath       = errors.New("layout: invalid split path")
	ErrNoMatchingSplit   = errors.New("layout: no ancestor split matches axis")
	ErrSameBlock         = errors.New("layout: source and target blocks are identical")
	ErrLayerNotFound     = errors.New("layout: layer not found")
	ErrInvalidBounds     = errors.New("layout: invalid layer bounds")
	ErrCannotModifyTiled = errors.New("layout: operation not allowed on tiled layer")
)

// Rect represents a normalized rectangle in [0, 1] x [0, 1].
type Rect struct {
	X float64
	Y float64
	W float64
	H float64
}

// ToArray returns the rectangle as [x, y, w, h].
func (r Rect) ToArray() [4]float64 {
	return [4]float64{r.X, r.Y, r.W, r.H}
}

// Node is either a leaf holding BlockID or an internal split node with First and Second children.
type Node struct {
	BlockID string
	Axis    Axis
	Ratio   float64
	First   *Node
	Second  *Node
}

// IsLeaf reports whether n is a leaf block node.
func (n *Node) IsLeaf() bool {
	return n != nil && n.BlockID != ""
}

// Tree represents a binary space partitioning layout tree.
type Tree struct {
	Root *Node
}

// NewTree creates a layout tree containing a single root block (or an empty tree if blockID is empty).
func NewTree(blockID string) *Tree {
	if blockID == "" {
		return &Tree{}
	}
	return &Tree{
		Root: &Node{BlockID: blockID},
	}
}

// clampRatio constrains a split ratio to [MinRatio, MaxRatio].
func clampRatio(r float64) float64 {
	if r >= MinRatio && r <= MaxRatio {
		return r
	}
	if math.IsNaN(r) {
		return DefaultRatio
	}
	if r < MinRatio {
		return MinRatio
	}
	return MaxRatio
}

// Contains reports whether blockID exists in the tree.
func (t *Tree) Contains(blockID string) bool {
	return t.findLeaf(t.Root, blockID) != nil
}

func (t *Tree) findLeaf(n *Node, blockID string) *Node {
	if n == nil || blockID == "" {
		return nil
	}
	if n.IsLeaf() {
		if n.BlockID == blockID {
			return n
		}
		return nil
	}
	if found := t.findLeaf(n.First, blockID); found != nil {
		return found
	}
	return t.findLeaf(n.Second, blockID)
}

// Split splits targetBlockID in direction dir, inserting newBlockID alongside it.
// DirLeft and DirUp place newBlockID in First; DirRight and DirDown place it in Second.
// DirAuto chooses DirRight when the target's rect is at least as wide as tall, and DirDown otherwise.
func (t *Tree) Split(targetBlockID string, dir Direction, newBlockID string) error {
	if newBlockID == "" {
		return ErrInvalidBlockID
	}
	var target *Node
	var targetRect Rect
	var dup bool
	if dir == DirAuto {
		findSplitTargetWithRect(t.Root, targetBlockID, newBlockID, Rect{X: 0, Y: 0, W: 1, H: 1}, &target, &targetRect, &dup)
	} else {
		findSplitTarget(t.Root, targetBlockID, newBlockID, &target, &dup)
	}
	if dup {
		return ErrDuplicateBlock
	}
	if target == nil {
		return ErrBlockNotFound
	}

	resolvedDir := dir
	if dir == DirAuto {
		if targetRect.W+geomEps >= targetRect.H {
			resolvedDir = DirRight
		} else {
			resolvedDir = DirDown
		}
	}

	var axis Axis
	var newFirst bool
	switch resolvedDir {
	case DirLeft:
		axis = AxisHorizontal
		newFirst = true
	case DirRight:
		axis = AxisHorizontal
		newFirst = false
	case DirUp:
		axis = AxisVertical
		newFirst = true
	case DirDown:
		axis = AxisVertical
		newFirst = false
	default:
		return ErrInvalidDirection
	}

	oldLeaf := &Node{BlockID: target.BlockID}
	newLeaf := &Node{BlockID: newBlockID}

	target.BlockID = ""
	target.Axis = axis
	target.Ratio = DefaultRatio
	if newFirst {
		target.First = newLeaf
		target.Second = oldLeaf
	} else {
		target.First = oldLeaf
		target.Second = newLeaf
	}
	return nil
}

// Remove deletes blockID from the tree and promotes its sibling.
// It returns the nearest neighbor block ID to focus next, whether the tree is now empty, and any error.
func (t *Tree) Remove(blockID string) (nextFocus string, empty bool, err error) {
	if t.Root == nil {
		return "", true, ErrBlockNotFound
	}
	if t.Root.IsLeaf() {
		if t.Root.BlockID != blockID {
			return "", false, ErrBlockNotFound
		}
		t.Root = nil
		return "", true, nil
	}

	var removed bool
	t.Root, nextFocus, removed = removeNode(t.Root, blockID)
	if !removed {
		return "", false, ErrBlockNotFound
	}
	return nextFocus, t.Root == nil, nil
}

func removeNode(n *Node, blockID string) (replacement *Node, nextFocus string, removed bool) {
	if n == nil || n.IsLeaf() {
		return n, "", false
	}

	if n.First != nil && n.First.IsLeaf() && n.First.BlockID == blockID {
		return n.Second, firstLeafID(n.Second), true
	}
	if n.Second != nil && n.Second.IsLeaf() && n.Second.BlockID == blockID {
		return n.First, lastLeafID(n.First), true
	}

	if rep, nf, ok := removeNode(n.First, blockID); ok {
		n.First = rep
		return n, nf, true
	}
	if rep, nf, ok := removeNode(n.Second, blockID); ok {
		n.Second = rep
		return n, nf, true
	}
	return n, "", false
}

func firstLeafID(n *Node) string {
	for n != nil {
		if n.IsLeaf() {
			return n.BlockID
		}
		n = n.First
	}
	return ""
}

func lastLeafID(n *Node) string {
	for n != nil {
		if n.IsLeaf() {
			return n.BlockID
		}
		n = n.Second
	}
	return ""
}

// Swap exchanges the positions of blockA and blockB in place.
func (t *Tree) Swap(blockA, blockB string) error {
	nodeA := t.findLeaf(t.Root, blockA)
	if nodeA == nil {
		return ErrBlockNotFound
	}
	nodeB := t.findLeaf(t.Root, blockB)
	if nodeB == nil {
		return ErrBlockNotFound
	}
	if blockA == blockB {
		return nil
	}
	nodeA.BlockID, nodeB.BlockID = nodeB.BlockID, nodeA.BlockID
	return nil
}

// Move detaches srcID from its current position and splits targetID in direction dir.
func (t *Tree) Move(srcID, targetID string, dir Direction) error {
	if srcID == targetID {
		return ErrSameBlock
	}
	switch dir {
	case DirLeft, DirRight, DirUp, DirDown, DirAuto:
	default:
		return ErrInvalidDirection
	}
	if !t.Contains(srcID) || !t.Contains(targetID) {
		return ErrBlockNotFound
	}
	if _, _, err := t.Remove(srcID); err != nil {
		return err
	}
	return t.Split(targetID, dir, srcID)
}

// Resize walks up ancestors from blockID to find the nearest split matching dir's axis
// and adjusts its ratio by amount (positive toward DirRight/DirDown, negative toward DirLeft/DirUp),
// clamped to [MinRatio, MaxRatio].
func (t *Tree) Resize(blockID string, dir Direction, amount float64) error {
	var axis Axis
	var sign float64
	switch dir {
	case DirLeft:
		axis = AxisHorizontal
		sign = -1
	case DirRight:
		axis = AxisHorizontal
		sign = 1
	case DirUp:
		axis = AxisVertical
		sign = -1
	case DirDown:
		axis = AxisVertical
		sign = 1
	default:
		return ErrInvalidDirection
	}

	found, resized := resizeNode(t.Root, blockID, axis, sign*amount)
	if !found {
		return ErrBlockNotFound
	}
	if !resized {
		return ErrNoMatchingSplit
	}
	return nil
}

func resizeNode(n *Node, blockID string, axis Axis, delta float64) (found bool, resized bool) {
	if n == nil {
		return false, false
	}
	if n.IsLeaf() {
		return n.BlockID == blockID, false
	}
	found, resized = resizeNode(n.First, blockID, axis, delta)
	if !found {
		found, resized = resizeNode(n.Second, blockID, axis, delta)
	}
	if !found {
		return false, false
	}
	if !resized && n.Axis == axis {
		n.Ratio = clampRatio(n.Ratio + delta)
		return true, true
	}
	return true, resized
}

// SetSplitRatio directly sets the ratio of the split node identified by path
// ("" for root, "0" for First, "1" for Second, "0.1" for First.Second, etc.).
func (t *Tree) SetSplitRatio(path string, ratio float64) error {
	if t.Root == nil {
		return ErrInvalidPath
	}
	cur := t.Root
	if len(path) > 0 {
		for i := 0; i < len(path); {
			if cur == nil || cur.IsLeaf() {
				return ErrInvalidPath
			}
			switch path[i] {
			case '0':
				cur = cur.First
			case '1':
				cur = cur.Second
			default:
				return ErrInvalidPath
			}
			i++
			if i < len(path) {
				if path[i] != '.' || i+1 == len(path) {
					return ErrInvalidPath
				}
				i++
			}
		}
	}
	if cur == nil || cur.IsLeaf() {
		return ErrInvalidPath
	}
	cur.Ratio = clampRatio(ratio)
	return nil
}

// Balance recursively sets split ratios proportionally to subtree leaf weight
// along each split's axis so N panes in a row or column receive equal space.
func (t *Tree) Balance() {
	balanceNode(t.Root)
}

func balanceNode(n *Node) (hWeight, vWeight int) {
	if n == nil {
		return 0, 0
	}
	if n.IsLeaf() {
		return 1, 1
	}
	h1, v1 := balanceNode(n.First)
	h2, v2 := balanceNode(n.Second)
	if n.Axis == AxisVertical {
		total := v1 + v2
		if total > 0 {
			n.Ratio = clampRatio(float64(v1) / float64(total))
		} else {
			n.Ratio = DefaultRatio
		}
		return max(h1, h2), total
	}
	total := h1 + h2
	if total > 0 {
		n.Ratio = clampRatio(float64(h1) / float64(total))
	} else {
		n.Ratio = DefaultRatio
	}
	return total, max(v1, v2)
}

func countLeaves(n *Node) int {
	if n == nil {
		return 0
	}
	if n.IsLeaf() {
		return 1
	}
	return countLeaves(n.First) + countLeaves(n.Second)
}

func findLeafRect(n *Node, blockID string, r Rect) (Rect, bool) {
	if n == nil {
		return Rect{}, false
	}
	if n.IsLeaf() {
		if n.BlockID == blockID {
			return r, true
		}
		return Rect{}, false
	}
	r1, r2 := splitRect(r, n.Axis, clampRatio(n.Ratio))
	if found, ok := findLeafRect(n.First, blockID, r1); ok {
		return found, true
	}
	return findLeafRect(n.Second, blockID, r2)
}

// Rects returns the normalized [0, 1] bounding rectangle for every leaf block in the tree.
func (t *Tree) Rects() map[string]Rect {
	if t.Root == nil {
		return make(map[string]Rect)
	}
	out := make(map[string]Rect, countLeaves(t.Root))
	collectRects(t.Root, Rect{X: 0, Y: 0, W: 1, H: 1}, out)
	return out
}

func collectRects(n *Node, r Rect, out map[string]Rect) {
	if n == nil {
		return
	}
	if n.IsLeaf() {
		out[n.BlockID] = r
		return
	}
	r1, r2 := splitRect(r, n.Axis, clampRatio(n.Ratio))
	collectRects(n.First, r1, out)
	collectRects(n.Second, r2, out)
}

func splitRect(r Rect, axis Axis, ratio float64) (Rect, Rect) {
	if axis == AxisVertical {
		h1 := r.H * ratio
		return Rect{X: r.X, Y: r.Y, W: r.W, H: h1},
			Rect{X: r.X, Y: r.Y + h1, W: r.W, H: r.H - h1}
	}
	w1 := r.W * ratio
	return Rect{X: r.X, Y: r.Y, W: w1, H: r.H},
		Rect{X: r.X + w1, Y: r.Y, W: r.W - w1, H: r.H}
}

func findSplitTarget(n *Node, targetID, newID string, target **Node, dup *bool) {
	if n == nil || *dup {
		return
	}
	if n.IsLeaf() {
		if n.BlockID == newID {
			*dup = true
		}
		if n.BlockID == targetID {
			*target = n
		}
		return
	}
	findSplitTarget(n.First, targetID, newID, target, dup)
	findSplitTarget(n.Second, targetID, newID, target, dup)
}

func findSplitTargetWithRect(n *Node, targetID, newID string, r Rect, target **Node, targetRect *Rect, dup *bool) {
	if n == nil || *dup {
		return
	}
	if n.IsLeaf() {
		if n.BlockID == newID {
			*dup = true
		}
		if n.BlockID == targetID {
			*target = n
			*targetRect = r
		}
		return
	}
	r1, r2 := splitRect(r, n.Axis, clampRatio(n.Ratio))
	findSplitTargetWithRect(n.First, targetID, newID, r1, target, targetRect, dup)
	findSplitTargetWithRect(n.Second, targetID, newID, r2, target, targetRect, dup)
}

func countNodes(n *Node) int {
	if n == nil {
		return 0
	}
	if n.IsLeaf() {
		return 1
	}
	return 1 + countNodes(n.First) + countNodes(n.Second)
}

// ToView converts the tree into a protocol.LayoutNodeView with computed normalized rects on every node.
func (t *Tree) ToView() *protocol.LayoutNodeView {
	if t.Root == nil {
		return nil
	}
	arena := make([]protocol.LayoutNodeView, countNodes(t.Root))
	idx := 0
	return toNodeViewArena(t.Root, Rect{X: 0, Y: 0, W: 1, H: 1}, arena, &idx)
}

func toNodeViewArena(n *Node, r Rect, arena []protocol.LayoutNodeView, idx *int) *protocol.LayoutNodeView {
	if n == nil {
		return nil
	}
	v := &arena[*idx]
	*idx++
	if n.IsLeaf() {
		v.Rect = r.ToArray()
		v.BlockID = n.BlockID
		return v
	}
	ratio := clampRatio(n.Ratio)
	r1, r2 := splitRect(r, n.Axis, ratio)
	v.Rect = r.ToArray()
	v.Axis = string(n.Axis)
	v.Ratio = ratio
	v.First = toNodeViewArena(n.First, r1, arena, idx)
	v.Second = toNodeViewArena(n.Second, r2, arena, idx)
	return v
}

func toNodeViewAndBlocksArena(
	n *Node,
	r Rect,
	arena []protocol.LayoutNodeView,
	idx *int,
	lookup func(blockID string) (protocol.BlockView, bool),
	blocks *[]protocol.BlockView,
) *protocol.LayoutNodeView {
	if n == nil {
		return nil
	}
	v := &arena[*idx]
	*idx++
	if n.IsLeaf() {
		v.Rect = r.ToArray()
		v.BlockID = n.BlockID
		if lookup != nil {
			if bv, ok := lookup(n.BlockID); ok {
				*blocks = append(*blocks, bv)
			}
		}
		return v
	}
	ratio := clampRatio(n.Ratio)
	r1, r2 := splitRect(r, n.Axis, ratio)
	v.Rect = r.ToArray()
	v.Axis = string(n.Axis)
	v.Ratio = ratio
	v.First = toNodeViewAndBlocksArena(n.First, r1, arena, idx, lookup, blocks)
	v.Second = toNodeViewAndBlocksArena(n.Second, r2, arena, idx, lookup, blocks)
	return v
}

func countNodesAndLeaves(n *Node) (nodes, leaves int) {
	if n == nil {
		return 0, 0
	}
	if n.IsLeaf() {
		return 1, 1
	}
	n1, l1 := countNodesAndLeaves(n.First)
	n2, l2 := countNodesAndLeaves(n.Second)
	return 1 + n1 + n2, l1 + l2
}

type focusCandidate struct {
	id         string
	rect       Rect
	overlaps   bool
	primaryGap float64
	perpGap    float64
	centerDist float64
	overlapLen float64
}

type focusSearch struct {
	fromID    string
	src       Rect
	srcRight  float64
	srcBottom float64
	srcCX     float64
	srcCY     float64
	dir       Direction
	best      focusCandidate
	hasBest   bool
}

// FocusDirection selects the geometric nearest neighbor from fromID in direction dir.
// Candidates overlapping the perpendicular span of fromID are strictly preferred over non-overlapping ones.
func (t *Tree) FocusDirection(fromID string, dir Direction) (string, bool) {
	switch dir {
	case DirLeft, DirRight, DirUp, DirDown:
	default:
		return "", false
	}
	if t.Root == nil || fromID == "" {
		return "", false
	}
	unit := Rect{X: 0, Y: 0, W: 1, H: 1}
	src, ok := findLeafRect(t.Root, fromID, unit)
	if !ok {
		return "", false
	}

	fs := focusSearch{
		fromID:    fromID,
		src:       src,
		srcRight:  src.X + src.W,
		srcBottom: src.Y + src.H,
		srcCX:     src.X + src.W/2,
		srcCY:     src.Y + src.H/2,
		dir:       dir,
	}
	findBestFocus(t.Root, unit, &fs)
	if !fs.hasBest {
		return "", false
	}
	return fs.best.id, true
}

func findBestFocus(n *Node, r Rect, fs *focusSearch) {
	if n == nil {
		return
	}
	src := fs.src
	// Prune entire subtrees whose bounding box cannot contain any leaf in direction dir,
	// or cannot improve upon an already-found overlapping candidate's primary gap or perpendicular overlap.
	switch fs.dir {
	case DirLeft:
		if r.X >= src.X+geomEps {
			return
		}
		if fs.hasBest && fs.best.overlaps {
			if src.X-(r.X+r.W) > fs.best.primaryGap+geomEps {
				return
			}
			if r.Y+r.H <= src.Y+geomEps || r.Y >= fs.srcBottom-geomEps {
				return
			}
		}
	case DirRight:
		if r.X+r.W <= fs.srcRight-geomEps {
			return
		}
		if fs.hasBest && fs.best.overlaps {
			if r.X-fs.srcRight > fs.best.primaryGap+geomEps {
				return
			}
			if r.Y+r.H <= src.Y+geomEps || r.Y >= fs.srcBottom-geomEps {
				return
			}
		}
	case DirUp:
		if r.Y >= src.Y+geomEps {
			return
		}
		if fs.hasBest && fs.best.overlaps {
			if src.Y-(r.Y+r.H) > fs.best.primaryGap+geomEps {
				return
			}
			if r.X+r.W <= src.X+geomEps || r.X >= fs.srcRight-geomEps {
				return
			}
		}
	case DirDown:
		if r.Y+r.H <= fs.srcBottom-geomEps {
			return
		}
		if fs.hasBest && fs.best.overlaps {
			if r.Y-fs.srcBottom > fs.best.primaryGap+geomEps {
				return
			}
			if r.X+r.W <= src.X+geomEps || r.X >= fs.srcRight-geomEps {
				return
			}
		}
	}
	if !n.IsLeaf() {
		r1, r2 := splitRect(r, n.Axis, clampRatio(n.Ratio))
		// Visit the closer / center-aligned half first so branch-and-bound prunes farther subtrees early.
		secondFirst := false
		switch fs.dir {
		case DirLeft:
			if n.Axis == AxisHorizontal {
				secondFirst = true
			} else {
				secondFirst = fs.srcCY >= r1.Y+r1.H
			}
		case DirRight:
			if n.Axis == AxisVertical {
				secondFirst = fs.srcCY >= r1.Y+r1.H
			}
		case DirUp:
			if n.Axis == AxisVertical {
				secondFirst = true
			} else {
				secondFirst = fs.srcCX >= r1.X+r1.W
			}
		case DirDown:
			if n.Axis == AxisHorizontal {
				secondFirst = fs.srcCX >= r1.X+r1.W
			}
		}
		if secondFirst {
			findBestFocus(n.Second, r2, fs)
			findBestFocus(n.First, r1, fs)
		} else {
			findBestFocus(n.First, r1, fs)
			findBestFocus(n.Second, r2, fs)
		}
		return
	}
	id := n.BlockID
	if id == fs.fromID {
		return
	}

	var primaryGap, overlapLen, perpGap, centerDist float64
	switch fs.dir {
	case DirLeft:
		if r.X+r.W > src.X+geomEps {
			return
		}
		primaryGap = max(0, src.X-(r.X+r.W))
		overlapLen = min(fs.srcBottom, r.Y+r.H) - max(src.Y, r.Y)
		perpGap = max(0, -overlapLen)
		centerDist = math.Abs((r.Y + r.H/2) - fs.srcCY)
	case DirRight:
		if r.X < fs.srcRight-geomEps {
			return
		}
		primaryGap = max(0, r.X-fs.srcRight)
		overlapLen = min(fs.srcBottom, r.Y+r.H) - max(src.Y, r.Y)
		perpGap = max(0, -overlapLen)
		centerDist = math.Abs((r.Y + r.H/2) - fs.srcCY)
	case DirUp:
		if r.Y+r.H > src.Y+geomEps {
			return
		}
		primaryGap = max(0, src.Y-(r.Y+r.H))
		overlapLen = min(fs.srcRight, r.X+r.W) - max(src.X, r.X)
		perpGap = max(0, -overlapLen)
		centerDist = math.Abs((r.X + r.W/2) - fs.srcCX)
	case DirDown:
		if r.Y < fs.srcBottom-geomEps {
			return
		}
		primaryGap = max(0, r.Y-fs.srcBottom)
		overlapLen = min(fs.srcRight, r.X+r.W) - max(src.X, r.X)
		perpGap = max(0, -overlapLen)
		centerDist = math.Abs((r.X + r.W/2) - fs.srcCX)
	}

	c := focusCandidate{
		id:         id,
		rect:       r,
		overlaps:   overlapLen > geomEps,
		primaryGap: primaryGap,
		perpGap:    perpGap,
		centerDist: centerDist,
		overlapLen: overlapLen,
	}

	if !fs.hasBest || isBetterFocusCandidate(&c, &fs.best) {
		fs.best = c
		fs.hasBest = true
	}
}

func isBetterFocusCandidate(a, b *focusCandidate) bool {
	if a.overlaps != b.overlaps {
		return a.overlaps
	}
	if a.overlaps {
		if math.Abs(a.primaryGap-b.primaryGap) > geomEps {
			return a.primaryGap < b.primaryGap
		}
		if math.Abs(a.centerDist-b.centerDist) > geomEps {
			return a.centerDist < b.centerDist
		}
		if math.Abs(a.overlapLen-b.overlapLen) > geomEps {
			return a.overlapLen > b.overlapLen
		}
	} else {
		distA := a.primaryGap + a.perpGap
		distB := b.primaryGap + b.perpGap
		if math.Abs(distA-distB) > geomEps {
			return distA < distB
		}
		if math.Abs(a.primaryGap-b.primaryGap) > geomEps {
			return a.primaryGap < b.primaryGap
		}
	}
	// Deterministic top-left tie-breaker, then lexicographic ID.
	if math.Abs(a.rect.Y-b.rect.Y) > geomEps {
		return a.rect.Y < b.rect.Y
	}
	if math.Abs(a.rect.X-b.rect.X) > geomEps {
		return a.rect.X < b.rect.X
	}
	return a.id < b.id
}

// BlockOrder returns all leaf block IDs in deterministic depth-first (First then Second) order.
func (t *Tree) BlockOrder() []string {
	if t == nil || t.Root == nil {
		return nil
	}
	order := make([]string, 0, countLeaves(t.Root))
	collectOrder(t.Root, &order)
	return order
}

// FirstBlockID returns the first leaf block ID in depth-first order, or "" if empty.
func (t *Tree) FirstBlockID() string {
	if t == nil {
		return ""
	}
	return firstLeafID(t.Root)
}

// LastBlockID returns the last leaf block ID in depth-first order, or "" if empty.
func (t *Tree) LastBlockID() string {
	if t == nil {
		return ""
	}
	return lastLeafID(t.Root)
}

// BlockCount returns the number of leaf blocks in the tree without allocating.
func (t *Tree) BlockCount() int {
	if t == nil {
		return 0
	}
	return countLeaves(t.Root)
}

// HasMultipleBlocks reports whether the tree contains at least two leaf blocks without allocating.
func (t *Tree) HasMultipleBlocks() bool {
	if t == nil || t.Root == nil || t.Root.IsLeaf() {
		return false
	}
	return countLeavesCapped(t.Root, 2) >= 2
}

func countLeavesCapped(n *Node, limit int) int {
	if n == nil || limit <= 0 {
		return 0
	}
	if n.IsLeaf() {
		return 1
	}
	c := countLeavesCapped(n.First, limit)
	if c >= limit {
		return c
	}
	return c + countLeavesCapped(n.Second, limit-c)
}

// ForEachBlock calls fn for every leaf block ID in deterministic depth-first order
// without allocating. Iteration stops early if fn returns false.
func (t *Tree) ForEachBlock(fn func(blockID string) bool) {
	if t == nil || t.Root == nil || fn == nil {
		return
	}
	forEachLeaf(t.Root, fn)
}

func forEachLeaf(n *Node, fn func(string) bool) bool {
	if n == nil {
		return true
	}
	if n.IsLeaf() {
		return fn(n.BlockID)
	}
	return forEachLeaf(n.First, fn) && forEachLeaf(n.Second, fn)
}

func collectOrder(n *Node, order *[]string) {
	if n == nil {
		return
	}
	if n.IsLeaf() {
		*order = append(*order, n.BlockID)
		return
	}
	collectOrder(n.First, order)
	collectOrder(n.Second, order)
}
