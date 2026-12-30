package palette

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
)

func refFuzzyScore(query, title, subtitle, group string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0, true
	}
	best := -1
	if sc, ok := scoreField(q, title); ok {
		best = sc + 200
	}
	if subtitle != "" {
		if sc, ok := scoreField(q, subtitle); ok && sc+60 > best {
			best = sc + 60
		}
	}
	if group != "" {
		if sc, ok := scoreField(q, group); ok && sc > best {
			best = sc
		}
	}
	if best < 0 && (subtitle != "" || group != "") {
		if sc, ok := scoreField(q, title+" "+subtitle+" "+group); ok {
			best = sc - 20
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

func TestFuzzyScoreParity(t *testing.T) {
	queries := []string{
		"", "  ", "s", "sr", "Split Right", "split", "tok", "dark theme", "main",
		"xyz123", "中", "café", "b/s", "tab main", "rose", "frappe", "tok th",
		"ia", "ai", "k", "github dark default", "a b c d e f g h",
	}
	cands := []struct{ title, sub, group string }{
		{"Split Right", "", "Actions"},
		{"Show Status Bar", "", "Actions"},
		{"Tab 1", "Main", "Tabs"},
		{"GitHub Dark Default", "", "Themes theme"},
		{"TokyoNight Storm", "", "Themes theme"},
		{"Rosé Pine", "", "Themes theme"},
		{"Catppuccin Frappé", "", "Themes theme"},
		{"server", "main* · /Users/dev/weft · working", "Panes"},
		{"中文终端", "Café / build/src", "Panes"},
		{"İa", "", "xİ"},
		{"aİ", "K", "Themes theme"},
		{"foo", "", "Café"},
		{"A B C D E F G H", "", "Actions"},
	}
	for _, q := range queries {
		for _, c := range cands {
			gotSc, gotOK := FuzzyScore(q, c.title, c.sub, c.group)
			wantSc, wantOK := refFuzzyScore(q, c.title, c.sub, c.group)
			if gotSc != wantSc || gotOK != wantOK {
				t.Fatalf("FuzzyScore(%q, %q, %q, %q) = (%d, %v), want (%d, %v)",
					q, c.title, c.sub, c.group, gotSc, gotOK, wantSc, wantOK)
			}
			if c.sub == "" {
				ql := strings.ToLower(strings.TrimSpace(q))
				gSc, gOK := scoreField(ql, c.group)
				wgSc, wgOK := fuzzyScoreLowerWithGroup(ql, isASCIIString(ql), c.title, c.group, gSc, gOK, isASCIIString(c.group))
				if wgSc != wantSc || wgOK != wantOK {
					t.Fatalf("fuzzyScoreLowerWithGroup(%q, %q, %q) = (%d, %v), want (%d, %v)",
						q, c.title, c.group, wgSc, wgOK, wantSc, wantOK)
				}
			}
		}
	}

	if got := formatShortcut("shift+mod+d"); got != "⇧⌘D" {
		t.Fatalf("formatShortcut(shift+mod+d) = %q, want ⇧⌘D", got)
	}
	if got := formatShortcut("ctrl+a b"); got != "⌃A B" {
		t.Fatalf("formatShortcut(ctrl+a b) = %q, want ⌃A B", got)
	}
}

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

func BenchmarkFuzzyScoreCatalog(b *testing.B) {
	type cand struct{ title, sub, group string }
	themes := theme.GhosttyThemes()
	catalog := make([]cand, 0, len(themes)+24)
	for _, th := range themes {
		catalog = append(catalog, cand{title: th, group: "Themes theme"})
	}
	actions := []cand{
		{"Split Right", "", "Actions"},
		{"Split Down", "", "Actions"},
		{"New Tab", "", "Actions"},
		{"Zoom Pane", "", "Actions"},
		{"Balance Splits", "", "Actions"},
		{"Quick Select", "", "Actions"},
		{"Copy Mode", "", "Actions"},
		{"Toggle Sidebar", "", "Actions"},
		{"main", "/Users/dev/workspace/weft", "Panes"},
		{"server", "main* · /Users/dev/workspace/weft · working", "Panes"},
	}
	catalog = append(catalog, actions...)
	queries := []string{"tok", "split", "sr", "github dark", "xyz99"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		q := queries[i%len(queries)]
		for _, c := range catalog {
			FuzzyScore(q, c.title, c.sub, c.group)
		}
		i++
	}
}
