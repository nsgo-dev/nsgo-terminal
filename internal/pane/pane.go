package pane

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uiterminal "github.com/nsgo-dev/nsgo/ui/terminal"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// View renders a single terminal pane: compact header, Ghostty VT view,
// Find bar overlay, and Vim-style Copy Mode overlay.
type View struct {
	Store       *state.Store
	BlockID     string
	ShowHeader  bool
	HideHeader  bool
	IsFloating  bool
	IsFocused   bool
	IsZoomed    bool
	MultiPane   bool
	TestID      string
}

func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	blk := store.Blocks[v.BlockID]
	if blk == nil {
		return core.View{Style: ui.FillRest}
	}

	if blk.Flavor != "" && blk.Flavor != "terminal" {
		return v.renderSpecialPane(cx, blk)
	}

	paneTestID := v.TestID
	if paneTestID == "" {
		paneTestID = "pane-" + v.BlockID
	}
	fileDragOver := core.NewSignal(cx, false)

	// Reactive pane state so persistent core.Each panes stay mounted across splits, focus, and zoom.
	isFocused := func() bool {
		store.Rev.Get()
		if w := store.ActiveWindow(); w != nil && w.Layout != nil {
			return w.Layout.FocusedBlockID == v.BlockID
		}
		return v.IsFocused
	}
	isMultiPane := func() bool {
		store.Rev.Get()
		if w := store.ActiveWindow(); w != nil && w.Layout != nil && w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
			return len(w.Layout.Tiled.Tree.BlockOrder()) > 1
		}
		return v.MultiPane
	}
	isZoomed := func() bool {
		store.Rev.Get()
		if w := store.ActiveWindow(); w != nil && w.Layout != nil {
			return w.Layout.ZoomedBlockID == v.BlockID
		}
		return v.IsZoomed
	}
	focusedMemo := core.NewMemo(cx, isFocused)

	return core.View{
		TestID:  paneTestID,
		MatchID: "pane-" + v.BlockID,
		OnPressDown: func(core.PressEvent) {
			if !core.Untracked(cx, isFocused) {
				store.FocusBlock(v.BlockID)
			}
		},
		OnFileDragEnter: func() {
			fileDragOver.Set(true)
		},
		OnFileDragLeave: func() {
			fileDragOver.Set(false)
		},
		OnFileDrop: func(uris []string) {
			fileDragOver.Set(false)
			if blk.ReadOnly {
				store.Notify(store.Strings().PaneLockedNotice)
				return
			}
			quoted := state.FormatDroppedPaths(uris)
			if quoted != "" && blk.Terminal != nil {
				blk.Terminal.Paste(quoted + " ")
			}
		},
		OnContextMenu: func(ev core.ContextMenuEvent) {
			if !desktop.IsAvailable(cx) {
				return
			}
			store.FocusBlock(v.BlockID)
			tr := store.Strings()
			lockLabel := tr.ReadOnlyLock
			if blk.ReadOnly {
				lockLabel = tr.ReadOnlyUnlock
			}
			broadcastChecked := false
			if w := store.ActiveWindow(); w != nil {
				broadcastChecked = w.Broadcast
			}
			desktop.PopupMenu(cx, []desktop.MenuItem{
				{Label: tr.MenuCopy, Shortcut: "mod+c", OnSelect: func() { store.Dispatch("pane.copy", nil) }},
				{Label: tr.MenuPaste, Shortcut: "mod+v", Disabled: blk.ReadOnly, OnSelect: func() { store.Dispatch("pane.paste", nil) }},
				{Label: tr.MenuSelectAll, OnSelect: func() { store.Dispatch("pane.select_all", nil) }},
				{Separator: true},
				{Label: tr.MenuFind, Shortcut: "mod+f", OnSelect: func() { store.Dispatch("client.find.open", nil) }},
				{Label: tr.QuickSelect, Shortcut: "shift+mod+o", OnSelect: func() { store.Dispatch("client.quick_select.toggle", nil) }},
				{Label: tr.Snippets, Shortcut: "shift+mod+s", OnSelect: func() { store.Dispatch("client.snippets.toggle", nil) }},
				{Separator: true},
				{Label: tr.SplitRight, Shortcut: "mod+d", OnSelect: func() { store.Dispatch("pane.split", map[string]any{"direction": "right"}) }},
				{Label: tr.SplitDown, Shortcut: "shift+mod+d", OnSelect: func() { store.Dispatch("pane.split", map[string]any{"direction": "down"}) }},
				{Label: tr.SwapNextPane, OnSelect: func() { store.Dispatch("pane.swap_next", nil) }},
				{Label: tr.BalanceSplits, OnSelect: func() { store.Dispatch("pane.balance", nil) }},
				{Label: tr.ZoomPane, Shortcut: "shift+mod+z", OnSelect: func() { store.Dispatch("pane.zoom", map[string]any{"block_id": v.BlockID}) }},
				{Label: tr.FloatPane, OnSelect: func() { store.Dispatch("pane.float", map[string]any{"block_id": v.BlockID}) }},
				{Separator: true},
				{Label: lockLabel, Checked: blk.ReadOnly, OnSelect: func() { store.Dispatch("pane.readonly.toggle", map[string]any{"block_id": v.BlockID}) }},
				{Label: tr.BroadcastInput, Checked: broadcastChecked, OnSelect: func() { store.Dispatch("pane.broadcast.toggle", nil) }},
				{Label: tr.Inspector, Shortcut: "alt+mod+i", Checked: store.InspectorOpen.Get(), OnSelect: func() { store.Dispatch("client.inspector.toggle", nil) }},
				{Separator: true},
				{Label: tr.CopyScrollback, OnSelect: func() { store.Dispatch("pane.scrollback.copy", nil) }},
				{Label: tr.ExportTranscript, OnSelect: func() { store.Dispatch("pane.scrollback.export", nil) }},
				{Label: tr.MenuClear, OnSelect: func() { store.Dispatch("weft.terminal.clear", nil) }},
				{Label: tr.MenuReset, OnSelect: func() { store.Dispatch("weft.terminal.reset", nil) }},
				{Separator: true},
				{Label: tr.Close, Shortcut: "mod+w", OnSelect: func() { store.Dispatch("pane.close", map[string]any{"block_id": v.BlockID}) }},
			}, ev.PagePosition, nil)
		},
		StyleFunc: func() core.Style {
			p := store.Palette()
			st := store.Settings.Get()
			store.StatusRev.Get()
			focused := isFocused()
			multi := isMultiPane()
			op := core.Alpha(1)
			if !focused && st.InactivePaneDimming && multi && !v.IsFloating && !blk.Unread && blk.Status.State != protocol.ProgramStateBlocked {
				op = core.Alpha(0.72)
			}
			// Notification Ring on unread/blocked panes (cmux-style attention border),
			// otherwise subtle active hairline on focused split.
			var borders core.Edges
			var borderColors core.EdgeColors
			if blk.Status.State == protocol.ProgramStateBlocked && !v.IsFloating {
				c := theme.WithAlpha(p.StatusBlocked, 0.85)
				borders = core.All(1.5)
				borderColors = core.EdgeColors{Top: c, Right: c, Bottom: c, Left: c}
			} else if blk.Unread && !focused && !v.IsFloating {
				c := theme.WithAlpha(p.Accent, 0.78)
				borders = core.All(1.5)
				borderColors = core.EdgeColors{Top: c, Right: c, Bottom: c, Left: c}
			} else if focused && st.ActivePaneBorder && multi && !v.IsFloating {
				borders = core.Edges{Top: 1.5}
				borderColors = core.EdgeColors{Top: theme.WithAlpha(p.Accent, 0.72)}
			}
			return core.Style{
				FlexGrow:     1,
				FlexShrink:   core.Shrink(1),
				MinWidth:     core.Pt(0),
				MinHeight:    core.Pt(0),
				Position:     core.Relative,
				Overflow:     core.Hidden,
				Background:   p.TermBG,
				Borders:      borders,
				BorderColors: borderColors,
				Opacity:      op,
				Transition:   motion.PaneTransition,
			}
		},
		Children: []core.Node{
			// Optional compact pane header bar
			core.Show{
				When: func() bool {
					if v.IsFloating || v.HideHeader {
						return false
					}
					mode := store.Settings.Get().PaneHeaders
					if mode == "never" {
						return false
					}
					if mode == "always" {
						return true
					}
					store.StatusRev.Get()
					hasActiveStatus := blk.Status.State != "" && blk.Status.State != protocol.ProgramStateIdle
					return v.ShowHeader || isMultiPane() || isZoomed() || blk.ReadOnly || hasActiveStatus
				},
				Then: func(cx *core.Scope) core.Node {
					return v.renderHeader(cx, blk, isFocused)
				},
			},
			// Terminal view wrapped in Dynamic that follows visual settings, passKeys, and focus transitions only
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					MinHeight:  core.Pt(0),
					Position:   core.Relative,
					Overflow:   core.Hidden,
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						st := store.Settings.Get()
						store.KeymapRev.Get()
						focused := focusedMemo.Get()
						lightTh := theme.ResolveTerminalTheme(st.LightTheme, false)
						darkTh := theme.ResolveTerminalTheme(st.DarkTheme, true)
						switch st.ColorScheme {
						case "dark":
							lightTh = darkTh
						case "light":
							darkTh = lightTh
						}
						padColor := terminal.PaddingBackground
						if st.FillPaddingWithProgramColor {
							padColor = terminal.PaddingExtend
						}
						termTestID := "terminal-" + v.BlockID
						if focused {
							termTestID = "terminal-active"
						}
						if blk.Terminal == nil {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
								Children: []core.Node{
									ui.Text(store.Strings().NoPanes, 12, ui.Regular, func() core.Color { return store.Palette().TextMuted }),
								},
							}
						}
						rcAction := terminal.RightClickContextMenu
						if cx.Env().Desktop() {
							// Leave desktop secondary clicks to Weft's full native context menu.
							rcAction = terminal.RightClickIgnore
						}
						return uiterminal.View{
							Terminal:            blk.Terminal,
							Ref:                 blk.Ref,
							TestID:              termTestID,
							Label:               blk.Title,
							AutoFocus:           focused && !store.HasModalOpen() && !blk.FindOpen && !blk.CopyMode.Active && !blk.ReadOnly,
							Theme:               lightTh,
							DarkTheme:           darkTh,
							Font:                core.Font{Family: st.FontFamily, Size: core.Points(st.FontSize)},
							Padding:             terminal.Padding{X: core.Points(st.PanePaddingX), Y: core.Points(st.PanePaddingY)},
							PaddingColor:        padColor,
							Transparent:         st.Transparent,
							MinimumContrast:     st.MinimumContrast,
							OptionAsMeta:        st.OptionAsMeta,
							AllowClipboardRead:  st.AllowClipboardRead,
							AllowClipboardWrite: st.AllowClipboardWrite,
							NoLinkHighlight:     st.NoLinkHighlight,
							PassKeys:            store.PassKeys(),
							RightClickAction:    rcAction,
							OnOpenLink:          store.HandleTerminalLink,
							KeyBarKeys:          []string{"escape", "tab", "ctrl", "alt", "ctrl+c", "left", "up", "down", "right", "|", "~", "/", "-"},
							OnSizeChange: func(int, int) {
								store.NotifyGridResize()
							},
							KeyBarStyleFunc: func() core.Style {
								p := store.Palette()
								return core.Style{
									Background:   p.ToolbarBG,
									Borders:      core.Edges{Top: 1},
									BorderColors: core.EdgeColors{Top: p.Hairline},
								}
							},
							KeyStyleFunc: func() core.Style {
								p := store.Palette()
								return core.Style{
									Background:   p.SurfaceBG,
									BorderWidth:  1,
									BorderColor:  p.Border,
									CornerRadius: 8,
									BorderCurve:  core.BorderCurveContinuous,
									Color:        p.Text,
								}
							},
							KeyOnStyleFunc: func() core.Style {
								p := store.Palette()
								return core.Style{
									Background:   p.Accent,
									BorderWidth:  1,
									BorderColor:  p.Accent,
									CornerRadius: 8,
									BorderCurve:  core.BorderCurveContinuous,
									Color:        p.OnAccent,
								}
							},
							OnFocus: func() {
								w := store.ActiveWindow()
								if w == nil || w.Layout == nil || w.Layout.FindLayer(v.BlockID) == nil {
									return
								}
								if w.Layout.FocusedBlockID != v.BlockID {
									store.FocusBlock(v.BlockID)
								}
							},
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
						}
					}),
					// Animated Find Bar overlay
					core.Presence{
						When: func() bool {
							store.Rev.Get()
							return blk.FindOpen
						},
						Then: func(cx *core.Scope) core.Node {
							return v.renderFindBar(cx, blk)
						},
					},
					// Animated Copy Mode overlay
					core.Presence{
						When: func() bool {
							store.Rev.Get()
							return blk.CopyMode.Active
						},
						Then: func(cx *core.Scope) core.Node {
							return v.renderCopyMode(cx, blk)
						},
					},
					// Quiet exited-process recovery bar when shell exits without auto-closing
					core.Show{
						When: func() bool {
							store.StatusRev.Get()
							store.Rev.Get()
							return blk.Exited
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "pane-exited-bar-" + v.BlockID,
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Position:       core.Absolute,
										Left:           core.Pt(12),
										Right:          core.Pt(12),
										Bottom:         core.Pt(12),
										ZIndex:         35,
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Gap:            8,
										Padding:        core.Symmetric(7, 12),
										CornerRadius:   10,
										BorderCurve:    core.BorderCurveContinuous,
										Background:     p.SurfaceBG,
										BorderWidth:    1,
										BorderColor:    p.Border,
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											ui.Icon(lucide.Terminal, 12, func() core.Color {
												if blk.ExitCode != 0 {
													return store.Palette().StatusError
												}
												return store.Palette().TextMuted
											}),
											ui.Textf(func() string {
												return fmt.Sprintf("%s (%d)", store.Strings().Exited, blk.ExitCode)
											}, 11, ui.Medium, func() core.Color { return store.Palette().Text }),
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											core.View{
												TestID: "pane-restart-" + v.BlockID,
												OnPress: func(core.PressEvent) {
													store.RestartBlock(v.BlockID)
												},
												StyleFunc: func() core.Style {
													p := store.Palette()
													return core.Style{
														Padding:      core.Symmetric(3, 9),
														CornerRadius: 6,
														Background:   p.Accent,
														Cursor:       core.CursorPointer,
														Transition:   motion.FastTransition,
														Active:       motion.PressScale(),
													}
												},
												Children: []core.Node{
													ui.Text(store.Strings().Restart, 11, ui.Semibold, func() core.Color { return store.Palette().OnAccent }),
												},
											},
											core.View{
												TestID: "pane-exited-close-" + v.BlockID,
												OnPress: func(core.PressEvent) {
													store.Dispatch("pane.close", map[string]any{"block_id": v.BlockID})
												},
												StyleFunc: func() core.Style {
													p := store.Palette()
													return core.Style{
														Padding:      core.Symmetric(3, 9),
														CornerRadius: 6,
														Background:   p.HoverBG,
														Cursor:       core.CursorPointer,
														Transition:   motion.FastTransition,
														Active:       motion.PressScale(),
													}
												},
												Children: []core.Node{
													ui.Text(store.Strings().Close, 11, ui.Medium, func() core.Color { return store.Palette().TextMuted }),
												},
											},
										},
									},
								},
							}
						},
					},
					// Drag-and-drop file path overlay
					core.Show{
						When: fileDragOver.Get,
						Then: func(cx *core.Scope) core.Node {
							p := store.Palette()
							return core.View{
								PointerEvents: core.PointerEventsNone,
								Style: core.Style{
									Position:        core.Absolute,
									Left:            core.Pt(8),
									Top:             core.Pt(8),
									Right:           core.Pt(8),
									Bottom:          core.Pt(8),
									ZIndex:          45,
									CornerRadius:    12,
									BorderCurve:     core.BorderCurveContinuous,
									Background:      theme.WithAlpha(p.Accent, 0.14),
									BackdropFilters: []core.Filter{core.Blur(10)},
									BorderWidth:     2,
									BorderStyle:     core.BorderDashed,
									BorderColor:     p.Accent,
									AlignItems:      core.AlignCenter,
									JustifyContent:  core.JustifyCenter,
									Gap:             8,
								},
								Children: []core.Node{
									ui.Icon(lucide.FileInput, 22, ui.Fixed(p.Accent)),
									core.Text{
										Content: store.Strings().DropToInsertPath,
										Style:   core.Style{FontSize: 13, FontWeight: ui.Semibold, Color: p.Text},
									},
								},
							}
						},
					},
				},
			},
		},
	}
}

func (v View) renderHeader(cx *core.Scope, blk *state.BlockState, isFocused func() bool) core.Node {
	store := v.Store
	headerHovered := core.NewSignal(cx, false)
	return core.View{
		TestID: "pane-header-" + v.BlockID,
		OnMouseEnter: func(core.MouseEvent) {
			headerHovered.Set(true)
		},
		OnMouseLeave: func(core.MouseEvent) {
			headerHovered.Set(false)
		},
		StyleFunc: func() core.Style {
			p := store.Palette()
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Height:         core.Pt(24),
				Padding:        core.Edges{Left: 14, Right: 10, Top: 4},
				Gap:            8,
				FlexShrink:     core.NoShrink,
				Background:     p.TermBG,
				Transition:     motion.FastTransition,
			}
		},
		Children: []core.Node{
			// Left: pulsing status dot + single clean title + subtle inline status text (no chunky pills)
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Overflow: core.Hidden},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						store.StatusRev.Get()
						p := store.Palette()
						col := p.TextFaint
						pulsing := false
						if blk.Status.State != "" && blk.Status.State != protocol.ProgramStateIdle {
							col = p.StatusColor(blk.Status.State)
							pulsing = blk.Status.State == protocol.ProgramStateWorking || blk.Status.State == protocol.ProgramStateBlocked
						} else if isFocused() {
							col = p.Accent
						}
						return motion.PulseDot{Color: col, Size: 5.5, Active: pulsing}
					}),
					core.Text{
						ContentFunc: func() string {
							store.StatusRev.Get()
							if d := shortDir(blk.Pwd); d != "" {
								return d
							}
							if blk.Title != "" {
								return blk.Title
							}
							return blk.Label
						},
						MaxLines: 1,
						Style:    core.Style{FontSize: 11, FontWeight: ui.Medium, FlexShrink: core.Shrink(1)},
						StyleFunc: func() core.Style {
							p := store.Palette()
							c := p.TextFaint
							if isFocused() {
								c = p.TextMuted
							}
							return core.Style{Color: c}
						},
					},
					// Live OSC 7501 status inline label (clean typographic accent, zero boxed badges)
					core.Dynamic(func(cx *core.Scope) core.Node {
						store.StatusRev.Get()
						st := blk.Status
						if st.State == "" || st.State == protocol.ProgramStateIdle {
							return core.Group{}
						}
						p := store.Palette()
						sc := p.StatusColor(st.State)
						label := statusLabel(store, st)
						nodes := []core.Node{
							core.Text{
								Content: "·  " + label,
								Style:   core.Style{FontSize: 10.5, FontWeight: ui.Medium, Color: sc},
							},
						}
						if len(blk.QueuedPrompts) > 0 {
							nodes = append(nodes, core.View{
								TestID: "pane-queue-badge-" + v.BlockID,
								Style: core.Style{
									Padding:      core.Symmetric(1, 6),
									CornerRadius: 6,
									Background:   p.AccentSoft,
								},
								Children: []core.Node{
									core.Text{
										Content: fmt.Sprintf("%s: %d", store.Strings().QueuedPrefix, len(blk.QueuedPrompts)),
										Style:   core.Style{FontSize: 10, FontWeight: ui.Semibold, Color: p.Accent},
									},
								},
							})
						}
						if st.State == protocol.ProgramStateBlocked && !blk.ReadOnly {
							tr := store.Strings()
							nodes = append(nodes,
								core.View{
									TestID: "pane-approve-" + v.BlockID,
									OnPress: func(core.PressEvent) {
										store.SendQuickReply(v.BlockID, "y\r")
									},
									Style: core.Style{
										Padding:      core.Symmetric(1, 6),
										CornerRadius: 6,
										Background:   theme.WithAlpha(p.StatusDone, 0.16),
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: theme.WithAlpha(p.StatusDone, 0.28)},
									},
									Children: []core.Node{
										core.Text{Content: tr.Approve + " (y)", Style: core.Style{FontSize: 9.5, FontWeight: ui.Semibold, Color: p.StatusDone}},
									},
								},
								core.View{
									TestID: "pane-deny-" + v.BlockID,
									OnPress: func(core.PressEvent) {
										store.SendQuickReply(v.BlockID, "n\r")
									},
									Style: core.Style{
										Padding:      core.Symmetric(1, 6),
										CornerRadius: 6,
										Background:   theme.WithAlpha(p.StatusError, 0.14),
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: theme.WithAlpha(p.StatusError, 0.26)},
									},
									Children: []core.Node{
										core.Text{Content: tr.Deny + " (n)", Style: core.Style{FontSize: 9.5, FontWeight: ui.Semibold, Color: p.StatusError}},
									},
								},
							)
						}
						return core.View{
							TestID: "pane-status-" + st.State,
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        6,
								FlexShrink: core.NoShrink,
							},
							Children: nodes,
						}
					}),
					// Read-Only Lock pill
					core.Show{
						When: func() bool {
							store.StatusRev.Get()
							return blk.ReadOnly
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "pane-readonly-badge",
								OnPress: func(core.PressEvent) {
									store.Dispatch("pane.readonly.toggle", map[string]any{"block_id": v.BlockID})
								},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          4,
										Padding:      core.Symmetric(1.5, 6),
										CornerRadius: 9,
										Background:   theme.WithAlpha(p.StatusBlocked, 0.16),
										BorderWidth:  1,
										BorderColor:  theme.WithAlpha(p.StatusBlocked, 0.35),
										Cursor:       core.CursorPointer,
									}
								},
								Children: []core.Node{
									ui.Icon(lucide.Lock, 9.5, func() core.Color { return store.Palette().StatusBlocked }),
									ui.Text(store.Strings().PaneLockedBadge, 9.5, ui.Semibold, func() core.Color { return store.Palette().StatusBlocked }),
								},
							}
						},
					},
					// Exited pill
					core.Show{
						When: func() bool {
							store.StatusRev.Get()
							return blk.Exited
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{Padding: core.Symmetric(1, 5), CornerRadius: 4, Background: theme.WithAlpha(p.StatusError, 0.18)}
								},
								Children: []core.Node{
									ui.Text(store.Strings().Exited, 9, ui.Bold, func() core.Color { return store.Palette().StatusError }),
								},
							}
						},
					},
				},
			},
			// Right: quiet micro-actions — hidden at rest, fade in cleanly on pane header hover
			core.View{
				StyleFunc: func() core.Style {
					op := core.Alpha(0)
					if headerHovered.Get() {
						op = core.Alpha(1)
					}
					return core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        2,
						FlexShrink: core.NoShrink,
						Opacity:    op,
						Transition: motion.HoverTransition,
					}
				},
				Children: []core.Node{
					microBtn(store, lucide.Columns2, store.Strings().SplitRight, "pane-split-right-"+v.BlockID, func() {
						store.FocusBlock(v.BlockID)
						store.Dispatch("pane.split", map[string]any{"direction": "right"})
					}),
					microBtn(store, lucide.PictureInPicture2, store.Strings().FloatPane, "pane-float-"+v.BlockID, func() {
						store.Dispatch("pane.float", map[string]any{"block_id": v.BlockID})
					}),
					microBtn(store, lucide.Maximize2, store.Strings().ZoomPane, "pane-zoom-"+v.BlockID, func() {
						store.Dispatch("pane.zoom", map[string]any{"block_id": v.BlockID})
					}),
					microBtn(store, lucide.X, store.Strings().Close, "pane-close-"+v.BlockID, func() {
						store.Dispatch("pane.close", map[string]any{"block_id": v.BlockID})
					}),
				},
			},
		},
	}
}

func (v View) renderFindBar(cx *core.Scope, blk *state.BlockState) core.Node {
	store := v.Store
	query := core.NewSignal(cx, blk.FindQuery)

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		store.Dispatch("client.find.close", nil)
	})
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		store.Dispatch("client.find.previous", nil)
	})
	cx.OnKeyWith("mod+g", core.KeyOptions{When: core.KeyAlways}, func() {
		store.Dispatch("client.find.next", nil)
	})
	cx.OnKeyWith("shift+mod+g", core.KeyOptions{When: core.KeyAlways}, func() {
		store.Dispatch("client.find.previous", nil)
	})

	barMotion := core.NewMotion(cx, &motion.BarSlideDownEnter)
	barMotion.Exit(motion.BarSlideDownExit)

	return core.View{
		TestID: "find-bar",
		StyleFunc: func() core.Style {
			p := store.Palette()
			return core.Style{
				Position:        core.Absolute,
				Top:             core.Pt(10),
				Right:           core.Pt(12),
				ZIndex:          30,
				Direction:       core.Row,
				AlignItems:      core.AlignCenter,
				Gap:             6,
				Padding:         core.Symmetric(6, 10),
				CornerRadius:    10,
				BorderCurve:     core.BorderCurveContinuous,
				Background:      p.GlassBG,
				BackdropFilters: []core.Filter{core.Blur(22)},
				BorderWidth:     1,
				BorderColor:     p.Border,
				Shadows:         motion.ModalShadows(p.Dark),
				Animated:        barMotion.Style(),
			}
		},
		Children: []core.Node{
			ui.Icon(lucide.Search, 13, func() core.Color { return store.Palette().TextMuted }),
			core.Input{
				TestID:      "find-input",
				AutoFocus:   true,
				Placeholder: store.Strings().FindPlaceholder,
				Value:       query.Get,
				OnChange: func(text string) {
					query.Set(text)
					store.ApplySearchQuery(v.BlockID, text)
				},
				OnSubmit: func(string) {
					store.Dispatch("client.find.next", nil)
				},
				Style: core.Style{Width: core.Pt(176), Height: core.Pt(24), FontSize: 12, Padding: core.Symmetric(0, 6)},
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{Color: p.Text, PlaceholderColor: p.TextFaint}
				},
			},
			core.Text{
				TestID: "find-count",
				ContentFunc: func() string {
					store.StatusRev.Get()
					st := blk.SearchStatus
					if st.Text == "" {
						return ""
					}
					if st.Total == 0 {
						return store.Strings().FindNoMatches
					}
					return fmt.Sprintf("%d of %d", st.Selected, st.Total)
				},
				Style: core.Style{FontSize: 11, FontVariant: core.FontTabularNums},
				StyleFunc: func() core.Style {
					store.StatusRev.Get()
					p := store.Palette()
					if blk.SearchStatus.Text != "" && blk.SearchStatus.Total == 0 {
						return core.Style{Color: p.StatusError}
					}
					return core.Style{Color: p.TextMuted}
				},
			},
			microBtn(store, lucide.ArrowUp, store.Strings().FindPrev, "find-prev", func() {
				store.Dispatch("client.find.previous", nil)
			}),
			microBtn(store, lucide.ArrowDown, store.Strings().FindNext, "find-next", func() {
				store.Dispatch("client.find.next", nil)
			}),
			microBtn(store, lucide.X, store.Strings().Close, "find-close", func() {
				store.Dispatch("client.find.close", nil)
			}),
		},
	}
}

func (v View) renderCopyMode(cx *core.Scope, blk *state.BlockState) core.Node {
	store := v.Store

	bindCopyKey := func(k string) {
		cx.OnKeyWith(k, core.KeyOptions{When: core.KeyAlways}, func() {
			if !blk.CopyMode.Active {
				return
			}
			yanked, exit, handled := HandleCopyModeKey(&blk.CopyMode, k)
			if !handled {
				return
			}
			if yanked != "" {
				cx.SetClipboard(yanked)
				store.Notify(store.Strings().CopiedText)
			}
			if exit {
				store.Dispatch("pane.copy_mode.exit", nil)
			} else {
				store.StatusRev.Update(func(n uint64) uint64 { return n + 1 })
			}
		})
	}
	for _, k := range []string{"h", "j", "k", "l", "left", "down", "up", "right", "w", "b", "0", "shift+4", "g", "shift+g", "v", "shift+v", "y", "q", "escape"} {
		bindCopyKey(k)
	}

	copyMotion := core.NewMotion(cx, &motion.ToastEnter)
	copyMotion.Exit(motion.ToastExit)

	return core.View{
		TestID: "copy-mode-banner",
		StyleFunc: func() core.Style {
			p := store.Palette()
			return core.Style{
				Position:        core.Absolute,
				Right:           core.Pt(12),
				Bottom:          core.Pt(12),
				ZIndex:          30,
				Direction:       core.Row,
				AlignItems:      core.AlignCenter,
				Gap:             8,
				Padding:         core.Symmetric(6, 11),
				CornerRadius:    10,
				BorderCurve:     core.BorderCurveContinuous,
				Background:      p.GlassBG,
				BackdropFilters: []core.Filter{core.Blur(22)},
				BorderWidth:     1,
				BorderColor:     p.PaneBorder,
				Shadows:         motion.ModalShadows(p.Dark),
				Animated:        copyMotion.Style(),
			}
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 4, Background: p.Accent}
				},
				Children: []core.Node{
					core.Text{
						TestID: "copy-mode-label",
						ContentFunc: func() string {
							store.StatusRev.Get()
							tr := store.Strings()
							switch blk.CopyMode.Mode {
							case "visual":
								return tr.CopyModeVisual
							case "line":
								return tr.CopyModeLine
							default:
								return tr.CopyMode
							}
						},
						Style: core.Style{FontSize: 10, FontWeight: ui.Bold},
						StyleFunc: func() core.Style {
							return core.Style{Color: store.Palette().OnAccent}
						},
					},
				},
			},
			core.Text{
				TestID: "copy-mode-pos",
				ContentFunc: func() string {
					store.StatusRev.Get()
					return fmt.Sprintf("Ln %d, Col %d", blk.CopyMode.Row+1, blk.CopyMode.Col+1)
				},
				Style: core.Style{FontSize: 11, FontVariant: core.FontTabularNums},
				StyleFunc: func() core.Style {
					return core.Style{Color: store.Palette().Text}
				},
			},
			core.Text{
				Content: "hjkl · v/V · y · esc",
				Style:   core.Style{FontSize: 10},
				StyleFunc: func() core.Style {
					return core.Style{Color: store.Palette().TextMuted}
				},
			},
			microBtn(store, lucide.X, store.Strings().Close, "copy-mode-exit", func() {
				store.Dispatch("pane.copy_mode.exit", nil)
			}),
		},
	}
}

func microBtn(store *state.Store, icon func() *core.SVG, label, testID string, onPress func()) core.Node {
	return core.View{
		TestID: testID,
		Label:  label,
		OnPress: func(core.PressEvent) {
			if onPress != nil {
				onPress()
			}
		},
		StyleFunc: func() core.Style {
			p := store.Palette()
			return core.Style{
				Width:          core.Pt(22),
				Height:         core.Pt(22),
				CornerRadius:   5,
				BorderCurve:    core.BorderCurveContinuous,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Transition:     motion.FastTransition,
				Hover:          &core.Style{Background: p.HoverBG},
				Active:         motion.PressScale(),
			}
		},
		Children: []core.Node{
			ui.Icon(icon, 12, func() core.Color { return store.Palette().TextMuted }),
		},
	}
}

func shortDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" || dir == "~" {
		return "~"
	}
	base := filepath.Base(dir)
	if base == "" || base == "." || base == "/" {
		return dir
	}
	return base
}

func statusLabel(store *state.Store, st protocol.ProgramStatus) string {
	tr := store.Strings()
	stateText := tr.StatusIdle
	switch st.State {
	case protocol.ProgramStateWorking:
		stateText = tr.StatusWorking
	case protocol.ProgramStateBlocked:
		stateText = tr.StatusBlocked
	case protocol.ProgramStateError:
		stateText = tr.StatusError
	case protocol.ProgramStateDone:
		stateText = tr.StatusDone
	}
	msg := strings.TrimSpace(st.Message)
	if r := []rune(msg); len(r) > 24 {
		msg = string(r[:24]) + "…"
	}

	var base string
	switch {
	case st.Label != "" && msg != "" && !strings.EqualFold(msg, st.Label):
		base = st.Label + " · " + msg
	case st.Label != "":
		base = st.Label + " · " + stateText
	case msg != "":
		base = stateText + " · " + msg
	default:
		base = stateText
	}
	if st.Progress != nil {
		base = fmt.Sprintf("%s %d%%", base, int(*st.Progress*100+0.5))
	}
	return base
}
