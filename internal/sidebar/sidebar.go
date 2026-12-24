package sidebar

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/menu"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// View renders the Rex-inspired vertical-tab sidebar:
// uncluttered traffic-light clearance, quiet session groups, full-capsule tab pills
// with circular icon badges and inline ellipsis menus, and a whisper-quiet bottom icon strip.
type View struct {
	Store    *state.Store
	Overlay  bool
	Vibrancy bool
}

func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	var lastTabTapID string
	var lastTabTapAt time.Time
	var lastSessTapID string
	var lastSessTapAt time.Time

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		if store.RenamingWindowID.Get() != "" {
			store.RenamingWindowID.Set("")
		}
		if store.RenamingSessionID.Get() != "" {
			store.RenamingSessionID.Set("")
		}
	})

	var drawerMotion *core.Motion
	var scrimMotion *core.Motion
	if v.Overlay {
		scrimMotion = core.NewMotion(cx, &motion.ScrimEnter)
		scrimMotion.Exit(motion.ScrimExit)
		drawerMotion = core.NewMotion(cx, &motion.DrawerLeftEnter)
		drawerMotion.Exit(motion.DrawerLeftExit)
	}

	panel := core.View{
		TestID: "sidebar",
		StyleFunc: func() core.Style {
			p := store.Palette()
			w := store.SidebarWidth.Get()
			if w < 180 {
				w = 224
			}
			bg := p.SidebarBG
			if v.Vibrancy && !v.Overlay {
				// Rich charcoal tint over native macOS vibrancy so the sidebar maintains
				// crisp contrast beside the full-bleed terminal without turning muddy grey.
				if p.Dark {
					bg = theme.WithAlpha(p.SidebarBG, 0.88)
				} else {
					bg = theme.WithAlpha(p.SidebarBG, 0.62)
				}
			}
			s := core.Style{
				Width:      core.Pt(core.Points(w)),
				Height:     core.Pct(100),
				FlexShrink: core.NoShrink,
				Background: bg,
			}
			if v.Overlay {
				s.Position = core.Absolute
				s.Left = core.Pt(0)
				s.Top = core.Pt(0)
				s.Bottom = core.Pt(0)
				s.ZIndex = 60
				s.Background = p.GlassBG
				s.BackdropFilters = []core.Filter{core.Blur(30)}
				if !p.Dark {
					s.GlassEffect = core.GlassRegular
				}
				s.Shadows = motion.ModalShadows(p.Dark)
				if drawerMotion != nil {
					s.Animated = drawerMotion.Style()
				}
			}
			return s
		},
		Children: []core.Node{
			v.renderTopBar(cx),
			core.Scroll{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinHeight:  core.Pt(0),
					Padding:    core.Edges{Top: 2, Bottom: 8, Left: 8, Right: 8},
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						store.Rev.Get()
						renaming := store.RenamingWindowID.Get() != "" || store.RenamingSessionID.Get() != ""
						if !renaming {
							store.StatusRev.Get()
						}
						if store.SidebarTab.Get() == state.SidebarActivity {
							return v.renderActivityList(cx)
						}
						return v.renderSessionTree(cx, &lastTabTapID, &lastTabTapAt, &lastSessTapID, &lastSessTapAt)
					}),
				},
			},
			v.renderFooter(cx),
		},
	}

	if v.Overlay {
		return core.View{
			TestID: "sidebar-drawer-backdrop",
			Style: core.Style{
				Position: core.Absolute,
				Left:     core.Pt(0),
				Top:      core.Pt(0),
				Right:    core.Pt(0),
				Bottom:   core.Pt(0),
				ZIndex:   55,
			},
			Children: []core.Node{
				core.View{
					OnPress: func(core.PressEvent) { store.SidebarOpen.Set(false) },
					StyleFunc: func() core.Style {
						s := core.Style{
							Position:        core.Absolute,
							Left:            core.Pt(0),
							Top:             core.Pt(0),
							Right:           core.Pt(0),
							Bottom:          core.Pt(0),
							Background:      store.Palette().ModalScrim,
							BackdropFilters: []core.Filter{core.Blur(8)},
						}
						if scrimMotion != nil {
							s.Animated = scrimMotion.Style()
						}
						return s
					},
				},
				panel,
			},
		}
	}
	return panel
}

// renderTopBar reserves clean space for macOS traffic lights and places only two
// quiet hover-faded controls (New Tab + Collapse Sidebar) on the far right.
func (v View) renderTopBar(cx *core.Scope) core.Node {
	store := v.Store
	return core.View{
		TestID:  "sidebar-host-header",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		StyleFunc: func() core.Style {
			leftPad := core.Points(12)
			if desktop.IsAvailable(cx) && !v.Overlay {
				if tb := desktop.TitleBar(cx); tb.Left > 0 {
					leftPad = tb.Left + 8
				}
			}
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyEnd,
				Height:         core.Pt(40),
				Padding:        core.Edges{Left: leftPad, Right: 8},
				FlexShrink:     core.NoShrink,
			}
		},
		Children: []core.Node{
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					quietIconBtn(store, lucide.Plus, store.Strings().NewTab, "toolbar-new-tab", nil, func() {
						store.Dispatch("client.tab.new", nil)
					}),
					quietIconBtn(store, lucide.PanelLeft, store.Strings().ToggleSidebar, "toolbar-sidebar-toggle", nil, func() {
						store.Dispatch("client.sidebar.toggle", nil)
					}),
				},
			},
		},
	}
}

func (v View) renderSessionTree(cx *core.Scope, lastTapID *string, lastTapAt *time.Time, lastSessTapID *string, lastSessTapAt *time.Time) core.Node {
	store := v.Store
	activeSessID := store.ActiveSessionID.Get()
	p := store.Palette()

	var nodes []core.Node
	for sIdx, sess := range store.Sessions {
		sess := sess
		isActiveSess := sess.SessionID == activeSessID
		collapsed := store.CollapsedSessions[sess.SessionID]

		openSessionMenu := func(pos core.Point) {
			if !desktop.IsAvailable(cx) {
				return
			}
			tr := store.Strings()
			items := []desktop.MenuItem{
				{Label: tr.NewTab, Shortcut: "mod+t", OnSelect: func() {
					store.SelectSession(sess.SessionID)
					store.Dispatch("client.tab.new", nil)
				}},
				{Label: tr.Rename, OnSelect: func() {
					store.SelectSession(sess.SessionID)
					store.RenamingSessionID.Set(sess.SessionID)
				}},
				{Label: func() string {
					if collapsed {
						return tr.Expand
					}
					return tr.Collapse
				}(), OnSelect: func() {
					store.ToggleSessionCollapsed(sess.SessionID)
				}},
			}
			if len(store.Sessions) > 1 {
				items = append(items,
					desktop.MenuItem{Separator: true},
					desktop.MenuItem{Label: tr.Close, OnSelect: func() {
						store.Dispatch("session.close", map[string]any{"session_id": sess.SessionID})
					}},
				)
			}
			desktop.PopupMenu(cx, items, pos, nil)
		}

		// Quiet session section header with collapse chevron, double-click inline rename, and context menu
		topMargin := core.Points(2)
		if sIdx > 0 {
			topMargin = 12
		}
		chevIcon := lucide.ChevronDown
		if collapsed {
			chevIcon = lucide.ChevronRight
		}
		var sessLabelNode core.Node
		if store.RenamingSessionID.Get() == sess.SessionID {
			sessRenameBuf := core.NewSignal(cx, sess.Label)
			sessLabelNode = core.Input{
				TestID:    "session-rename-input",
				AutoFocus: true,
				Value:     sessRenameBuf.Get,
				OnChange:  sessRenameBuf.Set,
				OnSubmit: func(text string) {
					store.Dispatch("session.rename", map[string]any{"session_id": sess.SessionID, "label": text})
					store.RenamingSessionID.Set("")
				},
				OnBlur: func() {
					if store.RenamingSessionID.Get() == sess.SessionID {
						store.Dispatch("session.rename", map[string]any{"session_id": sess.SessionID, "label": sessRenameBuf.Get()})
						store.RenamingSessionID.Set("")
					}
				},
				Style: core.Style{FlexGrow: 1, Height: core.Pt(20), FontSize: 11, Color: p.Text},
			}
		} else {
			labelColor := p.TextFaint
			if isActiveSess {
				labelColor = p.TextMuted
			}
			sessLabelNode = core.Text{
				Content:  sess.Label,
				MaxLines: 1,
				Style: core.Style{
					FontSize:      11,
					FontWeight:    ui.Medium,
					LetterSpacing: 0.1,
					Color:         labelColor,
					FlexShrink:    core.Shrink(1),
				},
			}
		}

		sessLeft := []core.Node{
			core.View{
				TestID: fmt.Sprintf("sidebar-session-%d-collapse", sIdx),
				OnPress: func(core.PressEvent) {
					store.ToggleSessionCollapsed(sess.SessionID)
				},
				Style: core.Style{
					Width:          core.Pt(16),
					Height:         core.Pt(16),
					CornerRadius:   4,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Opacity:        core.Alpha(0.55),
					Cursor:         core.CursorPointer,
					Transition:     motion.FastTransition,
					Hover:          &core.Style{Background: p.HoverBG, Opacity: core.Alpha(1)},
				},
				Children: []core.Node{
					theme.Icon(chevIcon, 10.5, theme.Fixed(p.TextFaint)),
				},
			},
			sessLabelNode,
		}
		if collapsed {
			sessLeft = append(sessLeft, core.Text{
				Content: fmt.Sprintf("%d", len(sess.Windows)),
				Style:   core.Style{FontSize: 10, Color: p.TextFaint, FontVariant: core.FontTabularNums},
			})
		}

		nodes = append(nodes, core.View{
			TestID: fmt.Sprintf("sidebar-session-%d", sIdx),
			OnPress: func(core.PressEvent) {
				now := time.Now()
				if !v.Overlay && *lastSessTapID == sess.SessionID && now.Sub(*lastSessTapAt) < 350*time.Millisecond {
					*lastSessTapID = ""
					*lastSessTapAt = time.Time{}
					store.RenamingSessionID.Set(sess.SessionID)
					return
				}
				*lastSessTapID = sess.SessionID
				*lastSessTapAt = now
				store.SelectSession(sess.SessionID)
			},
			OnContextMenu: func(ev core.ContextMenuEvent) {
				openSessionMenu(ev.PagePosition)
			},
			OnPan: func(ev core.PanEvent) {
				if ev.Phase != core.GestureEnded || len(store.Sessions) < 2 {
					return
				}
				steps := int(ev.Translation.Y / 28)
				if steps != 0 {
					target := sIdx + steps
					if target < 0 {
						target = 0
					}
					if target >= len(store.Sessions) {
						target = len(store.Sessions) - 1
					}
					if target != sIdx {
						store.MoveSession(sIdx, target)
					}
				}
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Height:         core.Pt(24),
				Padding:        core.Edges{Left: 4, Right: 6},
				Margin:         core.Edges{Top: topMargin, Bottom: 4},
				CornerRadius:   6,
				Cursor:         core.CursorPointer,
			},
			Children: []core.Node{
				core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: sessLeft,
				},
				core.View{
					TestID: fmt.Sprintf("sidebar-session-%d-new-tab", sIdx),
					Label:  store.Strings().NewTab,
					OnPress: func(core.PressEvent) {
						store.SelectSession(sess.SessionID)
						store.Dispatch("client.tab.new", nil)
					},
					Style: core.Style{
						Width:          core.Pt(18),
						Height:         core.Pt(18),
						CornerRadius:   5,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Opacity:        core.Alpha(0.35),
						Cursor:         core.CursorPointer,
						Transition:     motion.FastTransition,
						Hover:          &core.Style{Background: p.HoverBG, Opacity: core.Alpha(1)},
					},
					Children: []core.Node{
						theme.Icon(lucide.Plus, 11.5, theme.Fixed(p.TextMuted)),
					},
				},
			},
		})

		if collapsed {
			continue
		}

		// Rex-style full-capsule vertical tab pills
		showActivity := store.Settings.Get().ShowTabActivity
		for wIdx, w := range sess.Windows {
			w := w
			isActiveWin := isActiveSess && sess.ActiveWindowID == w.WindowID
			ws := store.WindowStatus(w)
			hasStatus := showActivity && ws.State != "" && ws.State != protocol.ProgramStateIdle
			pulsing := ws.State == protocol.ProgramStateWorking || ws.State == protocol.ProgramStateBlocked
			paneCount := 0
			if w.Layout != nil && w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
				paneCount = len(w.Layout.Tiled.Tree.BlockOrder())
			}

			tabTestID := fmt.Sprintf("sidebar-tab-%d-%d", sIdx, wIdx)
			if isActiveSess {
				tabTestID = fmt.Sprintf("tab-%d", wIdx)
			}

			openTabMenu := func(pos core.Point) {
				if !desktop.IsAvailable(cx) {
					return
				}
				tr := store.Strings()
				tagItems := []desktop.MenuItem{
					{Label: tr.ColorNone, Checked: w.ColorTag == "", OnSelect: func() {
						store.Dispatch("client.tab.color", map[string]any{"window_id": w.WindowID, "color": ""})
					}},
				}
				colorLabels := []struct{ key, label string }{
					{"blue", tr.ColorBlue},
					{"purple", tr.ColorPurple},
					{"green", tr.ColorGreen},
					{"amber", tr.ColorAmber},
					{"rose", tr.ColorRose},
					{"cyan", tr.ColorCyan},
				}
				for _, c := range colorLabels {
					cname := c.key
					tagItems = append(tagItems, desktop.MenuItem{
						Label:   c.label,
						Checked: w.ColorTag == cname,
						OnSelect: func() {
							store.Dispatch("client.tab.color", map[string]any{"window_id": w.WindowID, "color": cname})
						},
					})
				}
				desktop.PopupMenu(cx, []desktop.MenuItem{
					{Label: tr.Rename, Shortcut: "mod+r", OnSelect: func() {
						store.SelectWindow(sess.SessionID, w.WindowID)
						store.RenamingWindowID.Set(w.WindowID)
					}},
					{Label: tr.DuplicateTab, OnSelect: func() {
						store.SelectWindow(sess.SessionID, w.WindowID)
						store.Dispatch("client.tab.duplicate", map[string]any{"window_id": w.WindowID})
					}},
					{Label: tr.TabColor, Items: tagItems},
					{Separator: true},
					{Label: tr.SplitRight, Shortcut: "mod+d", OnSelect: func() {
						store.SelectWindow(sess.SessionID, w.WindowID)
						store.Dispatch("pane.split", map[string]any{"direction": "right"})
					}},
					{Label: tr.SplitDown, Shortcut: "shift+mod+d", OnSelect: func() {
						store.SelectWindow(sess.SessionID, w.WindowID)
						store.Dispatch("pane.split", map[string]any{"direction": "down"})
					}},
					{Label: tr.BroadcastInput, Checked: w.Broadcast, OnSelect: func() {
						store.SelectWindow(sess.SessionID, w.WindowID)
						store.Dispatch("pane.broadcast.toggle", nil)
					}},
					{Label: tr.Mute, Checked: w.Muted, OnSelect: func() {
						store.Dispatch("client.tab.mute", map[string]any{"window_id": w.WindowID})
					}},
					{Separator: true},
					{Label: tr.Close, Shortcut: "mod+w", OnSelect: func() {
						store.SelectWindow(sess.SessionID, w.WindowID)
						store.Dispatch("client.tab.close", map[string]any{"window_id": w.WindowID})
					}},
				}, pos, nil)
			}

			rowStyle := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Height:         core.Pt(32),
				Padding:        core.Edges{Left: 7, Right: 8},
				Margin:         core.Edges{Bottom: 2},
				CornerRadius:   16,
				BorderCurve:    core.BorderCurveContinuous,
				Cursor:         core.CursorPointer,
				Transition:     motion.HoverTransition,
				Hover:          &core.Style{Background: p.HoverBG},
				Active:         motion.PressScale(),
			}
			if isActiveWin {
				rowStyle.Background = p.ActiveBG
				rowStyle.BorderWidth = 1
				rowStyle.BorderColor = p.Border
			}

			// Circular left icon badge (18x18) echoing Rex's sculptural tab icons
			badgeBG := p.ElevatedBG
			badgeFG := p.TextMuted
			badgeIcon := lucide.Terminal
			if w.ColorTag != "" {
				if tc, ok := theme.TagColor(w.ColorTag); ok {
					badgeBG = theme.WithAlpha(tc, 0.22)
					badgeFG = tc
				}
			}
			if hasStatus {
				sc := p.StatusColor(ws.State)
				badgeBG = theme.WithAlpha(sc, 0.22)
				badgeFG = sc
				switch ws.State {
				case protocol.ProgramStateWorking:
					badgeIcon = lucide.Sparkles
				case protocol.ProgramStateBlocked:
					badgeIcon = lucide.CircleAlert
				case protocol.ProgramStateError:
					badgeIcon = lucide.CircleX
				case protocol.ProgramStateDone:
					badgeIcon = lucide.Check
				}
			} else if isActiveWin && w.ColorTag == "" {
				badgeFG = p.Text
			}

			var rightCluster []core.Node
			if w.Unread {
				rightCluster = append(rightCluster, core.View{
					Style: core.Style{Width: core.Pt(5.5), Height: core.Pt(5.5), CornerRadius: 3, Background: p.Accent},
				})
			}
			if paneCount > 1 {
				rightCluster = append(rightCluster, core.Text{
					Content: fmt.Sprintf("%d", paneCount),
					Style:   core.Style{FontSize: 10, Color: p.TextFaint, FontVariant: core.FontTabularNums},
				})
			}
			if pulsing {
				rightCluster = append(rightCluster, motion.PulseDot{Color: p.StatusColor(ws.State), Size: 5.5, Active: true})
			}
			rightCluster = append(rightCluster, core.View{
				TestID: fmt.Sprintf("tab-%d-menu", wIdx),
				OnPress: func(ev core.PressEvent) {
					openTabMenu(ev.PagePosition)
				},
				Style: core.Style{
					Width:          core.Pt(20),
					Height:         core.Pt(20),
					CornerRadius:   10,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Opacity:        core.Alpha(0.55),
					Transition:     motion.FastTransition,
					Hover:          &core.Style{Background: p.HoverBG, Opacity: core.Alpha(1)},
				},
				Children: []core.Node{
					theme.Icon(lucide.Ellipsis, 13, theme.Fixed(p.TextMuted)),
				},
			})

			var labelNode core.Node
			if store.RenamingWindowID.Get() == w.WindowID {
				renameBuf := core.NewSignal(cx, w.Label)
				labelNode = core.Input{
					TestID:    "tab-rename-input",
					AutoFocus: true,
					Value:     renameBuf.Get,
					OnChange:  renameBuf.Set,
					OnSubmit: func(text string) {
						store.Dispatch("client.tab.rename", map[string]any{"window_id": w.WindowID, "label": text})
						store.RenamingWindowID.Set("")
					},
					OnBlur: func() {
						if store.RenamingWindowID.Get() == w.WindowID {
							store.Dispatch("client.tab.rename", map[string]any{"window_id": w.WindowID, "label": renameBuf.Get()})
							store.RenamingWindowID.Set("")
						}
					},
					Style: core.Style{FlexGrow: 1, Height: core.Pt(22), FontSize: 12.5, Color: p.Text},
				}
			} else {
				fw := ui.Regular
				col := p.TextMuted
				if isActiveWin {
					fw = ui.Medium
					col = p.Text
				}
				labelNode = core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
					Children: func() []core.Node {
						row := []core.Node{
							core.Text{
								Content:  w.Label,
								MaxLines: 1,
								Style:    core.Style{FontSize: 12.5, FontWeight: fw, Color: col},
							},
						}
						// Show compact Git branch + dirty indicator and owning listening port pill.
						if w.Layout != nil {
							if fblk := store.Blocks[w.Layout.FocusedBlockID]; fblk != nil && fblk.GitBranch != "" {
								br := fblk.GitBranch
								if fblk.GitDirty {
									br += " *"
								}
								row = append(row, core.Text{
									Content:  br,
									MaxLines: 1,
									Style:    core.Style{FontSize: 10, FontFamily: "monospace", Color: p.TextFaint},
								})
							}
							if ports := store.ListeningPorts.Get(); len(ports) > 0 {
								for _, pt := range ports {
									if pt.BlockID != "" && w.Layout.FindLayer(pt.BlockID) != nil {
										row = append(row, core.Text{
											TestID:   fmt.Sprintf("sidebar-tab-port-%d", pt.Port),
											Content:  fmt.Sprintf(":%d", pt.Port),
											MaxLines: 1,
											Style:    core.Style{FontSize: 10, FontFamily: "monospace", FontWeight: ui.Medium, Color: p.Accent},
										})
										break
									}
								}
							}
						}
						return row
					}(),
				}
			}

			nodes = append(nodes, core.View{
				TestID: tabTestID,
				OnPress: func(core.PressEvent) {
					now := time.Now()
					if !v.Overlay && isActiveWin && *lastTapID == w.WindowID && now.Sub(*lastTapAt) < 350*time.Millisecond {
						*lastTapID = ""
						*lastTapAt = time.Time{}
						store.RenamingWindowID.Set(w.WindowID)
						return
					}
					*lastTapID = w.WindowID
					*lastTapAt = now
					store.SelectWindow(sess.SessionID, w.WindowID)
					if v.Overlay {
						store.SidebarOpen.Set(false)
					}
				},
				OnPan: func(ev core.PanEvent) {
					if ev.Phase != core.GestureEnded || len(sess.Windows) < 2 {
						return
					}
					steps := int(ev.Translation.Y / 36)
					if steps != 0 {
						target := wIdx + steps
						if target < 0 {
							target = 0
						}
						if target >= len(sess.Windows) {
							target = len(sess.Windows) - 1
						}
						if target != wIdx {
							store.Dispatch("tab.move", map[string]any{"window_id": w.WindowID, "index": target})
						}
					}
				},
				OnContextMenu: func(ev core.ContextMenuEvent) {
					openTabMenu(ev.PagePosition)
				},
				Style: rowStyle,
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(19),
									Height:         core.Pt(19),
									CornerRadius:   9.5,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Background:     badgeBG,
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									theme.Icon(badgeIcon, 10.5, theme.Fixed(badgeFG)),
								},
							},
							labelNode,
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
						Children: rightCluster,
					},
				},
			})
		}
	}

	// Live Listening Ports chips (cmux-style dev server discovery — click to open in built-in Browser split)
	if ports := store.ListeningPorts.Get(); len(ports) > 0 {
		var chips []core.Node
		maxPorts := len(ports)
		if maxPorts > 6 {
			maxPorts = 6
		}
		for _, pt := range ports[:maxPorts] {
			portNum := pt.Port
			proc := pt.Process
			label := fmt.Sprintf(":%d", portNum)
			if proc != "" && len(proc) <= 8 {
				label = fmt.Sprintf(":%d %s", portNum, proc)
			}
			chips = append(chips, core.View{
				TestID: fmt.Sprintf("sidebar-port-%d", portNum),
				OnPress: func(core.PressEvent) {
					title, targetURL := store.PortBrowserTarget(portNum)
					store.OpenSpecialPane("browser", title, targetURL, "")
				},
				Style: core.Style{
					Padding:      core.Symmetric(2, 7),
					CornerRadius: 6,
					Background:   p.SurfaceBG,
					BorderWidth:  1,
					BorderColor:  p.Hairline,
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: p.HoverBG, BorderColor: p.Accent},
				},
				Children: []core.Node{
					core.Text{Content: label, Style: core.Style{FontSize: 10, FontFamily: "monospace", Color: p.Accent}},
				},
			})
		}
		nodes = append(nodes, core.View{
			TestID: "sidebar-listening-ports",
			Style:  core.Style{Margin: core.Edges{Top: 12}, Padding: core.Edges{Left: 4, Right: 4}, Gap: 6},
			Children: []core.Node{
				core.Text{Content: store.Strings().Ports, Style: core.Style{FontSize: 9.5, FontWeight: ui.Semibold, Color: p.TextFaint, LetterSpacing: 0.6}},
				core.View{
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4},
					Children: chips,
				},
			},
		})
	}

	return core.View{Style: core.Style{Gap: 1}, Children: nodes}
}

func (v View) renderActivityList(cx *core.Scope) core.Node {
	store := v.Store
	p := store.Palette()
	tr := store.Strings()
	allItems := store.ActiveItems()
	filterQ := strings.ToLower(strings.TrimSpace(store.SidebarFilter.Get()))
	var items []state.ActivityItem
	for _, it := range allItems {
		if filterQ == "" ||
			strings.Contains(strings.ToLower(it.Block.Title), filterQ) ||
			strings.Contains(strings.ToLower(it.Block.Status.Label), filterQ) ||
			strings.Contains(strings.ToLower(it.Block.Status.Message), filterQ) ||
			strings.Contains(strings.ToLower(it.SessionLabel), filterQ) ||
			strings.Contains(strings.ToLower(it.WindowLabel), filterQ) {
			items = append(items, it)
		}
	}

	sortMode := store.ActivitySort.Get()
	sortLabel := tr.SortBySession
	if sortMode == state.ActivityByPriority {
		sortLabel = tr.SortByPriority
	}

	var nodes []core.Node
	nodes = append(nodes, core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Edges{Left: 8, Right: 4, Top: 2, Bottom: 6},
		},
		Children: []core.Node{
			core.Text{Content: tr.Activity, Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Color: p.TextMuted}},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					core.View{
						TestID: "sidebar-activity-sort",
						OnPress: func(core.PressEvent) {
							if store.ActivitySort.Get() == state.ActivityByPriority {
								store.ActivitySort.Set(state.ActivityBySession)
							} else {
								store.ActivitySort.Set(state.ActivityByPriority)
							}
						},
						Style: core.Style{
							Padding:      core.Symmetric(2, 6),
							CornerRadius: 6,
							Background:   p.InputBG,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: p.HoverBG},
						},
						Children: []core.Node{
							core.Text{Content: sortLabel, Style: core.Style{FontSize: 10, Color: p.TextMuted}},
						},
					},
					core.View{
						TestID: "sidebar-tab-sessions",
						OnPress: func(core.PressEvent) {
							store.SidebarTab.Set(state.SidebarSessions)
						},
						Style: core.Style{
							Padding:      core.Symmetric(2, 7),
							CornerRadius: 6,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: p.HoverBG},
						},
						Children: []core.Node{
							core.Text{Content: tr.Sessions, Style: core.Style{FontSize: 11, Color: p.TextFaint}},
						},
					},
				},
			},
		},
	})
	if len(allItems) > 0 || filterQ != "" {
		nodes = append(nodes, core.View{
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          6,
				Height:       core.Pt(26),
				Padding:      core.Symmetric(0, 8),
				Margin:       core.Edges{Bottom: 6},
				CornerRadius: 7,
				Background:   p.InputBG,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			},
			Children: []core.Node{
				theme.Icon(lucide.Search, 11, theme.Fixed(p.TextFaint)),
				core.Input{
					TestID:      "sidebar-activity-filter",
					Placeholder: tr.FilterHint,
					Value:       store.SidebarFilter.Get,
					OnChange:    store.SidebarFilter.Set,
					Style:       core.Style{FlexGrow: 1, FontSize: 11, Color: p.Text, PlaceholderColor: p.TextFaint},
				},
			},
		})
	}

	for i, it := range items {
		it := it
		sc := p.StatusColor(it.Block.Status.State)
		pulsing := it.Block.Status.State == protocol.ProgramStateWorking || it.Block.Status.State == protocol.ProgramStateBlocked
		primaryTitle := it.Block.Title
		if it.Block.Status.Label != "" {
			primaryTitle = it.Block.Status.Label
		}
		subtitle := it.Block.Status.Message
		if subtitle == "" {
			subtitle = it.SessionLabel + " · " + it.WindowLabel
		} else if it.Block.Status.Label != "" {
			subtitle = subtitle + " · " + it.WindowLabel
		}
		cardChildren := []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							motion.PulseDot{Color: sc, Size: 6, Active: pulsing},
							core.Text{Content: primaryTitle, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, Color: p.Text}},
						},
					},
					core.Text{
						Content: shortStatusName(store, it.Block.Status.State),
						Style:   core.Style{FontSize: 10, FontWeight: ui.Medium, Color: sc},
					},
				},
			},
			core.Text{
				Content:  subtitle,
				MaxLines: 1,
				Style:    core.Style{FontSize: 11, Color: p.TextMuted},
			},
		}
		if it.Block.Status.State == protocol.ProgramStateBlocked && !it.Block.ReadOnly {
			blkID := it.Block.BlockID
			cardChildren = append(cardChildren, core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Margin: core.Edges{Top: 4}},
				Children: []core.Node{
					core.View{
						TestID: fmt.Sprintf("activity-approve-%d", i),
						OnPress: func(core.PressEvent) {
							store.SendQuickReply(blkID, "y\r")
						},
						Style: core.Style{
							Padding:      core.Symmetric(2, 8),
							CornerRadius: 6,
							Background:   theme.WithAlpha(p.StatusDone, 0.16),
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: theme.WithAlpha(p.StatusDone, 0.28)},
						},
						Children: []core.Node{
							core.Text{Content: tr.Approve + " (y)", Style: core.Style{FontSize: 10, FontWeight: ui.Semibold, Color: p.StatusDone}},
						},
					},
					core.View{
						TestID: fmt.Sprintf("activity-deny-%d", i),
						OnPress: func(core.PressEvent) {
							store.SendQuickReply(blkID, "n\r")
						},
						Style: core.Style{
							Padding:      core.Symmetric(2, 8),
							CornerRadius: 6,
							Background:   theme.WithAlpha(p.StatusError, 0.14),
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: theme.WithAlpha(p.StatusError, 0.26)},
						},
						Children: []core.Node{
							core.Text{Content: tr.Deny + " (n)", Style: core.Style{FontSize: 10, FontWeight: ui.Semibold, Color: p.StatusError}},
						},
					},
				},
			})
		}
		nodes = append(nodes, core.View{
			TestID: fmt.Sprintf("activity-item-%d", i),
			OnPress: func(core.PressEvent) {
				store.FocusBlock(it.Block.BlockID)
				if v.Overlay {
					store.SidebarOpen.Set(false)
				}
			},
			Style: core.Style{
				Padding:      core.Symmetric(8, 10),
				Margin:       core.Edges{Bottom: 4},
				CornerRadius: 10,
				BorderCurve:  core.BorderCurveContinuous,
				Background:   p.SurfaceBG,
				Gap:          2,
				Cursor:       core.CursorPointer,
				Transition:   motion.HoverTransition,
				Hover:        &core.Style{Background: p.HoverBG},
				Active:       motion.PressScale(),
			},
			Children: cardChildren,
		})
	}

	if len(items) == 0 {
		nodes = append(nodes, core.View{
			Style: core.Style{Padding: core.All(18), AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.Text{Content: tr.NoActivity, Style: core.Style{FontSize: 12, Color: p.TextFaint}},
			},
		})
	}
	return core.View{Children: nodes}
}

// renderFooter mirrors Rex's ultra-minimal bottom icon strip:
// quiet monochrome icons only, zero text clutter, zero heavy divider.
func (v View) renderFooter(cx *core.Scope) core.Node {
	store := v.Store
	tr := store.Strings()
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Height:         core.Pt(38),
			Padding:        core.Symmetric(0, 10),
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{
			// Bottom-left: Settings + New Session
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					menu.Only(store, "client.settings", quietIconBtn(store, lucide.Settings, tr.Settings, "sidebar-settings", func() bool {
						return store.SettingsOpen.Get()
					}, func() {
						store.Dispatch("client.settings", nil)
					})),
					quietIconBtn(store, lucide.FolderPlus, tr.NewSession, "sidebar-new-session", nil, func() {
						store.Dispatch("session.new", nil)
					}),
				},
			},
			// Bottom-right: Activity, Split, Search/Palette, Pair/Network, Inspector
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					// Activity toggle with subtle count dot when active items exist
					menu.Only(store, "client.sidebar.activity.toggle", core.View{
						TestID: "sidebar-tab-activity",
						Label:  tr.Activity,
						OnPress: func(core.PressEvent) {
							if store.SidebarTab.Get() == state.SidebarActivity {
								store.SidebarTab.Set(state.SidebarSessions)
							} else {
								store.SidebarTab.Set(state.SidebarActivity)
							}
						},
						StyleFunc: func() core.Style {
							p := store.Palette()
							active := store.SidebarTab.Get() == state.SidebarActivity
							bg := core.RGBA(0, 0)
							if active {
								bg = p.ActiveBG
							}
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Gap:            3,
								Height:         core.Pt(26),
								MinWidth:       core.Pt(26),
								Padding:        core.Symmetric(0, 5),
								CornerRadius:   7,
								BorderCurve:    core.BorderCurveContinuous,
								Background:     bg,
								Cursor:         core.CursorPointer,
								Transition:     motion.HoverTransition,
								Hover:          &core.Style{Background: p.HoverBG},
								Active:         motion.PressScale(),
							}
						},
						Children: []core.Node{
							theme.Icon(lucide.Bell, 13.5, func() core.Color {
								p := store.Palette()
								if store.SidebarTab.Get() == state.SidebarActivity {
									return p.Text
								}
								return p.TextFaint
							}),
							core.Dynamic(func(cx *core.Scope) core.Node {
								store.Rev.Get()
								store.StatusRev.Get()
								n := len(store.ActiveItems())
								if n <= 0 {
									return core.Group{}
								}
								return core.Text{
									TestID:  "sidebar-activity-count",
									Content: fmt.Sprintf("%d", n),
									Style:   core.Style{FontSize: 10, FontWeight: ui.Semibold, Color: store.Palette().Accent, FontVariant: core.FontTabularNums},
								}
							}),
						},
					}),
					quietIconBtn(store, lucide.Search, tr.CommandPalette, "toolbar-palette", func() bool {
						return store.PaletteOpen.Get()
					}, func() {
						store.Dispatch("client.palette.toggle", nil)
					}),
					menu.Only(store, "client.pair_device", quietIconBtn(store, lucide.Globe, tr.PairDevice, "tabbar-pair", func() bool {
						return store.PairModalOpen.Get()
					}, func() {
						store.Dispatch("client.pair_device", nil)
					})),
				},
			},
		},
	}
}

func quietIconBtn(store *state.Store, icon func() *core.SVG, label, testID string, active func() bool, onPress func()) core.Node {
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
			isActive := active != nil && active()
			bg := core.RGBA(0, 0)
			if isActive {
				bg = p.ActiveBG
			}
			return core.Style{
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				CornerRadius:   7,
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
	}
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
