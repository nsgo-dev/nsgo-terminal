package config

import (
	"slices"
	"testing"
)

func TestNormalizeStrokeEdgeCasesAndPassKeysCache(t *testing.T) {
	for _, bad := range []string{"+a", "++", "ctrl+", "ctrl++a", "ctrl+ ", ""} {
		if got, err := NormalizeStrokeWith(bad, true); err == nil {
			t.Errorf("NormalizeStrokeWith(%q) = %q, want error", bad, got)
		}
	}
	cases := []struct {
		in   string
		want string
	}{
		{"cmd+d", "cmd+d"},
		{"cmd++", "cmd++"},
		{"+", "+"},
		{"ctrl+ctrl+a", "ctrl+a"},
		{"shift+ctrl+a", "ctrl+shift+a"},
		{"ctrl+esc", "ctrl+escape"},
		{"ctrl+|", `ctrl+shift+\`},
		{"|", `shift+\`},
		{"!", "shift+1"},
		{"?", "shift+/"},
		{"CTRL+ALT+LEFT", "ctrl+alt+left"},
		{"OPT+SHIFT+RETURN", "alt+shift+enter"},
		{"cmd+pgup", "cmd+pageup"},
		{"cmd+lbracket", "cmd+["},
		{"mod+t", "cmd+t"},
	}
	for _, tc := range cases {
		got, err := NormalizeStrokeWith(tc.in, true)
		if err != nil || got != tc.want {
			t.Errorf("NormalizeStrokeWith(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	if got := FormatStrokeDisplay("ctrl+escape"); got != "ctrl+esc" {
		t.Errorf("FormatStrokeDisplay(ctrl+escape) = %q, want ctrl+esc", got)
	}
	if got := FormatStrokeDisplay("escape"); got != "esc" {
		t.Errorf("FormatStrokeDisplay(escape) = %q, want esc", got)
	}

	// Verify PassKeys cache returns isolated copies and invalidates on chord/mode changes.
	snap := &Snapshot{
		Bindings: []Binding{
			{Key: "ctrl+a c", Strokes: []string{"ctrl+a", "c"}, Action: "tab.new"},
			{Key: "nav/j", Mode: "nav", Strokes: []string{"j"}, Action: "pane.down"},
		},
		Modes: map[string]ModeConfig{"nav": {Name: "nav", Exclusive: true}},
	}
	m := NewMatcherWith(snap, true)
	p1 := m.PassKeys()
	if !slices.Equal(p1, []string{"ctrl+a"}) {
		t.Fatalf("initial PassKeys = %v", p1)
	}
	p1[0] = "mutated"
	if !slices.Equal(m.PassKeys(), []string{"ctrl+a"}) {
		t.Fatalf("PassKeys cache leaked mutation: %v", m.PassKeys())
	}
	if res := m.Feed("ctrl+a"); res.Status != MatchPending {
		t.Fatalf("expected MatchPending, got %v", res.Status)
	}
	if got := m.PassKeys(); !slices.Equal(got, []string{"c", "escape"}) {
		t.Fatalf("pending PassKeys = %v, want [c escape]", got)
	}
	m.ResetPending()
	if got := m.PassKeys(); !slices.Equal(got, []string{"ctrl+a"}) {
		t.Fatalf("after ResetPending PassKeys = %v", got)
	}
	m.EnterMode("nav")
	if got := m.PassKeys(); !slices.Equal(got, []string{"j"}) {
		t.Fatalf("nav mode PassKeys = %v", got)
	}
}

func BenchmarkNormalizeStroke(b *testing.B) {
	inputs := []string{"cmd+d", "shift+cmd+z", "ctrl+alt+left", "Ctrl+Shift+P", "mod+t", "|", "esc"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		if _, err := NormalizeStrokeWith(inputs[i%len(inputs)], true); err != nil {
			b.Fatal(err)
		}
		i++
	}
}

func BenchmarkMatcherFeed(b *testing.B) {
	snap := &Snapshot{Bindings: DefaultBindingsWith(true)}
	m := NewMatcherWith(snap, true)
	strokes := []string{"a", "cmd+d", "shift+cmd+z", "enter"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		_ = m.Feed(strokes[i&3])
		i++
	}
}

func BenchmarkMatcherPassKeys(b *testing.B) {
	snap := &Snapshot{Bindings: DefaultBindingsWith(true)}
	m := NewMatcherWith(snap, true)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = m.PassKeys()
	}
}

func BenchmarkFormatStrokeDisplay(b *testing.B) {
	strokes := []string{"cmd+d", "shift+cmd+z", "ctrl+a", "escape", "ctrl+escape"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		_ = FormatStrokeDisplay(strokes[i%len(strokes)])
		i++
	}
}
