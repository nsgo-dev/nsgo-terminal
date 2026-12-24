package snippets

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// View renders the Liquid Glass Command Snippets & Workflows library modal.
type View struct {
	Store *state.Store
}

// Render implements core.Node.
func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	query := core.NewSignal(cx, "")
	adding := core.NewSignal(cx, false)
	newTitle := core.NewSignal(cx, "")
	newCmd := core.NewSignal(cx, "")
	newTag := core.NewSignal(cx, "")
	newAutoRun := core.NewSignal(cx, true)

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		if adding.Get() {
			adding.Set(false)
			return
		}
		store.SnippetsOpen.Set(false)
	})

	scrimMotion := core.NewMotion(cx, &motion.ScrimEnter)
	scrimMotion.Exit(motion.ScrimExit)
	cardMotion := core.NewMotion(cx, &motion.ModalEnter)
	cardMotion.Exit(motion.ModalExit)

	saveNew := func() {
		if strings.TrimSpace(newCmd.Get()) == "" {
			return
		}
		store.AddSnippet(newTitle.Get(), newCmd.Get(), newTag.Get(), newAutoRun.Get())
		newTitle.Set("")
		newCmd.Set("")
		newTag.Set("")
		newAutoRun.Set(true)
		adding.Set(false)
	}

	if !cx.Env().Desktop() {
		return v.renderMobile(cx, query, adding, newTitle, newCmd, newTag, newAutoRun, saveNew)
	}

	return core.View{
		TestID: "snippets-overlay",
		Style: core.Style{
			Position:       core.Absolute,
			Left:           core.Pt(0),
			Top:            core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			ZIndex:         100,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(24),
		},
		Children: []core.Node{
			core.View{
				OnPress: func(core.PressEvent) { store.SnippetsOpen.Set(false) },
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
				TestID: "snippets-modal",
				StyleFunc: func() core.Style {
					p := store.Palette()
					s := core.Style{
						Width:           core.Pct(100),
						MaxWidth:        core.Pt(580),
						MaxHeight:       core.Pt(520),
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
								Height:         core.Pt(48),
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
									theme.Icon(lucide.Bookmark, 15, func() core.Color { return store.Palette().Accent }),
									theme.Textf(func() string { return store.Strings().Snippets }, 14, ui.Semibold, func() core.Color { return store.Palette().Text }),
									core.Show{
										When: func() bool {
											store.Rev.Get()
											w := store.ActiveWindow()
											return w != nil && w.Broadcast
										},
										Then: func(cx *core.Scope) core.Node {
											p := store.Palette()
											return core.View{
												Style: core.Style{
													Padding:      core.Symmetric(2, 7),
													CornerRadius: 9,
													Background:   theme.WithAlpha(p.StatusBlocked, 0.18),
													BorderWidth:  1,
													BorderColor:  theme.WithAlpha(p.StatusBlocked, 0.36),
												},
												Children: []core.Node{
													core.Text{
														Content: store.Strings().BroadcastActive,
														Style:   core.Style{FontSize: 9.5, FontWeight: ui.Bold, Color: p.StatusBlocked},
													},
												},
											}
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.View{
										TestID: "snippets-add-toggle",
										OnPress: func(core.PressEvent) {
											adding.Update(func(v bool) bool { return !v })
										},
										StyleFunc: func() core.Style {
											p := store.Palette()
											return core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          5,
												Height:       core.Pt(28),
												Padding:      core.Symmetric(0, 10),
												CornerRadius: 7,
												BorderCurve:  core.BorderCurveContinuous,
												Background:   p.Accent,
												Cursor:       core.CursorPointer,
												Transition:   motion.FastTransition,
												Active:       motion.PressScale(),
											}
										},
										Children: []core.Node{
											theme.Icon(lucide.Plus, 13, func() core.Color { return store.Palette().OnAccent }),
											theme.Textf(func() string { return store.Strings().NewSnippet }, 11.5, ui.Semibold, func() core.Color { return store.Palette().OnAccent }),
										},
									},
									core.View{
										TestID: "snippets-close",
										OnPress: func(core.PressEvent) {
											store.SnippetsOpen.Set(false)
										},
										StyleFunc: func() core.Style {
											p := store.Palette()
											return core.Style{
												Width:          core.Pt(28),
												Height:         core.Pt(28),
												CornerRadius:   7,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Transition:     motion.FastTransition,
												Hover:          &core.Style{Background: p.HoverBG},
												Active:         motion.PressScale(),
											}
										},
										Children: []core.Node{
											theme.Icon(lucide.X, 14, func() core.Color { return store.Palette().TextMuted }),
										},
									},
								},
							},
						},
					},

					// Optional inline "New Snippet" composer
					core.Show{
						When: adding.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.Dynamic(func(cx *core.Scope) core.Node {
								p := store.Palette()
								tr := store.Strings()
								ar := newAutoRun.Get()
								return core.View{
									TestID: "snippets-new-form",
									Style: core.Style{
										Padding:      core.All(14),
										Gap:          8,
										Background:   p.SurfaceBG,
										Borders:      core.Edges{Bottom: 1},
										BorderColors: core.EdgeColors{Bottom: p.Hairline},
										FlexShrink:   core.NoShrink,
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, Gap: 8},
											Children: []core.Node{
												snippetField(p, "snippet-new-title", tr.SnippetTitle, newTitle.Get, newTitle.Set, saveNew, 2),
												snippetField(p, "snippet-new-tag", tr.SnippetTag, newTag.Get, newTag.Set, saveNew, 1),
											},
										},
										snippetField(p, "snippet-new-cmd", tr.SnippetCommand, newCmd.Get, newCmd.Set, saveNew, 1),
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
											Children: []core.Node{
												core.View{
													OnPress: func(core.PressEvent) { newAutoRun.Set(!ar) },
													Style: core.Style{
														Direction:    core.Row,
														AlignItems:   core.AlignCenter,
														Gap:          6,
														Padding:      core.Symmetric(4, 9),
														CornerRadius: 7,
														Background:   p.InputBG,
														BorderWidth:  1,
														BorderColor:  p.Hairline,
														Cursor:       core.CursorPointer,
													},
													Children: []core.Node{
														theme.Icon(func() func() *core.SVG {
															if ar {
																return lucide.Play
															}
															return lucide.CornerDownLeft
														}(), 12, theme.Fixed(p.Accent)),
														core.Text{
															Content: func() string {
																if ar {
																	return tr.SnippetAutoRun
																}
																return tr.SnippetInsertOnly
															}(),
															Style: core.Style{FontSize: 11.5, FontWeight: ui.Medium, Color: p.Text},
														},
													},
												},
												core.View{
													TestID: "snippet-save-btn",
													OnPress: func(core.PressEvent) { saveNew() },
													Style: core.Style{
														Height:         core.Pt(28),
														Padding:        core.Symmetric(0, 14),
														CornerRadius:   7,
														BorderCurve:    core.BorderCurveContinuous,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
														Background:     p.Accent,
														Cursor:         core.CursorPointer,
													},
													Children: []core.Node{
														core.Text{Content: tr.SaveSnippet, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.OnAccent}},
													},
												},
											},
										},
									},
								}
							})
						},
					},

					// Search bar
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          8,
								Height:       core.Pt(40),
								Padding:      core.Symmetric(0, 14),
								Borders:      core.Edges{Bottom: 1},
								BorderColors: core.EdgeColors{Bottom: p.Hairline},
								FlexShrink:   core.NoShrink,
							}
						},
						Children: []core.Node{
							theme.Icon(lucide.Search, 14, func() core.Color { return store.Palette().TextFaint }),
							core.Input{
								TestID:      "snippets-search",
								AutoFocus:   true,
								Placeholder: store.Strings().SearchSnippets,
								Value:       query.Get,
								OnChange:    query.Set,
								Style:       core.Style{FlexGrow: 1, Height: core.Pt(30), FontSize: 12.5},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{Color: p.Text, PlaceholderColor: p.TextFaint}
								},
							},
						},
					},

					// Clean flat Raycast-style snippet rows (zero card-in-card nesting)
					core.Scroll{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Padding: core.Edges{Top: 6, Bottom: 14, Left: 8, Right: 8}},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								q := strings.ToLower(strings.TrimSpace(query.Get()))
								all := store.Snippets.Get()
								p := store.Palette()
								tr := store.Strings()

								var rows []core.Node
								for i, sn := range all {
									sn := sn
									if q != "" &&
										!strings.Contains(strings.ToLower(sn.Title), q) &&
										!strings.Contains(strings.ToLower(sn.Command), q) &&
										!strings.Contains(strings.ToLower(sn.Tag), q) {
										continue
									}
									rows = append(rows, core.View{
										TestID: fmt.Sprintf("snippet-row-%d", i),
										OnPress: func(core.PressEvent) {
											store.SnippetsOpen.Set(false)
											store.RunSnippet(sn, false)
										},
										Style: core.Style{
											Padding:      core.Symmetric(9, 10),
											CornerRadius: 9,
											BorderCurve:  core.BorderCurveContinuous,
											Gap:          4,
											Cursor:       core.CursorPointer,
											Transition:   motion.HoverTransition,
											Hover:        &core.Style{Background: p.HoverBG},
											Active:       motion.PressScale(),
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															core.Text{
																Content:  sn.Title,
																MaxLines: 1,
																Style:    core.Style{FontSize: 12.5, FontWeight: ui.Medium, Color: p.Text},
															},
															core.Show{
																When: func() bool { return sn.Tag != "" },
																Then: func(*core.Scope) core.Node {
																	return core.Text{
																		Content: "#" + sn.Tag,
																		Style:   core.Style{FontSize: 10.5, Color: p.TextFaint},
																	}
																},
															},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
														Children: []core.Node{
															miniActionBtn(p, tr.InsertCmd, func() {
																store.SnippetsOpen.Set(false)
																store.RunSnippet(sn, true)
															}, false),
															miniActionBtn(p, tr.RunNow, func() {
																store.SnippetsOpen.Set(false)
																store.RunSnippet(sn, false)
															}, true),
															core.View{
																TestID: fmt.Sprintf("snippet-delete-%d", i),
																OnPress: func(core.PressEvent) {
																	store.DeleteSnippet(sn.ID)
																},
																Style: core.Style{
																	Width:          core.Pt(24),
																	Height:         core.Pt(24),
																	CornerRadius:   6,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																	Hover:          &core.Style{Background: theme.WithAlpha(p.StatusError, 0.14)},
																},
																Children: []core.Node{
																	theme.Icon(lucide.Trash, 12, theme.Fixed(p.TextFaint)),
																},
															},
														},
													},
												},
											},
											core.Text{
												Content:  sn.Command,
												MaxLines: 1,
												Style:    core.Style{FontSize: 11.5, FontFamily: ui.Mono, Color: p.TextMuted},
											},
										},
									})
								}
								if len(rows) == 0 {
									return core.View{
										Style: core.Style{Padding: core.All(28), AlignItems: core.AlignCenter},
										Children: []core.Node{
											core.Text{Content: tr.NoSnippets, Style: core.Style{FontSize: 12.5, Color: p.TextFaint}},
										},
									}
								}
								return core.View{Children: rows}
							}),
						},
					},
				},
			},
		},
	}
}

func snippetField(p theme.ChromePalette, testID, placeholder string, val func() string, onChange func(string), onSubmit func(), grow float32) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:     grow,
			Height:       core.Pt(32),
			Padding:      core.Symmetric(0, 10),
			CornerRadius: 7,
			BorderCurve:  core.BorderCurveContinuous,
			Background:   p.InputBG,
			BorderWidth:  1,
			BorderColor:  p.Hairline,
			JustifyContent: core.JustifyCenter,
			FocusWithin:  &core.Style{BorderColor: theme.WithAlpha(p.Accent, 0.7)},
		},
		Children: []core.Node{
			core.Input{
				TestID:      testID,
				Placeholder: placeholder,
				Value:       val,
				OnChange:    onChange,
				OnSubmit:    func(string) { onSubmit() },
				Style:       core.Style{FontSize: 12, Color: p.Text, PlaceholderColor: p.TextFaint},
			},
		},
	}
}

func miniActionBtn(p theme.ChromePalette, label string, onPress func(), primary bool) core.Node {
	bg := p.ElevatedBG
	fg := p.Text
	border := p.Border
	if primary {
		bg = p.AccentSoft
		fg = p.Accent
		border = theme.WithAlpha(p.Accent, 0.35)
	}
	return core.View{
		OnPress: func(core.PressEvent) {
			if onPress != nil {
				onPress()
			}
		},
		Style: core.Style{
			Height:         core.Pt(24),
			Padding:        core.Symmetric(0, 9),
			CornerRadius:   6,
			BorderCurve:    core.BorderCurveContinuous,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     bg,
			BorderWidth:    1,
			BorderColor:    border,
			Cursor:         core.CursorPointer,
			Transition:     motion.FastTransition,
			Active:         motion.PressScale(),
		},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{FontSize: 11, FontWeight: ui.Semibold, Color: fg}},
		},
	}
}

// renderMobile renders a full-screen native iOS/Android Snippets manager with safe-area
// navigation bar, inset-grouped touch rows, and one-tap Run/Insert actions.
func (v View) renderMobile(
	cx *core.Scope,
	query *core.Signal[string],
	adding *core.Signal[bool],
	newTitle, newCmd, newTag *core.Signal[string],
	newAutoRun *core.Signal[bool],
	saveNew func(),
) core.Node {
	store := v.Store
	return core.View{
		TestID: "snippets-overlay",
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
				TestID: "snippets-modal",
				Style:  core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Width: core.Pct(100)},
				Children: []core.Node{
					// Native mobile navigation bar
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							sa := cx.Env().SafeArea()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(50 + sa.Top),
								Padding:        core.Edges{Top: sa.Top, Left: 8, Right: 10},
								Background:     p.ToolbarBG,
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: p.Hairline},
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								TestID: "snippets-close",
								Label:  store.Strings().Close,
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticLight)
									store.SnippetsOpen.Set(false)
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
									theme.Icon(lucide.ChevronLeft, 22, func() core.Color { return store.Palette().Accent }),
								},
							},
							theme.Textf(func() string { return store.Strings().Snippets }, 17, ui.Semibold, func() core.Color { return store.Palette().Text }),
							core.View{
								TestID: "snippets-add-toggle",
								Label:  store.Strings().NewSnippet,
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticLight)
									adding.Update(func(v bool) bool { return !v })
								},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Width:          core.Pt(38),
										Height:         core.Pt(38),
										CornerRadius:   19,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Background:     p.Accent,
										Cursor:         core.CursorPointer,
										Transition:     motion.FastTransition,
										Active:         motion.PressScale(),
									}
								},
								Children: []core.Node{
									theme.Icon(lucide.Plus, 19, func() core.Color { return store.Palette().OnAccent }),
								},
							},
						},
					},
					// Mobile search input
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Padding:      core.Symmetric(10, 16),
								Background:   p.WindowBG,
								FlexShrink:   core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          8,
										Height:       core.Pt(42),
										Padding:      core.Symmetric(0, 12),
										CornerRadius: 12,
										Background:   p.SurfaceBG,
										BorderWidth:  1,
										BorderColor:  p.Hairline,
									}
								},
								Children: []core.Node{
									theme.Icon(lucide.Search, 16, func() core.Color { return store.Palette().TextFaint }),
									core.Input{
										TestID:      "snippets-search",
										Placeholder: store.Strings().SearchSnippets,
										Value:       query.Get,
										OnChange:    query.Set,
										Style:       core.Style{FlexGrow: 1, Height: core.Pt(36), FontSize: 15},
										StyleFunc: func() core.Style {
											p := store.Palette()
											return core.Style{Color: p.Text, PlaceholderColor: p.TextFaint}
										},
									},
								},
							},
						},
					},
					// Optional mobile "New Snippet" composer
					core.Show{
						When: adding.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.Dynamic(func(cx *core.Scope) core.Node {
								p := store.Palette()
								tr := store.Strings()
								return core.View{
									TestID: "snippets-new-form",
									Style: core.Style{
										Margin:       core.Edges{Left: 16, Right: 16, Bottom: 10},
										Padding:      core.All(14),
										Gap:          10,
										CornerRadius: 14,
										Background:   p.SurfaceBG,
										BorderWidth:  1,
										BorderColor:  p.Hairline,
										FlexShrink:   core.NoShrink,
									},
									Children: []core.Node{
										snippetField(p, "snippet-new-title", tr.SnippetTitle, newTitle.Get, newTitle.Set, saveNew, 1),
										snippetField(p, "snippet-new-cmd", tr.SnippetCommand, newCmd.Get, newCmd.Set, saveNew, 1),
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
											Children: []core.Node{
												snippetField(p, "snippet-new-tag", tr.SnippetTag, newTag.Get, newTag.Set, saveNew, 1),
												core.View{
													TestID: "snippet-new-autorun",
													OnPress: func(core.PressEvent) {
														cx.PlayHaptic(core.HapticSelection)
														newAutoRun.Update(func(v bool) bool { return !v })
													},
													Style: core.Style{
														Height:         core.Pt(34),
														Padding:        core.Symmetric(0, 12),
														CornerRadius:   9,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
														Background: func() core.Color {
															if newAutoRun.Get() {
																return p.AccentSoft
															}
															return p.InputBG
														}(),
														BorderWidth: 1,
														BorderColor: p.Hairline,
														FlexShrink:  core.NoShrink,
													},
													Children: []core.Node{
														core.Text{
															Content: func() string {
																if newAutoRun.Get() {
																	return tr.SnippetAutoRun
																}
																return tr.SnippetInsertOnly
															}(),
															Style: core.Style{
																FontSize:   12,
																FontWeight: ui.Medium,
																Color: func() core.Color {
																	if newAutoRun.Get() {
																		return p.Accent
																	}
																	return p.TextMuted
																}(),
															},
														},
													},
												},
											},
										},
										core.View{
											TestID: "snippet-save-btn",
											OnPress: func(core.PressEvent) {
												cx.PlayHaptic(core.HapticMedium)
												saveNew()
											},
											Style: core.Style{
												Height:         core.Pt(44),
												CornerRadius:   12,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Background:     p.Accent,
												Cursor:         core.CursorPointer,
											},
											Children: []core.Node{
												core.Text{Content: tr.SaveSnippet, Style: core.Style{FontSize: 15, FontWeight: ui.Semibold, Color: p.OnAccent}},
											},
										},
									},
								}
							})
						},
					},
					// Inset-grouped snippet list
					core.Scroll{
						StyleFunc: func() core.Style {
							sa := cx.Env().SafeArea()
							return core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinHeight:  core.Pt(0),
								Padding:    core.Edges{Top: 4, Left: 16, Right: 16, Bottom: sa.Bottom + 24},
							}
						},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								q := strings.ToLower(strings.TrimSpace(query.Get()))
								all := store.Snippets.Get()
								p := store.Palette()
								tr := store.Strings()

								var filtered []state.Snippet
								for _, sn := range all {
									if q != "" &&
										!strings.Contains(strings.ToLower(sn.Title), q) &&
										!strings.Contains(strings.ToLower(sn.Command), q) &&
										!strings.Contains(strings.ToLower(sn.Tag), q) {
										continue
									}
									filtered = append(filtered, sn)
								}
								if len(filtered) == 0 {
									return core.View{
										Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
										Children: []core.Node{
											core.Text{Content: tr.NoSnippets, Style: core.Style{FontSize: 14, Color: p.TextFaint}},
										},
									}
								}
								rows := make([]core.Node, 0, len(filtered))
								for i, sn := range filtered {
									i, sn := i, sn
									rs := core.Style{
										Padding:    core.Symmetric(12, 14),
										Gap:        6,
										Cursor:     core.CursorPointer,
										Transition: motion.FastTransition,
										Active:     &core.Style{Background: p.HoverBG},
									}
									if i < len(filtered)-1 {
										rs.Borders = core.Edges{Bottom: 1}
										rs.BorderColors = core.EdgeColors{Bottom: p.Hairline}
									}
									rows = append(rows, core.View{
										TestID: fmt.Sprintf("snippet-row-%d", i),
										OnPress: func(core.PressEvent) {
											cx.PlayHaptic(core.HapticMedium)
											store.SnippetsOpen.Set(false)
											store.RunSnippet(sn, false)
										},
										Style: rs,
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.Text{
														Content:  sn.Title,
														MaxLines: 1,
														Style:    core.Style{FontSize: 15, FontWeight: ui.Medium, Color: p.Text, FlexGrow: 1, MinWidth: core.Pt(0)},
													},
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
														Children: []core.Node{
															core.View{
																OnPress: func(core.PressEvent) {
																	cx.PlayHaptic(core.HapticLight)
																	store.SnippetsOpen.Set(false)
																	store.RunSnippet(sn, true)
																},
																Style: core.Style{
																	Height:         core.Pt(30),
																	Padding:        core.Symmetric(0, 10),
																	CornerRadius:   8,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																	Background:     p.InputBG,
																	BorderWidth:    1,
																	BorderColor:    p.Hairline,
																},
																Children: []core.Node{
																	core.Text{Content: tr.InsertCmd, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, Color: p.Text}},
																},
															},
															core.View{
																OnPress: func(core.PressEvent) {
																	cx.PlayHaptic(core.HapticMedium)
																	store.SnippetsOpen.Set(false)
																	store.RunSnippet(sn, false)
																},
																Style: core.Style{
																	Height:         core.Pt(30),
																	Padding:        core.Symmetric(0, 12),
																	CornerRadius:   8,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																	Background:     p.AccentSoft,
																},
																Children: []core.Node{
																	core.Text{Content: tr.RunNow, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.Accent}},
																},
															},
															core.View{
																TestID: fmt.Sprintf("snippet-delete-%d", i),
																Label:  tr.Delete,
																OnPress: func(core.PressEvent) {
																	cx.PlayHaptic(core.HapticLight)
																	store.DeleteSnippet(sn.ID)
																},
																Style: core.Style{
																	Width:          core.Pt(30),
																	Height:         core.Pt(30),
																	CornerRadius:   8,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																	Background:     p.InputBG,
																	BorderWidth:    1,
																	BorderColor:    p.Hairline,
																},
																Children: []core.Node{
																	theme.Icon(lucide.Trash, 13.5, theme.Fixed(p.TextFaint)),
																},
															},
														},
													},
												},
											},
											core.Text{
												Content:  sn.Command,
												MaxLines: 2,
												Style:    core.Style{FontSize: 12.5, FontFamily: ui.Mono, Color: p.TextMuted},
											},
										},
									})
								}
								return core.View{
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
							}),
						},
					},
				},
			},
		},
	}
}
