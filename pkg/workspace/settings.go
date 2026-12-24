package workspace

import (
	"reflect"

	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo/base/terminal"
)

// Appearance chooses between the light and the dark theme.
type Appearance int

const (
	// FollowApp is as light or dark as the app.
	FollowApp Appearance = iota
	Dark
	Light
)

// Cursor is the shape of the cursor.
type Cursor int

const (
	CursorBar Cursor = iota
	CursorBlock
	CursorUnderline
)

// PaneHeaders says when a pane shows its title and buttons above the terminal.
type PaneHeaders int

const (
	// HeadersAuto shows them when there are several panes.
	HeadersAuto PaneHeaders = iota
	HeadersAlways
	HeadersNever
)

// Settings are the appearance and the language of a workspace. The zero value looks like Weft and follows the app's appearance and language.
type Settings struct {
	Appearance Appearance
	// DarkTheme and LightTheme are names of Ghostty themes. DarkColors and LightColors win over them, in an app made with pkg/app until the user chooses another theme.
	DarkTheme, LightTheme   string
	DarkColors, LightColors *terminal.Theme
	// AppColors draws tabs, headers and menus in the colors of the app's NSGo theme. Otherwise their colors come from the terminal theme.
	AppColors bool

	// FontFamily is a monospaced font: the platform's when empty.
	FontFamily string
	// FontSize is 13 points when zero. What the user changed with the keyboard lasts until the app changes the settings.
	FontSize float64
	Cursor   Cursor
	// SteadyCursor stops the cursor from blinking.
	SteadyCursor bool
	Headers      PaneHeaders
	// NoDimming draws inactive panes like the active one.
	NoDimming bool
	// ScrollbackMB is how much output a new pane keeps: 10 when zero.
	ScrollbackMB int
	// AllowClipboardRead lets programs read the clipboard (OSC 52).
	AllowClipboardRead bool

	// Language is "en" or "zh", and the app's language when empty.
	Language string
	// Strings replaces UI text, for a language Weft does not have.
	Strings Strings
}

// apply writes the settings over those of the Store.
func (s Settings) apply(st *state.Settings) {
	st.ColorScheme = [...]string{"system", "dark", "light"}[s.Appearance]
	defaults := state.DefaultSettings()
	st.DarkTheme, st.LightTheme = defaults.DarkTheme, defaults.LightTheme
	if s.DarkTheme != "" {
		st.DarkTheme = s.DarkTheme
	}
	if s.LightTheme != "" {
		st.LightTheme = s.LightTheme
	}
	st.CustomDark, st.CustomLight = s.DarkColors, s.LightColors
	st.CustomDarkFor, st.CustomLightFor = "", ""
	if s.DarkColors != nil {
		st.CustomDarkFor = st.DarkTheme
	}
	if s.LightColors != nil {
		st.CustomLightFor = st.LightTheme
	}
	st.TintWithTheme = !s.AppColors
	st.FontFamily = s.FontFamily
	st.FontSize = defaults.FontSize
	if s.FontSize > 0 {
		st.FontSize = s.FontSize
	}
	st.CursorStyle = [...]string{"bar", "block", "underline"}[s.Cursor]
	st.CursorBlink = !s.SteadyCursor
	st.PaneHeaders = [...]string{"auto", "always", "never"}[s.Headers]
	st.InactivePaneDimming = !s.NoDimming
	st.ScrollbackMB = defaults.ScrollbackMB
	if s.ScrollbackMB > 0 {
		st.ScrollbackMB = s.ScrollbackMB
	}
	st.AllowClipboardRead = s.AllowClipboardRead
	st.Language = i18n.LangAuto
	if s.Language != "" {
		st.Language = i18n.Lang(s.Language)
	}
}

type localized = i18n.Strings

// Strings is the text a workspace shows. An empty field keeps Weft's own in the chosen language.
type Strings struct {
	// CatTerminal names a pane whose program set no title.
	CatTerminal string

	NewTab, Rename, DuplicateTab, TabColor, ColorNone, Mute, MarkUnread, Close, Minimize string

	SplitRight, SplitDown, SwapNextPane, BalanceSplits, ZoomPane, Zoomed, FloatPane, NoPanes string

	MenuCopy, MenuPaste, MenuSelectAll, MenuFind, MenuClear, MenuReset, CopyScrollback, CopiedText, DropToInsertPath string

	FindPlaceholder, FindNext, FindPrev, FindNoMatches string

	CopyMode, CopyModeVisual, CopyModeLine string

	QuickSelect, QuickSelectHint, NoQuickSelect, OpenURL string

	ReadOnlyLock, ReadOnlyUnlock, PaneLockedBadge, PaneLockedNotice string

	BroadcastInput, BroadcastActive, BroadcastPlaceholder, StopBroadcast string

	Exited, Restart, ConnectionLost, Reconnecting, Reconnect string
}

// apply replaces the fields of tr that have the same name.
func (s Strings) apply(tr *i18n.Strings) {
	from, to := reflect.ValueOf(s), reflect.ValueOf(tr).Elem()
	for i := range from.NumField() {
		if text := from.Field(i).String(); text != "" {
			to.FieldByName(from.Type().Field(i).Name).SetString(text)
		}
	}
}
