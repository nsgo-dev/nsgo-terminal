package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
)

func TestPersistedSettingsRoundTrip(t *testing.T) {
	st := DefaultSettings()
	st.ColorScheme = "light"
	st.DarkTheme = "TokyoNight"
	st.LightTheme = "Catppuccin Latte"
	st.TintWithTheme = false
	st.Language = i18n.LangZH
	st.FontFamily = "JetBrains Mono"
	st.FontSize = 16
	st.CursorStyle = "underline"
	st.CursorBlink = false
	st.ShowStatusBar = true
	st.ScrollbackMB = 32

	persisted := st.ToPersisted(280)
	got, gotW := ApplyPersisted(persisted)

	if got.ColorScheme != "light" || got.DarkTheme != "TokyoNight" || got.LightTheme != "Catppuccin Latte" {
		t.Fatalf("theme/scheme mismatch: %+v", got)
	}
	if got.TintWithTheme || got.Language != i18n.LangZH || got.FontSize != 16 || got.CursorStyle != "underline" || !got.ShowStatusBar || got.ScrollbackMB != 32 {
		t.Fatalf("settings round-trip mismatch: %+v", got)
	}
	if gotW != 280 {
		t.Fatalf("sidebar width = %.1f, want 280", gotW)
	}

	// Out-of-bounds or zero persisted fields fall back cleanly to safe defaults.
	safe, safeW := ApplyPersisted(PersistedSettings{FontSize: 2, ScrollbackMB: 0, SidebarWidth: 999})
	if safe.FontSize != 13 || safe.ScrollbackMB != 10 || safeW != DefaultSidebarWidth {
		t.Fatalf("expected safe defaults, got font=%.1f sb=%d w=%.1f", safe.FontSize, safe.ScrollbackMB, safeW)
	}
}

type stubAddrBackend struct {
	LocalBackend
	addr string
}

func (b *stubAddrBackend) Address() string { return b.addr }

func TestPortBrowserTarget(t *testing.T) {
	cases := []struct {
		addr      string
		port      int
		wantTitle string
		wantURL   string
	}{
		{"local", 3000, "localhost:3000", "http://127.0.0.1:3000"},
		{"unix:///tmp/weft.sock", 5173, "localhost:5173", "http://127.0.0.1:5173"},
		{"ssh://devbox", 8080, "localhost:8080", "http://127.0.0.1:8080"},
		{"ws://127.0.0.1:7502", 4321, "localhost:4321", "http://127.0.0.1:4321"},
		{"ws://192.168.1.50:7502", 3000, "192.168.1.50:3000", "http://192.168.1.50:3000"},
		{"tcp://build.internal:7502", 8000, "build.internal:8000", "http://build.internal:8000"},
	}
	for _, tc := range cases {
		s := &Store{backend: &stubAddrBackend{addr: tc.addr}}
		gotTitle, gotURL := s.PortBrowserTarget(tc.port)
		if gotTitle != tc.wantTitle || gotURL != tc.wantURL {
			t.Errorf("PortBrowserTarget(%q, %d) = (%q, %q), want (%q, %q)", tc.addr, tc.port, gotTitle, gotURL, tc.wantTitle, tc.wantURL)
		}
	}
}
