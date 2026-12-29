package settings

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
	"github.com/nsgo-dev/nsgo-terminal/internal/menu"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/agent"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// View renders the multi-category Weft Settings modal dialog.
type View struct {
	Store *state.Store
}

func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	themeQuery := core.NewSignal(cx, "")
	hostName := core.NewSignal(cx, "")
	hostAddr := core.NewSignal(cx, "")
	hostToken := core.NewSignal(cx, "")
	agentRev := core.NewSignal(cx, 0)

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		store.SettingsOpen.Set(false)
	})

	// Phone / tablet mobile viewports use a dedicated full-screen native Settings page
	// instead of a centered desktop modal dialog.
	if !cx.Env().Desktop() {
		return v.renderMobile(cx, themeQuery)
	}

	scrimMotion := core.NewMotion(cx, &motion.ScrimEnter)
	scrimMotion.Exit(motion.ScrimExit)
	cardMotion := core.NewMotion(cx, &motion.ModalEnter)
	cardMotion.Exit(motion.ModalExit)

	isCompact := func() bool {
		env := cx.Env()
		if !env.Desktop() {
			return true
		}
		w := env.Window().Width
		return w > 0 && w < 640
	}

	return core.View{
		TestID: "settings-overlay",
		StyleFunc: func() core.Style {
			pad := core.All(20)
			if isCompact() {
				sa := cx.Env().SafeArea()
				pad = core.Edges{Top: sa.Top + 10, Bottom: sa.Bottom + 10, Left: 10, Right: 10}
			}
			return core.Style{
				Position:       core.Absolute,
				Left:           core.Pt(0),
				Top:            core.Pt(0),
				Right:          core.Pt(0),
				Bottom:         core.Pt(0),
				ZIndex:         100,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Padding:        pad,
			}
		},
		Children: []core.Node{
			// Frosted animated scrim
			core.View{
				OnPress: func(core.PressEvent) { store.SettingsOpen.Set(false) },
				StyleFunc: func() core.Style {
					return core.Style{
						Position:        core.Absolute,
						Left:            core.Pt(0),
						Top:             core.Pt(0),
						Right:           core.Pt(0),
						Bottom:          core.Pt(0),
						Background:      store.Palette().ModalScrim,
						BackdropFilters: []core.Filter{core.Blur(8)},
						Animated:        scrimMotion.Style(),
					}
				},
			},
			// Frosted glass Settings modal
			core.View{
				TestID: "settings-modal",
				StyleFunc: func() core.Style {
					p := store.Palette()
					s := core.Style{
						Width:           core.Pct(100),
						MaxWidth:        core.Pt(780),
						Height:          core.Pct(100),
						MaxHeight:       core.Pt(560),
						CornerRadius:    14,
						BorderCurve:     core.BorderCurveContinuous,
						Overflow:        core.Hidden,
						Background:      p.GlassBG,
						BackdropFilters: []core.Filter{core.Blur(32)},
						BorderWidth:     1,
						BorderColor:     p.Border,
						Shadows:         motion.ModalShadows(p.Dark),
						Animated:        cardMotion.Style(),
					}
					if !p.Dark {
						s.GlassEffect = core.GlassRegular
					}
					return s
				},
				Children: []core.Node{
					// Header
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(44),
								Padding:        core.Symmetric(0, 16),
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: p.Hairline},
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									theme.Icon(lucide.Settings, 15, func() core.Color { return store.Palette().Accent }),
									theme.Textf(func() string { return store.Strings().Settings }, 14, ui.Semibold, func() core.Color { return store.Palette().Text }),
								},
							},
							core.View{
								TestID: "settings-close",
								Label:  store.Strings().Close,
								OnPress: func(core.PressEvent) { store.SettingsOpen.Set(false) },
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Width:          core.Pt(26),
										Height:         core.Pt(26),
										CornerRadius:   6,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									theme.Icon(lucide.X, 14, func() core.Color { return store.Palette().TextMuted }),
								},
							},
						},
					},
					// Body: Left nav on desktop, top horizontal category strip on compact/mobile viewports
					core.View{
						StyleFunc: func() core.Style {
							dir := core.Row
							if isCompact() {
								dir = core.Column
							}
							return core.Style{Direction: dir, FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)}
						},
						Children: []core.Node{
							v.renderNav(cx, isCompact),
							core.Scroll{
								StyleFunc: func() core.Style {
									pad := core.All(18)
									if isCompact() {
										pad = core.All(14)
									}
									return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Padding: pad}
								},
								Children: []core.Node{
									core.Dynamic(func(cx *core.Scope) core.Node {
										cat := store.SettingsCategory.Get()
										switch cat {
										case state.SettingsThemes:
											return v.renderThemes(cx, themeQuery)
										case state.SettingsTerminal:
											return v.renderTerminal(cx)
										case state.SettingsNotifications:
											return v.renderNotifications(cx)
										case state.SettingsAgents:
											return v.renderAgents(cx, agentRev)
										case state.SettingsHosts:
											return v.renderHosts(cx, hostName, hostAddr, hostToken)
										case state.SettingsDevices:
											return v.renderDevices(cx)
										case state.SettingsKeybindings:
											return v.renderKeybindings(cx)
										default:
											return v.renderInterface(cx)
										}
									}),
								},
							},
						},
					},
				},
			},
		},
	}
}

// categoryActions are the actions without which a category has nothing to set.
var categoryActions = map[state.SettingsCategory]string{
	state.SettingsAgents:  "client.settings.agents",
	state.SettingsHosts:   state.ActionHosts,
	state.SettingsDevices: "client.pair_device",
}

func (v View) renderNav(cx *core.Scope, isCompact func() bool) core.Node {
	store := v.Store
	type navSpec struct {
		cat   state.SettingsCategory
		icon  func() *core.SVG
		label func() string
	}
	items := []navSpec{
		{state.SettingsInterface, lucide.SlidersHorizontal, func() string { return store.Strings().CatInterface }},
		{state.SettingsThemes, lucide.Palette, func() string { return store.Strings().CatThemes }},
		{state.SettingsTerminal, lucide.Terminal, func() string { return store.Strings().CatTerminal }},
		{state.SettingsNotifications, lucide.Bell, func() string { return store.Strings().CatNotifications }},
		{state.SettingsAgents, lucide.Bot, func() string { return store.Strings().CatAgents }},
		{state.SettingsHosts, lucide.Server, func() string { return store.Strings().CatHosts }},
		{state.SettingsDevices, lucide.Smartphone, func() string { return store.Strings().MobileTabDevices }},
		{state.SettingsKeybindings, lucide.Keyboard, func() string { return store.Strings().CatKeybindings }},
	}

	var nodes []core.Node
	for _, it := range items {
		it := it
		if action := categoryActions[it.cat]; action != "" && !store.Allowed(action) {
			continue
		}
		nodes = append(nodes, core.View{
			TestID: "settings-cat-" + string(it.cat),
			OnPress: func(core.PressEvent) {
				store.SettingsCategory.Set(it.cat)
				if it.cat == state.SettingsDevices {
					store.RefreshPairingStatus()
				}
			},
			StyleFunc: func() core.Style {
				p := store.Palette()
				active := store.SettingsCategory.Get() == it.cat
				bg := core.RGBA(0, 0)
				if active {
					bg = p.ActiveBG
				}
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          7,
					Height:       core.Pt(32),
					Padding:      core.Symmetric(0, 10),
					CornerRadius: 6,
					FlexShrink:   core.NoShrink,
					Background:   bg,
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				theme.Icon(it.icon, 14, func() core.Color {
					p := store.Palette()
					if store.SettingsCategory.Get() == it.cat {
						return p.Accent
					}
					return p.TextMuted
				}),
				theme.Textf(it.label, 12, ui.Medium, func() core.Color {
					p := store.Palette()
					if store.SettingsCategory.Get() == it.cat {
						return p.Text
					}
					return p.TextMuted
				}),
			},
		})
	}

	return core.Show{
		When: isCompact,
		Then: func(cx *core.Scope) core.Node {
			return core.Scroll{
				Horizontal:    true,
				HideIndicator: true,
				StyleFunc: func() core.Style {
					p := store.Palette()
					navBG := core.RGBA(0x000000, 0.16)
					if !p.Dark {
						navBG = core.RGBA(0x000000, 0.025)
					}
					return core.Style{
						Height:       core.Pt(46),
						FlexShrink:   core.NoShrink,
						Background:   navBG,
						Borders:      core.Edges{Bottom: 1},
						BorderColors: core.EdgeColors{Bottom: p.Hairline},
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        4,
							Padding:    core.Symmetric(7, 10),
						},
						Children: nodes,
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					navBG := core.RGBA(0x000000, 0.16)
					if !p.Dark {
						navBG = core.RGBA(0x000000, 0.025)
					}
					return core.Style{
						Width:        core.Pt(164),
						FlexShrink:   core.NoShrink,
						Padding:      core.All(10),
						Gap:          2,
						Background:   navBG,
						Borders:      core.Edges{Right: 1},
						BorderColors: core.EdgeColors{Right: p.Hairline},
					}
				},
				Children: nodes,
			}
		},
	}
}

func (v View) renderInterface(cx *core.Scope) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			settingRow(store, tr.ColorScheme, segmentControl(store,
				func() string { return store.Settings.Get().ColorScheme },
				func(val string) { store.UpdateSettings(func(st *state.Settings) { st.ColorScheme = val }) },
				[]segOpt{{"system", tr.SchemeSystem}, {"dark", tr.SchemeDark}, {"light", tr.SchemeLight}},
			)),
			settingRow(store, tr.Language, segmentControl(store,
				func() string { return string(store.Settings.Get().Language) },
				func(val string) { store.UpdateSettings(func(st *state.Settings) { st.Language = i18n.Lang(val) }) },
				[]segOpt{{string(i18n.LangAuto), "Auto"}, {string(i18n.LangEN), "EN"}, {string(i18n.LangZH), "中文"}},
			)),
			toggleRow(store, tr.TintWithTheme, "setting-tint",
				func() bool { return store.Settings.Get().TintWithTheme },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.TintWithTheme = on }) }),
			stepperRow(store, tr.PanePaddingX,
				func() string { return fmt.Sprintf("%.0f pt", store.Settings.Get().PanePaddingX) },
				func() { store.UpdateSettings(func(st *state.Settings) { st.PanePaddingX = max(0, st.PanePaddingX-2) }) },
				func() { store.UpdateSettings(func(st *state.Settings) { st.PanePaddingX = min(32, st.PanePaddingX+2) }) }),
			stepperRow(store, tr.PanePaddingY,
				func() string { return fmt.Sprintf("%.0f pt", store.Settings.Get().PanePaddingY) },
				func() { store.UpdateSettings(func(st *state.Settings) { st.PanePaddingY = max(0, st.PanePaddingY-2) }) },
				func() { store.UpdateSettings(func(st *state.Settings) { st.PanePaddingY = min(32, st.PanePaddingY+2) }) }),
			toggleRow(store, tr.FillPaddingProgram, "setting-fill-padding",
				func() bool { return store.Settings.Get().FillPaddingWithProgramColor },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.FillPaddingWithProgramColor = on }) }),
			toggleRow(store, tr.ActivePaneBorder, "setting-active-border",
				func() bool { return store.Settings.Get().ActivePaneBorder },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.ActivePaneBorder = on }) }),
			toggleRow(store, tr.InactivePaneDimming, "setting-dim-inactive",
				func() bool { return store.Settings.Get().InactivePaneDimming },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.InactivePaneDimming = on }) }),
			settingRow(store, tr.PaneHeaders, segmentControl(store,
				func() string { return store.Settings.Get().PaneHeaders },
				func(val string) { store.UpdateSettings(func(st *state.Settings) { st.PaneHeaders = val }) },
				[]segOpt{{"auto", tr.HeaderAuto}, {"always", tr.HeaderAlways}, {"never", tr.HeaderNever}},
			)),
			toggleRow(store, tr.AutobalanceSplits, "setting-autobalance",
				func() bool { return store.Settings.Get().AutobalanceSplits },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.AutobalanceSplits = on }) }),
			toggleRow(store, tr.TransparentBG, "setting-transparent",
				func() bool { return store.Settings.Get().Transparent },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.Transparent = on }) }),
			menu.Only(store, "client.statusbar.toggle", toggleRow(store, tr.ShowStatusBar, "setting-status-bar",
				func() bool { return store.Settings.Get().ShowStatusBar },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.ShowStatusBar = on }) })),
			menu.Only(store, "client.quick_terminal.toggle", toggleRow(store, "Quick Terminal (Alt+`)", "setting-quick-terminal",
				func() bool { return store.Settings.Get().QuickTerminalEnabled },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.QuickTerminalEnabled = on }) })),
			menu.Only(store, "client.quick_terminal.toggle", toggleRow(store, "Menu Bar Tray Icon", "setting-tray-icon",
				func() bool { return store.Settings.Get().ShowTrayIcon },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.ShowTrayIcon = on }) })),
			menu.Only(store, "client.pair_device", toggleRow(store, "Allow Remote UI Control", "setting-remote-control",
				func() bool { return store.Settings.Get().AllowRemoteControl },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.AllowRemoteControl = on }) })),
			settingRow(store, "Import Ghostty Config", core.View{
				TestID: "setting-import-ghostty",
				OnPress: func(core.PressEvent) {
					_ = store.ImportGhosttyConfig("")
				},
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Padding:      core.Symmetric(5, 11),
						CornerRadius: 7,
						Background:   p.SurfaceBG,
						BorderWidth:  1,
						BorderColor:  p.Border,
						Cursor:       core.CursorPointer,
						Hover:        &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{
					theme.Text("Import ~/.config/ghostty/config", 11.5, ui.Medium, func() core.Color { return store.Palette().Text }),
				},
			}),
		},
	}
}

func (v View) renderThemes(cx *core.Scope, query *core.Signal[string]) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.View{
		Style: core.Style{Gap: 10},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Height:       core.Pt(34),
						Padding:      core.Symmetric(0, 12),
						CornerRadius: 8,
						Background:   p.SurfaceBG,
						BorderWidth:  1,
						BorderColor:  p.Border,
					}
				},
				Children: []core.Node{
					theme.Icon(lucide.Search, 14, func() core.Color { return store.Palette().TextMuted }),
					core.Input{
						TestID:      "settings-theme-search",
						Placeholder: tr.ThemeSearch,
						Value:       query.Get,
						OnChange:    query.Set,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow: 1,
								FontSize: 13,
								Color:    store.Palette().Text,
							}
						},
					},
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				q := strings.ToLower(strings.TrimSpace(query.Get()))
				activeName := store.ActiveThemeName()
				p := store.Palette()

				names := state.PopularThemes
				if q != "" {
					all := theme.GhosttyThemes()
					names = nil
					for _, n := range all {
						if strings.Contains(strings.ToLower(n), q) {
							names = append(names, n)
							if len(names) >= 36 {
								break
							}
						}
					}
				}

				// 2-column visual mini-terminal gallery cards
				var gridRows []core.Node
				for i := 0; i < len(names); i += 2 {
					var pair []core.Node
					for j := i; j < i+2 && j < len(names); j++ {
						name := names[j]
						th := theme.ResolveTerminalTheme(name, store.IsDark())
						isActive := name == activeName
						testID := "theme-option-" + strings.ToLower(strings.ReplaceAll(name, " ", "-"))

						var dots []core.Node
						for _, c := range []core.Color{th.Palette[1], th.Palette[2], th.Palette[3], th.Palette[4], th.Palette[5], th.Palette[6]} {
							dots = append(dots, core.View{
								Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: c},
							})
						}

						borderCol := p.Hairline
						borderW := core.Points(1)
						if isActive {
							borderCol = p.Accent
							borderW = 1.5
						}

						pair = append(pair, core.View{
							TestID: testID,
							OnPress: func(core.PressEvent) {
								store.Dispatch("client.theme.change", map[string]any{"theme": name})
							},
							Style: core.Style{
								FlexGrow:     1,
								FlexBasis:    core.Pt(0),
								CornerRadius: 11,
								BorderCurve:  core.BorderCurveContinuous,
								Overflow:     core.Hidden,
								Background:   p.SurfaceBG,
								BorderWidth:  borderW,
								BorderColor:  borderCol,
								Cursor:       core.CursorPointer,
								Transition:   motion.HoverTransition,
								Hover:        &core.Style{BorderColor: p.Border},
								Active:       motion.PressScale(),
							},
							Children: []core.Node{
								// Clean typographic terminal preview (zero fake traffic lights)
								core.View{
									Style: core.Style{
										Background:   th.Background,
										Padding:      core.Symmetric(12, 12),
										Gap:          4,
										Borders:      core.Edges{Bottom: 1},
										BorderColors: core.EdgeColors{Bottom: p.Hairline},
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
											Children: []core.Node{
												core.Text{Content: "weft", Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, FontWeight: ui.Bold, Color: th.Palette[2]}},
												core.Text{Content: "~/app", Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: th.Palette[4]}},
												core.Text{Content: "$ go test", Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: th.Foreground}},
											},
										},
									},
								},
								// Card footer: theme name + active check + palette dots
								core.View{
									Style: core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        core.Symmetric(8, 10),
										Gap:            6,
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, FlexGrow: 1, MinWidth: core.Pt(0)},
											Children: []core.Node{
												core.Text{
													Content:  name,
													MaxLines: 1,
													Style:    core.Style{FontSize: 11.5, FontWeight: ui.Medium, Color: p.Text},
												},
												core.Show{
													When: func() bool { return isActive },
													Then: func(*core.Scope) core.Node {
														return theme.Icon(lucide.Check, 12, theme.Fixed(p.Accent))
													},
												},
											},
										},
										core.View{
											Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, FlexShrink: core.NoShrink},
											Children: dots,
										},
									},
								},
							},
						})
					}
					if len(pair) == 1 {
						pair = append(pair, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}})
					}
					gridRows = append(gridRows, core.View{
						Style:    core.Style{Direction: core.Row, Gap: 10, Margin: core.Edges{Bottom: 10}},
						Children: pair,
					})
				}
				return core.View{Children: gridRows}
			}),
		},
	}
}

func (v View) renderTerminal(cx *core.Scope) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			settingRow(store, tr.FontFamily, segmentControl(store,
				func() string { return store.Settings.Get().FontFamily },
				func(val string) { store.UpdateSettings(func(st *state.Settings) { st.FontFamily = val }) },
				[]segOpt{{"", "System Mono"}, {"Menlo", "Menlo"}, {"JetBrains Mono", "JetBrains"}},
			)),
			stepperRow(store, tr.FontSize,
				func() string { return fmt.Sprintf("%.0f pt", store.Settings.Get().FontSize) },
				func() { store.Dispatch("client.font.decrease", nil) },
				func() { store.Dispatch("client.font.increase", nil) }),
			settingRow(store, tr.CursorStyle, segmentControl(store,
				func() string { return store.Settings.Get().CursorStyle },
				func(val string) { store.UpdateSettings(func(st *state.Settings) { st.CursorStyle = val }) },
				[]segOpt{{"block", tr.CursorBlock}, {"bar", tr.CursorBar}, {"underline", tr.CursorUnderline}},
			)),
			// Note: live cursor-blink toggle on open terminals awaits https://github.com/nsgo-dev/nsgo/issues/3482
			toggleRow(store, tr.CursorBlink, "setting-cursor-blink",
				func() bool { return store.Settings.Get().CursorBlink },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.CursorBlink = on }) }),
			stepperRow(store, tr.MinimumContrast,
				func() string {
					mc := store.Settings.Get().MinimumContrast
					if mc <= 0 {
						return "Off"
					}
					return fmt.Sprintf("%.1f", mc)
				},
				func() { store.UpdateSettings(func(st *state.Settings) { st.MinimumContrast = max(0, st.MinimumContrast-0.5) }) },
				func() { store.UpdateSettings(func(st *state.Settings) { st.MinimumContrast = min(21, st.MinimumContrast+0.5) }) }),
			toggleRow(store, tr.OptionAsMeta, "setting-option-meta",
				func() bool { return store.Settings.Get().OptionAsMeta },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.OptionAsMeta = on }) }),
			toggleRow(store, tr.ClipboardRead, "setting-clip-read",
				func() bool { return store.Settings.Get().AllowClipboardRead },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.AllowClipboardRead = on }) }),
			toggleRow(store, tr.ClipboardWrite, "setting-clip-write",
				func() bool { return store.Settings.Get().AllowClipboardWrite },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.AllowClipboardWrite = on }) }),
			toggleRow(store, tr.NoLinkHighlight, "setting-no-links",
				func() bool { return store.Settings.Get().NoLinkHighlight },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.NoLinkHighlight = on }) }),
			stepperRow(store, tr.ScrollbackMB,
				func() string { return fmt.Sprintf("%d MB", store.Settings.Get().ScrollbackMB) },
				func() { store.UpdateSettings(func(st *state.Settings) { st.ScrollbackMB = max(1, st.ScrollbackMB-5) }) },
				func() { store.UpdateSettings(func(st *state.Settings) { st.ScrollbackMB = min(256, st.ScrollbackMB+5) }) }),
		},
	}
}

func (v View) renderNotifications(cx *core.Scope) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			toggleRow(store, tr.ShowTabActivity, "setting-tab-activity",
				func() bool { return store.Settings.Get().ShowTabActivity },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.ShowTabActivity = on }) }),
			toggleRow(store, tr.SystemNotifications, "setting-sys-notif",
				func() bool { return store.Settings.Get().ShowSystemNotifications },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.ShowSystemNotifications = on }) }),
			toggleRow(store, tr.StatusWorking, "setting-st-working",
				func() bool { return store.Settings.Get().StatusWorking },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.StatusWorking = on }) }),
			toggleRow(store, tr.StatusBlocked, "setting-st-blocked",
				func() bool { return store.Settings.Get().StatusBlocked },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.StatusBlocked = on }) }),
			toggleRow(store, tr.StatusError, "setting-st-error",
				func() bool { return store.Settings.Get().StatusError },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.StatusError = on }) }),
			toggleRow(store, tr.StatusDone, "setting-st-done",
				func() bool { return store.Settings.Get().StatusDone },
				func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.StatusDone = on }) }),
		},
	}
}

func (v View) renderAgents(cx *core.Scope, rev *core.Signal[int]) core.Node {
	store := v.Store
	return core.Dynamic(func(cx *core.Scope) core.Node {
		rev.Get()
		p := store.Palette()
		tr := store.Strings()
		all := agent.All()

		var rows []core.Node
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Margin:         core.Edges{Bottom: 4},
			},
			Children: []core.Node{
				core.Text{
					Content: "weft agent hooks install all",
					Style:   core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.TextFaint},
				},
				ui.Button{
					TestID:  "agents-install-all",
					Text:    tr.InstallAllHooks,
					Variant: ui.ButtonPrimary,
					OnPress: func() {
						for _, kind := range []agent.Kind{agent.KindClaude, agent.KindCodex, agent.KindGemini} {
							_, _ = agent.InstallHooks(kind, agent.InstallOptions{})
						}
						rev.Update(func(n int) int { return n + 1 })
						store.Notify(tr.HooksInstalled)
					},
				},
			},
		})

		for _, info := range all {
			info := info
			st := agent.InspectHooks(info.Kind, agent.InstallOptions{})
			badgeText := tr.ZeroConfigDetected
			badgeCol := p.Accent
			if info.SupportsHooks {
				if st.Installed {
					badgeText = tr.HooksInstalled
					badgeCol = p.StatusDone
				} else {
					badgeText = tr.HooksNotInstalled
					badgeCol = p.TextMuted
				}
			}

			var actions []core.Node
			actions = append(actions, core.View{
				Style: core.Style{
					Padding:      core.Symmetric(2, 8),
					CornerRadius: 8,
					Background:   theme.WithAlpha(badgeCol, 0.14),
				},
				Children: []core.Node{
					core.Text{Content: badgeText, Style: core.Style{FontSize: 10.5, FontWeight: ui.Semibold, Color: badgeCol}},
				},
			})
			if info.SupportsHooks {
				if st.Installed {
					actions = append(actions, ui.Button{
						TestID:  "agent-uninstall-" + string(info.Kind),
						Text:    tr.UninstallHooks,
						Variant: ui.ButtonSecondary,
						OnPress: func() {
							if _, err := agent.UninstallHooks(info.Kind, agent.InstallOptions{}); err != nil {
								store.Notify(err.Error())
								return
							}
							rev.Update(func(n int) int { return n + 1 })
							store.Notify(info.Name + ": " + tr.UninstallHooks)
						},
					})
				} else {
					actions = append(actions, ui.Button{
						TestID:  "agent-install-" + string(info.Kind),
						Text:    tr.InstallHooks,
						Variant: ui.ButtonSecondary,
						OnPress: func() {
							if _, err := agent.InstallHooks(info.Kind, agent.InstallOptions{}); err != nil {
								store.Notify(err.Error())
								return
							}
							rev.Update(func(n int) int { return n + 1 })
							store.Notify(info.Name + ": " + tr.HooksInstalled)
						},
					})
				}
			}

			rows = append(rows, core.View{
				TestID: "agent-row-" + string(info.Kind),
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(8, 12),
					CornerRadius:   8,
					Background:     p.SurfaceBG,
					BorderWidth:    1,
					BorderColor:    p.Hairline,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{Content: info.Name, Style: core.Style{FontSize: 12.5, FontWeight: ui.Medium, Color: p.Text}},
							core.Text{Content: strings.Join(info.Commands, ", "), MaxLines: 1, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.TextFaint}},
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink},
						Children: actions,
					},
				},
			})
		}

		return core.View{
			Style:    core.Style{Gap: 8},
			Children: rows,
		}
	})
}

func (v View) renderHosts(cx *core.Scope, nameSig, addrSig, tokenSig *core.Signal[string]) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			// Add host form
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
						Children: []core.Node{
							ui.Input{
								TestID:      "host-name-input",
								Placeholder: tr.HostName,
								Value:       nameSig.Get,
								OnChange:    nameSig.Set,
								Style:       core.Style{Width: core.Pt(110)},
							},
							ui.Input{
								TestID:      "host-addr-input",
								Placeholder: tr.HostAddress,
								Value:       addrSig.Get,
								OnChange:    addrSig.Set,
								Style:       core.Style{FlexGrow: 1},
							},
							ui.Input{
								TestID:      "host-token-input",
								Placeholder: tr.TokenOptional,
								Value:       tokenSig.Get,
								OnChange:    tokenSig.Set,
								Style:       core.Style{Width: core.Pt(130)},
							},
							ui.Button{
								TestID: "host-add-btn",
								Text:   tr.AddHost,
								OnPress: func() {
									store.AddHostWithToken(nameSig.Get(), addrSig.Get(), tokenSig.Get())
									nameSig.Set("")
									addrSig.Set("")
									tokenSig.Set("")
								},
							},
						},
					},
				},
			},
			// Host list
			core.Dynamic(func(cx *core.Scope) core.Node {
				store.Rev.Get()
				p := store.Palette()
				activeID := store.ConnectedHostID.Get()
				var rows []core.Node
				for _, h := range store.Hosts {
					h := h
					connected := h.HostID == activeID
					var actions []core.Node
					if !connected {
						actions = append(actions, ui.Button{
							Text:    tr.Connect,
							Variant: ui.ButtonSecondary,
							OnPress: func() { store.ConnectHost(h.HostID) },
						})
					} else {
						actions = append(actions, theme.Text(tr.Connected, 11, ui.Semibold, theme.Fixed(p.StatusDone)))
					}
					if h.HostID != "local" {
						actions = append(actions, ui.Button{
							TestID:  "host-remove-" + h.HostID,
							Text:    tr.Remove,
							Variant: ui.ButtonDanger,
							OnPress: func() { store.RemoveHost(h.HostID) },
						})
					}
					rows = append(rows, core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Padding:        core.Symmetric(8, 12),
							Margin:         core.Edges{Bottom: 6},
							CornerRadius:   8,
							Background:     p.SurfaceBG,
							BorderWidth:    1,
							BorderColor:    p.Hairline,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 2},
								Children: []core.Node{
									core.Text{Content: h.Name, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.Text}},
									core.Text{Content: h.Address, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.TextMuted}},
								},
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: actions,
							},
						},
					})
				}
				return core.View{Children: rows}
			}),
		},
	}
}

func (v View) renderDevices(cx *core.Scope) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.Dynamic(func(cx *core.Scope) core.Node {
		status := store.PairingStatus.Get()
		p := store.Palette()

		var rows []core.Node
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.All(12),
				CornerRadius:   8,
				Background:     p.SurfaceBG,
				BorderWidth:    1,
				BorderColor:    p.Hairline,
				Gap:            10,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						theme.Icon(lucide.QrCode, 16, theme.Fixed(p.Accent)),
						core.Text{
							Content: tr.PairedDevices,
							Style:   core.Style{FontSize: 13, FontWeight: ui.Semibold, Color: p.Text},
						},
					},
				},
				ui.Button{
					TestID:  "settings-pair-qr",
					Text:    tr.PairWithQR + "…",
					Icon:    lucide.QrCode,
					Variant: ui.ButtonPrimary,
					OnPress: func() {
						store.OpenPairModal()
					},
				},
			},
		})

		if status == nil || len(status.Devices) == 0 {
			rows = append(rows, core.View{
				Style: core.Style{Padding: core.All(18), AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.Text{
						Content: tr.NoPairedDevices,
						Style:   core.Style{FontSize: 12, Color: p.TextFaint},
					},
				},
			})
		} else {
			for _, dev := range status.Devices {
				dev := dev
				devIcon := lucide.Laptop
				pl := strings.ToLower(dev.Platform)
				if strings.Contains(pl, "ios") || strings.Contains(pl, "android") || strings.Contains(pl, "mobile") {
					devIcon = lucide.Smartphone
				}
				sub := dev.PairedAt.Local().Format("Jan 2, 2006")
				if dev.Platform != "" {
					sub = dev.Platform + " · " + sub
				}
				rows = append(rows, core.View{
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Symmetric(8, 12),
						CornerRadius:   8,
						Background:     p.SurfaceBG,
						BorderWidth:    1,
						BorderColor:    p.Hairline,
						Gap:            8,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								theme.Icon(devIcon, 15, theme.Fixed(p.Accent)),
								core.View{
									Style: core.Style{Gap: 1, FlexGrow: 1, MinWidth: core.Pt(0)},
									Children: []core.Node{
										core.Text{Content: dev.Name, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.Text}},
										core.Text{Content: sub, MaxLines: 1, Style: core.Style{FontSize: 11, Color: p.TextMuted}},
									},
								},
							},
						},
						ui.Button{
							TestID:  "settings-revoke-" + dev.DeviceID,
							Text:    tr.RevokeDevice,
							Variant: ui.ButtonDanger,
							OnPress: func() {
								store.RevokePairedDevice(dev.DeviceID)
							},
						},
					},
				})
			}
		}

		return core.View{
			Style:    core.Style{Gap: 8},
			Children: rows,
		}
	})
}

func (v View) renderKeybindings(cx *core.Scope) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.Dynamic(func(cx *core.Scope) core.Node {
		st := store.Settings.Get()
		p := store.Palette()
		hash := st.ConfigHash
		if len(hash) > 12 {
			hash = hash[:12]
		}
		if hash == "" {
			hash = "builtin"
		}

		var rows []core.Node
		// Config info + Reload button
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.All(10),
				Margin:         core.Edges{Bottom: 10},
				CornerRadius:   8,
				Background:     p.SurfaceBG,
				BorderWidth:    1,
				BorderColor:    p.Hairline,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{Content: st.ConfigPath, MaxLines: 1, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.Text}},
						core.Text{
							Content: fmt.Sprintf("%s #%d · %s", tr.ConfigGeneration, st.ConfigGeneration, hash),
							Style:   core.Style{FontSize: 10, Color: p.TextMuted},
						},
					},
				},
				menu.Only(store, "client.config.reload", ui.Button{
					TestID:  "settings-reload-config",
					Text:    tr.ReloadConfig,
					Variant: ui.ButtonSecondary,
					Icon:    lucide.RefreshCw,
					OnPress: func() { store.Dispatch("client.config.reload", nil) },
				}),
			},
		})

		for _, b := range st.KeyBindings {
			mode := b.Mode
			if mode == "" {
				mode = "default"
			}
			rows = append(rows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 8),
					Borders:        core.Edges{Bottom: 1},
					BorderColors:   core.EdgeColors{Bottom: p.Hairline},
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Padding:      core.Symmetric(2, 6),
							CornerRadius: 4,
							Background:   p.InputBG,
							BorderWidth:  1,
							BorderColor:  p.Hairline,
						},
						Children: []core.Node{
							core.Text{Content: b.Display, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.Accent}},
						},
					},
					core.Text{Content: b.Action, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.Text}},
					core.Text{Content: mode, Style: core.Style{FontSize: 10, Color: p.TextFaint}},
				},
			})
		}

		return core.View{Children: rows}
	})
}

type segOpt struct{ val, label string }

func segmentControl(store *state.Store, get func() string, set func(string), opts []segOpt) core.Node {
	var children []core.Node
	for _, o := range opts {
		o := o
		children = append(children, core.View{
			OnPress: func(core.PressEvent) { set(o.val) },
			StyleFunc: func() core.Style {
				p := store.Palette()
				active := get() == o.val
				bg := core.RGBA(0, 0)
				if active {
					bg = p.Accent
				}
				return core.Style{
					Padding:      core.Symmetric(4, 10),
					CornerRadius: 5,
					Background:   bg,
					Cursor:       core.CursorPointer,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: o.label,
					Style:   core.Style{FontSize: 11, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						p := store.Palette()
						if get() == o.val {
							return core.Style{Color: p.OnAccent}
						}
						return core.Style{Color: p.TextMuted}
					},
				},
			},
		})
	}
	return core.View{
		StyleFunc: func() core.Style {
			p := store.Palette()
			return core.Style{
				Direction:    core.Row,
				Padding:      core.All(2),
				CornerRadius: 7,
				Background:   p.InputBG,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			}
		},
		Children: children,
	}
}

func settingRow(store *state.Store, label string, control core.Node) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := store.Palette()
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(32),
				Padding:        core.Edges{Bottom: 6},
				Borders:        core.Edges{Bottom: 1},
				BorderColors:   core.EdgeColors{Bottom: p.Hairline},
			}
		},
		Children: []core.Node{
			theme.Text(label, 12, ui.Medium, func() core.Color { return store.Palette().Text }),
			control,
		},
	}
}

func toggleRow(store *state.Store, label, testID string, checked func() bool, onChange func(bool)) core.Node {
	return settingRow(store, label, ui.Switch{
		TestID:   testID,
		Label:    label,
		Checked:  checked,
		OnChange: onChange,
		Size:     ui.SizeSmall,
	})
}

func stepperRow(store *state.Store, label string, value func() string, onDec, onInc func()) core.Node {
	btn := func(sym string, fn func()) core.Node {
		return core.View{
			OnPress: func(core.PressEvent) { fn() },
			StyleFunc: func() core.Style {
				p := store.Palette()
				return core.Style{
					Width:          core.Pt(24),
					Height:         core.Pt(24),
					CornerRadius:   5,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     p.InputBG,
					BorderWidth:    1,
					BorderColor:    p.Hairline,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				theme.Text(sym, 13, ui.Semibold, func() core.Color { return store.Palette().Text }),
			},
		}
	}
	return settingRow(store, label, core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			btn("-", onDec),
			core.Text{
				ContentFunc: value,
				Style:       core.Style{FontSize: 12, FontVariant: core.FontTabularNums, MinWidth: core.Pt(48), TextAlign: core.TextAlignCenter},
				StyleFunc:   func() core.Style { return core.Style{Color: store.Palette().Text} },
			},
			btn("+", onInc),
		},
	})
}
