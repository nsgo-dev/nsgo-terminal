package tabbar

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-terminal/internal/menu"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// View renders the unified Weft title/tab bar inside the elevated workspace card:
// smooth traffic-light clearance as sidebar slides, keyed core.Each tabs with a
// spring-gliding Follow pill, Rex-style hover split-tree preview, and grouped right actions.
type View struct {
	Store         *state.Store
	SidebarReveal func() float64
}

func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	tabRefs := make(map[string]*core.Ref)
	hoveredWinID := core.NewSignal(cx, "")

	getTabRef := func(id string) *core.Ref {
		r, ok := tabRefs[id]
		if !ok {
			r = &core.Ref{}
			tabRefs[id] = r
		}
		return r
	}

	windowIDs := func() []string {
		store.Rev.Get()
		sess := store.ActiveSession()
		if sess == nil {
			return nil
		}
		ids := make([]string, len(sess.Windows))
		for i, w := range sess.Windows {
			ids[i] = w.WindowID
		}
		return ids
	}

	findWindow := func(id string) (*state.SessionState, *state.WindowState) {
		sess := store.ActiveSession()
		if sess == nil {
			return nil, nil
		}
		for _, w := range sess.Windows {
			if w.WindowID == id {
				return sess, w
			}
		}
		return sess, nil
	}

	// Only a tab bar at the top of the window moves it.
	drag := core.WindowDragOn
	if store.Embedded() {
		drag = core.WindowDragInherit
	}

	return core.View{
		Style: core.Style{Position: core.Relative, FlexShrink: core.NoShrink, ZIndex: 20},
		Children: []core.Node{
			core.View{
				TestID:  "tabbar",
				Desktop: core.DesktopViewProps{WindowDrag: drag},
				StyleFunc: func() core.Style {
					p := store.Palette()
					h := core.Points(40)
					if store.Settings.Get().CompactToolbar {
						h = 34
					}
					rev := 0.0
					if v.SidebarReveal != nil {
						rev = v.SidebarReveal()
					} else if store.SidebarOpen.Get() {
						rev = 1.0
					}
					leftPad := core.Points(10)
					if desktop.IsAvailable(cx) && !store.Embedded() {
						if tb := desktop.TitleBar(cx); tb.Left > 0 {
							// Smoothly glide clear of macOS traffic lights as sidebar slides away.
							closedPad := tb.Left + 10
							leftPad = core.Points(float64(closedPad)*(1-rev) + 10*rev)
						}
					}
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Height:       core.Pt(h),
						Padding:      core.Edges{Left: leftPad, Right: 10},
						Gap:          8,
						Background:   p.TermBG,
						Borders:      core.Edges{Bottom: 1},
						BorderColors: core.EdgeColors{Bottom: p.Hairline},
						FlexShrink:   core.NoShrink,
					}
				},
				Children: []core.Node{
					// Quiet sidebar toggle (hover-only chrome, never a loud box)
					toolBtn(store, "client.sidebar.toggle", lucide.PanelLeft, store.Strings().ToggleSidebar, "toolbar-sidebar-toggle", nil, func() {
						store.Dispatch("client.sidebar.toggle", nil)
					}),

					// Horizontal scrollable keyed tab strip with spring-gliding Follow pill
					core.Scroll{
						Horizontal:    true,
						HideIndicator: true,
						Style:         core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pct(100)},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Height:     core.Pct(100),
									Position:   core.Relative,
									Gap:        3,
								},
								Children: []core.Node{
									// Spring-gliding active tab pill (persists across switches!)
									core.View{
										PointerEvents: core.PointerEventsNone,
										Follow: func() *core.Ref {
											store.Rev.Get()
											sess := store.ActiveSession()
											if sess == nil || sess.ActiveWindowID == "" {
												return nil
											}
											return getTabRef(sess.ActiveWindowID)
										},
										FollowTransition: motion.FollowTransition,
										StyleFunc: func() core.Style {
											p := store.Palette()
											return core.Style{
												Position:     core.Absolute,
												Top:          core.Pt(6),
												Bottom:       core.Pt(6),
												CornerRadius: 7,
												BorderCurve:  core.BorderCurveContinuous,
												Background:   p.ActiveBG,
											}
										},
									},
									core.Each(windowIDs, func(id string) string { return id }, func(cx *core.Scope, idFn func() string, idxFn func() int) core.Node {
										winID := idFn()
										ref := getTabRef(winID)
										renameBuf := core.NewSignal(cx, "")
										return core.View{
											Ref:     ref,
											Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
											TestID:  fmt.Sprintf("tab-%d", idxFn()),
											OnPress: func(core.PressEvent) {
												if sess, _ := findWindow(winID); sess != nil {
													store.SelectWindow(sess.SessionID, winID)
												}
											},
											OnContextMenu: func(ev core.ContextMenuEvent) {
												if !desktop.IsAvailable(cx) || !store.Allowed(state.ActionContextMenu) {
													return
												}
												_, w := findWindow(winID)
												tr := store.Strings()
												muted := w != nil && w.Muted
												unread := w != nil && w.Unread
												bcast := w != nil && w.Broadcast
												curColor := ""
												if w != nil {
													curColor = w.ColorTag
												}
												colorItem := func(key, label string) desktop.MenuItem {
													return desktop.MenuItem{
														Label:   label,
														Checked: curColor == key,
														OnSelect: func() {
															store.Dispatch("client.tab.color", map[string]any{"window_id": winID, "color": key})
														},
													}
												}
												broadcast := menu.Checked(menu.Item(store, tr.BroadcastInput, "", "pane.broadcast.toggle", nil), bcast)
												toggleBroadcast := broadcast.OnSelect
												broadcast.OnSelect = func() {
													if sess, _ := findWindow(winID); sess != nil {
														store.SelectWindow(sess.SessionID, winID)
													}
													toggleBroadcast()
												}
												desktop.PopupMenu(cx, menu.Tidy([]desktop.MenuItem{
													{Label: tr.Rename, OnSelect: func() {
														if w != nil {
															renameBuf.Set(store.WindowTitle(w))
														}
														store.RenamingWindowID.Set(winID)
													}},
													menu.Item(store, tr.DuplicateTab, "", "client.tab.duplicate", map[string]any{"window_id": winID}),
													{Label: tr.TabColor, Items: []desktop.MenuItem{
														colorItem("", tr.ColorNone),
														{Separator: true},
														colorItem("blue", "Blue"),
														colorItem("green", "Green"),
														colorItem("amber", "Amber"),
														colorItem("rose", "Rose"),
														colorItem("purple", "Purple"),
														colorItem("cyan", "Cyan"),
													}},
													{Separator: true},
													broadcast,
													menu.Checked(menu.Item(store, tr.Mute, "", "client.tab.mute", map[string]any{"window_id": winID}), muted),
													menu.Checked(menu.Item(store, tr.MarkUnread, "", "client.tab.unread", map[string]any{"window_id": winID}), unread),
													{Separator: true},
													menu.Item(store, tr.Close, "", "client.tab.close", map[string]any{"window_id": winID}),
												}), ev.PagePosition, nil)
											},
											OnMouseEnter: func(core.MouseEvent) {
												hoveredWinID.Set(winID)
											},
											OnMouseLeave: func(core.MouseEvent) {
												if hoveredWinID.Get() == winID {
													hoveredWinID.Set("")
												}
											},
											OnPan: func(ev core.PanEvent) {
												if ev.Phase != core.GestureEnded {
													return
												}
												sess, _ := findWindow(winID)
												if sess == nil || len(sess.Windows) < 2 {
													return
												}
												curIdx := -1
												for i, w := range sess.Windows {
													if w.WindowID == winID {
														curIdx = i
														break
													}
												}
												if curIdx < 0 {
													return
												}
												steps := int(ev.Translation.X / 90)
												if steps != 0 {
													target := curIdx + steps
													if target < 0 {
														target = 0
													}
													if target >= len(sess.Windows) {
														target = len(sess.Windows) - 1
													}
													if target != curIdx {
														store.Dispatch("tab.move", map[string]any{"window_id": winID, "index": target})
													}
												}
											},
											StyleFunc: func() core.Style {
												p := store.Palette()
												return core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          7,
													Height:       core.Pt(28),
													Padding:      core.Edges{Left: 11, Right: 7},
													CornerRadius: 8,
													BorderCurve:  core.BorderCurveContinuous,
													FlexShrink:   core.NoShrink,
													Cursor:       core.CursorPointer,
													ZIndex:       1,
													Transition:   motion.HoverTransition,
													Hover:        &core.Style{Background: p.HoverBG},
													Active:       motion.PressScale(),
												}
											},
											Children: []core.Node{
												core.Dynamic(func(cx *core.Scope) core.Node {
													store.Rev.Get()
													store.StatusRev.Get()
													_, w := findWindow(winID)
													if w == nil {
														return core.Group{}
													}
													p := store.Palette()
													ws := store.WindowStatus(w)
													hasStatus := ws.State != "" && ws.State != protocol.ProgramStateIdle
													pulsing := ws.State == protocol.ProgramStateWorking || ws.State == protocol.ProgramStateBlocked
													if !hasStatus && w.ColorTag == "" {
														return core.Group{}
													}
													dotCol := p.TextFaint
													if w.ColorTag != "" {
														if tc, ok := theme.TagColor(w.ColorTag); ok {
															dotCol = tc
														}
													}
													if hasStatus {
														dotCol = p.StatusColor(ws.State)
													}
													return motion.PulseDot{Color: dotCol, Size: 5.5, Active: pulsing}
												}),
												core.Show{
													When: func() bool { return store.RenamingWindowID.Get() == winID },
													Then: func(cx *core.Scope) core.Node {
														if renameBuf.Get() == "" {
															if _, w := findWindow(winID); w != nil {
																renameBuf.Set(store.WindowTitle(w))
															}
														}
														cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
															store.RenamingWindowID.Set("")
														})
														return core.Input{
															TestID:    "tab-rename-input",
															AutoFocus: true,
															Value:     renameBuf.Get,
															OnChange:  renameBuf.Set,
															OnSubmit: func(text string) {
																store.Dispatch("client.tab.rename", map[string]any{"window_id": winID, "label": text})
																store.RenamingWindowID.Set("")
															},
															OnBlur: func() {
																if store.RenamingWindowID.Get() == winID {
																	store.Dispatch("client.tab.rename", map[string]any{"window_id": winID, "label": renameBuf.Get()})
																	store.RenamingWindowID.Set("")
																}
															},
															StyleFunc: func() core.Style {
																p := store.Palette()
																return core.Style{
																	Width:      core.Pt(92),
																	Height:     core.Pt(20),
																	FontSize:   12,
																	Color:      p.Text,
																	Background: p.InputBG,
																}
															},
														}
													},
													Else: func(cx *core.Scope) core.Node {
														return core.Text{
															ContentFunc: func() string {
																store.Rev.Get()
																store.StatusRev.Get()
																if _, w := findWindow(winID); w != nil {
																	return store.WindowTitle(w)
																}
																return ""
															},
															MaxLines: 1,
															StyleFunc: func() core.Style {
																store.Rev.Get()
																p := store.Palette()
																sess := store.ActiveSession()
																active := sess != nil && sess.ActiveWindowID == winID
																fw := ui.Regular
																col := p.TextMuted
																if active {
																	fw = ui.Medium
																	col = p.Text
																}
																return core.Style{FontSize: 12, FontWeight: fw, Color: col}
															},
														}
													},
												},
												core.View{
													TestID: fmt.Sprintf("tab-%d-close", idxFn()),
													Label:  store.Strings().Close,
													OnPress: func(core.PressEvent) {
														if hoveredWinID.Get() == winID {
															hoveredWinID.Set("")
														}
														store.Dispatch("client.tab.close", map[string]any{"window_id": winID})
													},
													StyleFunc: func() core.Style {
														p := store.Palette()
														return core.Style{
															Width:          core.Pt(18),
															Height:         core.Pt(18),
															CornerRadius:   5,
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
															Opacity:        core.Alpha(0.5),
															Transition:     motion.FastTransition,
															Hover:          &core.Style{Background: p.HoverBG, Opacity: core.Alpha(1)},
														}
													},
													Children: []core.Node{
														theme.Icon(lucide.X, 11, func() core.Color { return store.Palette().TextMuted }),
													},
												},
											},
										}
									}),
									// New Tab "+" button inline after tabs
									menu.Only(store, "client.tab.new", core.View{
										TestID:  "toolbar-new-tab",
										Label:   store.Strings().NewTab,
										Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
										OnPress: func(core.PressEvent) {
											store.Dispatch("client.tab.new", nil)
										},
										StyleFunc: func() core.Style {
											p := store.Palette()
											return core.Style{
												Width:          core.Pt(26),
												Height:         core.Pt(26),
												CornerRadius:   7,
												BorderCurve:    core.BorderCurveContinuous,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Transition:     motion.HoverTransition,
												Hover:          &core.Style{Background: p.HoverBG},
												Active:         motion.PressScale(),
											}
										},
										Children: []core.Node{
											theme.Icon(lucide.Plus, 13.5, func() core.Color { return store.Palette().TextMuted }),
										},
									}),
								},
							},
						},
					},

					// Minimalist right cluster: 4 quiet non-redundant actions (Split, Pair, Palette, Inspector)
					core.View{
						Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
						Children: []core.Node{
							toolBtn(store, "pane.split", lucide.Columns2, store.Strings().SplitRight, "toolbar-split-right", nil, func() {
								store.Dispatch("pane.split", map[string]any{"direction": "right"})
							}),
							toolBtn(store, "client.pair_device", lucide.Smartphone, store.Strings().PairDevice, "tabbar-pair", func() bool {
								return store.PairModalOpen.Get()
							}, func() {
								store.Dispatch("client.pair_device", nil)
							}),
							toolBtn(store, "client.palette.toggle", lucide.Search, store.Strings().CommandPalette, "toolbar-palette", func() bool {
								return store.PaletteOpen.Get()
							}, func() {
								store.Dispatch("client.palette.toggle", nil)
							}),
							toolBtn(store, "client.inspector.toggle", lucide.PanelRight, store.Strings().Inspector, "toolbar-inspector", func() bool {
								return store.InspectorOpen.Get()
							}, func() {
								store.Dispatch("client.inspector.toggle", nil)
							}),
						},
					},
				},
			},

			// Rex-style animated Tab Hover Split-Tree Preview popover
			core.Presence{
				When: func() bool {
					hid := hoveredWinID.Get()
					if hid == "" {
						return false
					}
					_, w := findWindow(hid)
					return w != nil && w.Layout != nil && w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil && len(w.Layout.Tiled.Tree.BlockOrder()) > 1
				},
				Then: func(cx *core.Scope) core.Node {
					popMotion := core.NewMotion(cx, &motion.BarSlideDownEnter)
					popMotion.Exit(motion.BarSlideDownExit)
					return core.Dynamic(func(cx *core.Scope) core.Node {
						hid := hoveredWinID.Get()
						_, w := findWindow(hid)
						if w == nil || w.Layout == nil || w.Layout.Tiled == nil || w.Layout.Tiled.Tree == nil {
							return core.Group{}
						}
						p := store.Palette()
						order := w.Layout.Tiled.Tree.BlockOrder()
						return core.View{
							TestID:        "tab-hover-preview",
							PointerEvents: core.PointerEventsNone,
							Style: core.Style{
								Position:        core.Absolute,
								Top:             core.Pt(48),
								Left:            core.Pt(48),
								ZIndex:          70,
								Width:           core.Pt(236),
								Padding:         core.All(10),
								Gap:             8,
								CornerRadius:    12,
								BorderCurve:     core.BorderCurveContinuous,
								Background:      p.GlassBG,
								BackdropFilters: []core.Filter{core.Blur(28)},
								BorderWidth:     1,
								BorderColor:     p.Border,
								Shadows:         motion.ModalShadows(p.Dark),
								Animated:        popMotion.Style(),
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
									Children: []core.Node{
										core.Text{Content: store.WindowTitle(w), Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: p.Text}},
										core.Text{Content: fmt.Sprintf("%d panes", len(order)), Style: core.Style{FontSize: 10, Color: p.TextFaint, FontVariant: core.FontTabularNums}},
									},
								},
								core.View{
									Style: core.Style{
										Width:        core.Pct(100),
										Height:       core.Pt(118),
										CornerRadius: 7,
										Background:   p.CanvasBG,
										Padding:      core.All(4),
										BorderWidth:  1,
										BorderColor:  p.Hairline,
									},
									Children: []core.Node{
										renderMiniTree(store, w.Layout.Tiled.Tree.Root, w.Layout.FocusedBlockID, p),
									},
								},
							},
						}
					})
				},
			},
		},
	}
}

func renderMiniTree(store *state.Store, n *layout.Node, focusedID string, p theme.ChromePalette) core.Node {
	if n == nil {
		return core.Group{}
	}
	if n.IsLeaf() {
		blk := store.Blocks[n.BlockID]
		title := "shell"
		dotCol := p.TextFaint
		if blk != nil {
			if blk.Title != "" {
				title = blk.Title
			}
			if blk.Status.State != "" && blk.Status.State != protocol.ProgramStateIdle {
				dotCol = p.StatusColor(blk.Status.State)
			} else if n.BlockID == focusedID {
				dotCol = p.Accent
			}
		}
		border := p.Hairline
		bg := p.TermBG
		if n.BlockID == focusedID {
			border = p.PaneBorder
			bg = ui.Mix(p.TermBG, p.Accent, 0.08)
		}
		return core.View{
			Style: core.Style{
				FlexGrow:     1,
				FlexShrink:   core.Shrink(1),
				MinWidth:     core.Pt(0),
				MinHeight:    core.Pt(0),
				CornerRadius: 4,
				Background:   bg,
				BorderWidth:  1,
				BorderColor:  border,
				Padding:      core.All(4),
				Gap:          3,
				Overflow:     core.Hidden,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
					Children: []core.Node{
						core.View{Style: core.Style{Width: core.Pt(5), Height: core.Pt(5), CornerRadius: 3, Background: dotCol, FlexShrink: core.NoShrink}},
						core.Text{Content: title, MaxLines: 1, Style: core.Style{FontSize: 8.5, Color: p.TextMuted}},
					},
				},
			},
		}
	}
	dir := core.Column
	if n.Axis == layout.AxisHorizontal {
		dir = core.Row
	}
	ratio := n.Ratio
	if ratio < layout.MinRatio || ratio > layout.MaxRatio {
		ratio = layout.DefaultRatio
	}
	return core.View{
		Style: core.Style{Direction: dir, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 3},
		Children: []core.Node{
			core.View{
				Style:    core.Style{FlexGrow: float32(ratio), FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				Children: []core.Node{renderMiniTree(store, n.First, focusedID, p)},
			},
			core.View{
				Style:    core.Style{FlexGrow: float32(1 - ratio), FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				Children: []core.Node{renderMiniTree(store, n.Second, focusedID, p)},
			},
		},
	}
}

func toolBtn(store *state.Store, action string, icon func() *core.SVG, label, testID string, active func() bool, onPress func()) core.Node {
	return menu.Only(store, action, core.View{
		TestID:  testID,
		Label:   label,
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnPress: func(core.PressEvent) {
			if onPress != nil {
				onPress()
			}
		},
		StyleFunc: func() core.Style {
			p := store.Palette()
			isActive := active != nil && active()
			bg := core.RGBA(0, 0)
			if isActive {
				bg = p.ActiveBG
			}
			return core.Style{
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				CornerRadius:   6,
				BorderCurve:    core.BorderCurveContinuous,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Background:     bg,
				Cursor:         core.CursorPointer,
				Transition:     motion.HoverTransition,
				Hover:          &core.Style{Background: p.HoverBG},
				Active:         motion.PressScale(),
			}
		},
		Children: []core.Node{
			theme.Icon(icon, 13.5, func() core.Color {
				p := store.Palette()
				if active != nil && active() {
					return p.Text
				}
				return p.TextFaint
			}),
		},
	})
}
