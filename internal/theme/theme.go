package theme

import (
	"sync"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

type themeCacheKey struct {
	name string
	dark bool
}

var (
	resolvedThemeMu    sync.RWMutex
	resolvedThemeCache = make(map[themeCacheKey]*terminal.Theme)
	ghosttyThemesOnce  sync.Once
	ghosttyThemesList  []string
)

// GhosttyThemes returns the cached list of built-in Ghostty theme names.
func GhosttyThemes() []string {
	ghosttyThemesOnce.Do(func() {
		ghosttyThemesList = terminal.GhosttyThemes()
	})
	return ghosttyThemesList
}

// ChromePalette defines theme-tinted Weft UI surfaces and semantic colors.
type ChromePalette struct {
	Dark bool

	TermTheme   *terminal.Theme
	TermBG      core.Color
	TermFG      core.Color
	WindowBG    core.Color
	CanvasBG    core.Color
	SidebarBG   core.Color
	ToolbarBG   core.Color
	SurfaceBG   core.Color
	ElevatedBG  core.Color
	GlassBG     core.Color
	InputBG     core.Color
	HoverBG     core.Color
	ActiveBG    core.Color
	Border      core.Color
	Hairline    core.Color
	Specular    core.Color
	Text        core.Color
	TextMuted   core.Color
	TextFaint   core.Color
	Accent      core.Color
	AccentSoft  core.Color
	OnAccent    core.Color
	PaneBorder  core.Color
	ModalScrim  core.Color

	StatusWorking core.Color
	StatusBlocked core.Color
	StatusError   core.Color
	StatusDone    core.Color
	StatusIdle    core.Color
}

// ResolveTerminalTheme loads a Ghostty theme by name, falling back to dark/light default.
// Results are cached in-memory so repeated palette and theme-gallery reads avoid re-parsing theme files.
func ResolveTerminalTheme(name string, dark bool) *terminal.Theme {
	key := themeCacheKey{name: name, dark: dark}
	resolvedThemeMu.RLock()
	cached := resolvedThemeCache[key]
	resolvedThemeMu.RUnlock()
	if cached != nil {
		return cached
	}
	var resolved *terminal.Theme
	if name != "" {
		if th, err := terminal.GhosttyTheme(name); err == nil && th != nil {
			resolved = th
		}
	}
	if resolved == nil {
		if dark {
			if th, err := terminal.GhosttyTheme("GitHub Dark Default"); err == nil && th != nil {
				resolved = th
			} else {
				resolved = terminal.DarkTheme()
			}
		} else {
			if th, err := terminal.GhosttyTheme("GitHub Light Default"); err == nil && th != nil {
				resolved = th
			} else {
				resolved = terminal.LightTheme()
			}
		}
	}
	resolvedThemeMu.Lock()
	if existing := resolvedThemeCache[key]; existing != nil {
		resolvedThemeMu.Unlock()
		return existing
	}
	resolvedThemeCache[key] = resolved
	resolvedThemeMu.Unlock()
	return resolved
}

// Compute derives harmonious Weft chrome surfaces from the active Ghostty theme and NSGo palette.
func Compute(cx *core.Scope, dark bool, themeName string, tintWithTheme bool) ChromePalette {
	return ComputeFrom(cx, dark, ResolveTerminalTheme(themeName, dark), tintWithTheme)
}

// ComputeFrom is Compute for a theme that has no Ghostty name.
func ComputeFrom(cx *core.Scope, dark bool, th *terminal.Theme, tintWithTheme bool) ChromePalette {
	bg := th.Background
	fg := th.Foreground
	if bg == 0 {
		if dark {
			bg = core.RGB(0x0d1117)
		} else {
			bg = core.RGB(0xffffff)
		}
	}
	if fg == 0 {
		if dark {
			fg = core.RGB(0xe6edf3)
		} else {
			fg = core.RGB(0x1f2328)
		}
	}

	// Choose a crisp high-contrast accent.
	accent := core.RGB(0x3b82f6)
	if !dark {
		accent = core.RGB(0x0969da)
	}
	if cx != nil && !tintWithTheme {
		accent = cx.ResolveColor(cx.Palette().Accent)
	} else if th.Palette[4] != 0 {
		// Prefer saturated primary blue (palette[4]) over washed-out pastel bright blue.
		accent = th.Palette[4]
		if dark && luminance(accent) < 0.16 && th.Palette[12] != 0 {
			accent = th.Palette[12]
		}
	}

	onAccent := core.RGB(0xffffff)
	if luminance(accent) > 0.52 {
		onAccent = core.RGB(0x0b0f19)
	}

	statusWorking := core.RGB(0x38bdf8) // sky
	statusBlocked := core.RGB(0xf59e0b) // amber
	statusError := core.RGB(0xf43f5e)   // rose
	statusDone := core.RGB(0x22c55e)    // emerald
	statusIdle := core.RGB(0x71717a)    // zinc
	if !dark {
		statusWorking = core.RGB(0x0284c7)
		statusBlocked = core.RGB(0xd97706)
		statusError = core.RGB(0xe11d48)
		statusDone = core.RGB(0x059669)
		statusIdle = core.RGB(0x94a3b8)
	}

	if !tintWithTheme && cx != nil {
		p, resolve := ui.ColorsOf(cx).Now(), cx.ResolveColor
		glass := withAlpha(resolve(p.Raised), 0.88)
		spec := core.RGBA(0xffffff, 0.09)
		if !dark {
			spec = core.RGBA(0xffffff, 0.75)
		}
		return ChromePalette{
			Dark:          dark,
			TermTheme:     th,
			TermBG:        bg,
			TermFG:        fg,
			WindowBG:      resolve(p.Background),
			CanvasBG:      resolve(p.Background),
			SidebarBG:     resolve(p.Surface),
			ToolbarBG:     resolve(p.Surface),
			SurfaceBG:     resolve(p.Surface),
			ElevatedBG:    resolve(p.Raised),
			GlassBG:       glass,
			InputBG:       resolve(p.Field),
			HoverBG:       resolve(p.Hover),
			ActiveBG:      withAlpha(accent, 0.16),
			Border:        resolve(p.Border),
			Hairline:      resolve(p.Line),
			Specular:      spec,
			Text:          resolve(p.Text),
			TextMuted:     resolve(p.Muted),
			TextFaint:     resolve(p.Faint),
			Accent:        accent,
			AccentSoft:    withAlpha(accent, 0.16),
			OnAccent:      resolve(p.OnAccent),
			PaneBorder:    withAlpha(accent, 0.65),
			ModalScrim:    core.RGBA(0x04060a, 0.54),
			StatusWorking: statusWorking,
			StatusBlocked: statusBlocked,
			StatusError:   statusError,
			StatusDone:    statusDone,
			StatusIdle:    statusIdle,
		}
	}

	if dark {
		black := core.RGB(0x000000)
		white := core.RGB(0xffffff)
		// Rex/Linear-grade charcoal contrast ladder:
		// Sidebar sits cleanly ~6% lighter than the full-bleed terminal canvas,
		// with elevated pill capsules and whisper-thin 6% hairlines.
		canvasBG := ui.Mix(bg, black, 0.18)
		sidebarBG := ui.Mix(bg, white, 0.058)
		toolbarBG := sidebarBG
		surfaceBG := ui.Mix(bg, white, 0.048)
		elevatedBG := ui.Mix(bg, white, 0.095)
		glassBG := withAlpha(ui.Mix(bg, white, 0.055), 0.95)
		inputBG := core.RGBA(0xffffff, 0.055)
		hoverBG := core.RGBA(0xffffff, 0.06)
		activeBG := core.RGBA(0xffffff, 0.105)
		border := core.RGBA(0xffffff, 0.105)
		hairline := core.RGBA(0xffffff, 0.065)
		specular := core.RGBA(0xffffff, 0.13)
		return ChromePalette{
			Dark:          true,
			TermTheme:     th,
			TermBG:        bg,
			TermFG:        fg,
			WindowBG:      canvasBG,
			CanvasBG:      canvasBG,
			SidebarBG:     sidebarBG,
			ToolbarBG:     toolbarBG,
			SurfaceBG:     surfaceBG,
			ElevatedBG:    elevatedBG,
			GlassBG:       glassBG,
			InputBG:       inputBG,
			HoverBG:       hoverBG,
			ActiveBG:      activeBG,
			Border:        border,
			Hairline:      hairline,
			Specular:      specular,
			Text:          ui.Mix(fg, white, 0.14),
			TextMuted:     ui.Mix(fg, bg, 0.40),
			TextFaint:     ui.Mix(fg, bg, 0.58),
			Accent:        accent,
			AccentSoft:    withAlpha(accent, 0.14),
			OnAccent:      onAccent,
			PaneBorder:    withAlpha(accent, 0.52),
			ModalScrim:    core.RGBA(0x020408, 0.62),
			StatusWorking: statusWorking,
			StatusBlocked: statusBlocked,
			StatusError:   statusError,
			StatusDone:    statusDone,
			StatusIdle:    statusIdle,
		}
	}

	black := core.RGB(0x000000)
	white := core.RGB(0xffffff)
	canvasBG := ui.Mix(bg, black, 0.035)
	sidebarBG := ui.Mix(bg, black, 0.025)
	toolbarBG := bg
	surfaceBG := ui.Mix(bg, black, 0.028)
	elevatedBG := white
	glassBG := withAlpha(white, 0.94)
	inputBG := core.RGBA(0x000000, 0.045)
	hoverBG := core.RGBA(0x000000, 0.045)
	activeBG := core.RGBA(0x000000, 0.065)
	border := core.RGBA(0x000000, 0.095)
	hairline := core.RGBA(0x000000, 0.055)
	specular := core.RGBA(0xffffff, 0.85)
	return ChromePalette{
		Dark:          false,
		TermTheme:     th,
		TermBG:        bg,
		TermFG:        fg,
		WindowBG:      canvasBG,
		CanvasBG:      canvasBG,
		SidebarBG:     sidebarBG,
		ToolbarBG:     toolbarBG,
		SurfaceBG:     surfaceBG,
		ElevatedBG:    elevatedBG,
		GlassBG:       glassBG,
		InputBG:       inputBG,
		HoverBG:       hoverBG,
		ActiveBG:      activeBG,
		Border:        border,
		Hairline:      hairline,
		Specular:      specular,
		Text:          fg,
		TextMuted:     ui.Mix(fg, bg, 0.44),
		TextFaint:     ui.Mix(fg, bg, 0.62),
		Accent:        accent,
		AccentSoft:    withAlpha(accent, 0.11),
		OnAccent:      onAccent,
		PaneBorder:    withAlpha(accent, 0.48),
		ModalScrim:    core.RGBA(0x0f172a, 0.30),
		StatusWorking: statusWorking,
		StatusBlocked: statusBlocked,
		StatusError:   statusError,
		StatusDone:    statusDone,
		StatusIdle:    statusIdle,
	}
}

// StatusColor maps an OSC 7501 ProgramStatus state string to a semantic color.
func (p ChromePalette) StatusColor(state string) core.Color {
	switch state {
	case protocol.ProgramStateWorking:
		return p.StatusWorking
	case protocol.ProgramStateBlocked:
		return p.StatusBlocked
	case protocol.ProgramStateError:
		return p.StatusError
	case protocol.ProgramStateDone:
		return p.StatusDone
	default:
		return p.StatusIdle
	}
}

// WithAlpha returns c with the specified alpha in [0, 1].
func WithAlpha(c core.Color, a float32) core.Color {
	return withAlpha(c, a)
}

// TagColor resolves a semantic tab/session color tag name to an Apple-inspired accent color.
func TagColor(name string) (core.Color, bool) {
	switch name {
	case "blue":
		return core.RGB(0x3b82f6), true
	case "green":
		return core.RGB(0x22c55e), true
	case "amber":
		return core.RGB(0xf59e0b), true
	case "rose":
		return core.RGB(0xf43f5e), true
	case "purple":
		return core.RGB(0xa855f7), true
	case "cyan":
		return core.RGB(0x06b6d4), true
	default:
		return 0, false
	}
}

func withAlpha(c core.Color, a float32) core.Color {
	return c.WithAlpha(a)
}

func luminance(c core.Color) float64 {
	r, g, b, _ := c.Components()
	lin := func(x float64) float64 {
		if x <= 0.03928 {
			return x / 12.92
		}
		t := (x + 0.055) / 1.055
		return t * t * (0.85 + 0.15*t)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}
