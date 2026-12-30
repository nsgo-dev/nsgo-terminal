package layout

import (
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func assertRect(t *testing.T, name string, got, want Rect) {
	t.Helper()
	if !almostEqual(got.X, want.X) || !almostEqual(got.Y, want.Y) || !almostEqual(got.W, want.W) || !almostEqual(got.H, want.H) {
		t.Fatalf("%s rect = %+v, want %+v", name, got, want)
	}
}

func TestTreeSinglePaneAndRemoveLast(t *testing.T) {
	tr := NewTree("b1")
	rects := tr.Rects()
	assertRect(t, "b1", rects["b1"], Rect{0, 0, 1, 1})

	view := tr.ToView()
	if view == nil || view.BlockID != "b1" || view.Rect != ([4]float64{0, 0, 1, 1}) {
		t.Fatalf("unexpected single-pane view: %+v", view)
	}

	if _, ok := tr.FocusDirection("b1", DirRight); ok {
		t.Fatal("expected no focus neighbor in single pane")
	}

	if err := tr.Resize("b1", DirRight, 0.1); !errors.Is(err, ErrNoMatchingSplit) {
		t.Fatalf("expected ErrNoMatchingSplit on single pane, got %v", err)
	}

	next, empty, err := tr.Remove("b1")
	if err != nil {
		t.Fatalf("Remove last pane failed: %v", err)
	}
	if !empty || next != "" {
		t.Fatalf("expected empty=true, next=\"\", got empty=%v next=%q", empty, next)
	}
	if tr.ToView() != nil {
		t.Fatal("expected nil ToView for empty tree")
	}
	if _, _, err := tr.Remove("b1"); !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("expected ErrBlockNotFound on empty tree, got %v", err)
	}
}

func TestTreeSplitDirectionsAndAuto(t *testing.T) {
	// Root starts 1x1 -> DirAuto splits right (W >= H).
	tr := NewTree("a")
	if err := tr.Split("a", DirAuto, "b"); err != nil {
		t.Fatalf("Split DirAuto 1: %v", err)
	}
	rects := tr.Rects()
	assertRect(t, "a", rects["a"], Rect{0, 0, 0.5, 1})
	assertRect(t, "b", rects["b"], Rect{0.5, 0, 0.5, 1})

	// Now b is 0.5x1.0 (taller than wide) -> DirAuto splits down!
	if err := tr.Split("b", DirAuto, "c"); err != nil {
		t.Fatalf("Split DirAuto 2: %v", err)
	}
	rects = tr.Rects()
	assertRect(t, "b", rects["b"], Rect{0.5, 0, 0.5, 0.5})
	assertRect(t, "c", rects["c"], Rect{0.5, 0.5, 0.5, 0.5})

	// DirLeft puts new block in First (left of a).
	if err := tr.Split("a", DirLeft, "left"); err != nil {
		t.Fatalf("Split DirLeft: %v", err)
	}
	rects = tr.Rects()
	assertRect(t, "left", rects["left"], Rect{0, 0, 0.25, 1})
	assertRect(t, "a", rects["a"], Rect{0.25, 0, 0.25, 1})

	// DirUp puts new block in First (above c).
	if err := tr.Split("c", DirUp, "mid"); err != nil {
		t.Fatalf("Split DirUp: %v", err)
	}
	rects = tr.Rects()
	assertRect(t, "mid", rects["mid"], Rect{0.5, 0.5, 0.5, 0.25})
	assertRect(t, "c", rects["c"], Rect{0.5, 0.75, 0.5, 0.25})

	// Duplicate and missing target checks.
	if err := tr.Split("a", DirRight, "a"); !errors.Is(err, ErrDuplicateBlock) {
		t.Fatalf("expected ErrDuplicateBlock, got %v", err)
	}
	if err := tr.Split("missing", DirRight, "z"); !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("expected ErrBlockNotFound, got %v", err)
	}
	if err := tr.Split("a", DirRight, ""); !errors.Is(err, ErrInvalidBlockID) {
		t.Fatalf("expected ErrInvalidBlockID, got %v", err)
	}
	if err := tr.Split("a", Direction("diagonal"), "z"); !errors.Is(err, ErrInvalidDirection) {
		t.Fatalf("expected ErrInvalidDirection, got %v", err)
	}
}

func TestTreeFourPaneGridAndToView(t *testing.T) {
	tr := NewTree("tl")
	if err := tr.Split("tl", DirRight, "tr"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Split("tl", DirDown, "bl"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Split("tr", DirDown, "br"); err != nil {
		t.Fatal(err)
	}

	wantOrder := []string{"tl", "bl", "tr", "br"}
	if got := tr.BlockOrder(); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("BlockOrder = %v, want %v", got, wantOrder)
	}

	view := tr.ToView()
	if view.Axis != protocol.AxisHorizontal || view.Rect != ([4]float64{0, 0, 1, 1}) {
		t.Fatalf("unexpected root view: %+v", view)
	}
	if view.First.Axis != protocol.AxisVertical || view.First.Rect != ([4]float64{0, 0, 0.5, 1}) {
		t.Fatalf("unexpected first child view: %+v", view.First)
	}
	if view.Second.Second.BlockID != "br" || view.Second.Second.Rect != ([4]float64{0.5, 0.5, 0.5, 0.5}) {
		t.Fatalf("unexpected br view: %+v", view.Second.Second)
	}

	// Directional navigation in 2x2 grid.
	navCases := []struct {
		from string
		dir  Direction
		want string
		ok   bool
	}{
		{"tl", DirRight, "tr", true},
		{"tl", DirDown, "bl", true},
		{"tl", DirLeft, "", false},
		{"tl", DirUp, "", false},
		{"br", DirLeft, "bl", true},
		{"br", DirUp, "tr", true},
		{"bl", DirRight, "br", true},
		{"bl", DirUp, "tl", true},
	}
	for _, tc := range navCases {
		got, ok := tr.FocusDirection(tc.from, tc.dir)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("FocusDirection(%q, %q) = (%q, %v), want (%q, %v)", tc.from, tc.dir, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTreeFocusDirectionLShaped(t *testing.T) {
	// L-shape: A on left (0..0.5, 0..1), B top-right (0.5..1, 0..0.5), C bottom-right (0.5..1, 0.5..1).
	tr := NewTree("A")
	_ = tr.Split("A", DirRight, "B")
	_ = tr.Split("B", DirDown, "C")

	if got, ok := tr.FocusDirection("B", DirLeft); !ok || got != "A" {
		t.Fatalf("B left = (%q, %v), want (A, true)", got, ok)
	}
	if got, ok := tr.FocusDirection("C", DirLeft); !ok || got != "A" {
		t.Fatalf("C left = (%q, %v), want (A, true)", got, ok)
	}
	if got, ok := tr.FocusDirection("A", DirRight); !ok || got != "B" {
		t.Fatalf("A right = (%q, %v), want (B, true)", got, ok)
	}

	// Split A vertically unevenly: A1 (height 0.25) and A2 (height 0.75).
	// A2 center Y = 0.625 is closer to C (center 0.75, overlap 0.5) than B (center 0.25, overlap 0.25).
	_ = tr.Split("A", DirDown, "A2")
	_ = tr.SetSplitRatio("0", 0.25)
	if got, ok := tr.FocusDirection("A2", DirRight); !ok || got != "C" {
		t.Fatalf("A2 right = (%q, %v), want (C, true)", got, ok)
	}
	if got, ok := tr.FocusDirection("A", DirRight); !ok || got != "B" {
		t.Fatalf("A right = (%q, %v), want (B, true)", got, ok)
	}
}

func TestTreeBalanceAndResizeAndSetSplitRatio(t *testing.T) {
	// 3 panes in a row: a | (b | c) -> initial widths 0.5, 0.25, 0.25.
	tr := NewTree("a")
	_ = tr.Split("a", DirRight, "b")
	_ = tr.Split("b", DirRight, "c")

	tr.Balance()
	rects := tr.Rects()
	for _, id := range []string{"a", "b", "c"} {
		if !almostEqual(rects[id].W, 1.0/3.0) {
			t.Fatalf("pane %q width = %f, want 1/3", id, rects[id].W)
		}
	}

	// SetSplitRatio directly by path: root "" and right child "1".
	if err := tr.SetSplitRatio("", 0.2); err != nil {
		t.Fatalf("SetSplitRatio root: %v", err)
	}
	if err := tr.SetSplitRatio("1", 0.95); err != nil { // clamped to 0.9
		t.Fatalf("SetSplitRatio child: %v", err)
	}
	if !almostEqual(tr.Root.Ratio, 0.2) || !almostEqual(tr.Root.Second.Ratio, MaxRatio) {
		t.Fatalf("unexpected ratios: root=%f child=%f", tr.Root.Ratio, tr.Root.Second.Ratio)
	}
	if err := tr.SetSplitRatio("0", 0.5); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for leaf path, got %v", err)
	}
	if err := tr.SetSplitRatio("2", 0.5); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for bad segment, got %v", err)
	}

	// Resize walks up to nearest matching axis and clamps to [0.1, 0.9].
	if err := tr.Resize("b", DirLeft, 0.3); err != nil {
		t.Fatalf("Resize b left: %v", err)
	}
	if !almostEqual(tr.Root.Second.Ratio, 0.6) {
		t.Fatalf("after resize b left 0.3: ratio=%f, want 0.6", tr.Root.Second.Ratio)
	}
	if err := tr.Resize("b", DirLeft, 5.0); err != nil {
		t.Fatalf("Resize clamp low: %v", err)
	}
	if !almostEqual(tr.Root.Second.Ratio, MinRatio) {
		t.Fatalf("expected MinRatio=%f, got %f", MinRatio, tr.Root.Second.Ratio)
	}
	if err := tr.Resize("b", DirUp, 0.1); !errors.Is(err, ErrNoMatchingSplit) {
		t.Fatalf("expected ErrNoMatchingSplit for vertical resize on horizontal-only tree, got %v", err)
	}
}

func TestTreeSwapMoveAndRemoveNeighbor(t *testing.T) {
	tr := NewTree("a")
	_ = tr.Split("a", DirRight, "b")
	_ = tr.Split("b", DirDown, "c")

	// Swap a and c.
	if err := tr.Swap("a", "c"); err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if got := tr.BlockOrder(); !reflect.DeepEqual(got, []string{"c", "b", "a"}) {
		t.Fatalf("after swap order = %v, want [c b a]", got)
	}

	// Move a to left of c.
	if err := tr.Move("a", "c", DirLeft); err != nil {
		t.Fatalf("Move: %v", err)
	}
	if got := tr.BlockOrder(); !reflect.DeepEqual(got, []string{"a", "c", "b"}) {
		t.Fatalf("after move order = %v, want [a c b]", got)
	}
	if err := tr.Move("a", "a", DirRight); !errors.Is(err, ErrSameBlock) {
		t.Fatalf("expected ErrSameBlock, got %v", err)
	}

	// Remove middle block c (Second of [a|c]): nearest neighbor is a.
	next, empty, err := tr.Remove("c")
	if err != nil || empty || next != "a" {
		t.Fatalf("Remove c = (%q, %v, %v), want (a, false, nil)", next, empty, err)
	}
	// Remove a (First of [a|b]): nearest neighbor is b.
	next, empty, err = tr.Remove("a")
	if err != nil || empty || next != "b" {
		t.Fatalf("Remove a = (%q, %v, %v), want (b, false, nil)", next, empty, err)
	}
}

func TestWindowLayoutFloatingZOrderAndZoom(t *testing.T) {
	wl := NewWindowLayout("layer:tiled", "b1")
	if err := wl.Tiled.Tree.Split("b1", DirRight, "b2"); err != nil {
		t.Fatal(err)
	}

	// Zoom b1, toggle off, force on.
	zoomed, err := wl.ToggleZoom("b1", nil)
	if err != nil || !zoomed || wl.ZoomedBlockID != "b1" {
		t.Fatalf("ToggleZoom on failed: zoomed=%v id=%q err=%v", zoomed, wl.ZoomedBlockID, err)
	}
	zoomed, err = wl.ToggleZoom("b1", nil)
	if err != nil || zoomed || wl.ZoomedBlockID != "" {
		t.Fatalf("ToggleZoom off failed: zoomed=%v id=%q err=%v", zoomed, wl.ZoomedBlockID, err)
	}
	trVal := true
	zoomed, err = wl.ToggleZoom("b2", &trVal)
	if err != nil || !zoomed || wl.ZoomedBlockID != "b2" {
		t.Fatalf("ToggleZoom force=true failed: zoomed=%v id=%q err=%v", zoomed, wl.ZoomedBlockID, err)
	}
	if _, err := wl.ToggleZoom("missing", nil); !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("expected ErrBlockNotFound, got %v", err)
	}

	// Float b2 out of tiled layer (also clears zoom on b2).
	fl1, err := wl.FloatBlock("b2", [4]float64{0.1, 0.1, 0.5, 0.5})
	if err != nil {
		t.Fatalf("FloatBlock: %v", err)
	}
	if wl.ZoomedBlockID != "" {
		t.Fatalf("expected zoom cleared after floating zoomed block, got %q", wl.ZoomedBlockID)
	}
	if wl.Tiled.Tree.Contains("b2") {
		t.Fatal("b2 should have been removed from tiled tree")
	}
	if fl1.Kind != protocol.LayerKindFloating || fl1.ZIndex != 1 {
		t.Fatalf("unexpected floated layer: %+v", fl1)
	}

	// Add two more floating layers to test raise/lower Z-order.
	fl2 := wl.NewFloatingLayer("layer:f2", "b3", [4]float64{0.2, 0.2, 0.4, 0.4})
	fl3 := wl.NewFloatingLayer("layer:f3", "b4", [4]float64{0.3, 0.3, 0.4, 0.4})
	// Initial order: fl1(1), fl2(2), fl3(3).
	if err := wl.RaiseLayer(fl1.LayerID, ""); err != nil {
		t.Fatalf("RaiseLayer to top: %v", err)
	}
	// Now: fl2(1), fl3(2), fl1(3).
	if fl2.ZIndex != 1 || fl3.ZIndex != 2 || fl1.ZIndex != 3 {
		t.Fatalf("unexpected ZIndex after raise top: fl2=%d fl3=%d fl1=%d", fl2.ZIndex, fl3.ZIndex, fl1.ZIndex)
	}

	// Lower fl1 below fl3 -> fl2(1), fl1(2), fl3(3).
	if err := wl.LowerLayer(fl1.LayerID, fl3.LayerID); err != nil {
		t.Fatalf("LowerLayer below fl3: %v", err)
	}
	if fl2.ZIndex != 1 || fl1.ZIndex != 2 || fl3.ZIndex != 3 {
		t.Fatalf("unexpected ZIndex after lower below fl3: fl2=%d fl1=%d fl3=%d", fl2.ZIndex, fl1.ZIndex, fl3.ZIndex)
	}

	// Raise fl2 above fl1 -> fl1(1), fl2(2), fl3(3).
	if err := wl.RaiseLayer(fl2.LayerID, fl1.LayerID); err != nil {
		t.Fatalf("RaiseLayer above fl1: %v", err)
	}
	if fl1.ZIndex != 1 || fl2.ZIndex != 2 || fl3.ZIndex != 3 {
		t.Fatalf("unexpected ZIndex after raise above fl1: fl1=%d fl2=%d fl3=%d", fl1.ZIndex, fl2.ZIndex, fl3.ZIndex)
	}

	// Lower fl3 to bottom -> fl3(1), fl1(2), fl2(3).
	if err := wl.LowerLayer(fl3.LayerID, ""); err != nil {
		t.Fatalf("LowerLayer to bottom: %v", err)
	}
	if fl3.ZIndex != 1 || fl1.ZIndex != 2 || fl2.ZIndex != 3 {
		t.Fatalf("unexpected ZIndex after lower bottom: fl3=%d fl1=%d fl2=%d", fl3.ZIndex, fl1.ZIndex, fl2.ZIndex)
	}

	// ResizeLayer & validation.
	newBounds := [4]float64{0.05, 0.05, 0.8, 0.8}
	if err := wl.ResizeLayer(fl2.LayerID, newBounds); err != nil {
		t.Fatalf("ResizeLayer: %v", err)
	}
	if fl2.Bounds != newBounds {
		t.Fatalf("ResizeLayer did not update bounds: %v", fl2.Bounds)
	}
	if err := wl.ResizeLayer(fl2.LayerID, [4]float64{0, 0, 0, 0.5}); !errors.Is(err, ErrInvalidBounds) {
		t.Fatalf("expected ErrInvalidBounds, got %v", err)
	}

	// Minimize focused floating layer moves focus away.
	wl.FocusedBlockID = "b3"
	if err := wl.SetLayerMinimized(fl2.LayerID, true); err != nil {
		t.Fatalf("SetLayerMinimized: %v", err)
	}
	if !fl2.Minimized || wl.FocusedBlockID == "b3" {
		t.Fatalf("expected minimized=true and focus shifted off b3, got minimized=%v focus=%q", fl2.Minimized, wl.FocusedBlockID)
	}

	// ToLayerViews returns tiled + floating views.
	views := wl.ToLayerViews(func(id string) (protocol.BlockView, bool) {
		return protocol.BlockView{BlockID: id}, true
	})
	if len(views) != 4 || views[0].Kind != protocol.LayerKindTiled {
		t.Fatalf("unexpected layer views count=%d first=%+v", len(views), views[0])
	}

	// CloseLayer removes layer and returns its blocks.
	if _, err := wl.CloseLayer(wl.Tiled.LayerID); !errors.Is(err, ErrCannotModifyTiled) {
		t.Fatalf("expected ErrCannotModifyTiled closing tiled layer, got %v", err)
	}
	removed, err := wl.CloseLayer(fl1.LayerID)
	if err != nil {
		t.Fatalf("CloseLayer: %v", err)
	}
	if !reflect.DeepEqual(removed, []string{"b2"}) {
		t.Fatalf("CloseLayer removed = %v, want [b2]", removed)
	}
	if wl.FindLayer("b2") != nil {
		t.Fatal("b2 should no longer be found after CloseLayer")
	}

	// ForEachBlock visits tiled then floating in ZIndex order and supports early stop.
	var visited []string
	wl.ForEachBlock(func(id string) bool {
		visited = append(visited, id)
		return true
	})
	if !reflect.DeepEqual(visited, []string{"b1", "b4", "b3"}) {
		t.Fatalf("ForEachBlock = %v, want [b1 b4 b3]", visited)
	}
	var stopped []string
	wl.ForEachBlock(func(id string) bool {
		stopped = append(stopped, id)
		return len(stopped) < 2
	})
	if !reflect.DeepEqual(stopped, []string{"b1", "b4"}) {
		t.Fatalf("ForEachBlock early stop = %v, want [b1 b4]", stopped)
	}
}

func TestFocusDirectionPruningParity16(t *testing.T) {
	tr, ids := buildBenchTree(16)
	rects := tr.Rects()
	dirs := []Direction{DirLeft, DirRight, DirUp, DirDown}

	refFocus := func(fromID string, dir Direction) (string, bool) {
		src, ok := rects[fromID]
		if !ok {
			return "", false
		}
		srcCX := src.X + src.W/2
		srcCY := src.Y + src.H/2
		var best focusCandidate
		hasBest := false
		for id, r := range rects {
			if id == fromID {
				continue
			}
			var primaryGap, overlapLen, perpGap, centerDist float64
			switch dir {
			case DirLeft:
				if r.X+r.W > src.X+geomEps {
					continue
				}
				primaryGap = max(0, src.X-(r.X+r.W))
				overlapLen = min(src.Y+src.H, r.Y+r.H) - max(src.Y, r.Y)
				perpGap = max(0, -overlapLen)
				centerDist = math.Abs((r.Y + r.H/2) - srcCY)
			case DirRight:
				if r.X < src.X+src.W-geomEps {
					continue
				}
				primaryGap = max(0, r.X-(src.X+src.W))
				overlapLen = min(src.Y+src.H, r.Y+r.H) - max(src.Y, r.Y)
				perpGap = max(0, -overlapLen)
				centerDist = math.Abs((r.Y + r.H/2) - srcCY)
			case DirUp:
				if r.Y+r.H > src.Y+geomEps {
					continue
				}
				primaryGap = max(0, src.Y-(r.Y+r.H))
				overlapLen = min(src.X+src.W, r.X+r.W) - max(src.X, r.X)
				perpGap = max(0, -overlapLen)
				centerDist = math.Abs((r.X + r.W/2) - srcCX)
			case DirDown:
				if r.Y < src.Y+src.H-geomEps {
					continue
				}
				primaryGap = max(0, r.Y-(src.Y+src.H))
				overlapLen = min(src.X+src.W, r.X+r.W) - max(src.X, r.X)
				perpGap = max(0, -overlapLen)
				centerDist = math.Abs((r.X + r.W/2) - srcCX)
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
			if !hasBest || isBetterFocusCandidate(&c, &best) {
				best = c
				hasBest = true
			}
		}
		if !hasBest {
			return "", false
		}
		return best.id, true
	}

	for _, id := range ids {
		for _, dir := range dirs {
			gotID, gotOK := tr.FocusDirection(id, dir)
			wantID, wantOK := refFocus(id, dir)
			if gotID != wantID || gotOK != wantOK {
				t.Fatalf("FocusDirection(%q, %q) = (%q, %v), want (%q, %v)", id, dir, gotID, gotOK, wantID, wantOK)
			}
		}
	}
}
