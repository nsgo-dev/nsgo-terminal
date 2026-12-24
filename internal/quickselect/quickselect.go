package quickselect

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
)

// View renders the WezTerm/Kitty-inspired Quick-Select URL / Path / Git SHA / IP overlay.
type View struct {
	Store *state.Store
}

// Render implements core.Node.
func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	items := state.ExtractQuickSelectItems(store.ActiveScrollbackText(), 24)

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		store.QuickSelectOpen.Set(false)
	})
	for _, it := range items {
		it := it
		cx.OnKeyWith(it.Hint, core.KeyOptions{When: core.KeyAlways}, func() {
			cx.SetClipboard(it.Text)
			store.QuickSelectOpen.Set(false)
			store.Notify(store.Strings().CopiedText)
		})
	}

	if !cx.Env().Desktop() {
		return v.renderMobile(cx, items)
	}

	scrimMotion := core.NewMotion(cx, &motion.ScrimEnter)
	scrimMotion.Exit(motion.ScrimExit)
	cardMotion := core.NewMotion(cx, &motion.ModalEnter)
	cardMotion.Exit(motion.ModalExit)

	return core.View{
		TestID: "quickselect-overlay",
		Style: core.Style{
			Position:   core.Absolute,
			Left:       core.Pt(0),
			Top:        core.Pt(0),
			Right:      core.Pt(0),
			Bottom:     core.Pt(0),
			ZIndex:     100,
			AlignItems: core.AlignCenter,
			Padding:    core.Edges{Top: 72, Left: 20, Right: 20},
		},
		Children: []core.Node{
			core.View{
				OnPress: func(core.PressEvent) { store.QuickSelectOpen.Set(false) },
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
			core.View{
				TestID: "quickselect-modal",
				StyleFunc: func() core.Style {
					p := store.Palette()
					s := core.Style{
						Width:           core.Pct(100),
						MaxWidth:        core.Pt(560),
						MaxHeight:       core.Pt(420),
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
								Height:         core.Pt(46),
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
									ui.Icon(lucide.Crosshair, 15, func() core.Color { return store.Palette().Accent }),
									ui.Textf(func() string { return store.Strings().QuickSelect }, 14, ui.Semibold, func() core.Color { return store.Palette().Text }),
								},
							},
							ui.Textf(func() string { return store.Strings().QuickSelectHint }, 11, ui.Regular, func() core.Color { return store.Palette().TextMuted }),
						},
					},

					// Detected items list
					core.Scroll{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Padding: core.All(10)},
						Children: []core.Node{
							func() core.Node {
								p := store.Palette()
								tr := store.Strings()
								if len(items) == 0 {
									return core.View{
										Style: core.Style{Padding: core.All(28), AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											ui.Icon(lucide.Search, 20, ui.Fixed(p.TextFaint)),
											core.Text{Content: tr.NoQuickSelect, Style: core.Style{FontSize: 12.5, Color: p.TextMuted}},
										},
									}
								}
								var rows []core.Node
								for i, it := range items {
									it := it
									kindColor := p.Accent
									kindIcon := lucide.Link
									switch it.Kind {
									case "path":
										kindColor = p.StatusDone
										kindIcon = lucide.FileCode
									case "sha":
										kindColor = p.StatusBlocked
										kindIcon = lucide.GitCommitHorizontal
									case "ip":
										kindColor = p.StatusWorking
										kindIcon = lucide.Globe
									case "uuid":
										kindColor = p.TextMuted
										kindIcon = lucide.Hash
									}

									var right []core.Node
									right = append(right, core.View{
										Style: core.Style{
											Padding:      core.Symmetric(2, 6),
											CornerRadius: 5,
											Background:   theme.WithAlpha(kindColor, 0.14),
										},
										Children: []core.Node{
											core.Text{Content: strings.ToUpper(it.Kind), Style: core.Style{FontSize: 9.5, FontWeight: ui.Bold, Color: kindColor}},
										},
									})
									if it.Kind == "url" {
										right = append(right, core.View{
											TestID: fmt.Sprintf("quickselect-open-%d", i),
											OnPress: func(core.PressEvent) {
												cx.OpenURL(it.Text, nil)
												store.QuickSelectOpen.Set(false)
											},
											Style: core.Style{
												Height:         core.Pt(22),
												Padding:        core.Symmetric(0, 8),
												CornerRadius:   5,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Background:     p.AccentSoft,
												Cursor:         core.CursorPointer,
											},
											Children: []core.Node{
												core.Text{Content: tr.OpenURL, Style: core.Style{FontSize: 10.5, FontWeight: ui.Semibold, Color: p.Accent}},
											},
										})
									}

									rows = append(rows, core.View{
										TestID: fmt.Sprintf("quickselect-item-%d", i),
										OnPress: func(core.PressEvent) {
											cx.SetClipboard(it.Text)
											store.QuickSelectOpen.Set(false)
											store.Notify(tr.CopiedText)
										},
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Height:         core.Pt(36),
											Padding:        core.Symmetric(0, 10),
											Margin:         core.Edges{Bottom: 3},
											CornerRadius:   8,
											BorderCurve:    core.BorderCurveContinuous,
											Cursor:         core.CursorPointer,
											Transition:     motion.FastTransition,
											Hover:          &core.Style{Background: p.HoverBG},
											Active:         motion.PressScale(),
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, FlexGrow: 1, MinWidth: core.Pt(0)},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Width:          core.Pt(22),
															Height:         core.Pt(22),
															CornerRadius:   6,
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
															Background:     p.Accent,
															FlexShrink:     core.NoShrink,
														},
														Children: []core.Node{
															core.Text{
																Content: strings.ToUpper(it.Hint),
																Style:   core.Style{FontSize: 11, FontWeight: ui.Bold, FontFamily: ui.Mono, Color: p.OnAccent},
															},
														},
													},
													ui.Icon(kindIcon, 13, ui.Fixed(kindColor)),
													core.Text{
														Content:  it.Text,
														MaxLines: 1,
														Style:    core.Style{FontSize: 12, FontFamily: ui.Mono, Color: p.Text},
													},
												},
											},
											core.View{
												Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
												Children: right,
											},
										},
									})
								}
								return core.View{Children: rows}
							}(),
						},
					},
				},
			},
		},
	}
}

// renderMobile renders a full-screen native mobile sheet for tapping URLs, paths, IPs,
// and Git SHAs extracted from terminal output without awkward finger text selection.
func (v View) renderMobile(cx *core.Scope, items []state.QuickSelectItem) core.Node {
	store := v.Store
	p := store.Palette()
	tr := store.Strings()

	var body core.Node
	if len(items) == 0 {
		body = core.View{
			Style: core.Style{Padding: core.All(36), AlignItems: core.AlignCenter, Gap: 10},
			Children: []core.Node{
				ui.Icon(lucide.Link, 26, ui.Fixed(p.TextFaint)),
				core.Text{Content: tr.NoQuickSelect, Style: core.Style{FontSize: 14, Color: p.TextMuted}},
			},
		}
	} else {
		rows := make([]core.Node, 0, len(items))
		for i, it := range items {
			i, it := i, it
			kindColor := p.Accent
			kindIcon := lucide.Link
			switch it.Kind {
			case "path":
				kindColor = p.StatusDone
				kindIcon = lucide.FileCode
			case "sha":
				kindColor = p.StatusBlocked
				kindIcon = lucide.GitCommitHorizontal
			case "ip":
				kindColor = p.StatusWorking
				kindIcon = lucide.Globe
			case "uuid":
				kindColor = p.TextMuted
				kindIcon = lucide.Hash
			}
			rs := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(56),
				Padding:        core.Symmetric(10, 14),
				Gap:            10,
				Cursor:         core.CursorPointer,
				Transition:     motion.FastTransition,
				Active:         &core.Style{Background: p.HoverBG},
			}
			if i < len(items)-1 {
				rs.Borders = core.Edges{Bottom: 1}
				rs.BorderColors = core.EdgeColors{Bottom: p.Hairline}
			}
			var actionBtn core.Node
			if it.Kind == "url" {
				actionBtn = core.View{
					TestID: fmt.Sprintf("quickselect-open-%d", i),
					OnPress: func(core.PressEvent) {
						cx.PlayHaptic(core.HapticMedium)
						cx.OpenURL(it.Text, nil)
						store.QuickSelectOpen.Set(false)
					},
					Style: core.Style{
						Height:         core.Pt(32),
						Padding:        core.Symmetric(0, 12),
						CornerRadius:   9,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Background:     p.AccentSoft,
						FlexShrink:     core.NoShrink,
					},
					Children: []core.Node{
						core.Text{Content: tr.OpenURL, Style: core.Style{FontSize: 12.5, FontWeight: ui.Semibold, Color: p.Accent}},
					},
				}
			} else {
				actionBtn = ui.Icon(lucide.Copy, 16, ui.Fixed(p.TextFaint))
			}

			rows = append(rows, core.View{
				TestID: fmt.Sprintf("quickselect-item-%d", i),
				OnPress: func(core.PressEvent) {
					cx.PlayHaptic(core.HapticSuccess)
					cx.SetClipboard(it.Text)
					store.QuickSelectOpen.Set(false)
					store.Notify(tr.CopiedText)
				},
				Style: rs,
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(32),
									Height:         core.Pt(32),
									CornerRadius:   16,
									Background:     theme.WithAlpha(kindColor, 0.16),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									ui.Icon(kindIcon, 15, ui.Fixed(kindColor)),
								},
							},
							core.View{
								Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.Text{Content: it.Text, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontFamily: ui.Mono, Color: p.Text}},
									core.Text{Content: strings.ToUpper(it.Kind), Style: core.Style{FontSize: 11, Color: kindColor, FontWeight: ui.Medium}},
								},
							},
						},
					},
					actionBtn,
				},
			})
		}
		body = core.View{
			Style: core.Style{
				CornerRadius: 14,
				BorderCurve:  core.BorderCurveContinuous,
				Overflow:     core.Hidden,
				Background:   p.SurfaceBG,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			},
			Children: rows,
		}
	}

	return core.View{
		TestID: "quickselect-overlay",
		StyleFunc: func() core.Style {
			return core.Style{
				Position:   core.Absolute,
				Left:       core.Pt(0),
				Top:        core.Pt(0),
				Right:      core.Pt(0),
				Bottom:     core.Pt(0),
				ZIndex:     100,
				Background: store.Palette().WindowBG,
			}
		},
		Children: []core.Node{
			core.View{
				TestID: "quickselect-modal",
				Style:  core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Width: core.Pct(100)},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							pal := store.Palette()
							sa := cx.Env().SafeArea()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(50 + sa.Top),
								Padding:        core.Edges{Top: sa.Top, Left: 8, Right: 10},
								Background:     pal.ToolbarBG,
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: pal.Hairline},
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								TestID: "quickselect-close",
								Label:  tr.Close,
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticLight)
									store.QuickSelectOpen.Set(false)
								},
								Style: core.Style{
									Width:          core.Pt(44),
									Height:         core.Pt(44),
									CornerRadius:   10,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Cursor:         core.CursorPointer,
								},
								Children: []core.Node{
									ui.Icon(lucide.ChevronLeft, 22, func() core.Color { return store.Palette().Accent }),
								},
							},
							ui.Textf(func() string { return store.Strings().QuickSelect }, 17, ui.Semibold, func() core.Color { return store.Palette().Text }),
							core.View{Style: core.Style{Width: core.Pt(44)}},
						},
					},
					core.Scroll{
						StyleFunc: func() core.Style {
							sa := cx.Env().SafeArea()
							return core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinHeight:  core.Pt(0),
								Padding:    core.Edges{Top: 16, Left: 16, Right: 16, Bottom: sa.Bottom + 24},
							}
						},
						Children: []core.Node{body},
					},
				},
			},
		},
	}
}
