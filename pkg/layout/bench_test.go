package layout

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func buildBenchTree(n int) (*Tree, []string) {
	tr := NewTree("b0")
	ids := []string{"b0"}
	dirs := []Direction{DirRight, DirDown}
	for i := 1; i < n; i++ {
		id := fmt.Sprintf("b%d", i)
		target := ids[i%len(ids)]
		_ = tr.Split(target, dirs[i%2], id)
		ids = append(ids, id)
	}
	return tr, ids
}

func buildSkewedTree(n int) *Tree {
	tr := NewTree("b0")
	prev := "b0"
	for i := 1; i < n; i++ {
		id := fmt.Sprintf("b%d", i)
		_ = tr.Split(prev, DirRight, id)
		prev = id
	}
	return tr
}

func BenchmarkTreeRects16(b *testing.B) {
	tr, _ := buildBenchTree(16)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = tr.Rects()
	}
}

func BenchmarkTreeFocusDirection16(b *testing.B) {
	tr, ids := buildBenchTree(16)
	dirs := []Direction{DirLeft, DirRight, DirUp, DirDown}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		_, _ = tr.FocusDirection(ids[i%len(ids)], dirs[i&3])
		i++
	}
}

func BenchmarkTreeResize16(b *testing.B) {
	tr, ids := buildBenchTree(16)
	dirs := []Direction{DirLeft, DirRight, DirUp, DirDown}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		_ = tr.Resize(ids[i%len(ids)], dirs[i&3], 0.01)
		i++
	}
}

func BenchmarkTreeSetSplitRatio(b *testing.B) {
	tr, _ := buildBenchTree(16)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		ratio := 0.3 + float64(i%5)*0.1
		_ = tr.SetSplitRatio("0.1.0", ratio)
		i++
	}
}

func BenchmarkTreeBalance16(b *testing.B) {
	tr := buildSkewedTree(16)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tr.Balance()
	}
}

func BenchmarkTreeSplitRemoveAuto(b *testing.B) {
	tr, _ := buildBenchTree(12)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = tr.Split("b5", DirAuto, "temp")
		_, _, _ = tr.Remove("temp")
	}
}

func BenchmarkWindowLayoutToLayerViews(b *testing.B) {
	wl := NewWindowLayout("layer:tiled", "b0")
	for i := 1; i < 8; i++ {
		_ = wl.Tiled.Tree.Split(fmt.Sprintf("b%d", i-1), DirAuto, fmt.Sprintf("b%d", i))
	}
	wl.NewFloatingLayer("layer:f1", "f1", DefaultFloatingBounds)
	wl.NewFloatingLayer("layer:f2", "f2", DefaultFloatingBounds)
	lookup := func(id string) (protocol.BlockView, bool) {
		return protocol.BlockView{BlockID: id, Title: id}, true
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = wl.ToLayerViews(lookup)
	}
}
