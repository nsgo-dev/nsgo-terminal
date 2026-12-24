package mobileui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/menu"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/pane"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// View renders the native mobile (iOS / Android) Weft shell with large-title mobile
// navigation headers, inset-grouped touch lists, keyboard-aware terminal chrome,
// and a native pill-indicator bottom navigation bar.
type View struct {
	Store *state.Store
}

// Render implements core.Node.
func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	linkInput := core.NewSignal(cx, "")
	codeInput := core.NewSignal(cx, "")

	return core.View{
		TestID: "mobile-shell",
		StyleFunc: func() core.Style {
			sa := cx.Env().SafeArea()
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				MinHeight:  core.Pt(0),
				Width:      core.Pct(100),
				Padding:    core.Edges{Left: sa.Left, Right: sa.Right},
				Background: store.Palette().WindowBG,
			}
		},
		Children: []core.Node{
			// Active tab content area
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinHeight:  core.Pt(0),
					Position:   core.Relative,
					Overflow:   core.Hidden,
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						switch store.MobileTab.Get() {
						case "sessions":
							return v.renderSessionsTab(cx)
						case "devices":
							return v.renderDevicesTab(cx, linkInput, codeInput)
						default:
							return v.renderTerminalTab(cx)
						}
					}),
				},
			},
			// Native bottom navigation bar (auto-hidden while software keyboard is open)
			core.Show{
				When: func() bool { return cx.Env().KeyboardHeight() <= 0 },
				Then: func(cx *core.Scope) core.Node {
					return v.renderBottomBar(cx)
				},
			},
		},
	}
}

func (v View) renderTerminalTab(cx *core.Scope) core.Node {
	store := v.Store
	toolsOpen := core.NewSignal(cx, false)
	queueOpen := core.NewSignal(cx, false)
	queueDraft := core.NewSignal(cx, "")

	// Memoize only the active block ID so high-frequency StatusRev/OnSizeChange updates
	// never tear down or remount the live terminal view or drop mobile keyboard focus.
	activeBlockID := core.NewMemo(cx, func() string {
		store.Rev.Get()
		if blk := store.ActiveBlock(); blk != nil {
			return blk.BlockID
		}
		return ""
	})

	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
		Children: []core.Node{
			// Reactive topbar + multi-pane switcher pills
			core.Dynamic(func(cx *core.Scope) core.Node {
				store.Rev.Get()
				store.StatusRev.Get()
				p := store.Palette()
				tr := store.Strings()
				sess := store.ActiveSession()
				win := store.ActiveWindow()
				blk := store.ActiveBlock()

				title := tr.AppName
				if sess != nil {
					title = sess.Label
					if win != nil && win.Label != "" {
						title += " · " + win.Label
					}
				}

				var panes []string
				if win != nil && win.Layout != nil {
					for _, layer := range win.Layout.AllLayers() {
						if layer.Minimized || layer.Tree == nil {
							continue
						}
						panes = append(panes, layer.Tree.BlockOrder()...)
					}
				}

				remote := store.IsRemoteConnected()
				dotColor := p.TextFaint
				if remote {
					dotColor = p.StatusDone
				} else if store.ConnectionStatus.Get() == "connecting" {
					dotColor = p.StatusBlocked
				}

				var headerRight []core.Node

				// Quick mobile power actions: Find, Snippets, Quick-Select, and Tools strip
				headerRight = append(headerRight,
					menu.Only(store, "client.find.toggle", core.View{
						TestID: "mobile-terminal-find",
						Label:  tr.Find,
						OnPress: func(core.PressEvent) {
							cx.PlayHaptic(core.HapticLight)
							store.Dispatch("client.find.toggle", nil)
						},
						Style: core.Style{
							Width:          core.Pt(32),
							Height:         core.Pt(34),
							CornerRadius:   10,
							BorderCurve:    core.BorderCurveContinuous,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Transition:     motion.FastTransition,
							Active:         motion.PressScale(),
						},
						Children: []core.Node{
							theme.Icon(lucide.Search, 15.5, theme.Fixed(p.TextMuted)),
						},
					}),
					menu.Only(store, "client.snippets.toggle", core.View{
						TestID: "mobile-terminal-snippets",
						Label:  tr.Snippets,
						OnPress: func(core.PressEvent) {
							cx.PlayHaptic(core.HapticLight)
							cx.DismissKeyboard()
							store.Dispatch("client.snippets.toggle", nil)
						},
						Style: core.Style{
							Width:          core.Pt(32),
							Height:         core.Pt(34),
							CornerRadius:   10,
							BorderCurve:    core.BorderCurveContinuous,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Transition:     motion.FastTransition,
							Active:         motion.PressScale(),
						},
						Children: []core.Node{
							theme.Icon(lucide.Bookmark, 15.5, theme.Fixed(p.TextMuted)),
						},
					}),
					menu.Only(store, "client.quick_select.toggle", core.View{
						TestID: "mobile-terminal-quickselect",
						Label:  tr.QuickSelect,
						OnPress: func(core.PressEvent) {
							cx.PlayHaptic(core.HapticLight)
							cx.DismissKeyboard()
							store.Dispatch("client.quick_select.toggle", nil)
						},
						Style: core.Style{
							Width:          core.Pt(32),
							Height:         core.Pt(34),
							CornerRadius:   10,
							BorderCurve:    core.BorderCurveContinuous,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Transition:     motion.FastTransition,
							Active:         motion.PressScale(),
						},
						Children: []core.Node{
							theme.Icon(lucide.Link, 15.5, theme.Fixed(p.TextMuted)),
						},
					}),
					core.View{
						TestID: "mobile-terminal-tools",
						Label:  tr.Tools,
						OnPress: func(core.PressEvent) {
							cx.PlayHaptic(core.HapticLight)
							toolsOpen.Update(func(v bool) bool { return !v })
						},
						Style: core.Style{
							Width:          core.Pt(32),
							Height:         core.Pt(34),
							CornerRadius:   10,
							BorderCurve:    core.BorderCurveContinuous,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background: func() core.Color {
								if toolsOpen.Get() {
									return p.AccentSoft
								}
								return core.RGBA(0, 0)
							}(),
							Cursor:     core.CursorPointer,
							Transition: motion.FastTransition,
							Active:     motion.PressScale(),
						},
						Children: []core.Node{
							theme.Icon(lucide.Wrench, 15.5, theme.Fixed(func() core.Color {
								if toolsOpen.Get() {
									return p.Accent
								}
								return p.TextMuted
							}())),
						},
					},
				)

				// Keyboard-aware topbar action: dismiss keyboard while typing, quick settings otherwise
				headerRight = append(headerRight, core.Show{
					When: func() bool { return cx.Env().KeyboardHeight() > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "mobile-dismiss-keyboard",
							Label:  tr.Close,
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticLight)
								cx.DismissKeyboard()
							},
							Style: core.Style{
								Width:          core.Pt(36),
								Height:         core.Pt(34),
								CornerRadius:   10,
								BorderCurve:    core.BorderCurveContinuous,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     p.SurfaceBG,
								BorderWidth:    1,
								BorderColor:    p.Hairline,
								Cursor:         core.CursorPointer,
								Transition:     motion.FastTransition,
								Active:         motion.PressScale(),
							},
							Children: []core.Node{
								theme.Icon(lucide.KeyboardOff, 16, theme.Fixed(p.Text)),
							},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "mobile-terminal-settings",
							Label:  tr.Settings,
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticLight)
								store.Dispatch("client.settings", nil)
							},
							Style: core.Style{
								Width:          core.Pt(36),
								Height:         core.Pt(34),
								CornerRadius:   10,
								BorderCurve:    core.BorderCurveContinuous,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
								Transition:     motion.FastTransition,
								Active:         motion.PressScale(),
							},
							Children: []core.Node{
								theme.Icon(lucide.Settings, 17, theme.Fixed(p.TextMuted)),
							},
						}
					},
				})

				// Compact mobile terminal top bar extending behind the status bar / Dynamic Island
				sa := cx.Env().SafeArea()
				topBar := core.View{
					TestID: "mobile-terminal-topbar",
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Height:         core.Pt(46 + sa.Top),
						Padding:        core.Edges{Top: sa.Top, Left: 12, Right: 12},
						Gap:            8,
						Background:     p.ToolbarBG,
						Borders:        core.Edges{Bottom: 1},
						BorderColors:   core.EdgeColors{Bottom: p.Hairline},
						FlexShrink:     core.NoShrink,
					},
					Children: []core.Node{
						// Tappable session/tab switcher capsule
						core.View{
							TestID: "mobile-terminal-session-pill",
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticSelection)
								cx.DismissKeyboard()
								store.MobileTab.Set("sessions")
							},
							Style: core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          7,
								Height:       core.Pt(34),
								Padding:      core.Symmetric(0, 10),
								CornerRadius: 17,
								Background:   p.SurfaceBG,
								BorderWidth:  1,
								BorderColor:  p.Hairline,
								FlexShrink:   core.Shrink(1),
								MinWidth:     core.Pt(0),
								Cursor:       core.CursorPointer,
								Transition:   motion.FastTransition,
								Active:       motion.PressScale(),
							},
							Children: []core.Node{
								motion.PulseDot{Color: dotColor, Size: 7.5, Active: store.ConnectionStatus.Get() == "connecting"},
								core.Text{
									Content:  title,
									MaxLines: 1,
									Style:    core.Style{FontSize: 13.5, FontWeight: ui.Semibold, Color: p.Text},
								},
								theme.Icon(lucide.ChevronDown, 13, theme.Fixed(p.TextFaint)),
							},
						},
						core.View{
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
							Children: headerRight,
						},
					},
				}

				chrome := []core.Node{topBar}

				// Auto-reconnect banner when a remote host connection drops unexpectedly
				if !remote && store.ConnectionStatus.Get() == "disconnected" && store.HasLastRemote() {
					chrome = append(chrome, core.View{
						TestID: "mobile-reconnect-banner",
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Padding:        core.Symmetric(7, 14),
							Background:     theme.WithAlpha(p.StatusBlocked, 0.14),
							Borders:        core.Edges{Bottom: 1},
							BorderColors:   core.EdgeColors{Bottom: theme.WithAlpha(p.StatusBlocked, 0.3)},
							FlexShrink:     core.NoShrink,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									motion.PulseDot{Color: p.StatusBlocked, Size: 7, Active: true},
									core.Text{Content: tr.ConnectionLost + " · " + tr.Reconnecting, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, Color: p.StatusBlocked}},
								},
							},
							core.View{
								TestID: "mobile-reconnect-now",
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticMedium)
									store.ReconnectNow()
								},
								Style: core.Style{
									Padding:      core.Symmetric(4, 10),
									CornerRadius: 8,
									Background:   p.StatusBlocked,
									Cursor:       core.CursorPointer,
								},
								Children: []core.Node{
									core.Text{Content: tr.Reconnect, Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: p.OnAccent}},
								},
							},
						},
					})
				}

				// Dedicated AI Agent status + one-tap Approval Quick-Reply bar below the top bar so
				// the session pill and icon buttons never crowd each other on 390px phone screens.
				if blk != nil && blk.Status.State != "" && blk.Status.State != protocol.ProgramStateIdle {
					sc := p.StatusColor(blk.Status.State)
					statusLabel := compactAgentStatusLabel(store, blk.Status)
					if blk.Status.Message != "" {
						statusLabel += " · " + blk.Status.Message
					}
					if len(blk.QueuedPrompts) > 0 {
						statusLabel += fmt.Sprintf(" · Q:%d", len(blk.QueuedPrompts))
					}
					statusBadge := core.View{
						TestID: "mobile-terminal-status-" + blk.Status.State,
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          6,
							Padding:      core.Symmetric(4, 9),
							CornerRadius: 10,
							Background:   theme.WithAlpha(sc, 0.16),
							BorderWidth:  1,
							BorderColor:  theme.WithAlpha(sc, 0.35),
							FlexShrink:   core.Shrink(1),
							MinWidth:     core.Pt(0),
						},
						Children: []core.Node{
							motion.PulseDot{Color: sc, Size: 6.5, Active: blk.Status.State == protocol.ProgramStateWorking || blk.Status.State == protocol.ProgramStateBlocked},
							core.Text{
								Content:  statusLabel,
								MaxLines: 1,
								Style:    core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: sc},
							},
						},
					}
					bid := blk.BlockID
					queueChip := func() core.Node {
						if blk.ReadOnly {
							return nil
						}
						active := queueOpen.Get()
						bg := p.SurfaceBG
						fg := p.Text
						if active {
							bg = p.AccentSoft
							fg = p.Accent
						}
						return core.View{
							TestID: "mobile-queue-toggle",
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticLight)
								queueOpen.Update(func(v bool) bool { return !v })
							},
							Style: core.Style{
								Height:         core.Pt(28),
								Padding:        core.Symmetric(0, 9),
								CornerRadius:   8,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     bg,
								BorderWidth:    1,
								BorderColor:    p.Hairline,
								FlexShrink:     core.NoShrink,
								Cursor:         core.CursorPointer,
								Transition:     motion.FastTransition,
								Active:         motion.PressScale(),
							},
							Children: []core.Node{
								core.Text{Content: tr.QueueAction, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: fg}},
							},
						}
					}
					if blk.Status.State == protocol.ProgramStateBlocked && !blk.ReadOnly {
						quickChip := func(testID, label, seq string, bg, fg core.Color) core.Node {
							return core.View{
								TestID: testID,
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticMedium)
									store.SendQuickReply(bid, seq)
								},
								Style: core.Style{
									Height:         core.Pt(32),
									Padding:        core.Symmetric(0, 10),
									CornerRadius:   9,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Background:     bg,
									FlexShrink:     core.NoShrink,
									Cursor:         core.CursorPointer,
									Transition:     motion.FastTransition,
									Active:         motion.PressScale(),
								},
								Children: []core.Node{
									core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: fg}},
								},
							}
						}
						chrome = append(chrome, core.View{
							TestID: "mobile-approval-bar",
							Style: core.Style{
								Direction:    core.Column,
								Gap:          6,
								Padding:      core.Symmetric(7, 12),
								Background:   theme.WithAlpha(p.StatusBlocked, 0.10),
								Borders:      core.Edges{Bottom: 1},
								BorderColors: core.EdgeColors{Bottom: theme.WithAlpha(p.StatusBlocked, 0.28)},
								FlexShrink:   core.NoShrink,
							},
							Children: []core.Node{
								core.View{
									Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
									Children: []core.Node{statusBadge, queueChip()},
								},
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
									Children: []core.Node{
										quickChip("mobile-approve-btn", tr.Approve+" (y)", "y\r", p.StatusDone, p.OnAccent),
										quickChip("mobile-deny-btn", tr.Deny+" (n)", "n\r", theme.WithAlpha(p.StatusError, 0.18), p.StatusError),
										quickChip("mobile-enter-btn", "↵", "\r", p.SurfaceBG, p.Text),
										quickChip("mobile-esc-btn", "Esc", "\x1b", p.SurfaceBG, p.Text),
										quickChip("mobile-ctrlc-btn", "^C", "\x03", p.SurfaceBG, p.TextMuted),
									},
								},
							},
						})
					} else {
						chrome = append(chrome, core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            8,
								Padding:        core.Symmetric(5, 12),
								Background:     theme.WithAlpha(sc, 0.08),
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: theme.WithAlpha(sc, 0.22)},
								FlexShrink:     core.NoShrink,
							},
							Children: []core.Node{statusBadge, queueChip()},
						})
					}
				}

				// Mobile Power Tools strip (Split, Close, Clear, Reset, Read-Only, Copy Mode, Font −/+)
				if toolsOpen.Get() {
					toolChip := func(testID, label string, active bool, fn func()) core.Node {
						bg := p.SurfaceBG
						fg := p.Text
						if active {
							bg = p.AccentSoft
							fg = p.Accent
						}
						return core.View{
							TestID: testID,
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticLight)
								fn()
							},
							Style: core.Style{
								Height:         core.Pt(32),
								Padding:        core.Symmetric(0, 11),
								Margin:         core.Edges{Right: 8},
								CornerRadius:   10,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     bg,
								BorderWidth:    1,
								BorderColor:    p.Hairline,
								FlexShrink:     core.NoShrink,
								Cursor:         core.CursorPointer,
							},
							Children: []core.Node{
								core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, Color: fg}},
							},
						}
					}
					ro := blk != nil && blk.ReadOnly
					chrome = append(chrome, core.Scroll{
						Horizontal:    true,
						HideIndicator: true,
						Style: core.Style{
							Height:       core.Pt(44),
							Padding:      core.Symmetric(6, 12),
							Background:   p.SidebarBG,
							Borders:      core.Edges{Bottom: 1},
							BorderColors: core.EdgeColors{Bottom: p.Hairline},
							FlexShrink:   core.NoShrink,
						},
						Children: []core.Node{
							core.View{
								TestID: "mobile-tools-strip",
								Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter},
								Children: []core.Node{
									menu.Only(store, "client.unread.next", toolChip("mobile-tool-unread", tr.NextUnread, false, func() { store.Dispatch("client.unread.next", nil); toolsOpen.Set(false) })),
									menu.Only(store, "client.settings.agents", toolChip("mobile-tool-queue", tr.PromptQueue, queueOpen.Get(), func() { queueOpen.Update(func(v bool) bool { return !v }); toolsOpen.Set(false) })),
									menu.Only(store, "client.diff.open", toolChip("mobile-tool-diff", tr.GitDiff, false, func() { store.Dispatch("client.diff.open", nil); toolsOpen.Set(false) })),
									menu.Only(store, "client.browser.open", toolChip("mobile-tool-browser", tr.Browser, false, func() { store.Dispatch("client.browser.open", nil); toolsOpen.Set(false) })),
									menu.Only(store, "pane.split", toolChip("mobile-tool-split-right", tr.SplitRight, false, func() { store.Dispatch("pane.split", map[string]any{"direction": "right"}) })),
									menu.Only(store, "pane.split", toolChip("mobile-tool-split-down", tr.SplitDown, false, func() { store.Dispatch("pane.split", map[string]any{"direction": "down"}) })),
									menu.Only(store, "pane.close", toolChip("mobile-tool-close-pane", tr.Close, false, func() { store.Dispatch("pane.close", nil) })),
									menu.Only(store, "weft.terminal.clear", toolChip("mobile-tool-clear", tr.MenuClear, false, func() { store.Dispatch("weft.terminal.clear", nil) })),
									menu.Only(store, "weft.terminal.reset", toolChip("mobile-tool-reset", tr.MenuReset, false, func() { store.Dispatch("weft.terminal.reset", nil) })),
									menu.Only(store, "pane.readonly.toggle", toolChip("mobile-tool-readonly", tr.PaneLockedBadge, ro, func() { store.Dispatch("pane.readonly.toggle", nil) })),
									menu.Only(store, "pane.copy_mode.enter", toolChip("mobile-tool-copy-mode", tr.CopyMode, false, func() { store.Dispatch("pane.copy_mode.enter", nil); toolsOpen.Set(false) })),
									menu.Only(store, "client.font.decrease", toolChip("mobile-tool-font-dec", "A−", false, func() { store.Dispatch("client.font.decrease", nil) })),
									menu.Only(store, "client.font.increase", toolChip("mobile-tool-font-inc", "A+", false, func() { store.Dispatch("client.font.increase", nil) })),
								},
							},
						},
					})
				}

				// Horizontal one-thumb split pane switcher when active tab has multiple panes
				if len(panes) > 1 && blk != nil {
					var pills []core.Node
					for i, bid := range panes {
						bid := bid
						isCur := bid == blk.BlockID
						label := fmt.Sprintf("Pane %d", i+1)
						if b := store.Blocks[bid]; b != nil && b.Title != "" {
							label = b.Title
						}
						bg := p.SurfaceBG
						fg := p.TextMuted
						border := p.Hairline
						if isCur {
							bg = p.AccentSoft
							fg = p.Accent
							border = p.Accent
						}
						pills = append(pills, core.View{
							TestID: fmt.Sprintf("mobile-pane-pill-%d", i),
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticSelection)
								store.FocusBlock(bid)
							},
							Style: core.Style{
								Height:         core.Pt(32),
								Padding:        core.Symmetric(0, 12),
								Margin:         core.Edges{Right: 8},
								CornerRadius:   16,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     bg,
								BorderWidth:    1,
								BorderColor:    border,
								FlexShrink:     core.NoShrink,
								Cursor:         core.CursorPointer,
							},
							Children: []core.Node{
								core.Text{
									Content:  label,
									MaxLines: 1,
									Style:    core.Style{FontSize: 12, FontWeight: ui.Medium, Color: fg},
								},
							},
						})
					}
					chrome = append(chrome, core.Scroll{
						Horizontal:    true,
						HideIndicator: true,
						Style: core.Style{
							Height:       core.Pt(44),
							Padding:      core.Symmetric(6, 12),
							Background:   p.SidebarBG,
							Borders:      core.Edges{Bottom: 1},
							BorderColors: core.EdgeColors{Bottom: p.Hairline},
							FlexShrink:   core.NoShrink,
						},
						Children: []core.Node{
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter},
								Children: pills,
							},
						},
					})
				}

				return core.View{
					Style:    core.Style{FlexShrink: core.NoShrink},
					Children: chrome,
				}
			}),
			// Stable Prompt Queue composer kept outside StatusRev-driven chrome so live agent
			// status ticks or terminal resize events never remount the input or drop keyboard focus.
			core.Show{
				When: queueOpen.Get,
				Then: func(cx *core.Scope) core.Node {
					submitQueue := func(raw string) {
						txt := strings.TrimSpace(raw)
						if txt == "" {
							txt = strings.TrimSpace(queueDraft.Get())
						}
						if txt == "" {
							return
						}
						cx.PlayHaptic(core.HapticMedium)
						bid := activeBlockID.Get()
						if err := store.QueuePrompt(bid, txt, false); err == nil {
							queueDraft.Set("")
							queueOpen.Set(false)
						}
					}
					return core.View{
						TestID: "mobile-queue-composer",
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          8,
								Padding:      core.Symmetric(6, 12),
								Background:   p.SidebarBG,
								Borders:      core.Edges{Bottom: 1},
								BorderColors: core.EdgeColors{Bottom: p.Hairline},
								FlexShrink:   core.NoShrink,
							}
						},
						Children: []core.Node{
							core.Input{
								TestID:      "mobile-queue-input",
								Value:       queueDraft.Get,
								AutoFocus:   true,
								Placeholder: store.Strings().QueuePlaceholder,
								OnChange:    func(s string) { queueDraft.Set(s) },
								OnSubmit:    submitQueue,
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										FlexGrow:         1,
										FlexShrink:       core.Shrink(1),
										MinWidth:         core.Pt(0),
										Height:           core.Pt(34),
										Padding:          core.Symmetric(0, 10),
										CornerRadius:     9,
										Background:       p.InputBG,
										BorderWidth:      1,
										BorderColor:      p.Hairline,
										FontSize:         13,
										Color:            p.Text,
										PlaceholderColor: p.TextFaint,
									}
								},
							},
							core.View{
								TestID: "mobile-queue-send",
								OnPress: func(core.PressEvent) {
									submitQueue("")
								},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Height:         core.Pt(34),
										Padding:        core.Symmetric(0, 12),
										CornerRadius:   9,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Background:     p.Accent,
										FlexShrink:     core.NoShrink,
										Cursor:         core.CursorPointer,
										Transition:     motion.FastTransition,
										Active:         motion.PressScale(),
									}
								},
								Children: []core.Node{
									theme.Textf(func() string { return store.Strings().QueueAction }, 12.5, ui.Semibold, func() core.Color { return store.Palette().OnAccent }),
								},
							},
						},
					}
				},
			},
			// Persistent terminal pane slot — only switches when activeBlockID changes
			core.Dynamic(func(cx *core.Scope) core.Node {
				bid := activeBlockID.Get()
				if bid == "" || store.Blocks[bid] == nil {
					p := store.Palette()
					tr := store.Strings()
					return core.View{
						Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12},
						Children: []core.Node{
							core.Text{Content: tr.NoPanes, Style: core.Style{FontSize: 14, Color: p.TextMuted}},
							core.View{
								TestID: "mobile-empty-new-tab",
								OnPress: func(core.PressEvent) {
									cx.PlayHaptic(core.HapticLight)
									store.Dispatch("client.tab.new", nil)
								},
								Style: core.Style{
									Padding:      core.Symmetric(8, 16),
									CornerRadius: 10,
									Background:   p.SurfaceBG,
									BorderWidth:  1,
									BorderColor:  p.Hairline,
									Cursor:       core.CursorPointer,
								},
								Children: []core.Node{
									core.Text{Content: "+ " + tr.NewTab, Style: core.Style{FontSize: 13, FontWeight: ui.Medium, Color: p.Text}},
								},
							},
						},
					}
				}
				return pane.View{
					Store:      store,
					BlockID:    bid,
					ShowHeader: false,
					HideHeader: true,
					IsFocused:  true,
					TestID:     "mobile-terminal-pane",
				}
			}),
		},
	}
}

func (v View) renderSessionsTab(cx *core.Scope) core.Node {
	store := v.Store
	activeOnly := core.NewSignal(cx, false)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		store.Rev.Get()
		onlyActive := activeOnly.Get()
		if onlyActive {
			store.StatusRev.Get()
		}
		p := store.Palette()
		tr := store.Strings()
		activeSessID := store.ActiveSessionID.Get()

		var sections []core.Node
		for sIdx, sess := range store.Sessions {
			sess := sess
			isActiveSess := sess.SessionID == activeSessID

			var tabRows []core.Node
			for wIdx, w := range sess.Windows {
				w := w
				if onlyActive {
					ws := store.WindowStatus(w)
					if ws.State == "" || ws.State == protocol.ProgramStateIdle {
						continue
					}
				}
				isActiveWin := isActiveSess && sess.ActiveWindowID == w.WindowID
				paneCount := 0
				if w.Layout != nil && w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
					paneCount = len(w.Layout.Tiled.Tree.BlockOrder())
				}

				rowStyle := core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					MinHeight:      core.Pt(54),
					Padding:        core.Symmetric(10, 14),
					Cursor:         core.CursorPointer,
					Transition:     motion.FastTransition,
					Active:         &core.Style{Background: p.HoverBG},
				}
				if isActiveWin {
					rowStyle.Background = p.ActiveBG
				}
				if wIdx < len(sess.Windows)-1 {
					rowStyle.Borders = core.Edges{Bottom: 1}
					rowStyle.BorderColors = core.EdgeColors{Bottom: p.Hairline}
				}

				// Keep the pressable row outside StatusRev so background terminal
				// title/dir/agent updates never tear down an in-flight tap or scroll.
				tabRows = append(tabRows, core.View{
					TestID: fmt.Sprintf("mobile-session-%d-tab-%d", sIdx, wIdx),
					OnPress: func(core.PressEvent) {
						cx.PlayHaptic(core.HapticSelection)
						store.SelectWindow(sess.SessionID, w.WindowID)
						store.MobileTab.Set("terminal")
					},
					Style: rowStyle,
					Children: []core.Node{
						core.Dynamic(func(cx *core.Scope) core.Node {
							store.StatusRev.Get()
							ws := store.WindowStatus(w)
							hasStatus := store.Settings.Get().ShowTabActivity && ws.State != "" && ws.State != protocol.ProgramStateIdle
							subtitle := ""
							if w.Layout != nil && w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
								order := w.Layout.Tiled.Tree.BlockOrder()
								if blk := store.Blocks[w.Layout.FocusedBlockID]; blk != nil {
									if blk.Status.Message != "" {
										subtitle = blk.Status.Message
									} else if blk.Pwd != "" {
										subtitle = blk.Pwd
									}
								} else if len(order) > 0 {
									if blk := store.Blocks[order[0]]; blk != nil && blk.Pwd != "" {
										subtitle = blk.Pwd
									}
								}
							}

							dotCol := p.TextFaint
							if hasStatus {
								dotCol = p.StatusColor(ws.State)
							} else if isActiveWin {
								dotCol = p.Accent
							}

							var rightNodes []core.Node
							if hasStatus {
								sc := p.StatusColor(ws.State)
								rightNodes = append(rightNodes, core.View{
									TestID: fmt.Sprintf("mobile-session-status-%s", ws.State),
									Style: core.Style{
										Padding:      core.Symmetric(3, 8),
										CornerRadius: 10,
										Background:   theme.WithAlpha(sc, 0.16),
									},
									Children: []core.Node{
										core.Text{
											Content:  compactAgentStatusLabel(store, ws),
											MaxLines: 1,
											Style:    core.Style{FontSize: 10.5, FontWeight: ui.Bold, Color: sc},
										},
									},
								})
							}
							if paneCount > 1 {
								rightNodes = append(rightNodes, core.View{
									Style: core.Style{
										Padding:      core.Symmetric(2, 7),
										CornerRadius: 8,
										Background:   p.InputBG,
									},
									Children: []core.Node{
										core.Text{
											Content: fmt.Sprintf("%d", paneCount),
											Style:   core.Style{FontSize: 11, FontWeight: ui.Medium, Color: p.TextMuted, FontVariant: core.FontTabularNums},
										},
									},
								})
							}
							if len(sess.Windows) > 1 {
								rightNodes = append(rightNodes, core.View{
									TestID: fmt.Sprintf("mobile-session-%d-tab-%d-close", sIdx, wIdx),
									Label:  tr.Close,
									OnPress: func(core.PressEvent) {
										cx.PlayHaptic(core.HapticLight)
										store.SelectWindow(sess.SessionID, w.WindowID)
										store.Dispatch("client.tab.close", map[string]any{"window_id": w.WindowID})
									},
									Style: core.Style{
										Width:          core.Pt(32),
										Height:         core.Pt(32),
										CornerRadius:   8,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
									},
									Children: []core.Node{
										theme.Icon(lucide.X, 15, theme.Fixed(p.TextFaint)),
									},
								})
							}
							rightNodes = append(rightNodes, theme.Icon(lucide.ChevronRight, 16, theme.Fixed(p.TextFaint)))

							labelCol := []core.Node{
								core.Text{
									Content:  w.Label,
									MaxLines: 1,
									Style:    core.Style{FontSize: 15, FontWeight: ui.Medium, Color: p.Text},
								},
							}
							if subtitle != "" {
								labelCol = append(labelCol, core.Text{
									Content:  subtitle,
									MaxLines: 1,
									Style:    core.Style{FontSize: 12, Color: p.TextMuted},
								})
							}

							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, FlexGrow: 1, MinWidth: core.Pt(0), Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexGrow: 1, MinWidth: core.Pt(0)},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Width:          core.Pt(30),
													Height:         core.Pt(30),
													CornerRadius:   15,
													Background:     theme.WithAlpha(dotCol, 0.16),
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													FlexShrink:     core.NoShrink,
												},
												Children: []core.Node{
													theme.Icon(lucide.Terminal, 14, theme.Fixed(dotCol)),
												},
											},
											core.View{
												Style:    core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
												Children: labelCol,
											},
										},
									},
									core.View{
										Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink},
										Children: rightNodes,
									},
								},
							}
						}),
					},
				})
			}

			if len(tabRows) == 0 {
				continue
			}

			// Native inset-grouped section: uppercase header + rounded list card
			sessHeaderRight := []core.Node{
				core.Text{
					Content: fmt.Sprintf("%d", len(tabRows)),
					Style:   core.Style{FontSize: 12, Color: p.TextFaint, FontVariant: core.FontTabularNums},
				},
			}
			if len(store.Sessions) > 1 {
				sessHeaderRight = append(sessHeaderRight, core.View{
					TestID: fmt.Sprintf("mobile-session-%d-close", sIdx),
					Label:  tr.Close,
					OnPress: func(core.PressEvent) {
						cx.PlayHaptic(core.HapticLight)
						store.Dispatch("session.close", map[string]any{"session_id": sess.SessionID})
					},
					Style: core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 6, Cursor: core.CursorPointer},
					Children: []core.Node{
						theme.Icon(lucide.Trash, 13, theme.Fixed(p.TextFaint)),
					},
				})
			}
			sections = append(sections, core.View{
				TestID: fmt.Sprintf("mobile-session-card-%d", sIdx),
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Padding:        core.Symmetric(0, 6),
						},
						Children: []core.Node{
							core.Text{
								Content:  strings.ToUpper(sess.Label),
								MaxLines: 1,
								Style:    core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.TextFaint},
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: sessHeaderRight,
							},
						},
					},
					core.View{
						Style: core.Style{
							CornerRadius: 14,
							BorderCurve:  core.BorderCurveContinuous,
							Overflow:     core.Hidden,
							Background:   p.SurfaceBG,
							BorderWidth:  1,
							BorderColor:  p.Hairline,
						},
						Children: tabRows,
					},
				},
			})
		}

		sa := cx.Env().SafeArea()
		return core.View{
			Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
			Children: []core.Node{
				// Native mobile large-title header with clean circular touch actions
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Top: sa.Top + 14, Bottom: 12, Left: 18, Right: 16},
						FlexShrink:     core.NoShrink,
					},
					Children: []core.Node{
						core.Text{
							Content: tr.Sessions,
							Style:   core.Style{FontSize: 28, FontWeight: ui.Bold, Color: p.Text},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
							Children: []core.Node{
								core.View{
									TestID: "mobile-sessions-filter",
									OnPress: func(core.PressEvent) {
										cx.PlayHaptic(core.HapticSelection)
										activeOnly.Update(func(v bool) bool { return !v })
									},
									Style: core.Style{
										Height:         core.Pt(34),
										Padding:        core.Symmetric(0, 12),
										CornerRadius:   17,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Background: func() core.Color {
											if onlyActive {
												return p.AccentSoft
											}
											return p.SurfaceBG
										}(),
										BorderWidth: 1,
										BorderColor: func() core.Color {
											if onlyActive {
												return p.Accent
											}
											return p.Border
										}(),
										Cursor: core.CursorPointer,
									},
									Children: []core.Node{
										core.Text{
											Content: func() string {
												if onlyActive {
													return tr.ActiveOnly
												}
												return tr.AllSessions
											}(),
											Style: core.Style{
												FontSize:   12,
												FontWeight: ui.Semibold,
												Color: func() core.Color {
													if onlyActive {
														return p.Accent
													}
													return p.TextMuted
												}(),
											},
										},
									},
								},
								core.View{
									TestID: "mobile-new-session",
									Label:  tr.NewSession,
									OnPress: func(core.PressEvent) {
										cx.PlayHaptic(core.HapticLight)
										store.Dispatch("session.new", nil)
									},
									Style: core.Style{
										Width:          core.Pt(38),
										Height:         core.Pt(38),
										CornerRadius:   19,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Background:     p.SurfaceBG,
										BorderWidth:    1,
										BorderColor:    p.Border,
										Cursor:         core.CursorPointer,
										Transition:     motion.FastTransition,
										Active:         motion.PressScale(),
									},
									Children: []core.Node{
										theme.Icon(lucide.FolderPlus, 18, theme.Fixed(p.Text)),
									},
								},
								core.View{
									TestID: "mobile-new-tab",
									Label:  tr.NewTab,
									OnPress: func(core.PressEvent) {
										cx.PlayHaptic(core.HapticMedium)
										store.Dispatch("client.tab.new", nil)
										store.MobileTab.Set("terminal")
									},
									Style: core.Style{
										Width:          core.Pt(38),
										Height:         core.Pt(38),
										CornerRadius:   19,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Background:     p.Accent,
										Cursor:         core.CursorPointer,
										Transition:     motion.FastTransition,
										Active:         motion.PressScale(),
									},
									Children: []core.Node{
										theme.Icon(lucide.Plus, 20, theme.Fixed(p.OnAccent)),
									},
								},
							},
						},
					},
				},
				// Scrollable inset-grouped session list
				core.Scroll{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Padding: core.Edges{Top: 4, Left: 16, Right: 16, Bottom: 24}},
					Children: []core.Node{
						func() core.Node {
							if len(sections) == 0 {
								return core.View{
									TestID: "mobile-sessions-empty",
									Style: core.Style{
										Padding:        core.Symmetric(40, 20),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									},
									Children: []core.Node{
										core.Text{Content: tr.NoActivity, Style: core.Style{FontSize: 13.5, Color: p.TextMuted}},
									},
								}
							}
							return core.View{
								Style:    core.Style{Gap: 20},
								Children: sections,
							}
						}(),
					},
				},
			},
		}
	})
}

func (v View) renderDevicesTab(cx *core.Scope, linkInput, codeInput *core.Signal[string]) core.Node {
	store := v.Store
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := store.Palette()
		tr := store.Strings()
		connStatus := store.ConnectionStatus.Get()
		hostID := store.ConnectedHostID.Get()
		hostName := store.ConnectedHostName.Get()
		remote := store.IsRemoteConnected()
		busy := store.MobilePairBusy.Get()
		pairCode := store.MobilePairCode.Get()
		pairHost := store.MobilePairHost.Get()
		pairErr := store.MobilePairError.Get()
		saved := store.PairedHosts.Get()

		submitManualPair := func() {
			link := strings.TrimSpace(linkInput.Get())
			code := strings.TrimSpace(codeInput.Get())
			lower := strings.ToLower(link)
			if strings.HasPrefix(lower, "weft://") {
				store.StartMobilePairURI(link)
				return
			}
			// Direct ws:// / wss:// connection when no 6-digit pairing code is entered
			// (empty or static bearer token).
			digitsOnly := strings.ReplaceAll(code, "-", "")
			isSixDigit := len(digitsOnly) == 6
			if isSixDigit {
				for _, r := range digitsOnly {
					if r < '0' || r > '9' {
						isSixDigit = false
						break
					}
				}
			}
			if (strings.HasPrefix(lower, "ws://") || strings.HasPrefix(lower, "wss://")) && !isSixDigit {
				go func() {
					if err := store.ConnectRemote(link, code, ""); err == nil {
						store.SavePairedHost(state.SavedPairedHost{
							DeviceID: "direct:" + link,
							Name:     link,
							Endpoint: link,
							Token:    code,
						})
					}
				}()
				return
			}
			store.StartMobilePairCode(link, code)
		}

		var sections []core.Node

		// 1. Live Connected / Connecting banner (only shown when actively connected or connecting)
		if remote || connStatus == "connecting" {
			displayHost := hostName
			if displayHost == "" {
				displayHost = hostID
			}
			dotColor := p.StatusDone
			subText := hostID
			borderCol := theme.WithAlpha(p.StatusDone, 0.45)
			if !remote {
				dotColor = p.StatusWorking
				subText = "Connecting..."
				borderCol = theme.WithAlpha(p.StatusWorking, 0.45)
			}

			bannerChildren := []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						motion.PulseDot{Color: dotColor, Size: 10, Active: true},
						core.View{
							Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.Text{
									Content:  displayHost,
									MaxLines: 1,
									Style:    core.Style{FontSize: 15, FontWeight: ui.Semibold, Color: p.Text},
								},
								core.Text{
									Content:  subText,
									MaxLines: 1,
									Style:    core.Style{FontSize: 12, FontFamily: ui.Mono, Color: p.TextMuted},
								},
							},
						},
					},
				},
			}
			if remote {
				bannerChildren = append(bannerChildren, core.View{
					TestID: "mobile-disconnect",
					Label:  tr.Disconnect,
					OnPress: func(core.PressEvent) {
						cx.PlayHaptic(core.HapticWarning)
						store.DisconnectRemote()
					},
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Gap:            5,
						Height:         core.Pt(36),
						Padding:        core.Symmetric(0, 12),
						CornerRadius:   10,
						BorderCurve:    core.BorderCurveContinuous,
						Background:     theme.WithAlpha(p.StatusError, 0.14),
						Cursor:         core.CursorPointer,
						Transition:     motion.FastTransition,
						Active:         motion.PressScale(),
					},
					Children: []core.Node{
						theme.Icon(lucide.Unplug, 14, theme.Fixed(p.StatusError)),
						core.Text{Content: tr.Disconnect, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold, Color: p.StatusError}},
					},
				})
			}

			sections = append(sections, core.View{
				TestID: "mobile-host-card",
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.All(16),
					CornerRadius:   16,
					BorderCurve:    core.BorderCurveContinuous,
					Background:     p.SurfaceBG,
					BorderWidth:    1,
					BorderColor:    borderCol,
					Gap:            10,
				},
				Children: bannerChildren,
			})
		}

		// 2. Primary Hero CTA: Scan Desktop QR Code (54pt mobile touch height)
		sections = append(sections, core.View{
			TestID: "mobile-scan-qr",
			Label:  tr.ScanQRCode,
			OnPress: func(core.PressEvent) {
				cx.PlayHaptic(core.HapticMedium)
				cx.ScanCode(core.ScanOptions{Kinds: []core.CodeKind{core.CodeQR}}, func(code *core.ScannedCode, err error) {
					if err != nil {
						store.MobilePairError.Set(err.Error())
						return
					}
					if code != nil && strings.TrimSpace(code.Text) != "" {
						cx.PlayHaptic(core.HapticSuccess)
						store.StartMobilePairURI(code.Text)
					}
				})
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Height:         core.Pt(54),
				Gap:            10,
				CornerRadius:   16,
				BorderCurve:    core.BorderCurveContinuous,
				Background:     p.Accent,
				Cursor:         core.CursorPointer,
				Transition:     motion.HoverTransition,
				Active:         motion.PressScale(),
			},
			Children: []core.Node{
				theme.Icon(lucide.QrCode, 20, theme.Fixed(p.OnAccent)),
				core.Text{
					Content: tr.ScanQRCode,
					Style:   core.Style{FontSize: 16, FontWeight: ui.Semibold, Color: p.OnAccent},
				},
			},
		})

		// 3. Live Waiting for Desktop Approval card
		if busy {
			waitChildren := []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9},
					Children: []core.Node{
						motion.PulseDot{Color: p.StatusWorking, Size: 8, Active: true},
						core.Text{
							Content: tr.ConfirmPairing,
							Style:   core.Style{FontSize: 14.5, FontWeight: ui.Semibold, Color: p.Text},
						},
					},
				},
			}
			if pairHost != "" {
				waitChildren = append(waitChildren, core.Text{
					Content: pairHost,
					Style:   core.Style{FontSize: 12, FontFamily: ui.Mono, Color: p.TextMuted},
				})
			}
			if pairCode != "" {
				waitChildren = append(waitChildren, core.Text{
					TestID:  "mobile-pair-waiting-code",
					Content: pairCode,
					Style: core.Style{
						FontSize:      30,
						FontWeight:    ui.Bold,
						FontFamily:    ui.Mono,
						LetterSpacing: 4,
						Color:         p.Accent,
					},
				})
			}
			waitChildren = append(waitChildren, core.View{
				TestID: "mobile-pair-cancel",
				Label:  tr.Close,
				OnPress: func(core.PressEvent) {
					cx.PlayHaptic(core.HapticLight)
					store.CancelMobilePair()
				},
				Style: core.Style{
					Height:         core.Pt(40),
					Padding:        core.Symmetric(0, 22),
					CornerRadius:   12,
					BorderCurve:    core.BorderCurveContinuous,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     p.SurfaceBG,
					BorderWidth:    1,
					BorderColor:    p.Border,
					Cursor:         core.CursorPointer,
					Transition:     motion.FastTransition,
					Active:         motion.PressScale(),
				},
				Children: []core.Node{
					core.Text{Content: tr.Close, Style: core.Style{FontSize: 14, FontWeight: ui.Medium, Color: p.Text}},
				},
			})

			sections = append(sections, core.View{
				TestID: "mobile-pair-waiting",
				Style: core.Style{
					Padding:      core.All(20),
					CornerRadius: 16,
					BorderCurve:  core.BorderCurveContinuous,
					Background:   p.ElevatedBG,
					BorderWidth:  1,
					BorderColor:  p.PaneBorder,
					AlignItems:   core.AlignCenter,
					Gap:          12,
				},
				Children: waitChildren,
			})
		}

		// 4. Pairing error banner
		if pairErr != "" {
			sections = append(sections, core.View{
				TestID: "mobile-pair-error",
				Style: core.Style{
					Padding:      core.Symmetric(12, 14),
					CornerRadius: 14,
					BorderCurve:  core.BorderCurveContinuous,
					Background:   theme.WithAlpha(p.StatusError, 0.14),
					BorderWidth:  1,
					BorderColor:  theme.WithAlpha(p.StatusError, 0.35),
				},
				Children: []core.Node{
					core.Text{
						Content: pairErr,
						Style:   core.Style{FontSize: 13, Color: p.StatusError},
					},
				},
			})
		}

		// 5. Saved Paired Computers (prominently placed BEFORE manual form for 1-tap reconnect)
		var savedListContent core.Node
		if len(saved) == 0 {
			savedListContent = core.View{
				Style: core.Style{
					Padding:      core.Symmetric(22, 16),
					CornerRadius: 14,
					BorderCurve:  core.BorderCurveContinuous,
					Background:   p.SurfaceBG,
					BorderWidth:  1,
					BorderColor:  p.Hairline,
					AlignItems:   core.AlignCenter,
					Gap:          8,
				},
				Children: []core.Node{
					theme.Icon(lucide.Laptop, 24, theme.Fixed(p.TextFaint)),
					core.Text{
						Content: tr.NoPairedDevices,
						Style:   core.Style{FontSize: 13.5, Color: p.TextMuted},
					},
				},
			}
		} else {
			var hostRows []core.Node
			for idx, h := range saved {
				idx, h := idx, h
				isCurrent := remote && hostID == h.Endpoint
				rowStyle := core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					MinHeight:      core.Pt(58),
					Padding:        core.Symmetric(10, 14),
					Gap:            10,
					Cursor:         core.CursorPointer,
					Transition:     motion.FastTransition,
					Active:         &core.Style{Background: p.HoverBG},
				}
				if idx < len(saved)-1 {
					rowStyle.Borders = core.Edges{Bottom: 1}
					rowStyle.BorderColors = core.EdgeColors{Bottom: p.Hairline}
				}
				iconCol := p.Accent
				if isCurrent {
					iconCol = p.StatusDone
				}
				hostRows = append(hostRows, core.View{
					TestID: "mobile-saved-host-" + h.DeviceID,
					OnPress: func(core.PressEvent) {
						cx.PlayHaptic(core.HapticMedium)
						go func() {
							_ = store.ConnectRemote(h.Endpoint, h.Token, h.Name)
						}()
					},
					Style: rowStyle,
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Style: core.Style{
										Width:          core.Pt(34),
										Height:         core.Pt(34),
										CornerRadius:   17,
										Background:     theme.WithAlpha(iconCol, 0.16),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
									},
									Children: []core.Node{
										theme.Icon(lucide.Laptop, 16, theme.Fixed(iconCol)),
									},
								},
								core.View{
									Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
									Children: []core.Node{
										core.Text{Content: h.Name, MaxLines: 1, Style: core.Style{FontSize: 15, FontWeight: ui.Medium, Color: p.Text}},
										core.Text{Content: h.Endpoint, MaxLines: 1, Style: core.Style{FontSize: 12, FontFamily: ui.Mono, Color: p.TextMuted}},
									},
								},
							},
						},
						core.View{
							TestID: "mobile-saved-remove-" + h.DeviceID,
							Label:  tr.Remove,
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticWarning)
								store.RemovePairedHost(h.DeviceID)
							},
							Style: core.Style{
								Width:          core.Pt(38),
								Height:         core.Pt(38),
								CornerRadius:   10,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
							},
							Children: []core.Node{
								theme.Icon(lucide.Trash, 16, theme.Fixed(p.TextFaint)),
							},
						},
					},
				})
			}
			savedListContent = core.View{
				Style: core.Style{
					CornerRadius: 14,
					BorderCurve:  core.BorderCurveContinuous,
					Overflow:     core.Hidden,
					Background:   p.SurfaceBG,
					BorderWidth:  1,
					BorderColor:  p.Hairline,
				},
				Children: hostRows,
			}
		}

		sections = append(sections, core.View{
			Style: core.Style{Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(0, 6)},
					Children: []core.Node{
						core.Text{
							Content:  strings.ToUpper(tr.PairedDevices),
							MaxLines: 1,
							Style:    core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.TextFaint},
						},
						core.Text{
							Content: fmt.Sprintf("%d", len(saved)),
							Style:   core.Style{FontSize: 12, Color: p.TextFaint, FontVariant: core.FontTabularNums},
						},
					},
				},
				savedListContent,
			},
		})

		// 6. Manual Pairing inset-grouped form
		sections = append(sections, core.View{
			Style: core.Style{Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{Padding: core.Edges{Left: 6}},
					Children: []core.Node{
						core.Text{
							Content:  strings.ToUpper(tr.PairManually),
							MaxLines: 1,
							Style:    core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: p.TextFaint},
						},
					},
				},
				core.View{
					TestID: "mobile-pair-manual-card",
					Style: core.Style{
						CornerRadius: 14,
						BorderCurve:  core.BorderCurveContinuous,
						Overflow:     core.Hidden,
						Background:   p.SurfaceBG,
						BorderWidth:  1,
						BorderColor:  p.Hairline,
					},
					Children: []core.Node{
						mobileGroupedInput(p, "mobile-pair-link", tr.EnterLinkOrHost, linkInput.Get, linkInput.Set, submitManualPair, true),
						mobileGroupedInput(p, "mobile-pair-code", tr.EnterSixDigitCode, codeInput.Get, codeInput.Set, submitManualPair, true),
						core.View{
							TestID: "mobile-pair-submit",
							Label:  tr.Connect,
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticMedium)
								submitManualPair()
							},
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Gap:            8,
								Height:         core.Pt(50),
								Cursor:         core.CursorPointer,
								Transition:     motion.FastTransition,
								Active:         &core.Style{Background: p.HoverBG},
							},
							Children: []core.Node{
								theme.Icon(lucide.Plug, 16, theme.Fixed(p.Accent)),
								core.Text{
									Content: tr.Connect,
									Style:   core.Style{FontSize: 15, FontWeight: ui.Semibold, Color: p.Accent},
								},
							},
						},
					},
				},
			},
		})

		sa := cx.Env().SafeArea()
		return core.View{
			Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
			Children: []core.Node{
				// Native mobile large-title header
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Top: sa.Top + 14, Bottom: 12, Left: 18, Right: 16},
						FlexShrink:     core.NoShrink,
					},
					Children: []core.Node{
						core.Text{
							Content: tr.MobileTabDevices,
							Style:   core.Style{FontSize: 28, FontWeight: ui.Bold, Color: p.Text},
						},
						core.View{
							TestID: "mobile-open-settings",
							Label:  tr.Settings,
							OnPress: func(core.PressEvent) {
								cx.PlayHaptic(core.HapticLight)
								store.Dispatch("client.settings", nil)
							},
							Style: core.Style{
								Width:          core.Pt(40),
								Height:         core.Pt(40),
								CornerRadius:   20,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     p.SurfaceBG,
								BorderWidth:    1,
								BorderColor:    p.Hairline,
								Cursor:         core.CursorPointer,
								Transition:     motion.FastTransition,
								Active:         motion.PressScale(),
							},
							Children: []core.Node{
								theme.Icon(lucide.Settings, 18, theme.Fixed(p.Text)),
							},
						},
					},
				},
				// Scrollable content
				core.Scroll{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Padding: core.Edges{Top: 4, Left: 16, Right: 16, Bottom: 28}},
					Children: []core.Node{
						core.View{
							Style:    core.Style{Gap: 20},
							Children: sections,
						},
					},
				},
			},
		}
	})
}

func mobileGroupedInput(p theme.ChromePalette, testID, placeholder string, value func() string, onChange func(string), onSubmit func(), divider bool) core.Node {
	s := core.Style{
		Direction:  core.Row,
		AlignItems: core.AlignCenter,
		Height:     core.Pt(50),
		Padding:    core.Symmetric(0, 14),
	}
	if divider {
		s.Borders = core.Edges{Bottom: 1}
		s.BorderColors = core.EdgeColors{Bottom: p.Hairline}
	}
	return core.View{
		Style: s,
		Children: []core.Node{
			core.Input{
				TestID:      testID,
				Placeholder: placeholder,
				Value:       value,
				OnChange:    onChange,
				OnSubmit:    func(string) { onSubmit() },
				Style: core.Style{
					FlexGrow:         1,
					Height:           core.Pt(44),
					FontSize:         15,
					Color:            p.Text,
					PlaceholderColor: p.TextFaint,
				},
			},
		},
	}
}

func (v View) renderBottomBar(cx *core.Scope) core.Node {
	store := v.Store

	tabBtn := func(id, testID string, icon func() *core.SVG, label func() string, showConnectedDot bool) core.Node {
		return core.View{
			TestID: testID,
			OnPress: func(core.PressEvent) {
				cx.PlayHaptic(core.HapticSelection)
				store.MobileTab.Set(id)
			},
			Style: core.Style{
				FlexGrow:       1,
				Height:         core.Pt(54),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            3,
				Cursor:         core.CursorPointer,
				Transition:     motion.FastTransition,
				Active:         motion.PressScale(),
			},
			Children: []core.Node{
				// Native mobile pill-highlighted icon container (no desktop/web top border bar)
				core.View{
					StyleFunc: func() core.Style {
						p := store.Palette()
						bg := core.RGBA(0, 0)
						if store.MobileTab.Get() == id {
							bg = p.AccentSoft
						}
						return core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            4,
							Width:          core.Pt(56),
							Height:         core.Pt(30),
							CornerRadius:   15,
							Background:     bg,
							Transition:     motion.FastTransition,
						}
					},
					Children: []core.Node{
						theme.Icon(icon, 19, func() core.Color {
							p := store.Palette()
							if store.MobileTab.Get() == id {
								return p.Accent
							}
							return p.TextMuted
						}),
						core.Show{
							When: func() bool {
								store.ConnectionStatus.Get()
								return showConnectedDot && store.IsRemoteConnected()
							},
							Then: func(*core.Scope) core.Node {
								return core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:        core.Pt(6),
											Height:       core.Pt(6),
											CornerRadius: 3,
											Background:   store.Palette().StatusDone,
										}
									},
								}
							},
						},
					},
				},
				theme.Textf(label, 11, ui.Medium, func() core.Color {
					p := store.Palette()
					if store.MobileTab.Get() == id {
						return p.Accent
					}
					return p.TextMuted
				}),
			},
		}
	}

	return core.View{
		TestID: "mobile-tabbar",
		StyleFunc: func() core.Style {
			p := store.Palette()
			sa := cx.Env().SafeArea()
			return core.Style{
				Direction:       core.Row,
				AlignItems:      core.AlignStart,
				Height:          core.Pt(58 + sa.Bottom),
				Padding:         core.Edges{Top: 4, Bottom: sa.Bottom},
				Background:      p.GlassBG,
				BackdropFilters: []core.Filter{core.Blur(24)},
				GlassEffect:     core.GlassRegular,
				Borders:         core.Edges{Top: 1},
				BorderColors:    core.EdgeColors{Top: p.Hairline},
				FlexShrink:      core.NoShrink,
			}
		},
		Children: []core.Node{
			tabBtn("terminal", "mobile-tab-terminal", lucide.Terminal, func() string { return store.Strings().MobileTabTerminal }, false),
			tabBtn("sessions", "mobile-tab-sessions", lucide.Layers, func() string { return store.Strings().MobileTabSessions }, false),
			menu.Only(store, state.ActionHosts, tabBtn("devices", "mobile-tab-devices", lucide.Smartphone, func() string { return store.Strings().MobileTabDevices }, true)),
		},
	}
}

func compactAgentStatusLabel(store *state.Store, st protocol.ProgramStatus) string {
	stateStr := shortStatusName(store, st.State)
	brand := strings.TrimSpace(st.Label)
	switch brand {
	case "Claude Code":
		brand = "Claude"
	case "Gemini CLI":
		brand = "Gemini"
	case "Cursor Agent":
		brand = "Cursor"
	}
	if brand != "" {
		return brand + " · " + stateStr
	}
	return stateStr
}

func shortStatusName(store *state.Store, st string) string {
	tr := store.Strings()
	switch st {
	case protocol.ProgramStateWorking:
		return tr.StatusWorking
	case protocol.ProgramStateBlocked:
		return tr.StatusBlocked
	case protocol.ProgramStateError:
		return tr.StatusError
	case protocol.ProgramStateDone:
		return tr.StatusDone
	default:
		return tr.StatusIdle
	}
}
