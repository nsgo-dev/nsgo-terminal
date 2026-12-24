package statusbar

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/menu"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// View renders a whisper-thin 24px Ghostty/Zellij-inspired bottom status strip
// showing connection, active directory, live grid dimensions, safety pills, and quick tools.
type View struct {
	Store *state.Store
}

// Render implements core.Node.
func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	return core.Show{
		When: func() bool {
			return store.Settings.Get().ShowStatusBar
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				store.Rev.Get()
				store.StatusRev.Get()
				p := store.Palette()
				tr := store.Strings()
				win := store.ActiveWindow()
				blk := store.ActiveBlock()

				cols, rows := 80, 24
				pwd := "~"
				readOnly := false
				if blk != nil {
					if blk.Terminal != nil {
						c, r := blk.Terminal.Size()
						if c > 0 && r > 0 {
							cols, rows = c, r
						}
					}
					if blk.Pwd != "" {
						pwd = compactPath(blk.Pwd)
					}
					readOnly = blk.ReadOnly
				}
				broadcast := win != nil && win.Broadcast
				zoomed := win != nil && win.Layout != nil && win.Layout.ZoomedBlockID != ""
				paneCount := 0
				if win != nil && win.Layout != nil && win.Layout.Tiled != nil && win.Layout.Tiled.Tree != nil {
					paneCount = len(win.Layout.Tiled.Tree.BlockOrder())
				}
				fontSize := store.Settings.Get().FontSize

				var leftItems []core.Node
				leftItems = append(leftItems,
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
						Children: []core.Node{
							core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: p.StatusDone}},
							core.Text{Content: store.ConnectedHostName.Get(), Style: core.Style{FontSize: 10.5, FontWeight: ui.Medium, Color: p.TextMuted}},
						},
					},
					sep(p),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							theme.Icon(lucide.Folder, 10.5, theme.Fixed(p.TextFaint)),
							core.Text{Content: pwd, MaxLines: 1, Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: p.TextMuted}},
						},
					},
				)
				if blk != nil && blk.Status.State != "" && blk.Status.State != protocol.ProgramStateIdle {
					sc := p.StatusColor(blk.Status.State)
					badge := blk.Status.State
					switch blk.Status.State {
					case protocol.ProgramStateWorking:
						badge = tr.StatusWorking
					case protocol.ProgramStateBlocked:
						badge = tr.StatusBlocked
					case protocol.ProgramStateDone:
						badge = tr.StatusDone
					case protocol.ProgramStateError:
						badge = tr.StatusError
					}
					if blk.Status.Label != "" {
						badge = blk.Status.Label + " · " + badge
					}
					leftItems = append(leftItems, statusChip(sc, badge, func() {
						store.SidebarOpen.Set(true)
						store.SidebarTab.Set(state.SidebarActivity)
					}))
				}
				if broadcast {
					leftItems = append(leftItems, statusChip(p.StatusBlocked, tr.BroadcastActive, func() {
						store.Dispatch("pane.broadcast.toggle", nil)
					}))
				}
				if readOnly {
					leftItems = append(leftItems, statusChip(p.StatusBlocked, tr.PaneLockedBadge, func() {
						store.Dispatch("pane.readonly.toggle", nil)
					}))
				}
				if zoomed {
					leftItems = append(leftItems, statusChip(p.Accent, tr.Zoomed, func() {
						store.Dispatch("pane.zoom", nil)
					}))
				}

				return core.View{
					TestID: "status-bar",
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Height:         core.Pt(24),
						Padding:        core.Symmetric(0, 10),
						Background:     p.TermBG,
						Borders:        core.Edges{Top: 1},
						BorderColors:   core.EdgeColors{Top: p.Hairline},
						FlexShrink:     core.NoShrink,
					},
					Children: []core.Node{
						core.View{
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0), Overflow: core.Hidden},
							Children: leftItems,
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
							Children: func() []core.Node {
								var right []core.Node
								if paneCount > 1 {
									right = append(right, core.Text{
										Content: fmt.Sprintf("%d panes", paneCount),
										Style:   core.Style{FontSize: 10, Color: p.TextFaint, FontVariant: core.FontTabularNums},
									}, sep(p))
								}
								if fontSize != 13 {
									right = append(right, core.View{
										TestID: "statusbar-font-reset",
										OnPress: func(core.PressEvent) {
											store.Dispatch("client.font.reset", nil)
										},
										Style: core.Style{
											Padding:      core.Symmetric(1, 5),
											CornerRadius: 4,
											Background:   p.InputBG,
											Cursor:       core.CursorPointer,
											Hover:        &core.Style{Background: p.HoverBG},
										},
										Children: []core.Node{
											core.Text{
												Content: fmt.Sprintf("%.0fpt", fontSize),
												Style:   core.Style{FontSize: 10, FontFamily: ui.Mono, Color: p.Accent, FontVariant: core.FontTabularNums},
											},
										},
									}, sep(p))
								}
								themeIcon := lucide.Moon
								if p.Dark {
									themeIcon = lucide.Sun
								}
								right = append(right,
									core.Text{
										TestID:  "status-bar-size",
										Content: fmt.Sprintf("%d×%d", cols, rows),
										Style:   core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: p.TextFaint, FontVariant: core.FontTabularNums},
									},
									sep(p),
									menu.Only(store, "client.quick_select.toggle", barAction(p, lucide.Crosshair, tr.QuickSelect, "statusbar-quickselect", store.QuickSelectOpen.Get(), func() {
										store.Dispatch("client.quick_select.toggle", nil)
									})),
									menu.Only(store, "client.snippets.toggle", barAction(p, lucide.Bookmark, tr.Snippets, "statusbar-snippets", store.SnippetsOpen.Get(), func() {
										store.Dispatch("client.snippets.toggle", nil)
									})),
									menu.Only(store, "client.inspector.toggle", barAction(p, lucide.PanelRight, tr.Inspector, "statusbar-inspector", store.InspectorOpen.Get(), func() {
										store.Dispatch("client.inspector.toggle", nil)
									})),
									core.View{
										TestID: "statusbar-theme-toggle",
										Label:  tr.MenuToggleTheme,
										OnPress: func(core.PressEvent) {
											store.Dispatch("client.appearance.switch_mode", nil)
										},
										Style: core.Style{
											Width:          core.Pt(20),
											Height:         core.Pt(18),
											CornerRadius:   4,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Cursor:         core.CursorPointer,
											Hover:          &core.Style{Background: p.HoverBG},
										},
										Children: []core.Node{
											theme.Icon(themeIcon, 11, theme.Fixed(p.TextFaint)),
										},
									},
								)
								return right
							}(),
						},
					},
				}
			})
		},
	}
}

func sep(p theme.ChromePalette) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(1), Height: core.Pt(10), Background: p.Hairline}}
}

func statusChip(col core.Color, label string, onPress func()) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) {
			if onPress != nil {
				onPress()
			}
		},
		Style: core.Style{
			Padding:      core.Symmetric(1, 6),
			CornerRadius: 6,
			Background:   theme.WithAlpha(col, 0.16),
			BorderWidth:  1,
			BorderColor:  theme.WithAlpha(col, 0.34),
			Cursor:       core.CursorPointer,
			Transition:   motion.FastTransition,
			Active:       motion.PressScale(),
		},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{FontSize: 9.5, FontWeight: ui.Bold, Color: col}},
		},
	}
}

func barAction(p theme.ChromePalette, icon func() *core.SVG, label, testID string, active bool, onPress func()) core.Node {
	fg := p.TextFaint
	if active {
		fg = p.Accent
	}
	return core.View{
		TestID: testID,
		Label:  label,
		OnPress: func(core.PressEvent) {
			if onPress != nil {
				onPress()
			}
		},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          4,
			Height:       core.Pt(18),
			Padding:      core.Symmetric(0, 5),
			CornerRadius: 4,
			Cursor:       core.CursorPointer,
			Transition:   motion.FastTransition,
			Hover:        &core.Style{Background: p.HoverBG},
			Active:       motion.PressScale(),
		},
		Children: []core.Node{
			theme.Icon(icon, 11, theme.Fixed(fg)),
			core.Text{Content: label, Style: core.Style{FontSize: 10, FontWeight: ui.Medium, Color: fg}},
		},
	}
}

func compactPath(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" || dir == "~" {
		return "~"
	}
	parts := strings.Split(filepath.Clean(dir), string(filepath.Separator))
	if len(parts) <= 2 {
		return dir
	}
	return "…/" + parts[len(parts)-2] + "/" + parts[len(parts)-1]
}
