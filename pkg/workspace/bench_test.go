package workspace

import (
	"fmt"
	"testing"
)

func buildBenchLayout(tabs, panesPerTab int) Layout {
	out := Layout{Active: "tab-0", Tabs: make([]TabLayout, tabs)}
	for t := range tabs {
		var root *Node
		for p := range panesPerTab {
			leaf := &Node{Pane: &PaneLayout{
				ID:        fmt.Sprintf("pane-%d-%d", t, p),
				SessionID: fmt.Sprintf("sess-%d-%d", t, p),
				Title:     fmt.Sprintf("zsh — ~/proj/%d", p),
				Dir:       fmt.Sprintf("/Users/dev/proj/%d", p),
			}}
			if root == nil {
				root = leaf
			} else {
				root = &Node{Vertical: p%2 == 1, Ratio: 0.5, First: root, Second: leaf}
			}
		}
		out.Tabs[t] = TabLayout{
			ID:      fmt.Sprintf("tab-%d", t),
			Title:   fmt.Sprintf("Tab %d", t),
			Root:    root,
			Focused: fmt.Sprintf("pane-%d-0", t),
			Floating: []Floating{{
				Root:   &Node{Pane: &PaneLayout{ID: fmt.Sprintf("float-%d", t), SessionID: fmt.Sprintf("fs-%d", t)}},
				Bounds: [4]float64{0.15, 0.15, 0.7, 0.7},
			}},
		}
	}
	return out
}

func TestLayoutEqualSemantics(t *testing.T) {
	a := buildBenchLayout(2, 3)
	b := buildBenchLayout(2, 3)

	// Unnamed title and dir changes are ignored.
	b.Tabs[0].Root.First.First.Pane.Title = "different"
	b.Tabs[0].Root.First.First.Pane.Dir = "/other/dir"
	if !a.equal(b) {
		t.Fatal("expected equal when only unnamed title and dir differ")
	}

	// Named title changes ARE significant.
	a.Tabs[0].Root.First.First.Pane.Named = true
	b.Tabs[0].Root.First.First.Pane.Named = true
	if a.equal(b) {
		t.Fatal("expected unequal when named pane title differs")
	}
	b.Tabs[0].Root.First.First.Pane.Title = a.Tabs[0].Root.First.First.Pane.Title
	if !a.equal(b) {
		t.Fatal("expected equal when named pane title matches")
	}

	// Nil vs empty Floating slices are equal.
	a.Tabs[1].Floating = nil
	b.Tabs[1].Floating = []Floating{}
	if !a.equal(b) {
		t.Fatal("expected equal for nil vs empty Floating slice")
	}

	// Ratio change is detected.
	b.Tabs[0].Root.Ratio = 0.6
	if a.equal(b) {
		t.Fatal("expected unequal when split ratio differs")
	}
}

func BenchmarkLayoutEqual(b *testing.B) {
	a := buildBenchLayout(6, 4)
	c := buildBenchLayout(6, 4)
	// Differ only in dynamic title/dir which equal() ignores.
	c.Tabs[0].Root.First.First.First.Pane.Title = "vim main.go"
	c.Tabs[0].Root.First.First.First.Pane.Dir = "/tmp/other"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !a.equal(c) {
			b.Fatal("expected equal")
		}
	}
}
