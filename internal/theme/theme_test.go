package theme

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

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

// An app's theme may name colors by role, which only its scope can turn into channels.
func TestAppThemeWithSemanticColors(t *testing.T) {
	compute := func(accent, surface core.Color) ChromePalette {
		root := core.NewRoot(core.RootOptions{Post: func(func()) {}, RequestFrame: func() {}})
		defer root.Dispose()
		th := core.DefaultTheme()
		for _, p := range []*core.Palette{&th.Light, &th.Dark} {
			p.Colors["brand"] = core.RGB(0x336699)
			p.Accent = accent
			p.Colors["raised"] = surface
		}
		root.SetTheme(th)
		return Compute(root, true, "GitHub Dark Default", false)
	}
	brand := core.ThemeColor("brand")
	got := compute(brand, brand.Mix(core.RGB(0xffffff), 0.5))
	want := compute(core.RGB(0x336699), core.RGB(0x336699).Mix(core.RGB(0xffffff), 0.5))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("semantic colors gave\n%+v, want\n%+v", got, want)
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
