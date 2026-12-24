package app

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-terminal/internal/menu"
	"github.com/nsgo-dev/nsgo-terminal/internal/pane"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// installQuickTerminalAndTray wires Ghostty-style Global Quick Terminal (top-docked
// drop-down panel toggled by global hotkey) and an optional Menu Bar Tray icon.
func installQuickTerminalAndTray(cx *core.Scope, store *state.Store) {
	var quickPanel *desktop.Window
	var tray *desktop.Tray

	toggleQuickPanel := func() {
		if quickPanel == nil {
			quickPanel = desktop.OpenPanel(cx, desktop.PanelOptions{
				Width:      920,
				Height:     440,
				HideOnBlur: true,
				Material:   core.WindowMaterialSidebar,
				Dock: desktop.PanelDock{
					Edge:   core.PlaceTop,
					Margin: 8,
				},
			}, func(pcx *core.Scope) core.Node {
				return core.Dynamic(func(pcx *core.Scope) core.Node {
					store.Rev.Get()
					p := store.Palette()
					blk := store.ActiveBlock()
					var body core.Node
					if blk != nil {
						body = pane.View{
							Store:      store,
							BlockID:    blk.BlockID,
							ShowHeader: false,
							IsFocused:  true,
							TestID:     "quick-terminal-pane",
						}
					} else {
						body = core.View{
							Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							Children: []core.Node{
								core.Text{Content: store.AppName() + " Quick Terminal", Style: core.Style{FontSize: 13, Color: p.TextMuted}},
							},
						}
					}
					return core.View{
						TestID: "quick-terminal-panel",
						Style: core.Style{
							FlexGrow:     1,
							Background:   p.TermBG,
							CornerRadius: 12,
							BorderWidth:  1,
							BorderColor:  p.Border,
							Overflow:     core.Hidden,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Height:         core.Pt(30),
									Padding:        core.Symmetric(0, 12),
									Background:     p.SidebarBG,
									Borders:        core.Edges{Bottom: 1},
									BorderColors:   core.EdgeColors{Bottom: p.Hairline},
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											theme.Icon(lucide.Terminal, 13, theme.Fixed(p.Accent)),
											core.Text{Content: "Quick Terminal", Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: p.Text}},
										},
									},
									core.View{
										TestID: "quick-terminal-close",
										OnPress: func(core.PressEvent) {
											if quickPanel != nil {
												quickPanel.Hide()
											}
										},
										Style: core.Style{Padding: core.All(4), Cursor: core.CursorPointer},
										Children: []core.Node{
											theme.Icon(lucide.X, 13, theme.Fixed(p.TextMuted)),
										},
									},
								},
							},
							body,
						},
					}
				})
			})
		}
		if quickPanel != nil {
			quickPanel.Toggle()
		}
	}

	store.OnQuickTerminal = toggleQuickPanel

	// Sync global hotkey registration with Settings.QuickTerminalEnabled / HotKey.
	// NSGo ties RegisterHotKey to the current reactive effect owner and unregisters it
	// automatically when the effect re-runs or disposes.
	cx.Effect(func() {
		st := store.Settings.Get()
		if !st.QuickTerminalEnabled {
			return
		}
		spec := st.QuickTerminalHotKey
		if spec == "" {
			spec = "alt+grave"
		}
		desktop.RegisterHotKey(cx, spec, func() {
			toggleQuickPanel()
		})
	})

	// Sync optional Menu Bar Tray icon with Settings.ShowTrayIcon and live blocked count.
	cx.Effect(func() {
		st := store.Settings.Get()
		store.StatusRev.Get()
		if !st.ShowTrayIcon {
			if tray != nil {
				tray.Remove()
				tray = nil
			}
			return
		}
		blocked := 0
		working := 0
		for _, blk := range store.Blocks {
			switch blk.Status.State {
			case protocol.ProgramStateBlocked:
				blocked++
			case protocol.ProgramStateWorking:
				working++
			}
		}
		title := store.AppName()
		if blocked > 0 {
			title += fmt.Sprintf(" (%d!)", blocked)
		} else if working > 0 {
			title += fmt.Sprintf(" (%d)", working)
		}
		if tray == nil {
			tray = desktop.NewTray(cx, desktop.TrayOptions{
				Title:   title,
				Tooltip: store.AppName() + " Terminal Multiplexer",
				Menu: func() []desktop.MenuItem {
					return menu.Tidy([]desktop.MenuItem{
						{Label: "Toggle Quick Terminal", OnSelect: toggleQuickPanel},
						menu.Item(store, "Jump to Next Unread Agent", "", "client.unread.next", nil),
						{Separator: true},
						menu.Item(store, "New Window", "", "client.window.new", nil),
						menu.Item(store, "Settings…", "", "client.settings", nil),
					})
				},
			})
		} else {
			tray.SetTitle(title)
		}
	})
}
