package theme

import "testing"

func TestResolveTerminalThemeCache(t *testing.T) {
	a := ResolveTerminalTheme("GitHub Dark Default", true)
	b := ResolveTerminalTheme("GitHub Dark Default", true)
	if a == nil || b == nil {
		t.Fatal("expected non-nil resolved terminal theme")
	}
	if a != b {
		t.Fatalf("expected cached *terminal.Theme pointer reuse, got %p != %p", a, b)
	}
	if len(GhosttyThemes()) == 0 {
		t.Fatal("expected non-empty GhosttyThemes catalog")
	}
}

func BenchmarkResolveTerminalThemeCached(b *testing.B) {
	_ = ResolveTerminalTheme("GitHub Dark Default", true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ResolveTerminalTheme("GitHub Dark Default", true)
	}
}

func BenchmarkComputePalette(b *testing.B) {
	_ = ResolveTerminalTheme("GitHub Dark Default", true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Compute(nil, true, "GitHub Dark Default", true)
	}
}
