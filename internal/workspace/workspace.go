package workspace

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/pane"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const splitAnimDuration = 260 * time.Millisecond

// View renders the active window's spatial split-pane workspace with real
// frame-driven 60/120fps animations on split, close, swap, balance, preset, and zoom,
// plus interactive drag dividers, floating pane layers, and the broadcast input bar.
type View struct {
	Store *state.Store
}

type splitDivider struct {
	Path       string
	Axis       layout.Axis
	Ratio      float64
	ParentRect layout.Rect
}

func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	wsRef := &core.Ref{}
	wsSize := core.NewSignal(cx, core.Size{Width: 1000, Height: 700})

	type dragDividerState struct {
		Active  bool
		Path    string
		Ratio   float64
		CenterX float64
		CenterY float64
	}

	// Frame-driven spatial animation state for tiled panes.
	animT := core.NewSignal(cx, 1.0)
	// placed changes with fromRects and toRects. animT does not tell when they do: it stays at 1 as another tab shows, whose panes may have been drawn before their places are known.
	placed := core.NewSignal(cx, 0)
	replaced := func() { placed.Update(func(n int) int { return n + 1 }) }
	dragState := core.NewSignal(cx, dragDividerState{})
	var dragStartPage core.Point
	var dragStartRatio float64
	var dragCurRatio float64
	var dragAxis layout.Axis
	var dragParentSpan float64
	var dragParentRect layout.Rect
	var dragWindowID string
	var lastDividerTapPath string
	var lastDividerTapAt time.Time

	prevWinID := ""
	fromRects := make(map[string]layout.Rect)
	toRects := make(map[string]layout.Rect)
	enteringIDs := make(map[string]bool)
	var cancelAnim func()

	type targetSnap struct {
		winID  string
		order  []string
		rects  map[string]layout.Rect
		zoomed string
	}

	computeTarget := func() targetSnap {
		win := store.ActiveWindow()
		if win == nil || win.Layout == nil || win.Layout.Tiled == nil || win.Layout.Tiled.Tree == nil {
			return targetSnap{}
		}
		order := win.Layout.Tiled.Tree.BlockOrder()
		rects := win.Layout.Tiled.Tree.Rects()
		zoomed := win.Layout.ZoomedBlockID
		if zoomed != "" && store.Blocks[zoomed] != nil {
			if _, ok := rects[zoomed]; ok {
				zRects := make(map[string]layout.Rect, len(rects))
				for k, r := range rects {
					zRects[k] = r
				}
				zRects[zoomed] = layout.Rect{X: 0, Y: 0, W: 1, H: 1}
				return targetSnap{winID: win.WindowID, order: order, rects: zRects, zoomed: zoomed}
			}
		}
		return targetSnap{winID: win.WindowID, order: order, rects: rects}
	}

	interpRect := func(id string, t float64) layout.Rect {
		dst, hasDst := toRects[id]
		if !hasDst {
			return layout.Rect{X: 0, Y: 0, W: 1, H: 1}
		}
		src, hasSrc := fromRects[id]
		if !hasSrc || t >= 1.0 {
			return dst
		}
		if t <= 0 {
			return src
		}
		return layout.Rect{
			X: src.X + (dst.X-src.X)*t,
			Y: src.Y + (dst.Y-src.Y)*t,
			W: src.W + (dst.W-src.W)*t,
			H: src.H + (dst.H-src.H)*t,
		}
	}

	// Initialise baseline rects without animating initial mount.
	{
		initSnap := core.Untracked(cx, computeTarget)
		prevWinID = initSnap.winID
		for k, r := range initSnap.rects {
			fromRects[k] = r
			toRects[k] = r
		}
	}

	// Watch layout revisions and launch smooth EaseOutExpo spatial interpolation whenever
	// split geometry changes within the same tab (split, close, swap, balance, preset, zoom).
	cx.Effect(func() {
		store.Rev.Get()
		ts := computeTarget()
		wid, order, nextRects := ts.winID, ts.order, ts.rects

		snap := func() {
			if cancelAnim != nil {
				cancelAnim()
				cancelAnim = nil
			}
			prevWinID = wid
			fromRects = make(map[string]layout.Rect, len(nextRects))
			toRects = make(map[string]layout.Rect, len(nextRects))
			enteringIDs = make(map[string]bool)
			for k, r := range nextRects {
				fromRects[k] = r
				toRects[k] = r
			}
			animT.Set(1.0)
			replaced()
		}

		if wid == "" || len(order) == 0 || wid != prevWinID || dragState.Get().Active || cx.Env().ReduceMotion() {
			snap()
			return
		}

		// Check whether any pane's target rect changed.
		changed := len(nextRects) != len(toRects)
		if !changed {
			for k, nr := range nextRects {
				or, ok := toRects[k]
				if !ok || !rectNearlyEqual(nr, or) {
					changed = true
					break
				}
			}
		}
		if !changed {
			return
		}

		// Snapshot every existing pane's live on-screen rect right now so mid-flight
		// interruptions reverse cleanly without jumping.
		curT := core.Untracked(cx, animT.Get)
		curVisual := make(map[string]layout.Rect, len(toRects))
		for k := range toRects {
			curVisual[k] = interpRect(k, curT)
		}

		nextFrom := make(map[string]layout.Rect, len(nextRects))
		nextEntering := make(map[string]bool)
		for k, dst := range nextRects {
			if prevR, existed := curVisual[k]; existed {
				nextFrom[k] = prevR
			} else {
				// Brand-new split pane: start collapsed along the exact split boundary
				// of its shrinking sibling so the two panes glide flush with zero gap.
				nextFrom[k] = inferSplitStartRect(dst, curVisual, nextRects)
				nextEntering[k] = true
			}
		}

		if cancelAnim != nil {
			cancelAnim()
			cancelAnim = nil
		}
		prevWinID = wid
		fromRects = nextFrom
		toRects = nextRects
		enteringIDs = nextEntering
		animT.Set(0.0)
		replaced()
		// The view owns the glide. Owned by this effect, it would stop where it is when Rev changes for another reason, such as a session getting its ID.
		cx.Run(func() {
			cancelAnim = cx.Animate(splitAnimDuration, motion.EaseOutExpo, func(p float64) {
				animT.Set(p)
			})
		})
	})

	tiledBlockIDs := func() []string {
		store.Rev.Get()
		win := store.ActiveWindow()
		if win == nil || win.Layout == nil || win.Layout.Tiled == nil || win.Layout.Tiled.Tree == nil {
			return nil
		}
		return win.Layout.Tiled.Tree.BlockOrder()
	}

	return core.View{
		Ref:    wsRef,
		TestID: "workspace",
		OnLayout: func(b core.Bounds) {
			if b.Size.Width > 0 && b.Size.Height > 0 {
				wsSize.Set(b.Size)
			}
		},
		OnMouseMove: func(ev core.MouseEvent) {
			ds := dragState.Get()
			if !ds.Active || dragParentSpan <= 20 {
				return
			}
			var delta float64
			if dragAxis == layout.AxisHorizontal {
				delta = float64(ev.PagePosition.X - dragStartPage.X)
			} else {
				delta = float64(ev.PagePosition.Y - dragStartPage.Y)
			}
			dragCurRatio = clampRatio(dragStartRatio + delta/dragParentSpan)
			cxPos, cyPos := dividerMidpoint(dragAxis, dragParentRect, dragCurRatio)
			dragState.Set(dragDividerState{
				Active:  true,
				Path:    ds.Path,
				Ratio:   dragCurRatio,
				CenterX: cxPos,
				CenterY: cyPos,
			})
			store.SetSplitRatio(dragWindowID, ds.Path, dragCurRatio)
		},
		OnPressUp: func(core.PressEvent) {
			if ds := dragState.Get(); ds.Active {
				dragState.Set(dragDividerState{})
				store.CommitSplitRatio(dragWindowID, ds.Path, dragCurRatio)
			}
		},
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				MinWidth:   core.Pt(0),
				MinHeight:  core.Pt(0),
				Height:     core.Pct(100),
				Position:   core.Relative,
				Overflow:   core.Hidden,
				Background: store.Palette().TermBG,
			}
		},
		Children: []core.Node{
			// Slim reconnect banner whenever the active local/remote server drops unexpectedly
			core.Show{
				When: func() bool { return store.ConnectionStatus.Get() == "disconnected" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "desktop-reconnect-banner",
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(34),
								Padding:        core.Symmetric(0, 14),
								Background:     theme.WithAlpha(p.StatusBlocked, 0.14),
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: theme.WithAlpha(p.StatusBlocked, 0.35)},
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									core.Dynamic(func(cx *core.Scope) core.Node {
										return motion.PulseDot{Color: store.Palette().StatusBlocked, Size: 7, Active: true}
									}),
									theme.Textf(func() string {
										tr := store.Strings()
										return tr.ConnectionLost + " · " + tr.Reconnecting
									}, 12, ui.Medium, func() core.Color { return store.Palette().StatusBlocked }),
								},
							},
							core.View{
								TestID: "desktop-reconnect-now",
								OnPress: func(core.PressEvent) {
									store.ReconnectNow()
								},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Padding:      core.Symmetric(4, 10),
										CornerRadius: 6,
										Background:   p.StatusBlocked,
										Cursor:       core.CursorPointer,
										Transition:   motion.FastTransition,
										Active:       motion.PressScale(),
									}
								},
								Children: []core.Node{
									theme.Textf(func() string { return store.Strings().Reconnect }, 11.5, ui.Semibold, func() core.Color { return store.Palette().OnAccent }),
								},
							},
						},
					}
				},
			},
			// Main spatial viewport holding persistent keyed tiled panes + drag dividers + floating layers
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
					// Empty fallback when no panes exist (neither tiled nor floating)
					core.Show{
						When: func() bool {
							store.Rev.Get()
							w := store.ActiveWindow()
							if w == nil || w.Layout == nil {
								return true
							}
							if w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil && w.Layout.Tiled.Tree.Root != nil {
								return false
							}
							if len(w.Layout.Floating) > 0 {
								return false
							}
							return true
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Position:       core.Absolute,
									Left:           core.Pt(0),
									Top:            core.Pt(0),
									Right:          core.Pt(0),
									Bottom:         core.Pt(0),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Gap:            12,
								},
								Children: []core.Node{
									theme.Text(store.Strings().NoPanes, 13, ui.Regular, func() core.Color { return store.Palette().TextMuted }),
									core.View{
										TestID: "workspace-empty-new-tab",
										OnPress: func(core.PressEvent) {
											store.Dispatch("client.tab.new", nil)
										},
										StyleFunc: func() core.Style {
											p := store.Palette()
											return core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          6,
												Padding:      core.Symmetric(6, 12),
												CornerRadius: 7,
												Background:   p.SurfaceBG,
												BorderWidth:  1,
												BorderColor:  p.Hairline,
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: p.HoverBG, BorderColor: p.Accent},
											}
										},
										Children: []core.Node{
											theme.Text("+ "+store.Strings().NewTab, 12, ui.Medium, func() core.Color { return store.Palette().Text }),
										},
									},
								},
							}
						},
					},

					// Persistent keyed tiled panes: never remount on split/close/focus/zoom,
					// gliding smoothly between normalized split rects via cx.Animate!
					core.Each(tiledBlockIDs, func(id string) string { return id }, func(cx *core.Scope, idFn func() string, _ func() int) core.Node {
						bid := idFn()
						return core.View{
							TestID: "tiled-pane-slot-" + bid,
							StyleFunc: func() core.Style {
								store.Rev.Get()
								placed.Get()
								t := animT.Get()
								p := store.Palette()
								r := interpRect(bid, t)

								win := store.ActiveWindow()
								zoomedID := ""
								if win != nil && win.Layout != nil {
									zoomedID = win.Layout.ZoomedBlockID
								}
								z := 1
								op := core.Alpha(1)
								pe := core.PointerEventsAuto
								if zoomedID != "" {
									if zoomedID == bid {
										z = 12
									} else {
										op = core.Alpha(0)
										pe = core.PointerEventsNone
									}
								} else if enteringIDs[bid] && t < 1.0 {
									// Newly split pane smoothly fades in while expanding from split edge.
									op = core.Alpha(float32(min(1.0, 0.25+t*0.95)))
								}

								var leftB, topB core.Points
								if zoomedID == "" {
									if r.X > 0.002 {
										leftB = 1
									}
									if r.Y > 0.002 {
										topB = 1
									}
								}

								return core.Style{
									Position:      core.Absolute,
									Left:          core.Pct(float32(r.X * 100)),
									Top:           core.Pct(float32(r.Y * 100)),
									Width:         core.Pct(float32(max(0.0, r.W*100))),
									Height:        core.Pct(float32(max(0.0, r.H*100))),
									ZIndex:        z,
									Opacity:       op,
									PointerEvents: pe,
									Overflow:      core.Hidden,
									Borders:       core.Edges{Left: leftB, Top: topB},
									BorderColors:  core.EdgeColors{Left: p.Hairline, Top: p.Hairline},
								}
							},
							Children: []core.Node{
								// Keep pane.View locked to its target layout dimensions while the outer
								// clipping box animates smoothly: avoids hammering PTY SIGWINCH 16x per split!
								core.View{
									StyleFunc: func() core.Style {
										placed.Get()
										t := animT.Get()
										if t >= 0.995 {
											return core.Style{Width: core.Pct(100), Height: core.Pct(100)}
										}
										dst, ok := toRects[bid]
										sz := wsSize.Get()
										if !ok || sz.Width <= 0 || sz.Height <= 0 {
											return core.Style{Width: core.Pct(100), Height: core.Pct(100)}
										}
										return core.Style{
											Width:      core.Pt(core.Points(float64(sz.Width) * dst.W)),
											Height:     core.Pt(core.Points(float64(sz.Height) * dst.H)),
											FlexShrink: core.NoShrink,
										}
									},
									Children: []core.Node{
										pane.View{
											Store:   store,
											BlockID: bid,
										},
									},
								},
							},
						}
					}),

					// Interactive drag-resize split dividers overlaid along split boundaries
					core.Dynamic(func(cx *core.Scope) core.Node {
						store.Rev.Get()
						win := store.ActiveWindow()
						if win == nil || win.Layout == nil || win.Layout.Tiled == nil || win.Layout.Tiled.Tree == nil || win.Layout.ZoomedBlockID != "" {
							return core.Group{}
						}
						var divs []splitDivider
						collectDividers(win.Layout.Tiled.Tree.Root, layout.Rect{X: 0, Y: 0, W: 1, H: 1}, "", &divs)
						if len(divs) == 0 {
							return core.Group{}
						}
						var handles []core.Node
						for _, d := range divs {
							d := d
							isHoriz := d.Axis == layout.AxisHorizontal
							handles = append(handles, core.View{
								TestID: fmt.Sprintf("split-divider-%s", d.Path),
								OnPressDown: func(ev core.PressEvent) {
									now := time.Now()
									if d.Path == lastDividerTapPath && now.Sub(lastDividerTapAt) < 350*time.Millisecond {
										lastDividerTapPath = ""
										lastDividerTapAt = time.Time{}
										store.SetSplitRatio(win.WindowID, d.Path, layout.DefaultRatio)
										store.CommitSplitRatio(win.WindowID, d.Path, layout.DefaultRatio)
										return
									}
									lastDividerTapPath = d.Path
									lastDividerTapAt = now

									sz := wsSize.Get()
									dragWindowID = win.WindowID
									dragAxis = d.Axis
									dragStartPage = ev.PagePosition
									dragStartRatio = d.Ratio
									dragCurRatio = d.Ratio
									dragParentRect = d.ParentRect
									if isHoriz {
										dragParentSpan = float64(sz.Width) * d.ParentRect.W
									} else {
										dragParentSpan = float64(sz.Height) * d.ParentRect.H
									}
									cxPos, cyPos := dividerMidpoint(d.Axis, d.ParentRect, d.Ratio)
									dragState.Set(dragDividerState{
										Active:  true,
										Path:    d.Path,
										Ratio:   d.Ratio,
										CenterX: cxPos,
										CenterY: cyPos,
									})
								},
								OnPressUp: func(core.PressEvent) {
									if ds := dragState.Get(); ds.Active {
										dragState.Set(dragDividerState{})
										store.CommitSplitRatio(dragWindowID, ds.Path, dragCurRatio)
									}
								},
								StyleFunc: func() core.Style {
									// Hide drag handles mid-animation so they never lag behind sliding panes.
									if animT.Get() < 0.99 {
										return core.Style{Position: core.Absolute, Width: core.Pt(0), Height: core.Pt(0), PointerEvents: core.PointerEventsNone}
									}
									p := store.Palette()
									ds := dragState.Get()
									active := ds.Active && ds.Path == d.Path
									if isHoriz {
										splitX := d.ParentRect.X + d.ParentRect.W*d.Ratio
										s := core.Style{
											Position:       core.Absolute,
											Left:           core.Pct(float32(splitX * 100)),
											Top:            core.Pct(float32(d.ParentRect.Y * 100)),
											Width:          core.Pt(7),
											Height:         core.Pct(float32(d.ParentRect.H * 100)),
											Transform:      core.Transform{TranslateX: -3},
											ZIndex:         6,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Cursor:         core.CursorColResize,
										}
										if active {
											s.Background = theme.WithAlpha(p.Accent, 0.25)
										}
										return s
									}
									splitY := d.ParentRect.Y + d.ParentRect.H*d.Ratio
									s := core.Style{
										Position:       core.Absolute,
										Left:           core.Pct(float32(d.ParentRect.X * 100)),
										Top:            core.Pct(float32(splitY * 100)),
										Width:          core.Pct(float32(d.ParentRect.W * 100)),
										Height:         core.Pt(7),
										Transform:      core.Transform{TranslateY: -3},
										ZIndex:         6,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorRowResize,
									}
									if active {
										s.Background = theme.WithAlpha(p.Accent, 0.25)
									}
									return s
								},
								Children: []core.Node{
									core.View{
										StyleFunc: func() core.Style {
											p := store.Palette()
											bg := core.RGBA(0, 0)
											ds := dragState.Get()
											if ds.Active && ds.Path == d.Path {
												bg = p.Accent
											}
											if isHoriz {
												return core.Style{
													Width:      core.Pt(1.5),
													Height:     core.Pct(100),
													Background: bg,
													Transition: motion.FastTransition,
													Hover:      &core.Style{Background: theme.WithAlpha(p.Accent, 0.5)},
												}
											}
											return core.Style{
												Height:     core.Pt(1.5),
												Width:      core.Pct(100),
												Background: bg,
												Transition: motion.FastTransition,
												Hover:      &core.Style{Background: theme.WithAlpha(p.Accent, 0.5)},
											}
										},
									},
								},
							})
						}
						return core.Group(handles)
					}),

					// Live split ratio HUD pill while dragging a split divider
					core.Show{
						When: func() bool { return dragState.Get().Active },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID:        "split-drag-pill",
								PointerEvents: core.PointerEventsNone,
								StyleFunc: func() core.Style {
									p := store.Palette()
									ds := dragState.Get()
									return core.Style{
										Position:        core.Absolute,
										Left:            core.Pct(float32(ds.CenterX * 100)),
										Top:             core.Pct(float32(ds.CenterY * 100)),
										Transform:       core.Transform{TranslateX: -34, TranslateY: -13},
										ZIndex:          30,
										Height:          core.Pt(26),
										Padding:         core.Symmetric(0, 9),
										CornerRadius:    13,
										BorderCurve:     core.BorderCurveContinuous,
										AlignItems:      core.AlignCenter,
										JustifyContent:  core.JustifyCenter,
										Background:      p.GlassBG,
										BackdropFilters: []core.Filter{core.Blur(18)},
										BorderWidth:     1,
										BorderColor:     p.Border,
										Shadows:         motion.CardShadows(p.Dark),
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											pct := int(math.Round(clampRatio(dragState.Get().Ratio) * 100))
											return fmt.Sprintf("%d%% · %d%%", pct, 100-pct)
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:    10.5,
												FontWeight:  ui.Semibold,
												FontFamily:  ui.Mono,
												FontVariant: core.FontTabularNums,
												Color:       store.Palette().Text,
											}
										},
									},
								},
							}
						},
					},

					// Zoomed badge overlay (click to unzoom)
					core.Show{
						When: func() bool {
							store.Rev.Get()
							win := store.ActiveWindow()
							return win != nil && win.Layout != nil && win.Layout.ZoomedBlockID != "" && store.Blocks[win.Layout.ZoomedBlockID] != nil
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "zoomed-badge",
								OnPress: func(core.PressEvent) {
									if win := store.ActiveWindow(); win != nil && win.Layout != nil {
										store.Dispatch("pane.zoom", map[string]any{"block_id": win.Layout.ZoomedBlockID})
									}
								},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(14),
										Bottom:       core.Pt(12),
										ZIndex:       25,
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          5,
										Padding:      core.Symmetric(4, 10),
										CornerRadius: 12,
										Background:   p.Accent,
										Cursor:       core.CursorPointer,
										Transition:   motion.FastTransition,
										Active:       motion.PressScale(),
									}
								},
								Children: []core.Node{
									theme.Icon(lucide.Minimize2, 11, func() core.Color { return store.Palette().OnAccent }),
									theme.Text(store.Strings().Zoomed, 10, ui.Bold, func() core.Color { return store.Palette().OnAccent }),
								},
							}
						},
					},

					// Floating layers + minimized floating dock chips
					core.Dynamic(func(cx *core.Scope) core.Node {
						store.Rev.Get()
						win := store.ActiveWindow()
						if win == nil || win.Layout == nil || len(win.Layout.Floating) == 0 {
							return core.Group{}
						}
						wl := win.Layout
						var nodes []core.Node
						var minimized []*layout.Layer
						for _, fl := range wl.Floating {
							if fl.Minimized {
								minimized = append(minimized, fl)
								continue
							}
							nodes = append(nodes, renderFloatingLayer(cx, store, fl, wl.FocusedBlockID, wsSize))
						}
						if len(minimized) > 0 {
							var chips []core.Node
							for _, fl := range minimized {
								fl := fl
								title := "Float"
								if fl.Tree != nil {
									if firstID := fl.Tree.FirstBlockID(); firstID != "" {
										if blk := store.Blocks[firstID]; blk != nil && blk.Title != "" {
											title = blk.Title
										}
									}
								}
								chips = append(chips, core.View{
									TestID: "float-chip-" + fl.LayerID,
									OnPress: func(core.PressEvent) {
										store.Dispatch("pane.minimize_floating", map[string]any{"layer_id": fl.LayerID})
									},
									StyleFunc: func() core.Style {
										p := store.Palette()
										return core.Style{
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Gap:          6,
											Padding:      core.Symmetric(4, 10),
											CornerRadius: 14,
											Background:   p.ElevatedBG,
											BorderWidth:  1,
											BorderColor:  p.Border,
											Cursor:       core.CursorPointer,
											Hover:        &core.Style{Background: p.HoverBG},
										}
									},
									Children: []core.Node{
										theme.Icon(lucide.PictureInPicture2, 11, func() core.Color { return store.Palette().Accent }),
										theme.Text(title, 11, ui.Medium, func() core.Color { return store.Palette().Text }),
									},
								})
							}
							nodes = append(nodes, core.View{
								TestID: "floating-dock",
								Style: core.Style{
									Position:   core.Absolute,
									Left:       core.Pt(10),
									Bottom:     core.Pt(10),
									ZIndex:     40,
									Direction:  core.Row,
									Gap:        6,
									AlignItems: core.AlignCenter,
								},
								Children: chips,
							})
						}
						return core.Group(nodes)
					}),
				},
			},

			// Animated iTerm2-style Broadcast Input bar when active tab broadcasts to all unlocked panes
			core.Presence{
				When: func() bool {
					store.Rev.Get()
					w := store.ActiveWindow()
					return w != nil && w.Broadcast
				},
				Then: func(cx *core.Scope) core.Node {
					barMotion := core.NewMotion(cx, &motion.ToastEnter)
					barMotion.Exit(motion.ToastExit)
					bcastInput := core.NewSignal(cx, "")
					sendBroadcast := func() {
						txt := bcastInput.Get()
						if txt == "" {
							return
						}
						bcastInput.Set("")
						store.Dispatch("pane.broadcast.send", map[string]any{"text": txt})
					}
					return core.View{
						TestID: "broadcast-bar",
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:       core.Row,
								AlignItems:      core.AlignCenter,
								Gap:             10,
								Height:          core.Pt(40),
								Padding:         core.Symmetric(0, 12),
								Background:      theme.WithAlpha(p.StatusBlocked, 0.14),
								BackdropFilters: []core.Filter{core.Blur(18)},
								Borders:         core.Edges{Top: 1},
								BorderColors:    core.EdgeColors{Top: theme.WithAlpha(p.StatusBlocked, 0.45)},
								FlexShrink:      core.NoShrink,
								Animated:        barMotion.Style(),
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexShrink: core.NoShrink},
								Children: []core.Node{
									core.Dynamic(func(cx *core.Scope) core.Node {
										return motion.PulseDot{Color: store.Palette().StatusBlocked, Size: 7, Active: true}
									}),
									core.Text{
										ContentFunc: func() string {
											store.Rev.Get()
											store.StatusRev.Get()
											n := 0
											if w := store.ActiveWindow(); w != nil && w.Layout != nil {
												for _, l := range w.Layout.AllLayers() {
													if l.Tree == nil {
														continue
													}
													for _, bid := range l.Tree.BlockOrder() {
														if b := store.Blocks[bid]; b != nil && !b.ReadOnly {
															n++
														}
													}
												}
											}
											return fmt.Sprintf("%s · %d", store.Strings().BroadcastActive, n)
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 10.5, FontWeight: ui.Bold, Color: store.Palette().StatusBlocked}
										},
									},
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										FlexGrow:       1,
										Height:         core.Pt(26),
										Padding:        core.Symmetric(0, 9),
										CornerRadius:   7,
										BorderCurve:    core.BorderCurveContinuous,
										Background:     p.InputBG,
										BorderWidth:    1,
										BorderColor:    theme.WithAlpha(p.StatusBlocked, 0.35),
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Input{
										TestID:      "broadcast-input",
										Placeholder: store.Strings().BroadcastPlaceholder,
										Value:       bcastInput.Get,
										OnChange:    bcastInput.Set,
										OnSubmit:    func(string) { sendBroadcast() },
										StyleFunc: func() core.Style {
											p := store.Palette()
											return core.Style{FontSize: 12, FontFamily: ui.Mono, Color: p.Text, PlaceholderColor: p.TextFaint}
										},
									},
								},
							},
							core.View{
								TestID: "broadcast-stop",
								OnPress: func(core.PressEvent) {
									store.Dispatch("pane.broadcast.toggle", nil)
								},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{
										Height:         core.Pt(24),
										Padding:        core.Symmetric(0, 10),
										CornerRadius:   6,
										BorderCurve:    core.BorderCurveContinuous,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Background:     theme.WithAlpha(p.StatusBlocked, 0.22),
										BorderWidth:    1,
										BorderColor:    theme.WithAlpha(p.StatusBlocked, 0.45),
										Cursor:         core.CursorPointer,
										Transition:     motion.FastTransition,
										Active:         motion.PressScale(),
									}
								},
								Children: []core.Node{
									theme.Textf(func() string { return store.Strings().StopBroadcast }, 11, ui.Semibold, func() core.Color { return store.Palette().StatusBlocked }),
								},
							},
						},
					}
				},
			},
		},
	}
}

func clampRatio(r float64) float64 {
	if r < layout.MinRatio {
		return layout.MinRatio
	}
	if r > layout.MaxRatio {
		return layout.MaxRatio
	}
	return r
}

func dividerMidpoint(axis layout.Axis, parent layout.Rect, ratio float64) (float64, float64) {
	if axis == layout.AxisHorizontal {
		return parent.X + parent.W*ratio, parent.Y + parent.H*0.5
	}
	return parent.X + parent.W*0.5, parent.Y + parent.H*ratio
}

func collectDividers(n *layout.Node, r layout.Rect, path string, out *[]splitDivider) {
	if n == nil || n.IsLeaf() {
		return
	}
	ratio := n.Ratio
	if ratio < layout.MinRatio || ratio > layout.MaxRatio {
		ratio = layout.DefaultRatio
	}
	*out = append(*out, splitDivider{
		Path:       path,
		Axis:       n.Axis,
		Ratio:      ratio,
		ParentRect: r,
	})
	var r0, r1 layout.Rect
	if n.Axis == layout.AxisHorizontal {
		w0 := r.W * ratio
		r0 = layout.Rect{X: r.X, Y: r.Y, W: w0, H: r.H}
		r1 = layout.Rect{X: r.X + w0, Y: r.Y, W: r.W - w0, H: r.H}
	} else {
		h0 := r.H * ratio
		r0 = layout.Rect{X: r.X, Y: r.Y, W: r.W, H: h0}
		r1 = layout.Rect{X: r.X, Y: r.Y + h0, W: r.W, H: r.H - h0}
	}
	p0, p1 := "0", "1"
	if path != "" {
		p0 = path + ".0"
		p1 = path + ".1"
	}
	collectDividers(n.First, r0, p0, out)
	collectDividers(n.Second, r1, p1, out)
}

// inferSplitStartRect calculates the tight starting edge sliver where a newly
// split pane starts so it glides open flush against its shrinking sibling without 0px collapse.
func inferSplitStartRect(dst layout.Rect, prevRects, nextRects map[string]layout.Rect) layout.Rect {
	const eps = 0.015
	const minFrac = 0.06
	for id, prev := range prevRects {
		sib, ok := nextRects[id]
		if !ok {
			continue
		}
		// Was dst carved out of prev?
		if dst.X >= prev.X-eps && dst.Y >= prev.Y-eps &&
			dst.X+dst.W <= prev.X+prev.W+eps && dst.Y+dst.H <= prev.Y+prev.H+eps {
			// Split Right: sibling sits immediately to the left of dst
			if math.Abs((sib.X+sib.W)-dst.X) < eps && math.Abs(sib.Y-dst.Y) < eps {
				w := dst.W * minFrac
				return layout.Rect{X: prev.X + prev.W - w, Y: dst.Y, W: w, H: dst.H}
			}
			// Split Left: sibling sits immediately to the right of dst
			if math.Abs((dst.X+dst.W)-sib.X) < eps && math.Abs(sib.Y-dst.Y) < eps {
				w := dst.W * minFrac
				return layout.Rect{X: prev.X, Y: dst.Y, W: w, H: dst.H}
			}
			// Split Down: sibling sits immediately above dst
			if math.Abs((sib.Y+sib.H)-dst.Y) < eps && math.Abs(sib.X-dst.X) < eps {
				h := dst.H * minFrac
				return layout.Rect{X: dst.X, Y: prev.Y + prev.H - h, W: dst.W, H: h}
			}
			// Split Up: sibling sits immediately below dst
			if math.Abs((dst.Y+dst.H)-sib.Y) < eps && math.Abs(sib.X-dst.X) < eps {
				h := dst.H * minFrac
				return layout.Rect{X: dst.X, Y: prev.Y, W: dst.W, H: h}
			}
		}
	}
	// Fallback: expand from right/bottom edge of destination rect.
	if dst.W <= dst.H {
		w := dst.W * minFrac
		return layout.Rect{X: dst.X + dst.W - w, Y: dst.Y, W: w, H: dst.H}
	}
	h := dst.H * minFrac
	return layout.Rect{X: dst.X, Y: dst.Y + dst.H - h, W: dst.W, H: h}
}

func rectNearlyEqual(a, b layout.Rect) bool {
	const eps = 0.0005
	return math.Abs(a.X-b.X) < eps && math.Abs(a.Y-b.Y) < eps && math.Abs(a.W-b.W) < eps && math.Abs(a.H-b.H) < eps
}

func renderFloatingLayer(cx *core.Scope, store *state.Store, fl *layout.Layer, focusedID string, wsSize *core.Signal[core.Size]) core.Node {
	var blockID string
	if fl.Tree != nil {
		if order := fl.Tree.BlockOrder(); len(order) > 0 {
			blockID = order[0]
		}
	}
	if blockID == "" {
		return core.Group{}
	}
	blk := store.Blocks[blockID]
	title := "Float"
	if blk != nil && blk.Title != "" {
		title = blk.Title
	}
	isFocused := blockID == focusedID

	dragging := core.NewSignal(cx, false)
	resizing := core.NewSignal(cx, false)
	var startPage core.Point
	var startX, startY, startW, startH float64

	return core.View{
		TestID: "floating-layer-" + fl.LayerID,
		OnPressDown: func(core.PressEvent) {
			store.RaiseFloating(fl.LayerID)
		},
		OnMouseMove: func(ev core.MouseEvent) {
			sz := wsSize.Get()
			if sz.Width <= 20 || sz.Height <= 20 {
				return
			}
			dx := float64(ev.PagePosition.X-startPage.X) / float64(sz.Width)
			dy := float64(ev.PagePosition.Y-startPage.Y) / float64(sz.Height)
			if dragging.Get() {
				store.MoveFloating(fl.LayerID, startX+dx, startY+dy)
			} else if resizing.Get() {
				store.ResizeFloating(fl.LayerID, startW+dx, startH+dy)
			}
		},
		OnPressUp: func(core.PressEvent) {
			dragging.Set(false)
			resizing.Set(false)
		},
		StyleFunc: func() core.Style {
			p := store.Palette()
			border := p.Border
			if isFocused {
				border = p.Accent
			}
			return core.Style{
				Position:     core.Absolute,
				Left:         core.Pct(float32(fl.Bounds[0] * 100)),
				Top:          core.Pct(float32(fl.Bounds[1] * 100)),
				Width:        core.Pct(float32(fl.Bounds[2] * 100)),
				Height:       core.Pct(float32(fl.Bounds[3] * 100)),
				ZIndex:       15 + fl.ZIndex,
				CornerRadius: 12,
				BorderCurve:  core.BorderCurveContinuous,
				Overflow:     core.Hidden,
				Background:   p.TermBG,
				BorderWidth:  1,
				BorderColor:  border,
				Shadows:      motion.ModalShadows(p.Dark),
				Transition:   motion.PaneTransition,
			}
		},
		Children: []core.Node{
			// Draggable floating titlebar
			core.View{
				OnPressDown: func(ev core.PressEvent) {
					store.RaiseFloating(fl.LayerID)
					dragging.Set(true)
					startPage = ev.PagePosition
					startX, startY = fl.Bounds[0], fl.Bounds[1]
				},
				OnPressUp: func(core.PressEvent) {
					dragging.Set(false)
				},
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Height:         core.Pt(28),
						Padding:        core.Symmetric(0, 10),
						Background:     p.ElevatedBG,
						Borders:        core.Edges{Bottom: 1},
						BorderColors:   core.EdgeColors{Bottom: p.Hairline},
						Cursor:         core.CursorGrab,
						FlexShrink:     core.NoShrink,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							theme.Icon(lucide.PictureInPicture2, 12, func() core.Color { return store.Palette().Accent }),
							theme.Text(title, 11, ui.Semibold, func() core.Color { return store.Palette().Text }),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							floatBtn(store, lucide.Minus, store.Strings().Minimize, "float-min-"+fl.LayerID, func() {
								store.Dispatch("pane.minimize_floating", map[string]any{"layer_id": fl.LayerID})
							}),
							floatBtn(store, lucide.X, store.Strings().Close, "float-close-"+fl.LayerID, func() {
								store.CloseFloatingLayer(fl.LayerID)
							}),
						},
					},
				},
			},
			pane.View{
				Store:      store,
				BlockID:    blockID,
				IsFloating: true,
				IsFocused:  isFocused,
			},
			// Bottom-right corner resize handle
			core.View{
				TestID: "float-resize-" + fl.LayerID,
				OnPressDown: func(ev core.PressEvent) {
					store.RaiseFloating(fl.LayerID)
					resizing.Set(true)
					startPage = ev.PagePosition
					startW, startH = fl.Bounds[2], fl.Bounds[3]
				},
				OnPressUp: func(core.PressEvent) {
					resizing.Set(false)
				},
				Style: core.Style{
					Position: core.Absolute,
					Right:    core.Pt(0),
					Bottom:   core.Pt(0),
					Width:    core.Pt(14),
					Height:   core.Pt(14),
					ZIndex:   5,
					Cursor:   core.CursorGrab,
				},
			},
		},
	}
}

func floatBtn(store *state.Store, icon func() *core.SVG, label, testID string, onPress func()) core.Node {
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
				Width:          core.Pt(20),
				Height:         core.Pt(20),
				CornerRadius:   4,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			theme.Icon(icon, 12, func() core.Color { return store.Palette().TextMuted }),
		},
	}
}
