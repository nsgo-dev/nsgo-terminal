package app

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/inspector"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/keyengine"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/mobileui"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/motion"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/pairing"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/palette"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/quickselect"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/settings"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/sidebar"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/snippets"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/state"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/statusbar"
	"github.com/nsgo-dev/weft-app/apps/terminal/internal/workspace"
)

const sidebarSlideDuration = 240 * time.Millisecond

// NewRoot returns an NSGo root view function configured with opts.
// If onStore is non-nil, it receives the created *state.Store (useful for tests).
func NewRoot(opts state.Options, onStore func(*state.Store)) func(cx *core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		winOpts := opts
		if winOpts.OnNewWindow == nil {
			winOpts.OnNewWindow = func() {
				desktop.OpenWindow(cx, desktop.WindowOptions{
					Title:  "Weft",
					Width:  1280,
					Height: 800,
				}, NewRoot(opts, nil))
			}
		}

		store := state.NewStore(cx, winOpts)
		if onStore != nil {
			onStore(store)
		}

		// Handle weft://pair?... deep links (e.g. from mobile camera QR scans).
		cx.OnOpenLinks(func(links []string) {
			for _, l := range links {
				store.HandleOpenLink(l)
			}
		})

		// Handle files opened via Finder/Dock into built-in Markdown/File viewer split panes.
		desktop.OnOpenFiles(cx, func(paths []string) {
			store.OpenLocalFiles(paths)
		})

		// Sync AppKit/UIKit native window appearance (so WindowMaterialSidebar & GlassEffect match Weft's theme).
		cx.Effect(func() {
			scheme := store.Settings.Get().ColorScheme
			switch scheme {
			case "dark":
				cx.SetAppearance(core.AppearanceDark)
			case "light":
				cx.SetAppearance(core.AppearanceLight)
			default:
				cx.SetAppearance(core.AppearanceSystem)
			}
		})

		// Sync initial appearance, native macOS vibrancy material, hidden titlebar, menu bar, and Dock menu.
		if desktop.IsAvailable(cx) {
			desktop.SetTitle(cx, "Weft")
			desktop.SetTitleBar(cx, desktop.TitleBarHidden, 44)
			desktop.SetWindowMaterial(cx, desktop.WindowMaterialSidebar)
			installMenuBar(cx, store)
			installDockMenu(cx, store)
			installQuickTerminalAndTray(cx, store)
		}

		// Gently poll Git branch + listening ports in background on desktop (never in DemoMode).
		if desktop.IsAvailable(cx) && !winOpts.DemoMode {
			stopCtx := make(chan struct{})
			cx.Cleanup(func() { close(stopCtx) })
			go func() {
				store.RefreshContextAsync()
				t := time.NewTicker(6 * time.Second)
				defer t.Stop()
				for {
					select {
					case <-stopCtx:
						return
					case <-t.C:
						store.RefreshContextAsync()
					}
				}
			}()
		}

		cx.Effect(func() {
			store.Rev.Get()
			if !desktop.IsAvailable(cx) {
				return
			}
			title := "Weft"
			if sess := store.ActiveSession(); sess != nil {
				title = "Weft — " + sess.Label
				if w := store.ActiveWindow(); w != nil {
					title += " · " + w.Label
				}
			}
			desktop.SetTitle(cx, title)
		})

		// Return keyboard focus to the active terminal whenever a modal overlay closes.
		wasModalOpen := false
		cx.Effect(func() {
			nowOpen := store.HasModalOpen()
			if wasModalOpen && !nowOpen {
				store.FocusActiveTerminal()
			}
			wasModalOpen = nowOpen
		})

		// Auto-collapse sidebar on narrow/mobile viewports initially.
		isNarrow := func() bool {
			env := cx.Env()
			if !env.Desktop() {
				return true
			}
			w := env.Window().Width
			return w > 0 && w < 720
		}
		if core.Untracked(cx, isNarrow) {
			store.SidebarOpen.Set(false)
		}

		// Frame-synchronized smooth sidebar reveal [0..1] (matches NSGo ui.SidebarShellInset):
		// keeps the sidebar mounted during slide so width, card margin, corner radius, and opacity
		// interpolate fluidly at display refresh rate instead of snapping in/out.
		initReveal := 0.0
		if core.Untracked(cx, store.SidebarOpen.Get) && !core.Untracked(cx, isNarrow) {
			initReveal = 1.0
		}
		sidebarReveal := core.NewSignal(cx, initReveal)
		sidebarMounted := core.NewSignal(cx, initReveal > 0)
		wasDockedOpen := initReveal > 0
		var stopSlide func()
		cx.Effect(func() {
			wantDocked := store.SidebarOpen.Get() && !isNarrow()
			if wantDocked == wasDockedOpen {
				return
			}
			wasDockedOpen = wantDocked
			cx.Untrack(func() {
				if stopSlide != nil {
					stopSlide()
					stopSlide = nil
				}
				to := 0.0
				if wantDocked {
					to = 1.0
					sidebarMounted.Set(true)
				}
				from := sidebarReveal.Get()
				if cx.Env().ReduceMotion() {
					sidebarReveal.Set(to)
					sidebarMounted.Set(wantDocked)
					return
				}
				stopSlide = cx.Animate(sidebarSlideDuration, motion.EaseOutExpo, func(p float64) {
					sidebarReveal.Set(from + (to-from)*p)
					if p >= 1 && !wantDocked {
						sidebarMounted.Set(false)
					}
				})
			})
		})

		hasVibrancy := func() bool {
			return desktop.IsAvailable(cx) && cx.Env().OS() == core.OSMacOS
		}

		// Interactive docked sidebar edge drag-to-resize state (180..380pt, double-click resets to 224pt).
		sidebarDragging := core.NewSignal(cx, false)
		var dragStartX core.Points
		var dragStartW float64
		var lastResizeTapAt time.Time

		return core.View{
			TestID: "weft-root",
			StyleFunc: func() core.Style {
				sa := cx.Env().SafeArea()
				bg := store.Palette().WindowBG
				if hasVibrancy() {
					// Transparent over NSVisualEffectView WindowMaterialSidebar so macOS vibrancy shines through.
					bg = core.RGBA(0x000000, 0.08)
					if !store.Palette().Dark {
						bg = core.RGBA(0xffffff, 0.12)
					}
				}
				var pad core.Edges
				if cx.Env().Desktop() {
					pad = core.Edges{Top: sa.Top, Bottom: sa.Bottom}
				}
				return core.Style{
					Width:      core.Pct(100),
					Height:     core.Pct(100),
					Position:   core.Relative,
					Overflow:   core.Hidden,
					Background: bg,
					Padding:    pad,
				}
			},
			Children: []core.Node{
				// Global key chord / modal engine binder
				keyengine.Binder{Store: store},

				// Mobile (iOS/Android/Phone) shell vs Desktop shell
				core.Show{
					When: func() bool { return !cx.Env().Desktop() },
					Then: func(cx *core.Scope) core.Node {
						return mobileui.View{Store: store}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.View{
							OnMouseMove: func(ev core.MouseEvent) {
								if !sidebarDragging.Get() {
									return
								}
								nextW := dragStartW + float64(ev.PagePosition.X-dragStartX)
								store.SetSidebarWidth(nextW, false)
							},
							OnPressUp: func(core.PressEvent) {
								if sidebarDragging.Get() {
									sidebarDragging.Set(false)
									store.SetSidebarWidth(store.SidebarWidth.Get(), true)
								}
							},
							Style: core.Style{
								Direction:  core.Row,
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinHeight:  core.Pt(0),
								Position:   core.Relative,
							},
							Children: []core.Node{
								// Smoothly sliding docked sidebar slot over macOS vibrancy chrome
								core.Show{
									When: sidebarMounted.Get,
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											StyleFunc: func() core.Style {
												rev := sidebarReveal.Get()
												w := store.SidebarWidth.Get()
												if w < 180 {
													w = 224
												}
												return core.Style{
													Width:      core.Pt(core.Points(w * rev)),
													Height:     core.Pct(100),
													FlexShrink: core.NoShrink,
													Overflow:   core.Hidden,
													Opacity:    core.Alpha(float32(min(1, rev*1.25))),
												}
											},
											Children: []core.Node{
												core.View{
													StyleFunc: func() core.Style {
														rev := sidebarReveal.Get()
														w := store.SidebarWidth.Get()
														if w < 180 {
															w = 224
														}
														return core.Style{
															Width:     core.Pt(core.Points(w)),
															Height:    core.Pct(100),
															Transform: core.Transform{TranslateX: core.Points(-(1 - rev) * 20)},
														}
													},
													Children: []core.Node{
														sidebar.View{Store: store, Overlay: false, Vibrancy: hasVibrancy()},
													},
												},
											},
										}
									},
								},
								// Full-bleed edge-to-edge terminal canvas (Rex craft):
								// Zero top tabbar, zero outer inset gap — 100% height belongs to the terminal.
								core.View{
									StyleFunc: func() core.Style {
										p := store.Palette()
										rev := sidebarReveal.Get()
										var leftBorder core.Points
										if rev > 0.05 {
											leftBorder = 1
										}
										return core.Style{
											FlexGrow:     1,
											FlexShrink:   core.Shrink(1),
											MinWidth:     core.Pt(0),
											MinHeight:    core.Pt(0),
											Position:     core.Relative,
											Overflow:     core.Hidden,
											Background:   p.TermBG,
											Padding:      core.Edges{Top: core.Points(36 * (1 - rev))},
											Borders:      core.Edges{Left: leftBorder},
											BorderColors: core.EdgeColors{Left: p.Hairline},
										}
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{
												Direction:  core.Row,
												FlexGrow:   1,
												FlexShrink: core.Shrink(1),
												MinWidth:   core.Pt(0),
												MinHeight:  core.Pt(0),
												Position:   core.Relative,
												Overflow:   core.Hidden,
											},
											Children: []core.Node{
												workspace.View{Store: store},
												// Animated Terminal Inspector docked right drawer (no overlap with panes or broadcast bar)
												core.Presence{
													When: store.InspectorOpen.Get,
													Then: func(cx *core.Scope) core.Node {
														return inspector.View{Store: store}
													},
												},
											},
										},
										statusbar.View{Store: store},
										// Docked sidebar drag-to-resize handle along the left edge of the terminal canvas
										core.Show{
											When: func() bool { return sidebarReveal.Get() > 0.95 },
											Then: func(cx *core.Scope) core.Node {
												return core.View{
													TestID: "sidebar-resize-handle",
													OnPressDown: func(ev core.PressEvent) {
														now := time.Now()
														if now.Sub(lastResizeTapAt) < 350*time.Millisecond {
															lastResizeTapAt = time.Time{}
															store.SetSidebarWidth(state.DefaultSidebarWidth, true)
															return
														}
														lastResizeTapAt = now
														dragStartX = ev.PagePosition.X
														dragStartW = store.SidebarWidth.Get()
														sidebarDragging.Set(true)
													},
													OnPressUp: func(core.PressEvent) {
														if sidebarDragging.Get() {
															sidebarDragging.Set(false)
															store.SetSidebarWidth(store.SidebarWidth.Get(), true)
														}
													},
													StyleFunc: func() core.Style {
														p := store.Palette()
														bg := core.RGBA(0, 0)
														if sidebarDragging.Get() {
															bg = p.Accent
														}
														return core.Style{
															Position:   core.Absolute,
															Left:       core.Pt(-2),
															Top:        core.Pt(0),
															Bottom:     core.Pt(0),
															Width:      core.Pt(5),
															ZIndex:     25,
															Cursor:     core.CursorColResize,
															Background: bg,
															Transition: motion.FastTransition,
															Hover:      &core.Style{Background: p.PaneBorder},
														}
													},
												}
											},
										},
										// Subtle top window-drag strip over full-bleed canvas
										core.View{
											Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
											Style: core.Style{
												Position: core.Absolute,
												Top:      core.Pt(0),
												Left:     core.Pt(0),
												Right:    core.Pt(0),
												Height:   core.Pt(10),
												ZIndex:   15,
											},
										},
										// Floating sidebar reopen button ONLY when sidebar is collapsed
										core.Show{
											When: func() bool {
												return !store.SidebarOpen.Get() || isNarrow()
											},
											Then: func(cx *core.Scope) core.Node {
												return core.View{
													TestID:  "toolbar-sidebar-toggle",
													Label:   store.Strings().ToggleSidebar,
													Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
													OnPress: func(core.PressEvent) {
														store.Dispatch("client.sidebar.toggle", nil)
													},
													StyleFunc: func() core.Style {
														p := store.Palette()
														left := core.Points(12)
														if desktop.IsAvailable(cx) {
															if tb := desktop.TitleBar(cx); tb.Left > 0 {
																left = tb.Left + 10
															}
														}
														return core.Style{
															Position:       core.Absolute,
															Top:            core.Pt(5),
															Left:           core.Pt(left),
															ZIndex:         30,
															Width:          core.Pt(26),
															Height:         core.Pt(26),
															CornerRadius:   7,
															BorderCurve:    core.BorderCurveContinuous,
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
															Opacity:        core.Alpha(0.65),
															Cursor:         core.CursorPointer,
															Transition:     motion.HoverTransition,
															Hover:          &core.Style{Background: p.HoverBG, Opacity: core.Alpha(1)},
															Active:         motion.PressScale(),
														}
													},
													Children: []core.Node{
														ui.Icon(lucide.PanelLeft, 13.5, func() core.Color { return store.Palette().TextMuted }),
													},
												}
											},
										},
									},
								},
								// Animated overlay drawer sidebar on narrow desktop viewports
								core.Presence{
									When: func() bool { return store.SidebarOpen.Get() && isNarrow() },
									Then: func(cx *core.Scope) core.Node {
										return sidebar.View{Store: store, Overlay: true, Vibrancy: false}
									},
								},
							},
						}
					},
				},

				// Key Sequence Hints & Mode HUD
				keyengine.HUD{Store: store},

				// Animated Command Palette modal
				core.Presence{
					When: store.PaletteOpen.Get,
					Then: func(cx *core.Scope) core.Node {
						return palette.View{Store: store}
					},
				},

				// Animated Settings modal
				core.Presence{
					When: store.SettingsOpen.Get,
					Then: func(cx *core.Scope) core.Node {
						return settings.View{Store: store}
					},
				},

				// Animated Desktop QR Pairing modal
				pairing.Modal{Store: store},

				// Animated Command Snippets & Workflows modal
				core.Presence{
					When: store.SnippetsOpen.Get,
					Then: func(cx *core.Scope) core.Node {
						return snippets.View{Store: store}
					},
				},

				// Animated Quick-Select URL / Path / Git SHA overlay
				core.Presence{
					When: store.QuickSelectOpen.Get,
					Then: func(cx *core.Scope) core.Node {
						return quickselect.View{Store: store}
					},
				},

				// Animated frosted-glass Toast banner
				core.Presence{
					When: func() bool { return store.ToastMessage.Get() != "" },
					Then: func(cx *core.Scope) core.Node {
						toastMotion := core.NewMotion(cx, &motion.ToastEnter)
						toastMotion.Exit(motion.ToastExit)
						return core.View{
							TestID: "weft-toast",
							StyleFunc: func() core.Style {
								p := store.Palette()
								return core.Style{
									Position:        core.Absolute,
									Bottom:          core.Pt(18),
									Right:           core.Pt(18),
									MaxWidth:        core.Pt(340),
									ZIndex:          95,
									PointerEvents:   core.PointerEventsNone,
									Direction:       core.Row,
									AlignItems:      core.AlignCenter,
									Gap:             8,
									Padding:         core.Symmetric(8, 14),
									CornerRadius:    12,
									BorderCurve:     core.BorderCurveContinuous,
									Background:      p.GlassBG,
									BackdropFilters: []core.Filter{core.Blur(22)},
									GlassEffect:     core.GlassRegular,
									BorderWidth:     1,
									BorderColor:     p.Border,
									Shadows:         motion.CardShadows(p.Dark),
									Animated:        toastMotion.Style(),
								}
							},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:        core.Pt(6),
											Height:       core.Pt(6),
											CornerRadius: 3,
											Background:   store.Palette().Accent,
										}
									},
								},
								core.View{
									Style:    core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
									Children: []core.Node{ui.Textf(store.ToastMessage.Get, 12, ui.Medium, func() core.Color { return store.Palette().Text })},
								},
							},
						}
					},
				},
			},
		}
	}
}

func installMenuBar(cx *core.Scope, store *state.Store) {
	tr := store.Strings()
	desktop.SetApplicationMenu(cx, []desktop.MenuItem{
		{
			Label: tr.AppName,
			Items: []desktop.MenuItem{
				{Role: desktop.MenuAbout},
				{Separator: true},
				{Label: tr.Settings, Shortcut: "mod+,", OnSelect: func() { store.Dispatch("client.settings", nil) }},
				{Label: tr.PairMobileDevice + "…", OnSelect: func() { store.Dispatch("client.pair_device", nil) }},
				{Label: tr.ReloadConfig, OnSelect: func() { store.Dispatch("client.config.reload", nil) }},
				{Separator: true},
				{Role: desktop.MenuHide},
				{Role: desktop.MenuHideOthers},
				{Role: desktop.MenuShowAll},
				{Separator: true},
				{Label: tr.MenuQuit, Role: desktop.MenuQuit},
			},
		},
		{
			Label: tr.MenuFile,
			Items: []desktop.MenuItem{
				{Label: tr.NewSession, OnSelect: func() { store.Dispatch("session.new", nil) }},
				{Label: tr.NewTab, Shortcut: "mod+t", OnSelect: func() { store.Dispatch("client.tab.new", nil) }},
				{Label: tr.Rename, Shortcut: "mod+r", OnSelect: func() { store.Dispatch("client.tab.rename", nil) }},
				{Label: tr.MenuNewWindow, Shortcut: "mod+n", OnSelect: func() { store.Dispatch("client.window.new", nil) }},
				{Separator: true},
				{Label: tr.MenuUndoClose, Shortcut: "shift+mod+t", OnSelect: func() { store.Dispatch("session.undo_close", nil) }},
				{Label: tr.Close, Shortcut: "mod+w", OnSelect: func() { store.Dispatch("pane.close", nil) }},
			},
		},
		{
			Label: tr.MenuEdit,
			Items: []desktop.MenuItem{
				{Label: tr.MenuCopy, Role: desktop.MenuCopy, OnSelect: func() { store.Dispatch("pane.copy", nil) }},
				{Label: tr.MenuPaste, Role: desktop.MenuPaste, OnSelect: func() { store.Dispatch("pane.paste", nil) }},
				{Label: tr.MenuSelectAll, Role: desktop.MenuSelectAll, OnSelect: func() { store.Dispatch("pane.select_all", nil) }},
				{Separator: true},
				{Label: tr.MenuFind, Shortcut: "mod+f", OnSelect: func() { store.Dispatch("client.find.open", nil) }},
				{Label: tr.CopyMode, OnSelect: func() { store.Dispatch("pane.copy_mode.enter", nil) }},
				{Separator: true},
				{Label: tr.MenuClear, OnSelect: func() { store.Dispatch("weft.terminal.clear", nil) }},
				{Label: tr.MenuReset, OnSelect: func() { store.Dispatch("weft.terminal.reset", nil) }},
			},
		},
		{
			Label: tr.MenuView,
			Items: []desktop.MenuItem{
				{Label: tr.CommandPalette, Shortcut: "shift+mod+p", OnSelect: func() { store.Dispatch("client.palette.toggle", nil) }},
				{Label: tr.Snippets, Shortcut: "shift+mod+s", OnSelect: func() { store.Dispatch("client.snippets.toggle", nil) }},
				{Label: tr.QuickSelect, Shortcut: "shift+mod+o", OnSelect: func() { store.Dispatch("client.quick_select.toggle", nil) }},
				{Label: tr.Inspector, Shortcut: "alt+mod+i", OnSelect: func() { store.Dispatch("client.inspector.toggle", nil) }},
				{Separator: true},
				{Label: tr.ToggleSidebar, Shortcut: "mod+b", OnSelect: func() { store.Dispatch("client.sidebar.toggle", nil) }},
				{Label: tr.ShowStatusBar, OnSelect: func() { store.Dispatch("client.statusbar.toggle", nil) }},
				{Label: tr.MenuToggleTheme, OnSelect: func() { store.Dispatch("client.appearance.switch_mode", nil) }},
				{Separator: true},
				{Label: tr.MenuFontInc, Shortcut: "mod+=", OnSelect: func() { store.Dispatch("client.font.increase", nil) }},
				{Label: tr.MenuFontDec, Shortcut: "mod+-", OnSelect: func() { store.Dispatch("client.font.decrease", nil) }},
				{Label: tr.MenuFontReset, Shortcut: "mod+0", OnSelect: func() { store.Dispatch("client.font.reset", nil) }},
				{Separator: true},
				{Label: tr.MenuPrevPrompt, OnSelect: func() { store.Dispatch("client.prompt.previous", nil) }},
				{Label: tr.MenuNextPrompt, OnSelect: func() { store.Dispatch("client.prompt.next", nil) }},
			},
		},
		{
			Label: tr.MenuPane,
			Items: []desktop.MenuItem{
				{Label: tr.SplitRight, Shortcut: "mod+d", OnSelect: func() { store.Dispatch("pane.split", map[string]any{"direction": "right"}) }},
				{Label: tr.SplitDown, Shortcut: "shift+mod+d", OnSelect: func() { store.Dispatch("pane.split", map[string]any{"direction": "down"}) }},
				{Label: tr.SwapNextPane, OnSelect: func() { store.Dispatch("pane.swap_next", nil) }},
				{Label: tr.BalanceSplits, OnSelect: func() { store.Dispatch("pane.balance", nil) }},
				{
					Label: tr.LayoutPresets,
					Items: []desktop.MenuItem{
						{Label: tr.LayoutTwoCols, OnSelect: func() { store.Dispatch("layout.preset", map[string]any{"preset": "2-columns"}) }},
						{Label: tr.LayoutMainStack, OnSelect: func() { store.Dispatch("layout.preset", map[string]any{"preset": "main-stack"}) }},
						{Label: tr.LayoutGrid2x2, OnSelect: func() { store.Dispatch("layout.preset", map[string]any{"preset": "2x2-grid"}) }},
						{Label: tr.LayoutThreeCols, OnSelect: func() { store.Dispatch("layout.preset", map[string]any{"preset": "3-columns"}) }},
					},
				},
				{Separator: true},
				{Label: tr.BroadcastInput, Shortcut: "alt+shift+mod+i", OnSelect: func() { store.Dispatch("pane.broadcast.toggle", nil) }},
				{Label: tr.ReadOnlyLock, OnSelect: func() { store.Dispatch("pane.readonly.toggle", nil) }},
				{Label: tr.CopyScrollback, OnSelect: func() { store.Dispatch("pane.scrollback.copy", nil) }},
				{Label: tr.ExportTranscript, OnSelect: func() { store.Dispatch("pane.scrollback.export", nil) }},
				{Separator: true},
				{Label: tr.ZoomPane, Shortcut: "shift+mod+z", OnSelect: func() { store.Dispatch("pane.zoom", nil) }},
				{Label: tr.FloatPane, OnSelect: func() { store.Dispatch("pane.float", nil) }},
				{Label: tr.NewFloatingPane, OnSelect: func() { store.Dispatch("pane.new_floating", nil) }},
			},
		},
		{
			Label: tr.MenuWindow,
			Role:  desktop.MenuWindowMenu,
			Items: []desktop.MenuItem{
				{Role: desktop.MenuMinimize},
				{Role: desktop.MenuZoom},
				{Role: desktop.MenuToggleFullScreen},
			},
		},
		{
			Label: tr.MenuHelp,
			Role:  desktop.MenuHelpMenu,
		},
	})
}

func installDockMenu(cx *core.Scope, store *state.Store) {
	tr := store.Strings()
	desktop.SetDockMenu(cx, []desktop.MenuItem{
		{Label: tr.MenuNewWindow, OnSelect: func() { store.Dispatch("client.window.new", nil) }},
		{Label: tr.NewTab, OnSelect: func() { store.Dispatch("client.tab.new", nil) }},
		{Label: tr.PairMobileDevice + "…", OnSelect: func() { store.Dispatch("client.pair_device", nil) }},
	})
}
