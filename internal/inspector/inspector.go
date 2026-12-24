package inspector

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// View renders the Ghostty-inspired Terminal Inspector slide-in right drawer
// showing live grid dimensions, working directory, OSC 7501 status, pane safety controls,
// extracted links/paths, and scrollback export actions.
type View struct {
	Store *state.Store
}

// Render implements core.Node.
func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	queueDraft := core.NewSignal(cx, "")
	drawerMotion := core.NewMotion(cx, &motion.DrawerRightEnter)
	drawerMotion.Exit(motion.DrawerRightExit)

	return core.View{
		TestID: "inspector-drawer",
		StyleFunc: func() core.Style {
			p := store.Palette()
			s := core.Style{
				Width:        core.Pt(292),
				Height:       core.Pct(100),
				FlexShrink:   core.NoShrink,
				Overflow:     core.Hidden,
				Background:   p.SidebarBG,
				Borders:      core.Edges{Left: 1},
				BorderColors: core.EdgeColors{Left: p.Hairline},
				Animated:     drawerMotion.Style(),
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
						Padding:        core.Symmetric(0, 14),
						Borders:        core.Edges{Bottom: 1},
						BorderColors:   core.EdgeColors{Bottom: p.Hairline},
						FlexShrink:     core.NoShrink,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Icon(lucide.PanelRight, 14, func() core.Color { return store.Palette().Accent }),
							theme.Textf(func() string { return store.Strings().Inspector }, 13, ui.Semibold, func() core.Color { return store.Palette().Text }),
						},
					},
					core.View{
						TestID: "inspector-close",
						OnPress: func(core.PressEvent) {
							store.InspectorOpen.Set(false)
						},
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Width:          core.Pt(26),
								Height:         core.Pt(26),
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
							theme.Icon(lucide.X, 13.5, func() core.Color { return store.Palette().TextMuted }),
						},
					},
				},
			},

			// Live body
			core.Scroll{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Padding: core.All(14)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						store.Rev.Get()
						store.StatusRev.Get()
						p := store.Palette()
						tr := store.Strings()
						blk := store.ActiveBlock()
						win := store.ActiveWindow()
						sess := store.ActiveSession()

						if blk == nil {
							return core.Text{Content: tr.NoPanes, Style: core.Style{FontSize: 12, Color: p.TextMuted}}
						}

						cols, rows := 80, 24
						if blk.Terminal != nil {
							c, r := blk.Terminal.Size()
							if c > 0 && r > 0 {
								cols, rows = c, r
							}
						}
						pwd := blk.Pwd
						if pwd == "" {
							pwd = "~"
						}
						statusName := tr.StatusIdle
						statusColor := p.TextMuted
						if blk.Status.State != "" && blk.Status.State != protocol.ProgramStateIdle {
							switch blk.Status.State {
							case protocol.ProgramStateWorking:
								statusName = tr.StatusWorking
							case protocol.ProgramStateBlocked:
								statusName = tr.StatusBlocked
							case protocol.ProgramStateError:
								statusName = tr.StatusError
							case protocol.ProgramStateDone:
								statusName = tr.StatusDone
							default:
								statusName = blk.Status.State
							}
							if blk.Status.Message != "" {
								statusName += " · " + blk.Status.Message
							}
							statusColor = p.StatusColor(blk.Status.State)
						}

						sessLabel := "-"
						if sess != nil {
							sessLabel = sess.Label
						}
						winLabel := "-"
						broadcast := false
						if win != nil {
							winLabel = win.Label
							broadcast = win.Broadcast
						}

						detected := state.ExtractQuickSelectItems(store.ActiveScrollbackText(), 6)

						var linkNodes []core.Node
						if len(detected) == 0 {
							linkNodes = append(linkNodes, core.Text{
								Content: tr.NoQuickSelect,
								Style:   core.Style{FontSize: 11, Color: p.TextFaint},
							})
						} else {
							for _, it := range detected {
								it := it
								linkNodes = append(linkNodes, core.View{
									OnPress: func(core.PressEvent) {
										cx.SetClipboard(it.Text)
										store.Notify(tr.CopiedText)
									},
									Style: core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Gap:            6,
										Padding:        core.Symmetric(5, 8),
										CornerRadius:   7,
										Background:     p.InputBG,
										Cursor:         core.CursorPointer,
										Transition:     motion.FastTransition,
										Hover:          &core.Style{Background: p.HoverBG},
									},
									Children: []core.Node{
										core.Text{
											Content:  it.Text,
											MaxLines: 1,
											Style:    core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.Text, FlexGrow: 1},
										},
										theme.Icon(lucide.Copy, 11, theme.Fixed(p.TextFaint)),
									},
								})
							}
						}

						return core.View{
							Style: core.Style{Gap: 12},
							Children: []core.Node{
								// Live Metadata Card
								sectionCard(p, func() []core.Node {
									rowsNodes := []core.Node{
										metaRow(p, tr.TerminalDimensions, fmt.Sprintf("%d × %d", cols, rows), p.Text),
										metaRow(p, tr.SessionTab, sessLabel+" · "+winLabel, p.Text),
										metaRow(p, tr.HostLabel, store.ConnectedHostName.Get(), p.Accent),
									}
									agentLabel := blk.Status.Label
									if agentLabel == "" {
										agentLabel = blk.Status.ID
									}
									if agentLabel != "" {
										rowsNodes = append(rowsNodes, metaRow(p, tr.AgentLabel, agentLabel, p.Accent))
									}
									if blk.GitBranch != "" {
										branchText := blk.GitBranch
										branchColor := p.Text
										if blk.GitDirty {
											branchText += " *"
											branchColor = p.StatusBlocked
										}
										rowsNodes = append(rowsNodes, metaRow(p, "Git", branchText, branchColor))
									}
									rowsNodes = append(rowsNodes,
										metaRow(p, tr.StatusLabel, statusName, statusColor),
										metaRow(p, tr.PaneIDLabel, blk.BlockID, p.TextMuted),
									)
									if blk.Status.State == protocol.ProgramStateBlocked && !blk.ReadOnly {
										rowsNodes = append(rowsNodes, core.View{
											Style: core.Style{Direction: core.Row, Gap: 6, Margin: core.Edges{Top: 4}},
											Children: []core.Node{
												inspectorBtn(p, lucide.Check, tr.Approve+" (y)", func() {
													store.SendQuickReply(blk.BlockID, "y\r")
												}),
												inspectorBtn(p, lucide.X, tr.Deny+" (n)", func() {
													store.SendQuickReply(blk.BlockID, "n\r")
												}),
												inspectorBtn(p, lucide.CornerDownLeft, "Esc", func() {
													store.SendQuickReply(blk.BlockID, "\x1b")
												}),
											},
										})
									}
									return rowsNodes
								}()),

								// Active Pane Listening Ports (scoped to this block's process tree)
								func() core.Node {
									allPorts := store.ListeningPorts.Get()
									var blockPorts []protocol.PortInfo
									for _, pt := range allPorts {
										if pt.BlockID == blk.BlockID {
											blockPorts = append(blockPorts, pt)
										}
									}
									if len(blockPorts) == 0 {
										return nil
									}
									chips := make([]core.Node, 0, len(blockPorts))
									for _, pt := range blockPorts {
										portNum := pt.Port
										label := fmt.Sprintf(":%d", portNum)
										if pt.Process != "" {
											label = fmt.Sprintf(":%d %s", portNum, pt.Process)
										}
										chips = append(chips, core.View{
											TestID: fmt.Sprintf("inspector-port-%d", portNum),
											OnPress: func(core.PressEvent) {
												title, targetURL := store.PortBrowserTarget(portNum)
												if !store.Allowed("client.browser.open") {
													cx.OpenURL(targetURL, nil)
													return
												}
												store.OpenSpecialPane("browser", title, targetURL, "")
											},
											Style: core.Style{
												Padding:      core.Symmetric(3, 8),
												CornerRadius: 6,
												Background:   p.InputBG,
												BorderWidth:  1,
												BorderColor:  p.Hairline,
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: p.HoverBG, BorderColor: p.Accent},
											},
											Children: []core.Node{
												core.Text{Content: label, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.Accent}},
											},
										})
									}
									return core.View{
										TestID: "inspector-ports-card",
										Children: []core.Node{
											sectionCard(p, []core.Node{
												core.Text{Content: tr.Ports, Style: core.Style{FontSize: 10.5, FontWeight: ui.Semibold, Color: p.TextFaint}},
												core.View{
													Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
													Children: chips,
												},
											}),
										},
									}
								}(),

								// Prompt Queue list (composer is pinned below so live StatusRev updates never drop focus)
								func() core.Node {
									if len(blk.QueuedPrompts) == 0 {
										return nil
									}
									bid := blk.BlockID
									cardChildren := []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
											Children: []core.Node{
												core.Text{Content: fmt.Sprintf("%s (%d)", tr.PromptQueue, len(blk.QueuedPrompts)), Style: core.Style{FontSize: 10.5, FontWeight: ui.Semibold, Color: p.TextFaint}},
												core.View{
													TestID: "inspector-queue-clear",
													OnPress: func(core.PressEvent) {
														store.ClearQueuedPrompts(bid)
													},
													Style: core.Style{Cursor: core.CursorPointer, Padding: core.Symmetric(2, 6), CornerRadius: 5, Hover: &core.Style{Background: p.HoverBG}},
													Children: []core.Node{
														core.Text{Content: tr.Clear, Style: core.Style{FontSize: 10.5, FontWeight: ui.Medium, Color: p.TextMuted}},
													},
												},
											},
										},
									}
									for i, qp := range blk.QueuedPrompts {
										cardChildren = append(cardChildren, core.View{
											TestID: fmt.Sprintf("inspector-queued-item-%d", i),
											Style: core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          6,
												Padding:      core.Symmetric(4, 8),
												CornerRadius: 6,
												Background:   p.InputBG,
											},
											Children: []core.Node{
												core.Text{Content: fmt.Sprintf("%d.", i+1), Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono, Color: p.Accent, FlexShrink: core.NoShrink}},
												core.Text{Content: qp.Text, MaxLines: 1, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: p.Text, FlexGrow: 1, MinWidth: core.Pt(0)}},
											},
										})
									}
									return sectionCard(p, cardChildren)
								}(),

								// Agent Inbox (multi-agent peer messages)
								func() core.Node {
									msgs := store.AgentInbox.Get()
									if len(msgs) == 0 {
										return nil
									}
									inboxChildren := []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
											Children: []core.Node{
												core.Text{Content: fmt.Sprintf("%s (%d)", tr.AgentInbox, len(msgs)), Style: core.Style{FontSize: 10.5, FontWeight: ui.Semibold, Color: p.TextFaint}},
												core.View{
													TestID: "inspector-inbox-clear",
													OnPress: func(core.PressEvent) {
														store.ClearAgentInbox()
													},
													Style: core.Style{Cursor: core.CursorPointer, Padding: core.Symmetric(2, 6), CornerRadius: 5, Hover: &core.Style{Background: p.HoverBG}},
													Children: []core.Node{
														core.Text{Content: tr.Clear, Style: core.Style{FontSize: 10.5, FontWeight: ui.Medium, Color: p.TextMuted}},
													},
												},
											},
										},
									}
									start := len(msgs) - 6
									if start < 0 {
										start = 0
									}
									for i := len(msgs) - 1; i >= start; i-- {
										m := msgs[i]
										sender := m.From
										if sender == "" {
											sender = "agent"
										}
										inboxChildren = append(inboxChildren, core.View{
											Style: core.Style{
												Padding:      core.Symmetric(5, 8),
												Gap:          2,
												CornerRadius: 6,
												Background:   p.InputBG,
											},
											Children: []core.Node{
												core.Text{Content: sender, MaxLines: 1, Style: core.Style{FontSize: 10, FontWeight: ui.Semibold, Color: p.Accent}},
												core.Text{Content: m.Text, MaxLines: 2, Style: core.Style{FontSize: 11, Color: p.Text}},
											},
										})
									}
									return core.View{
										TestID:   "inspector-agent-inbox",
										Children: []core.Node{sectionCard(p, inboxChildren)},
									}
								}(),

								// Working Directory Card with Copy & Reveal
								sectionCard(p, []core.Node{
									core.Text{Content: tr.WorkingDirectory, Style: core.Style{FontSize: 10.5, FontWeight: ui.Semibold, Color: p.TextFaint}},
									core.Text{Content: pwd, MaxLines: 2, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono, Color: p.Text}},
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 6, Margin: core.Edges{Top: 2}},
										Children: []core.Node{
											inspectorBtn(p, lucide.Copy, tr.MenuCopy, func() {
												cx.SetClipboard(pwd)
												store.Notify(tr.CopiedText)
											}),
											inspectorBtn(p, lucide.FolderOpen, tr.RevealInFinder, func() {
												if desktop.IsAvailable(cx) {
													desktop.RevealFile(cx, pwd, nil)
												}
											}),
										},
									},
								}),

								// Safety & Broadcast Controls
								sectionCard(p, []core.Node{
									toggleRow(p, lucide.Lock, tr.ReadOnlyLock, blk.ReadOnly, "inspector-toggle-readonly", func() {
										store.Dispatch("pane.readonly.toggle", map[string]any{"block_id": blk.BlockID})
									}),
									toggleRow(p, lucide.Radio, tr.BroadcastInput, broadcast, "inspector-toggle-broadcast", func() {
										store.Dispatch("pane.broadcast.toggle", nil)
									}),
								}),

								// Scrollback Export Actions
								sectionCard(p, []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 6},
										Children: []core.Node{
											inspectorBtn(p, lucide.ClipboardCopy, tr.CopyScrollback, func() {
												store.Dispatch("pane.scrollback.copy", nil)
											}),
											inspectorBtn(p, lucide.Download, tr.ExportTranscript, func() {
												store.Dispatch("pane.scrollback.export", nil)
											}),
										},
									},
								}),

								// Detected Links & Paths from live scrollback
								sectionCard(p, append([]core.Node{
									core.Text{Content: tr.ExtractedLinks, Style: core.Style{FontSize: 10.5, FontWeight: ui.Semibold, Color: p.TextFaint}},
								}, linkNodes...)),
							},
						}
					}),
				},
			},

			// Stable bottom Prompt Queue composer (never remounted by live StatusRev updates)
			func() core.Node {
				submitQueue := func(raw string) {
					txt := strings.TrimSpace(raw)
					if txt == "" {
						txt = strings.TrimSpace(queueDraft.Get())
					}
					if txt == "" {
						return
					}
					if err := store.QueuePrompt("", txt, false); err == nil {
						queueDraft.Set("")
					}
				}
				return core.View{
					StyleFunc: func() core.Style {
						p := store.Palette()
						return core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          6,
							Padding:      core.Symmetric(10, 14),
							Borders:      core.Edges{Top: 1},
							BorderColors: core.EdgeColors{Top: p.Hairline},
							FlexShrink:   core.NoShrink,
						}
					},
					Children: []core.Node{
						core.Input{
							TestID:      "inspector-queue-input",
							Value:       queueDraft.Get,
							Placeholder: store.Strings().QueuePlaceholder,
							OnChange:    func(s string) { queueDraft.Set(s) },
							OnSubmit:    submitQueue,
							StyleFunc: func() core.Style {
								p := store.Palette()
								return core.Style{
									FlexGrow:         1,
									FlexShrink:       core.Shrink(1),
									MinWidth:         core.Pt(0),
									Height:           core.Pt(28),
									Padding:          core.Symmetric(0, 8),
									CornerRadius:     7,
									Background:       p.InputBG,
									BorderWidth:      1,
									BorderColor:      p.Hairline,
									FontSize:         11.5,
									Color:            p.Text,
									PlaceholderColor: p.TextFaint,
								}
							},
						},
						core.View{
							TestID: "inspector-queue-submit",
							OnPress: func(core.PressEvent) {
								submitQueue("")
							},
							StyleFunc: func() core.Style {
								p := store.Palette()
								return core.Style{
									Height:         core.Pt(28),
									Padding:        core.Symmetric(0, 9),
									CornerRadius:   7,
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
								theme.Icon(lucide.Send, 11.5, func() core.Color { return store.Palette().OnAccent }),
							},
						},
					},
				}
			}(),
		},
	}
}

func sectionCard(p theme.ChromePalette, children []core.Node) core.Node {
	return core.View{
		Style: core.Style{
			Padding:      core.Edges{Top: 2, Bottom: 12},
			Gap:          8,
			Borders:      core.Edges{Bottom: 1},
			BorderColors: core.EdgeColors{Bottom: p.Hairline},
		},
		Children: children,
	}
}

func metaRow(p theme.ChromePalette, label, val string, valColor core.Color) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 10, MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{FontSize: 11, Color: p.TextFaint, FlexShrink: core.NoShrink}},
			core.Text{
				Content:  val,
				MaxLines: 1,
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					TextAlign:  core.TextAlignRight,
					FontSize:   11.5,
					FontFamily: ui.Mono,
					FontWeight: ui.Medium,
					Color:      valColor,
				},
			},
		},
	}
}

func inspectorBtn(p theme.ChromePalette, icon func() *core.SVG, label string, onPress func()) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) {
			if onPress != nil {
				onPress()
			}
		},
		Style: core.Style{
			FlexGrow:       1,
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            5,
			Height:         core.Pt(28),
			Padding:        core.Symmetric(0, 8),
			CornerRadius:   7,
			BorderCurve:    core.BorderCurveContinuous,
			Background:     p.ElevatedBG,
			BorderWidth:    1,
			BorderColor:    p.Border,
			Cursor:         core.CursorPointer,
			Transition:     motion.FastTransition,
			Hover:          &core.Style{Background: p.HoverBG},
			Active:         motion.PressScale(),
		},
		Children: []core.Node{
			theme.Icon(icon, 12, theme.Fixed(p.Accent)),
			core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 11, FontWeight: ui.Medium, Color: p.Text}},
		},
	}
}

func toggleRow(p theme.ChromePalette, icon func() *core.SVG, label string, on bool, testID string, onPress func()) core.Node {
	pillBG := p.InputBG
	pillBorder := p.Hairline
	dotCol := p.TextFaint
	if on {
		pillBG = theme.WithAlpha(p.StatusBlocked, 0.16)
		pillBorder = theme.WithAlpha(p.StatusBlocked, 0.36)
		dotCol = p.StatusBlocked
	}
	return core.View{
		TestID: testID,
		OnPress: func(core.PressEvent) {
			if onPress != nil {
				onPress()
			}
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(6, 9),
			CornerRadius:   8,
			BorderCurve:    core.BorderCurveContinuous,
			Background:     pillBG,
			BorderWidth:    1,
			BorderColor:    pillBorder,
			Cursor:         core.CursorPointer,
			Transition:     motion.FastTransition,
			Active:         motion.PressScale(),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7},
				Children: []core.Node{
					theme.Icon(icon, 13, theme.Fixed(dotCol)),
					core.Text{Content: label, Style: core.Style{FontSize: 11.5, FontWeight: ui.Medium, Color: p.Text}},
				},
			},
			motion.PulseDot{Color: dotCol, Size: 7, Active: on},
		},
	}
}
