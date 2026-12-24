package settings

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/i18n"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// renderMobile renders a true full-screen native iOS/Android Settings experience:
// edge-to-edge navigation bar, inset grouped cards, 48pt+ touch targets, push-in
// Theme Gallery subpage, and strictly mobile-relevant preferences (zero desktop-only
// split-pane, titlebar, or keyboard-chord clutter).
func (v View) renderMobile(cx *core.Scope, themeQuery *core.Signal[string]) core.Node {
	store := v.Store
	subpage := core.NewSignal(cx, "") // "" (main) | "themes"

	return core.View{
		TestID: "settings-overlay",
		StyleFunc: func() core.Style {
			p := store.Palette()
			return core.Style{
				Position:   core.Absolute,
				Left:       core.Pt(0),
				Top:        core.Pt(0),
				Right:      core.Pt(0),
				Bottom:     core.Pt(0),
				ZIndex:     100,
				Background: p.WindowBG,
			}
		},
		Children: []core.Node{
			core.View{
				TestID: "settings-modal",
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinHeight:  core.Pt(0),
					Width:      core.Pct(100),
				},
				Children: []core.Node{
					// Native mobile navigation bar (safe-area aware, 48pt touch controls)
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							sa := cx.Env().SafeArea()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(50 + sa.Top),
								Padding:        core.Edges{Top: sa.Top, Left: 8, Right: 8},
								Background:     p.ToolbarBG,
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: p.Hairline},
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							// Back / Close navigation button
							core.View{
								TestID: "settings-close",
								Label:  store.Strings().Close,
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticLight)
									if subpage.Get() != "" {
										subpage.Set("")
										return
									}
									store.SettingsOpen.Set(false)
								},
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									Gap:            2,
									Height:         core.Pt(44),
									MinWidth:       core.Pt(44),
									Padding:        core.Symmetric(0, 8),
									CornerRadius:   10,
									Cursor:         core.CursorPointer,
									Transition:     motion.FastTransition,
									Active:         motion.PressScale(),
								},
								Children: []core.Node{
									theme.Icon(lucide.ChevronLeft, 22, func() core.Color { return store.Palette().Accent }),
									theme.Textf(func() string {
										if subpage.Get() != "" {
											return store.Strings().Settings
										}
										return ""
									}, 15, ui.Regular, func() core.Color { return store.Palette().Accent }),
								},
							},
							// Centered page title
							theme.Textf(func() string {
								if subpage.Get() == "themes" {
									return store.Strings().CatThemes
								}
								return store.Strings().Settings
							}, 17, ui.Semibold, func() core.Color { return store.Palette().Text }),
							// Right Done action (44pt touch target)
							core.View{
								TestID: "settings-done",
								Label:  store.Strings().Close,
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticLight)
									store.SettingsOpen.Set(false)
								},
								Style: core.Style{
									Height:         core.Pt(44),
									MinWidth:       core.Pt(44),
									Padding:        core.Symmetric(0, 10),
									AlignItems:     core.AlignEnd,
									JustifyContent: core.JustifyCenter,
									Cursor:         core.CursorPointer,
									Transition:     motion.FastTransition,
									Active:         motion.PressScale(),
								},
								Children: []core.Node{
									theme.Textf(func() string { return store.Strings().Close }, 15, ui.Semibold, func() core.Color { return store.Palette().Accent }),
								},
							},
						},
					},
					// Full-bleed scrollable native grouped content
					core.Scroll{
						StyleFunc: func() core.Style {
							sa := cx.Env().SafeArea()
							return core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinHeight:  core.Pt(0),
								Padding:    core.Edges{Top: 18, Left: 16, Right: 16, Bottom: sa.Bottom + 28},
							}
						},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								if subpage.Get() == "themes" {
									return v.renderThemes(cx, themeQuery)
								}
								return v.renderMobileMain(cx, subpage)
							}),
						},
					},
				},
			},
		},
	}
}

func (v View) renderMobileMain(cx *core.Scope, subpage *core.Signal[string]) core.Node {
	store := v.Store
	tr := store.Strings()

	return core.View{
		Style: core.Style{Gap: 22},
		Children: []core.Node{
			// Appearance section (native inset grouped card)
			mobileGroup(store, tr.CatInterface, []core.Node{
				mobileStackedRow(store, tr.ColorScheme, mobileSegment(store,
					func() string { return store.Settings.Get().ColorScheme },
					func(val string) {
						cx.PlayHaptic(core.HapticSelection)
						store.UpdateSettings(func(st *state.Settings) { st.ColorScheme = val })
					},
					[]segOpt{{"system", tr.SchemeSystem}, {"dark", tr.SchemeDark}, {"light", tr.SchemeLight}},
				), true),
				mobileStackedRow(store, tr.Language, mobileSegment(store,
					func() string { return string(store.Settings.Get().Language) },
					func(val string) {
						cx.PlayHaptic(core.HapticSelection)
						store.UpdateSettings(func(st *state.Settings) { st.Language = i18n.Lang(val) })
					},
					[]segOpt{{string(i18n.LangAuto), "Auto"}, {string(i18n.LangEN), "EN"}, {string(i18n.LangZH), "中文"}},
				), true),
				// Theme gallery push row with live swatch preview
				core.View{
					TestID: "mobile-settings-themes-row",
					OnPress: func(core.PressEvent) {
						cx.PlayHaptic(core.HapticLight)
						subpage.Set("themes")
					},
					StyleFunc: func() core.Style {
						p := store.Palette()
						return core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							MinHeight:      core.Pt(52),
							Padding:        core.Symmetric(12, 14),
							Borders:        core.Edges{Bottom: 1},
							BorderColors:   core.EdgeColors{Bottom: p.Hairline},
							Cursor:         core.CursorPointer,
							Transition:     motion.FastTransition,
							Active:         &core.Style{Background: p.HoverBG},
						}
					},
					Children: []core.Node{
						theme.Text(tr.CatThemes, 15, ui.Regular, func() core.Color { return store.Palette().Text }),
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										p := store.Palette()
										return core.Style{
											Width:        core.Pt(14),
											Height:       core.Pt(14),
											CornerRadius: 7,
											Background:   p.TermBG,
											BorderWidth:  1.5,
											BorderColor:  p.Accent,
										}
									},
								},
								theme.Textf(store.ActiveThemeName, 14, ui.Regular, func() core.Color { return store.Palette().TextMuted }),
								theme.Icon(lucide.ChevronRight, 16, func() core.Color { return store.Palette().TextFaint }),
							},
						},
					},
				},
				mobileToggleRow(store, cx, tr.TintWithTheme, "setting-tint",
					func() bool { return store.Settings.Get().TintWithTheme },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.TintWithTheme = on }) },
					false),
			}),

			// Terminal section (touch-sized steppers & pickers, zero desktop clutter)
			mobileGroup(store, tr.CatTerminal, []core.Node{
				mobileStepperRow(store, cx, tr.FontSize,
					func() string { return fmt.Sprintf("%.0f pt", store.Settings.Get().FontSize) },
					func() { store.Dispatch("client.font.decrease", nil) },
					func() { store.Dispatch("client.font.increase", nil) },
					true),
				mobileStackedRow(store, tr.FontFamily, mobileSegment(store,
					func() string { return store.Settings.Get().FontFamily },
					func(val string) {
						cx.PlayHaptic(core.HapticSelection)
						store.UpdateSettings(func(st *state.Settings) { st.FontFamily = val })
					},
					[]segOpt{{"", "System"}, {"Menlo", "Menlo"}, {"JetBrains Mono", "JetBrains"}},
				), true),
				mobileStackedRow(store, tr.CursorStyle, mobileSegment(store,
					func() string { return store.Settings.Get().CursorStyle },
					func(val string) {
						cx.PlayHaptic(core.HapticSelection)
						store.UpdateSettings(func(st *state.Settings) { st.CursorStyle = val })
					},
					[]segOpt{{"block", tr.CursorBlock}, {"bar", tr.CursorBar}, {"underline", tr.CursorUnderline}},
				), true),
				mobileToggleRow(store, cx, tr.CursorBlink, "setting-cursor-blink",
					func() bool { return store.Settings.Get().CursorBlink },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.CursorBlink = on }) },
					true),
				mobileToggleRow(store, cx, tr.OptionAsMeta, "setting-option-meta",
					func() bool { return store.Settings.Get().OptionAsMeta },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.OptionAsMeta = on }) },
					true),
				mobileToggleRow(store, cx, tr.ClipboardRead, "setting-clip-read",
					func() bool { return store.Settings.Get().AllowClipboardRead },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.AllowClipboardRead = on }) },
					true),
				mobileToggleRow(store, cx, tr.ClipboardWrite, "setting-clip-write",
					func() bool { return store.Settings.Get().AllowClipboardWrite },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.AllowClipboardWrite = on }) },
					true),
				mobileToggleRow(store, cx, tr.NoLinkHighlight, "setting-no-links",
					func() bool { return store.Settings.Get().NoLinkHighlight },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.NoLinkHighlight = on }) },
					true),
				mobileStepperRow(store, cx, tr.ScrollbackMB,
					func() string { return fmt.Sprintf("%d MB", store.Settings.Get().ScrollbackMB) },
					func() { store.UpdateSettings(func(st *state.Settings) { st.ScrollbackMB = max(1, st.ScrollbackMB-5) }) },
					func() { store.UpdateSettings(func(st *state.Settings) { st.ScrollbackMB = min(256, st.ScrollbackMB+5) }) },
					false),
			}),

			// Notifications section
			mobileGroup(store, tr.CatNotifications, []core.Node{
				mobileToggleRow(store, cx, tr.ShowTabActivity, "setting-tab-activity",
					func() bool { return store.Settings.Get().ShowTabActivity },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.ShowTabActivity = on }) },
					true),
				mobileToggleRow(store, cx, tr.SystemNotifications, "setting-sys-notif",
					func() bool { return store.Settings.Get().ShowSystemNotifications },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.ShowSystemNotifications = on }) },
					true),
				mobileToggleRow(store, cx, tr.StatusBlocked, "setting-st-blocked",
					func() bool { return store.Settings.Get().StatusBlocked },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.StatusBlocked = on }) },
					true),
				mobileToggleRow(store, cx, tr.StatusError, "setting-st-error",
					func() bool { return store.Settings.Get().StatusError },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.StatusError = on }) },
					true),
				mobileToggleRow(store, cx, tr.StatusDone, "setting-st-done",
					func() bool { return store.Settings.Get().StatusDone },
					func(on bool) { store.UpdateSettings(func(st *state.Settings) { st.StatusDone = on }) },
					false),
			}),
		},
	}
}

func mobileGroup(store *state.Store, header string, rows []core.Node) core.Node {
	return core.View{
		Style: core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 6}},
				Children: []core.Node{
					theme.Text(strings.ToUpper(header), 12, ui.Semibold, func() core.Color { return store.Palette().TextFaint }),
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						CornerRadius: 14,
						BorderCurve:  core.BorderCurveContinuous,
						Overflow:     core.Hidden,
						Background:   p.SurfaceBG,
						BorderWidth:  1,
						BorderColor:  p.Hairline,
					}
				},
				Children: rows,
			},
		},
	}
}

func mobileStackedRow(store *state.Store, label string, control core.Node, divider bool) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := store.Palette()
			s := core.Style{
				Padding: core.Symmetric(12, 14),
				Gap:     10,
			}
			if divider {
				s.Borders = core.Edges{Bottom: 1}
				s.BorderColors = core.EdgeColors{Bottom: p.Hairline}
			}
			return s
		},
		Children: []core.Node{
			theme.Text(label, 15, ui.Regular, func() core.Color { return store.Palette().Text }),
			control,
		},
	}
}

func mobileSegment(store *state.Store, get func() string, set func(string), opts []segOpt) core.Node {
	children := make([]core.Node, 0, len(opts))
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
					FlexGrow:       1,
					FlexBasis:      core.Pt(0),
					Height:         core.Pt(36),
					CornerRadius:   9,
					BorderCurve:    core.BorderCurveContinuous,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     bg,
					Cursor:         core.CursorPointer,
					Transition:     motion.FastTransition,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: o.label,
					Style:   core.Style{FontSize: 13.5, FontWeight: ui.Medium},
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
				Gap:          3,
				Padding:      core.All(3),
				CornerRadius: 11,
				BorderCurve:  core.BorderCurveContinuous,
				Background:   p.InputBG,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			}
		},
		Children: children,
	}
}

func mobileToggleRow(store *state.Store, cx *core.Scope, label, testID string, checked func() bool, onChange func(bool), divider bool) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := store.Palette()
			s := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(52),
				Padding:        core.Symmetric(10, 14),
				Gap:            12,
			}
			if divider {
				s.Borders = core.Edges{Bottom: 1}
				s.BorderColors = core.EdgeColors{Bottom: p.Hairline}
			}
			return s
		},
		Children: []core.Node{
			theme.Text(label, 15, ui.Regular, func() core.Color { return store.Palette().Text }),
			ui.Switch{
				TestID:  testID,
				Label:   label,
				Checked: checked,
				OnChange: func(on bool) {
					cx.PlayHaptic(core.HapticSelection)
					onChange(on)
				},
			},
		},
	}
}

func mobileStepperRow(store *state.Store, cx *core.Scope, label string, value func() string, onDec, onInc func(), divider bool) core.Node {
	btn := func(sym string, fn func()) core.Node {
		return core.View{
			OnPress: func(core.PressEvent) {
				cx.PlayHaptic(core.HapticLight)
				fn()
			},
			StyleFunc: func() core.Style {
				p := store.Palette()
				return core.Style{
					Width:          core.Pt(36),
					Height:         core.Pt(36),
					CornerRadius:   10,
					BorderCurve:    core.BorderCurveContinuous,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     p.InputBG,
					BorderWidth:    1,
					BorderColor:    p.Hairline,
					Cursor:         core.CursorPointer,
					Transition:     motion.FastTransition,
					Active:         motion.PressScale(),
				}
			},
			Children: []core.Node{
				theme.Text(sym, 18, ui.Semibold, func() core.Color { return store.Palette().Text }),
			},
		}
	}
	return core.View{
		StyleFunc: func() core.Style {
			p := store.Palette()
			s := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(52),
				Padding:        core.Symmetric(8, 14),
				Gap:            12,
			}
			if divider {
				s.Borders = core.Edges{Bottom: 1}
				s.BorderColors = core.EdgeColors{Bottom: p.Hairline}
			}
			return s
		},
		Children: []core.Node{
			theme.Text(label, 15, ui.Regular, func() core.Color { return store.Palette().Text }),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					btn("−", onDec),
					core.Text{
						ContentFunc: value,
						Style:       core.Style{FontSize: 14, FontWeight: ui.Medium, FontVariant: core.FontTabularNums, MinWidth: core.Pt(54), TextAlign: core.TextAlignCenter},
						StyleFunc:   func() core.Style { return core.Style{Color: store.Palette().Text} },
					},
					btn("+", onInc),
				},
			},
		},
	}
}

// Reference theme package so mobile.go stays self-contained if extended.
var _ = theme.WithAlpha
