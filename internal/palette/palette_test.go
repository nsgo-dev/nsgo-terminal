package palette

import (
	"testing"
)

func TestFuzzyScoreRanking(t *testing.T) {
	exact, ok := FuzzyScore("Split Right", "Split Right", "", "Actions")
	if !ok {
		t.Fatal("expected exact match")
	}
	prefix, ok := FuzzyScore("split", "Split Right", "", "Actions")
	if !ok {
		t.Fatal("expected prefix match")
	}
	acronym, ok := FuzzyScore("sr", "Split Right", "", "Actions")
	if !ok {
		t.Fatal("expected acronym subsequence match for 'sr'")
	}
	scattered, ok := FuzzyScore("sr", "Show Status Bar", "", "Actions")
	if !ok {
		t.Fatal("expected scattered match for 'sr'")
	}
	subtitleOnly, ok := FuzzyScore("main", "Tab 1", "Main", "Tabs")
	if !ok {
		t.Fatal("expected subtitle match")
	}
	titleMatch, ok := FuzzyScore("main", "Main", "1 tabs", "Sessions")
	if !ok {
		t.Fatal("expected title match")
	}
	if _, miss := FuzzyScore("xyz123", "Split Right", "", "Actions"); miss {
		t.Fatal("expected non-matching query to return ok=false")
	}

	if exact <= prefix {
		t.Fatalf("expected exact (%d) > prefix (%d)", exact, prefix)
	}
	if acronym <= scattered {
		t.Fatalf("expected word-boundary acronym (%d) > scattered (%d)", acronym, scattered)
	}
	if titleMatch <= subtitleOnly {
		t.Fatalf("expected title match (%d) > subtitle match (%d)", titleMatch, subtitleOnly)
	}
}

func BenchmarkFuzzyScore(b *testing.B) {
	candidates := []struct{ title, sub, group string }{
		{"Split Right", "", "Actions"},
		{"Split Down", "", "Actions"},
		{"Balance Splits", "", "Actions"},
		{"Zoom Pane", "", "Actions"},
		{"GitHub Dark Default", "", "Themes"},
		{"TokyoNight Storm", "", "Themes"},
		{"Catppuccin Mocha", "", "Themes"},
		{"Tab 1", "Main", "Tabs"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range candidates {
			FuzzyScore("sr", c.title, c.sub, c.group)
		}
	}
}
