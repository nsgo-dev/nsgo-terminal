package state

import (
	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo/base/terminal"
)

// Settings holds the complete Weft Terminal configuration model.
type Settings struct {
	// Appearance
	ColorScheme   string // "system", "dark", "light"
	LightTheme    string // Ghostty theme name
	DarkTheme     string // Ghostty theme name
	TintWithTheme bool
	Language      i18n.Lang

	// Interface
	PanePaddingX                float64
	PanePaddingY                float64
	FillPaddingWithProgramColor bool
	Transparent                 bool
	ActivePaneBorder            bool
	InactivePaneDimming         bool
	PaneHeaders                 string // "auto", "always", "never"
	AutobalanceSplits           bool
	CompactToolbar              bool
	ShowStatusBar               bool

	// Terminal
	FontFamily          string
	FontSize            float64
	CursorStyle         string // "block", "bar", "underline"
	CursorBlink         bool
	MinimumContrast     float64
	OptionAsMeta        bool
	AllowClipboardRead  bool
	AllowClipboardWrite bool
	NoLinkHighlight     bool
	ScrollbackMB        int

	// Notifications & Activity
	ShowTabActivity         bool
	ShowSystemNotifications bool
	StatusWorking           bool
	StatusBlocked           bool
	StatusError             bool
	StatusDone              bool

	// Desktop Quick Terminal, Tray & Security
	QuickTerminalEnabled bool
	QuickTerminalHotKey  string
	ShowTrayIcon         bool
	AllowRemoteControl   bool

	// Config metadata (live from pkg/config.Manager)
	ConfigPath       string
	ConfigGeneration uint64
	ConfigHash       string
	KeyBindings      []config.Binding

	// Themes a host app supplies. Each stands in for the named theme it came with, so that the user can still choose another.
	CustomLight    *terminal.Theme
	CustomDark     *terminal.Theme
	CustomLightFor string
	CustomDarkFor  string
}

// TerminalTheme returns the terminal colors for dark or light mode.
func (s Settings) TerminalTheme(dark bool) *terminal.Theme {
	custom, insteadOf, name := s.CustomLight, s.CustomLightFor, s.LightTheme
	if dark {
		custom, insteadOf, name = s.CustomDark, s.CustomDarkFor, s.DarkTheme
	}
	if custom != nil && name == insteadOf {
		return custom
	}
	return theme.ResolveTerminalTheme(name, dark)
}

// DefaultSettings returns Weft's default settings.
func DefaultSettings() Settings {
	return Settings{
		ColorScheme:   "dark",
		LightTheme:    "GitHub Light Default",
		DarkTheme:     "GitHub Dark Default",
		TintWithTheme: true,
		Language:      i18n.LangAuto,

		PanePaddingX:                16,
		PanePaddingY:                14,
		FillPaddingWithProgramColor: false,
		ActivePaneBorder:            true,
		InactivePaneDimming:         true,
		PaneHeaders:                 "auto",
		AutobalanceSplits:           false,
		CompactToolbar:              false,
		ShowStatusBar:               false,

		FontFamily:          "",
		FontSize:            13,
		CursorStyle:         "bar",
		CursorBlink:         true,
		MinimumContrast:     0,
		OptionAsMeta:        true,
		AllowClipboardRead:  false,
		AllowClipboardWrite: true,
		NoLinkHighlight:     false,
		ScrollbackMB:        10,

		ShowTabActivity:         true,
		ShowSystemNotifications: true,
		StatusWorking:           true,
		StatusBlocked:           true,
		StatusError:             true,
		StatusDone:              true,

		QuickTerminalEnabled: false,
		QuickTerminalHotKey:  "alt+grave",
		ShowTrayIcon:         false,
		AllowRemoteControl:   true,
	}
}

// DefaultSidebarWidth is the default docked desktop sidebar width in points.
const (
	DefaultSidebarWidth = 224.0
	MinSidebarWidth     = 180.0
	MaxSidebarWidth     = 380.0
)

// PersistedSettings is the JSON-serializable subset of user preferences saved across launches.
type PersistedSettings struct {
	ColorScheme   string    `json:"color_scheme"`
	LightTheme    string    `json:"light_theme"`
	DarkTheme     string    `json:"dark_theme"`
	TintWithTheme bool      `json:"tint_with_theme"`
	Language      i18n.Lang `json:"language"`

	PanePaddingX                float64 `json:"pane_padding_x"`
	PanePaddingY                float64 `json:"pane_padding_y"`
	FillPaddingWithProgramColor bool    `json:"fill_padding_with_program_color"`
	Transparent                 bool    `json:"transparent"`
	ActivePaneBorder            bool    `json:"active_pane_border"`
	InactivePaneDimming         bool    `json:"inactive_pane_dimming"`
	PaneHeaders                 string  `json:"pane_headers"`
	AutobalanceSplits           bool    `json:"autobalance_splits"`
	CompactToolbar              bool    `json:"compact_toolbar"`
	ShowStatusBar               bool    `json:"show_status_bar"`
	SidebarWidth                float64 `json:"sidebar_width"`

	FontFamily          string  `json:"font_family"`
	FontSize            float64 `json:"font_size"`
	CursorStyle         string  `json:"cursor_style"`
	CursorBlink         bool    `json:"cursor_blink"`
	MinimumContrast     float64 `json:"minimum_contrast"`
	OptionAsMeta        bool    `json:"option_as_meta"`
	AllowClipboardRead  bool    `json:"allow_clipboard_read"`
	AllowClipboardWrite bool    `json:"allow_clipboard_write"`
	NoLinkHighlight     bool    `json:"no_link_highlight"`
	ScrollbackMB        int     `json:"scrollback_mb"`

	ShowTabActivity         bool `json:"show_tab_activity"`
	ShowSystemNotifications bool `json:"show_system_notifications"`
	StatusWorking           bool `json:"status_working"`
	StatusBlocked           bool `json:"status_blocked"`
	StatusError             bool `json:"status_error"`
	StatusDone              bool `json:"status_done"`

	QuickTerminalEnabled bool   `json:"quick_terminal_enabled"`
	QuickTerminalHotKey  string `json:"quick_terminal_hotkey,omitempty"`
	ShowTrayIcon         bool   `json:"show_tray_icon"`
	AllowRemoteControl   *bool  `json:"allow_remote_control,omitempty"`
}

// DefaultPersistedSettings returns the default persisted preferences snapshot.
func DefaultPersistedSettings() PersistedSettings {
	return DefaultSettings().ToPersisted(DefaultSidebarWidth)
}

// ToPersisted extracts user preferences suitable for persistent storage.
func (s Settings) ToPersisted(sidebarWidth float64) PersistedSettings {
	if sidebarWidth < MinSidebarWidth || sidebarWidth > MaxSidebarWidth {
		sidebarWidth = DefaultSidebarWidth
	}
	return PersistedSettings{
		ColorScheme:                 s.ColorScheme,
		LightTheme:                  s.LightTheme,
		DarkTheme:                   s.DarkTheme,
		TintWithTheme:               s.TintWithTheme,
		Language:                    s.Language,
		PanePaddingX:                s.PanePaddingX,
		PanePaddingY:                s.PanePaddingY,
		FillPaddingWithProgramColor: s.FillPaddingWithProgramColor,
		Transparent:                 s.Transparent,
		ActivePaneBorder:            s.ActivePaneBorder,
		InactivePaneDimming:         s.InactivePaneDimming,
		PaneHeaders:                 s.PaneHeaders,
		AutobalanceSplits:           s.AutobalanceSplits,
		CompactToolbar:              s.CompactToolbar,
		ShowStatusBar:               s.ShowStatusBar,
		SidebarWidth:                sidebarWidth,
		FontFamily:                  s.FontFamily,
		FontSize:                    s.FontSize,
		CursorStyle:                 s.CursorStyle,
		CursorBlink:                 s.CursorBlink,
		MinimumContrast:             s.MinimumContrast,
		OptionAsMeta:                s.OptionAsMeta,
		AllowClipboardRead:          s.AllowClipboardRead,
		AllowClipboardWrite:         s.AllowClipboardWrite,
		NoLinkHighlight:             s.NoLinkHighlight,
		ScrollbackMB:                s.ScrollbackMB,
		ShowTabActivity:             s.ShowTabActivity,
		ShowSystemNotifications:     s.ShowSystemNotifications,
		StatusWorking:               s.StatusWorking,
		StatusBlocked:               s.StatusBlocked,
		StatusError:                 s.StatusError,
		StatusDone:                  s.StatusDone,
		QuickTerminalEnabled:        s.QuickTerminalEnabled,
		QuickTerminalHotKey:         s.QuickTerminalHotKey,
		ShowTrayIcon:                s.ShowTrayIcon,
		AllowRemoteControl:          boolPtr(s.AllowRemoteControl),
	}
}

func boolPtr(v bool) *bool { return &v }

// ApplyPersisted merges a persisted preference snapshot over defaults with safe bounds.
func ApplyPersisted(p PersistedSettings) (Settings, float64) {
	st := DefaultSettings()
	if p.ColorScheme != "" {
		st.ColorScheme = p.ColorScheme
	}
	if p.LightTheme != "" {
		st.LightTheme = p.LightTheme
	}
	if p.DarkTheme != "" {
		st.DarkTheme = p.DarkTheme
	}
	st.TintWithTheme = p.TintWithTheme
	if p.Language != "" {
		st.Language = p.Language
	}
	if p.PanePaddingX >= 0 && p.PanePaddingX <= 32 {
		st.PanePaddingX = p.PanePaddingX
	}
	if p.PanePaddingY >= 0 && p.PanePaddingY <= 32 {
		st.PanePaddingY = p.PanePaddingY
	}
	st.FillPaddingWithProgramColor = p.FillPaddingWithProgramColor
	st.Transparent = p.Transparent
	st.ActivePaneBorder = p.ActivePaneBorder
	st.InactivePaneDimming = p.InactivePaneDimming
	if p.PaneHeaders == "auto" || p.PaneHeaders == "always" || p.PaneHeaders == "never" {
		st.PaneHeaders = p.PaneHeaders
	}
	st.AutobalanceSplits = p.AutobalanceSplits
	st.CompactToolbar = p.CompactToolbar
	st.ShowStatusBar = p.ShowStatusBar
	st.FontFamily = p.FontFamily
	if p.FontSize >= 9 && p.FontSize <= 32 {
		st.FontSize = p.FontSize
	}
	if p.CursorStyle == "block" || p.CursorStyle == "bar" || p.CursorStyle == "underline" {
		st.CursorStyle = p.CursorStyle
	}
	st.CursorBlink = p.CursorBlink
	if p.MinimumContrast >= 0 && p.MinimumContrast <= 21 {
		st.MinimumContrast = p.MinimumContrast
	}
	st.OptionAsMeta = p.OptionAsMeta
	st.AllowClipboardRead = p.AllowClipboardRead
	st.AllowClipboardWrite = p.AllowClipboardWrite
	st.NoLinkHighlight = p.NoLinkHighlight
	if p.ScrollbackMB >= 1 && p.ScrollbackMB <= 256 {
		st.ScrollbackMB = p.ScrollbackMB
	}
	st.ShowTabActivity = p.ShowTabActivity
	st.ShowSystemNotifications = p.ShowSystemNotifications
	st.StatusWorking = p.StatusWorking
	st.StatusBlocked = p.StatusBlocked
	st.StatusError = p.StatusError
	st.StatusDone = p.StatusDone
	st.QuickTerminalEnabled = p.QuickTerminalEnabled
	if p.QuickTerminalHotKey != "" {
		st.QuickTerminalHotKey = p.QuickTerminalHotKey
	}
	st.ShowTrayIcon = p.ShowTrayIcon
	if p.AllowRemoteControl != nil {
		st.AllowRemoteControl = *p.AllowRemoteControl
	}

	w := p.SidebarWidth
	if w < MinSidebarWidth || w > MaxSidebarWidth {
		w = DefaultSidebarWidth
	}
	return st, w
}

// TerminalCursorStyle converts Settings.CursorStyle to base/terminal.CursorStyle.
func (s Settings) TerminalCursorStyle() terminal.CursorStyle {
	switch s.CursorStyle {
	case "bar":
		return terminal.CursorBar
	case "underline":
		return terminal.CursorUnderline
	default:
		return terminal.CursorBlock
	}
}

// ApplyLuaSettings applies values declared via weft.setting(...) / weft.set(...)
// in init.lua onto s with safe bounds validation.
func (s *Settings) ApplyLuaSettings(m map[string]any) {
	if len(m) == 0 {
		return
	}
	getStr := func(keys ...string) (string, bool) {
		for _, k := range keys {
			if raw, ok := m[k]; ok {
				if v, ok := raw.(string); ok {
					return v, true
				}
			}
		}
		return "", false
	}
	getBool := func(keys ...string) (bool, bool) {
		for _, k := range keys {
			if raw, ok := m[k]; ok {
				if v, ok := raw.(bool); ok {
					return v, true
				}
			}
		}
		return false, false
	}
	getNum := func(keys ...string) (float64, bool) {
		for _, k := range keys {
			if raw, ok := m[k]; ok {
				switch v := raw.(type) {
				case float64:
					return v, true
				case int:
					return float64(v), true
				case int64:
					return float64(v), true
				}
			}
		}
		return 0, false
	}

	if v, ok := getStr("color_scheme", "appearance"); ok {
		if v == "dark" || v == "light" || v == "system" {
			s.ColorScheme = v
		}
	}
	if v, ok := getStr("theme"); ok && v != "" {
		s.DarkTheme = v
		s.LightTheme = v
	}
	if v, ok := getStr("dark_theme"); ok && v != "" {
		s.DarkTheme = v
	}
	if v, ok := getStr("light_theme"); ok && v != "" {
		s.LightTheme = v
	}
	if v, ok := getBool("tint_with_theme"); ok {
		s.TintWithTheme = v
	}
	if v, ok := getStr("language", "lang"); ok && v != "" {
		s.Language = i18n.Lang(v)
	}
	if v, ok := getStr("font_family", "font"); ok {
		s.FontFamily = v
	}
	if v, ok := getNum("font_size"); ok && v >= 9 && v <= 32 {
		s.FontSize = v
	}
	if v, ok := getStr("cursor_style", "cursor"); ok {
		if v == "block" || v == "bar" || v == "underline" {
			s.CursorStyle = v
		}
	}
	if v, ok := getBool("cursor_blink"); ok {
		s.CursorBlink = v
	}
	if v, ok := getNum("minimum_contrast"); ok && v >= 0 && v <= 21 {
		s.MinimumContrast = v
	}
	if v, ok := getBool("option_as_meta"); ok {
		s.OptionAsMeta = v
	}
	if v, ok := getBool("allow_clipboard_read"); ok {
		s.AllowClipboardRead = v
	}
	if v, ok := getBool("allow_clipboard_write"); ok {
		s.AllowClipboardWrite = v
	}
	if v, ok := getBool("no_link_highlight"); ok {
		s.NoLinkHighlight = v
	}
	if v, ok := getNum("scrollback_mb", "scrollback"); ok && v >= 1 && v <= 256 {
		s.ScrollbackMB = int(v)
	}
	if v, ok := getNum("pane_padding_x"); ok && v >= 0 && v <= 32 {
		s.PanePaddingX = v
	}
	if v, ok := getNum("pane_padding_y"); ok && v >= 0 && v <= 32 {
		s.PanePaddingY = v
	}
	if v, ok := getBool("transparent"); ok {
		s.Transparent = v
	}
	if v, ok := getBool("active_pane_border"); ok {
		s.ActivePaneBorder = v
	}
	if v, ok := getBool("inactive_pane_dimming"); ok {
		s.InactivePaneDimming = v
	}
	if v, ok := getStr("pane_headers"); ok && (v == "auto" || v == "always" || v == "never") {
		s.PaneHeaders = v
	}
	if v, ok := getBool("autobalance_splits"); ok {
		s.AutobalanceSplits = v
	}
	if v, ok := getBool("show_status_bar"); ok {
		s.ShowStatusBar = v
	}
	if v, ok := getBool("show_tab_activity"); ok {
		s.ShowTabActivity = v
	}
	if v, ok := getBool("show_system_notifications"); ok {
		s.ShowSystemNotifications = v
	}
	if v, ok := getBool("quick_terminal_enabled"); ok {
		s.QuickTerminalEnabled = v
	}
	if v, ok := getStr("quick_terminal_hotkey"); ok && v != "" {
		s.QuickTerminalHotKey = v
	}
	if v, ok := getBool("show_tray_icon"); ok {
		s.ShowTrayIcon = v
	}
	if v, ok := getBool("allow_remote_control"); ok {
		s.AllowRemoteControl = v
	}
}

// PopularThemes lists curated Ghostty themes shown first in the Themes picker & Palette.
var PopularThemes = []string{
	"GitHub Dark Default",
	"TokyoNight",
	"TokyoNight Storm",
	"Catppuccin Mocha",
	"Catppuccin Macchiato",
	"Catppuccin Frappe",
	"Catppuccin Latte",
	"Dracula",
	"Nord",
	"Rose Pine",
	"Rose Pine Dawn",
	"Gruvbox Dark",
	"Gruvbox Light",
	"One Half Dark",
	"Solarized Dark Higher Contrast",
	"GitHub Light Default",
}
