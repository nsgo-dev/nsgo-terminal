package pane

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
)

func makeCopyModeState(nLines int) *state.CopyModeState {
	lines := make([]string, nLines)
	for i := range lines {
		lines[i] = "2026-12-26 INFO pkg/workspace/layout.go:142 rendered split pane tree cleanly"
	}
	return &state.CopyModeState{
		Active:    true,
		Mode:      "normal",
		Lines:     lines,
		Row:       nLines / 2,
		Col:       10,
		AnchorRow: 10,
		AnchorCol: 5,
	}
}

func TestCopyModeSelectionAndUnicode(t *testing.T) {
	cm := &state.CopyModeState{
		Active: true,
		Mode:   "visual",
		Lines: []string{
			"alpha 你好 world",
			"middle 日本語 line",
			"omega 测试 end",
		},
		AnchorRow: 0,
		AnchorCol: 6, // '你'
		Row:       2,
		Col:       7, // '试'
	}
	got := extractSelection(cm)
	want := "你好 world\nmiddle 日本語 line\nomega 测试"
	if got != want {
		t.Fatalf("extractSelection = %q, want %q", got, want)
	}

	cm2 := &state.CopyModeState{
		Active: true,
		Mode:   "normal",
		Lines:  []string{"你好世界"},
		Row:    0,
		Col:    0,
	}
	HandleCopyModeKey(cm2, "$")
	if cm2.Col != 3 {
		t.Fatalf("$ on 4-rune line: col = %d, want 3", cm2.Col)
	}
}

func BenchmarkCopyModeMotion(b *testing.B) {
	cm := makeCopyModeState(500)
	keys := []string{"j", "k", "h", "l", "$", "0", "w", "b"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		HandleCopyModeKey(cm, keys[i&7])
		i++
	}
}

func BenchmarkCopyModeExtractSelection(b *testing.B) {
	cm := makeCopyModeState(500)
	cm.Mode = "visual"
	cm.AnchorRow = 100
	cm.AnchorCol = 5
	cm.Row = 300
	cm.Col = 40
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := extractSelection(cm)
		if !strings.Contains(out, "INFO") {
			b.Fatal("unexpected selection")
		}
	}
}
