package palette

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	maxPaletteVisible       = 14
	maxPaletteEmptyActions  = 8
	maxPaletteEmptyThemes   = 4
	maxPaletteEmptySnippets = 2
)

type iconKind int

const (
	iconNone iconKind = iota
	iconSession
	iconTab
	iconPane
	iconAction
	iconLayout
	iconSnippet
	iconTheme
)

func iconForKind(k iconKind) func() *core.SVG {
	switch k {
	case iconSession:
		return lucide.Layers
	case iconTab:
		return lucide.AppWindow
	case iconPane:
		return lucide.Terminal
	case iconAction:
		return lucide.Command
	case iconLayout:
		return lucide.LayoutGrid
	case iconSnippet:
		return lucide.Bookmark
	case iconTheme:
		return lucide.Palette
	default:
		return nil
	}
}

type entry struct {
	ID       string
	Group    string
	Title    string
	Subtitle string
	Shortcut string
	IconKind iconKind
	Swatches []core.Color
	Run      func()
	score    int
	order    int
}

type filteredResult struct {
	Items []entry
	Total int
}

// View renders the Weft Command Palette modal overlay with ranked fuzzy search across
// Sessions, Tabs, Panes, Actions, Snippets, and Ghostty Themes.
type View struct {
	Store *state.Store
}

func (v View) Render(cx *core.Scope) core.Node {
	store := v.Store
	query := core.NewSignal(cx, "")
	selected := core.NewSignal(cx, 0)

	var lastResult filteredResult
	filtered := core.NewMemoFunc(cx, func() filteredResult {
		// Freeze results while the modal is playing its exit fade so executing an action
		// (which bumps store.Rev) never triggers an invisible palette rebuild.
		if !store.PaletteOpen.Get() && len(lastResult.Items) > 0 {
			return lastResult
		}
		store.Rev.Get()
		tr := store.Strings()
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		qASCII := isASCIIString(q)
		dark := store.IsDark()
		var out []entry
		seq := 0

		add := func(e entry) {
			if q == "" {
				e.order = seq
				seq++
				out = append(out, e)
				return
			}
			sc, ok := fuzzyScoreLower(q, qASCII, e.Title, e.Subtitle, e.Group)
			if ok {
				e.score = sc
				e.order = seq
				seq++
				out = append(out, e)
			}
		}

		// Sessions
		for _, sess := range store.Sessions {
			sess := sess
			add(entry{
				ID:       "sess-" + sess.SessionID,
				Group:    tr.GroupSessions,
				Title:    sess.Label,
				Subtitle: fmt.Sprintf("%d tabs", len(sess.Windows)),
				IconKind: iconSession,
				Run:      func() { store.SelectSession(sess.SessionID) },
			})
		}

		// Tabs
		for _, sess := range store.Sessions {
			sess := sess
			for _, w := range sess.Windows {
				w := w
				add(entry{
					ID:       "tab-" + w.WindowID,
					Group:    tr.GroupTabs,
					Title:    w.Label,
					Subtitle: sess.Label,
					IconKind: iconTab,
					Run:      func() { store.SelectWindow(sess.SessionID, w.WindowID) },
				})
			}
		}

		// Panes (Open Quickly enriched with Git branch & live agent state)
		for id, blk := range store.Blocks {
			id, blk := id, blk
			subParts := []string{}
			if blk.GitBranch != "" {
				br := blk.GitBranch
				if blk.GitDirty {
					br += "*"
				}
				subParts = append(subParts, br)
			}
			if blk.Pwd != "" {
				subParts = append(subParts, blk.Pwd)
			}
			if blk.Status.State != "" && blk.Status.State != "idle" {
				subParts = append(subParts, blk.Status.State)
			}
			add(entry{
				ID:       "pane-" + id,
				Group:    tr.GroupPanes,
				Title:    blk.Title,
				Subtitle: strings.Join(subParts, " · "),
				IconKind: iconPane,
				Run:      func() { store.FocusBlock(id) },
			})
		}

		// Actions (ordered by everyday frequency so empty-query view surfaces top commands first)
		actions := []struct {
			title, action, shortcut string
			args                    map[string]any
		}{
			{tr.SplitRight, "pane.split", "mod+d", map[string]any{"direction": "right"}},
			{tr.SplitDown, "pane.split", "shift+mod+d", map[string]any{"direction": "down"}},
			{tr.NewTab, "client.tab.new", "mod+t", nil},
			{tr.NewSession, "session.new", "", nil},
			{tr.ZoomPane, "pane.zoom", "shift+mod+z", nil},
			{tr.BalanceSplits, "pane.balance", "ctrl+a b", nil},
			{tr.MenuFind, "client.find.open", "mod+f", nil},
			{tr.Snippets, "client.snippets.toggle", "shift+mod+s", nil},
			{tr.QuickSelect, "client.quick_select.toggle", "shift+mod+o", nil},
			{tr.Settings, "client.settings", "mod+,", nil},
			{tr.ToggleSidebar, "client.sidebar.toggle", "mod+b", nil},
			{tr.MenuClear, "weft.terminal.clear", "", nil},
			{tr.SwapNextPane, "pane.swap_next", "ctrl+a s", nil},
			{tr.NewFloatingPane, "pane.new_floating", "", nil},
			{tr.FloatPane, "pane.float", "ctrl+a f", nil},
			{tr.BroadcastInput, "pane.broadcast.toggle", "alt+shift+mod+i", nil},
			{tr.ReadOnlyLock, "pane.readonly.toggle", "ctrl+a r", nil},
			{tr.CopyMode, "pane.copy_mode.enter", "ctrl+a [", nil},
			{tr.Inspector, "client.inspector.toggle", "alt+mod+i", nil},
			{tr.CopyScrollback, "pane.scrollback.copy", "", nil},
			{tr.ExportTranscript, "pane.scrollback.export", "", nil},
			{tr.ShowStatusBar, "client.statusbar.toggle", "", nil},
			{tr.DuplicateTab, "client.tab.duplicate", "", nil},
			{tr.Rename, "client.tab.rename", "mod+r", nil},
			{tr.Activity, "client.sidebar.activity.toggle", "", nil},
			{tr.PairMobileDevice + "…", "client.pair_device", "", nil},
			{tr.ReloadConfig, "client.config.reload", "", nil},
			{tr.MenuToggleTheme, "client.appearance.switch_mode", "", nil},
			{tr.MenuReset, "weft.terminal.reset", "", nil},
			{tr.MenuUndoClose, "session.undo_close", "shift+mod+t", nil},
			{tr.MenuFontInc, "client.font.increase", "mod+=", nil},
			{tr.MenuFontDec, "client.font.decrease", "mod+-", nil},
			{tr.MenuFontReset, "client.font.reset", "mod+0", nil},
			{tr.MenuPrevPrompt, "client.prompt.previous", "mod+up", nil},
			{tr.MenuNextPrompt, "client.prompt.next", "mod+down", nil},
			{tr.JumpNextUnread, "client.unread.next", "shift+mod+u", nil},
			{tr.OpenBrowserSplit, "client.browser.open", "", map[string]any{"url": "http://127.0.0.1:3000"}},
			{tr.OpenDiffSplit, "client.diff.open", "", map[string]any{"source": "unstaged"}},
			{tr.SaveRecipe, "client.recipe.save", "", nil},
			{tr.ToggleQuickTerminal, "client.quick_terminal.toggle", "alt+grave", nil},
			{tr.AgentsAndHooks, "client.settings.agents", "", nil},
		}
		for _, cmd := range store.Commands() {
			add(entry{
				ID:       "act-" + cmd.Action,
				Group:    tr.GroupActions,
				Title:    cmd.Title(),
				Shortcut: formatShortcut(cmd.Shortcut),
				IconKind: iconAction,
				Run:      func() { store.Dispatch(cmd.Action, nil) },
			})
		}
		panes := store.HostPanes()
		for _, flavor := range slices.Sorted(maps.Keys(panes)) {
			add(entry{
				ID:       "open-" + flavor,
				Group:    tr.GroupActions,
				Title:    panes[flavor].Title(),
				IconKind: iconPane,
				Run:      func() { store.OpenHostPane(flavor, "") },
			})
		}
		shown := 0
		for _, a := range actions {
			if !store.Allowed(a.action) {
				continue
			}
			if q == "" && shown >= maxPaletteEmptyActions {
				break
			}
			shown++
			a := a
			add(entry{
				ID:       "act-" + a.action + "-" + a.title,
				Group:    tr.GroupActions,
				Title:    a.title,
				Shortcut: formatShortcut(a.shortcut),
				IconKind: iconAction,
				Run:      func() { store.Dispatch(a.action, a.args) },
			})
		}

		// Layout Presets
		presets := []struct {
			title, id string
		}{
			{tr.LayoutTwoCols, "2-columns"},
			{tr.LayoutMainStack, "main-stack"},
			{tr.LayoutGrid2x2, "2x2-grid"},
			{tr.LayoutThreeCols, "3-columns"},
		}
		for _, pr := range presets {
			if !store.Allowed("layout.preset") {
				break
			}
			pr := pr
			add(entry{
				ID:       "layout-" + pr.id,
				Group:    tr.GroupLayouts,
				Title:    pr.title,
				IconKind: iconLayout,
				Run:      func() { store.Dispatch("layout.preset", map[string]any{"preset": pr.id}) },
			})
		}

		// Workspace Recipes (built-in & user-saved layout templates)
		for _, r := range store.ListRecipes() {
			if !store.Allowed("client.recipe.open") {
				break
			}
			r := r
			add(entry{
				ID:       "recipe-" + r.Name,
				Group:    tr.Recipes,
				Title:    r.Name,
				Subtitle: r.Description,
				IconKind: iconLayout,
				Run:      func() { store.OpenRecipe(r.Name) },
			})
		}

		// Saved Command Snippets
		snips := store.Snippets.Get()
		for i, sn := range snips {
			if !store.Allowed("client.snippets.toggle") || (q == "" && i >= maxPaletteEmptySnippets) {
				break
			}
			sn := sn
			add(entry{
				ID:       "snip-" + sn.ID,
				Group:    tr.GroupSnippets,
				Title:    sn.Title,
				Subtitle: sn.Command,
				IconKind: iconSnippet,
				Run:      func() { store.RunSnippet(sn, false) },
			})
		}

		// User-defined Lua actions from init.lua
		if mgr := store.ConfigManager(); mgr != nil {
			if snap := mgr.Snapshot(); snap != nil && len(snap.Actions) > 0 {
				names := make([]string, 0, len(snap.Actions))
				for name, spec := range snap.Actions {
					if spec.HasRunner {
						names = append(names, name)
					}
				}
				sort.Strings(names)
				for _, name := range names {
					name := name
					spec := snap.Actions[name]
					add(entry{
						ID:       "lua-" + name,
						Group:    "Lua",
						Title:    name,
						Subtitle: spec.Description,
						IconKind: iconAction,
						Run:      func() { store.Dispatch(name, nil) },
					})
				}
			}
		}

		// Ghostty Themes (curated popular themes when empty query; ranked full search when typing)
		if q == "" {
			for i, name := range state.PopularThemes {
				if i >= maxPaletteEmptyThemes {
					break
				}
				name := name
				th := theme.ResolveTerminalTheme(name, dark)
				add(entry{
					ID:       "theme-" + name,
					Group:    tr.GroupThemes,
					Title:    name,
					IconKind: iconTheme,
					Swatches: []core.Color{th.Background, th.Palette[1], th.Palette[2], th.Palette[4], th.Palette[5]},
					Run:      func() { store.Dispatch("client.theme.change", map[string]any{"theme": name}) },
				})
			}
		} else {
			type themeMatch struct {
				name  string
				score int
			}
			var matched []themeMatch
			themeGroup := tr.GroupThemes + " theme"
			// Pre-score the constant themeGroup once instead of re-scanning it for all 400+ themes.
			groupScore, groupOK := scoreField(q, themeGroup)
			groupASCII := isASCIIString(themeGroup)
			for _, name := range theme.GhosttyThemes() {
				if sc, ok := fuzzyScoreLowerWithGroup(q, qASCII, name, themeGroup, groupScore, groupOK, groupASCII); ok {
					matched = append(matched, themeMatch{name: name, score: sc})
				}
			}
			sort.SliceStable(matched, func(i, j int) bool {
				return matched[i].score > matched[j].score
			})
			if len(matched) > 10 {
				matched = matched[:10]
			}
			for _, m := range matched {
				name := m.name
				th := theme.ResolveTerminalTheme(name, dark)
				themeScore := m.score
				// Keep exact theme name matches at full score, while preventing 400+
				// theme names from outranking primary commands on short partial queries.
				if themeScore < 1150 {
					themeScore -= 120
				}
				out = append(out, entry{
					ID:       "theme-" + name,
					Group:    tr.GroupThemes,
					Title:    name,
					IconKind: iconTheme,
					Swatches: []core.Color{th.Background, th.Palette[1], th.Palette[2], th.Palette[4], th.Palette[5]},
					Run:      func() { store.Dispatch("client.theme.change", map[string]any{"theme": name}) },
					score:    themeScore,
					order:    seq,
				})
				seq++
			}
		}

		if q != "" {
			sort.SliceStable(out, func(i, j int) bool {
				if out[i].score != out[j].score {
					return out[i].score > out[j].score
				}
				return out[i].order < out[j].order
			})
		}

		total := len(out)
		if len(out) > maxPaletteVisible {
			out = out[:maxPaletteVisible]
		}
		res := filteredResult{Items: out, Total: total}
		lastResult = res
		return res
	}, nil)

	slotRefs := make([]*core.Ref, maxPaletteVisible)
	for i := range slotRefs {
		slotRefs[i] = &core.Ref{}
	}
	revealSelected := func(idx int) {
		if idx >= 0 && idx < len(slotRefs) && slotRefs[idx] != nil {
			slotRefs[idx].Reveal(core.RevealOptions{Animated: true})
		}
	}

	executeSelected := func() {
		if !store.PaletteOpen.Get() {
			return
		}
		items := filtered.GetUntracked().Items
		if len(items) == 0 {
			return
		}
		idx := selected.Get()
		if idx < 0 || idx >= len(items) {
			idx = 0
		}
		store.PaletteOpen.Set(false)
		items[idx].Run()
	}

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		store.PaletteOpen.Set(false)
	})
	cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways}, func() {
		n := len(filtered.GetUntracked().Items)
		if n > 0 {
			next := (selected.Get() + 1) % n
			selected.Set(next)
			revealSelected(next)
		}
	})
	cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() {
		n := len(filtered.GetUntracked().Items)
		if n > 0 {
			next := (selected.Get() - 1 + n) % n
			selected.Set(next)
			revealSelected(next)
		}
	})
	cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, executeSelected)

	scrimMotion := core.NewMotion(cx, &motion.ScrimEnter)
	scrimMotion.Exit(motion.ScrimExit)
	cardMotion := core.NewMotion(cx, &motion.ModalEnter)
	cardMotion.Exit(motion.ModalExit)

	return core.View{
		TestID: "palette-overlay",
		Style: core.Style{
			Position:   core.Absolute,
			Left:       core.Pt(0),
			Top:        core.Pt(0),
			Right:      core.Pt(0),
			Bottom:     core.Pt(0),
			ZIndex:     100,
			AlignItems: core.AlignCenter,
			Padding:    core.Edges{Top: 68, Left: 16, Right: 16},
		},
		Children: []core.Node{
			// Frosted animated backdrop
			core.View{
				OnPress: func(core.PressEvent) { store.PaletteOpen.Set(false) },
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
			// Frosted glass Spotlight-style palette card
			core.View{
				TestID: "palette-modal",
				StyleFunc: func() core.Style {
					p := store.Palette()
					s := core.Style{
						Width:           core.Pct(100),
						MaxWidth:        core.Pt(560),
						MaxHeight:       core.Pt(456),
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
					// Search input row
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          8,
								Height:       core.Pt(44),
								Padding:      core.Symmetric(0, 14),
								Borders:      core.Edges{Bottom: 1},
								BorderColors: core.EdgeColors{Bottom: p.Hairline},
								FlexShrink:   core.NoShrink,
							}
						},
						Children: []core.Node{
							theme.Icon(lucide.Search, 15, func() core.Color { return store.Palette().Accent }),
							core.Input{
								TestID:      "palette-input",
								AutoFocus:   true,
								Placeholder: store.Strings().PalettePlaceholder,
								Value:       query.Get,
								OnChange: func(text string) {
									query.Set(text)
									selected.Set(0)
								},
								OnSubmit: func(string) { executeSelected() },
								Style:    core.Style{FlexGrow: 1, Height: core.Pt(34), FontSize: 13},
								StyleFunc: func() core.Style {
									p := store.Palette()
									return core.Style{Color: p.Text, PlaceholderColor: p.TextFaint}
								},
							},
						},
					},
					// Ranked/grouped results: slot-pooled via core.Each keyed by visible row index
					// so typing only patches text/icons in-place instead of tearing down views on every keystroke.
					core.Scroll{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Padding: core.Edges{Top: 6, Bottom: 12, Left: 8, Right: 8}},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(filtered.Get().Items) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
										Children: []core.Node{
											theme.Textf(func() string { return store.Strings().NoResults }, 12, ui.Regular, func() core.Color { return store.Palette().TextFaint }),
										},
									}
								},
							},
							core.Each(
								func() []int {
									n := len(filtered.Get().Items)
									slots := make([]int, n)
									for i := 0; i < n; i++ {
										slots[i] = i
									}
									return slots
								},
								func(slot int) int { return slot },
								func(cx *core.Scope, slotFn func() int, _ func() int) core.Node {
									slot := slotFn()
									curItem := func() entry {
										items := filtered.Get().Items
										if slot >= 0 && slot < len(items) {
											return items[slot]
										}
										return entry{}
									}
									iconMemo := core.NewMemo(cx, func() iconKind {
										return curItem().IconKind
									})
									hasSubtitle := core.NewMemo(cx, func() bool {
										return curItem().Subtitle != ""
									})
									hasShortcut := core.NewMemo(cx, func() bool {
										return curItem().Shortcut != ""
									})
									hasSwatches := core.NewMemo(cx, func() bool {
										return len(curItem().Swatches) > 0
									})
									showGroupTag := core.NewMemo(cx, func() bool {
										it := curItem()
										return strings.TrimSpace(query.Get()) != "" && it.Shortcut == "" && it.Group != ""
									})
									showGroupHeader := core.NewMemo(cx, func() bool {
										if strings.TrimSpace(query.Get()) != "" {
											return false
										}
										items := filtered.Get().Items
										if slot < 0 || slot >= len(items) {
											return false
										}
										return slot == 0 || items[slot-1].Group != items[slot].Group
									})

									return core.View{
										Children: []core.Node{
											core.Show{
												When: showGroupHeader.Get,
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Padding: core.Edges{Top: 6, Bottom: 3, Left: 8}},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return strings.ToUpper(curItem().Group) },
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 10, FontWeight: ui.Bold, Color: store.Palette().TextFaint}
																},
															},
														},
													}
												},
											},
											core.View{
												Ref:    slotRefs[slot],
												TestID: fmt.Sprintf("palette-item-%d", slot),
												OnPress: func(core.PressEvent) {
													items := filtered.GetUntracked().Items
													if slot < 0 || slot >= len(items) {
														return
													}
													run := items[slot].Run
													store.PaletteOpen.Set(false)
													if run != nil {
														run()
													}
												},
												StyleFunc: func() core.Style {
													pal := store.Palette()
													bg := core.RGBA(0, 0)
													if selected.Get() == slot {
														bg = pal.ActiveBG
													}
													return core.Style{
														Direction:      core.Row,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifySpaceBetween,
														Height:         core.Pt(36),
														Padding:        core.Symmetric(0, 11),
														CornerRadius:   9,
														BorderCurve:    core.BorderCurveContinuous,
														Background:     bg,
														Cursor:         core.CursorPointer,
														Transition:     motion.FastTransition,
														Hover:          &core.Style{Background: pal.HoverBG},
														Active:         motion.PressScale(),
													}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															core.Dynamic(func(cx *core.Scope) core.Node {
																ic := iconForKind(iconMemo.Get())
																if ic == nil {
																	return core.Group{}
																}
																return theme.Icon(ic, 13.5, func() core.Color {
																	pal := store.Palette()
																	if selected.Get() == slot {
																		return pal.Accent
																	}
																	return pal.TextFaint
																})
															}),
															core.Text{
																ContentFunc: func() string { return curItem().Title },
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 12.5, FontWeight: ui.Medium, Color: store.Palette().Text}
																},
															},
															core.Show{
																When: hasSubtitle.Get,
																Then: func(cx *core.Scope) core.Node {
																	return core.Text{
																		ContentFunc: func() string { return curItem().Subtitle },
																		MaxLines:    1,
																		StyleFunc: func() core.Style {
																			return core.Style{FontSize: 11, Color: store.Palette().TextFaint}
																		},
																	}
																},
															},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
														Children: []core.Node{
															core.Show{
																When: showGroupTag.Get,
																Then: func(cx *core.Scope) core.Node {
																	return core.Text{
																		ContentFunc: func() string { return curItem().Group },
																		StyleFunc: func() core.Style {
																			return core.Style{FontSize: 10, Color: store.Palette().TextFaint}
																		},
																	}
																},
															},
															core.Show{
																When: hasSwatches.Get,
																Then: func(cx *core.Scope) core.Node {
																	dots := make([]core.Node, 5)
																	for di := 0; di < 5; di++ {
																		di := di
																		dots[di] = core.View{
																			StyleFunc: func() core.Style {
																				pal := store.Palette()
																				sw := curItem().Swatches
																				var bg core.Color
																				if di < len(sw) {
																					bg = sw[di]
																				}
																				return core.Style{
																					Width:        core.Pt(10),
																					Height:       core.Pt(10),
																					CornerRadius: 3,
																					Background:   bg,
																					BorderWidth:  1,
																					BorderColor:  pal.Hairline,
																				}
																			},
																		}
																	}
																	return core.View{
																		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3},
																		Children: dots,
																	}
																},
															},
															core.Show{
																When: hasShortcut.Get,
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		StyleFunc: func() core.Style {
																			pal := store.Palette()
																			return core.Style{
																				Padding:      core.Symmetric(2, 6),
																				CornerRadius: 5,
																				Background:   pal.InputBG,
																				BorderWidth:  1,
																				BorderColor:  pal.Hairline,
																			}
																		},
																		Children: []core.Node{
																			core.Text{
																				ContentFunc: func() string { return curItem().Shortcut },
																				StyleFunc: func() core.Style {
																					return core.Style{FontSize: 10, FontFamily: ui.Mono, Color: store.Palette().TextMuted}
																				},
																			},
																		},
																	}
																},
															},
														},
													},
												},
											},
										},
									}
								},
							),
						},
					},
					// Keyboard hints + match count footer bar
					core.View{
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(32),
								Padding:        core.Symmetric(0, 14),
								Borders:        core.Edges{Top: 1},
								BorderColors:   core.EdgeColors{Top: p.Hairline},
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
								Children: []core.Node{
									keyHintChip(store, "↑↓", store.Strings().Navigate),
									keyHintChip(store, "↵", store.Strings().Select),
									keyHintChip(store, "Esc", store.Strings().Close),
								},
							},
							theme.Textf(func() string {
								res := filtered.Get()
								if strings.TrimSpace(query.Get()) == "" {
									return store.AppName()
								}
								if res.Total > len(res.Items) {
									return fmt.Sprintf("%d / %d", len(res.Items), res.Total)
								}
								return fmt.Sprintf("%d", res.Total)
							}, 10.5, ui.Medium, func() core.Color { return store.Palette().TextFaint }),
						},
					},
				},
			},
		},
	}
}

func keyHintChip(store *state.Store, k, label string) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Padding:      core.Symmetric(1, 5),
						CornerRadius: 4,
						Background:   p.InputBG,
						BorderWidth:  1,
						BorderColor:  p.Hairline,
					}
				},
				Children: []core.Node{
					theme.Text(k, 9.5, ui.Medium, func() core.Color { return store.Palette().TextMuted }),
				},
			},
			theme.Text(label, 10.5, ui.Regular, func() core.Color { return store.Palette().TextFaint }),
		},
	}
}

func formatShortcut(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	wrotePart := false
	for i := 0; i < len(s); {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
			i++
		}
		part := s[start:i]
		if wrotePart {
			b.WriteByte(' ')
		}
		wrotePart = true
		for rest := part; ; {
			tok, after, hasPlus := strings.Cut(rest, "+")
			switch tok {
			case "mod":
				b.WriteString("⌘")
			case "shift":
				b.WriteString("⇧")
			case "alt":
				b.WriteString("⌥")
			case "ctrl":
				b.WriteString("⌃")
			default:
				if len(tok) == 1 && tok[0] >= 'a' && tok[0] <= 'z' {
					b.WriteByte(tok[0] - ('a' - 'A'))
				} else {
					b.WriteString(strings.ToUpper(tok))
				}
			}
			if !hasPlus {
				break
			}
			rest = after
		}
	}
	return b.String()
}

var wordBoundaryTable = func() [256]bool {
	var t [256]bool
	for _, b := range []byte{' ', '\t', '\n', '\v', '\f', '\r', '-', '_', '/', '.', ':'} {
		t[b] = true
	}
	return t
}()

// FuzzyScore evaluates how well query matches an entry's title, subtitle, and group.
// Higher scores rank closer matches (exact > prefix > acronym/word-boundary > contiguous > scattered).
func FuzzyScore(query, title, subtitle, group string) (int, bool) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return 0, true
	}
	if len(trimmed) <= 128 {
		ascii := true
		hasUpper := false
		for i := 0; i < len(trimmed); i++ {
			c := trimmed[i]
			if c >= utf8.RuneSelf {
				ascii = false
				break
			}
			if c >= 'A' && c <= 'Z' {
				hasUpper = true
			}
		}
		if ascii {
			if !hasUpper {
				return fuzzyScoreLowerASCII(trimmed, title, subtitle, group)
			}
			var qBuf [128]byte
			for i := 0; i < len(trimmed); i++ {
				qBuf[i] = lowerASCIIByte(trimmed[i])
			}
			return fuzzyScoreLowerASCII(qBuf[:len(trimmed)], title, subtitle, group)
		}
	}
	q := strings.ToLower(trimmed)
	return fuzzyScoreLower(q, isASCIIString(q), title, subtitle, group)
}

func fuzzyScoreLower(q string, qASCII bool, title, subtitle, group string) (int, bool) {
	if q == "" {
		return 0, true
	}
	if qASCII && len(q) <= 128 {
		return fuzzyScoreLowerASCII(q, title, subtitle, group)
	}
	best := -1
	if sc, ok := scoreField(q, title); ok {
		best = sc + 200
	}
	if subtitle != "" {
		if sc, ok := scoreField(q, subtitle); ok && sc+60 > best {
			best = sc + 60
		}
	}
	if group != "" {
		if sc, ok := scoreField(q, group); ok && sc > best {
			best = sc
		}
	}
	if best < 0 && (subtitle != "" || group != "") {
		if sc, ok := scoreField(q, title+" "+subtitle+" "+group); ok {
			best = sc - 20
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

func fuzzyScoreLowerWithGroup(q string, qASCII bool, title, group string, groupScore int, groupOK, groupASCII bool) (int, bool) {
	if q == "" {
		return 0, true
	}
	if qASCII && len(q) <= 128 {
		best := -1
		tASCII := true
		tQi := 0
		if sc, ok, ascii, matchedPrefix := scoreFieldASCII(q, title, !groupOK); ok {
			best = sc + 200
		} else {
			tASCII = ascii
			tQi = matchedPrefix
		}
		if groupOK && groupScore > best {
			best = groupScore
		}
		if best < 0 && group != "" {
			if tASCII && groupASCII {
				if tQi == 0 && q[0] != ' ' {
					return 0, false
				}
				qi := tQi
				if qi < len(q) && q[qi] == ' ' {
					qi++
				}
				if qi < len(q) && q[qi] == ' ' {
					qi++
				}
				if qi < len(q) {
					qi = advanceSubseqASCII(q, qi, group)
				}
				if qi < len(q) {
					return 0, false
				}
				combLen := len(title) + len(group) + 2
				if combLen <= 256 {
					var comb [256]byte
					n := copy(comb[:], title)
					comb[n] = ' '
					comb[n+1] = ' '
					n += 2
					n += copy(comb[n:], group)
					if sc, ok := scoreFieldASCIIBytes(q, comb[:n]); ok {
						best = sc - 20
					}
				} else if sc, ok := scoreFieldCombined(q, title, "", group); ok {
					best = sc - 20
				}
			} else if sc, ok := scoreFieldCombined(q, title, "", group); ok {
				best = sc - 20
			}
		}
		if best < 0 {
			return 0, false
		}
		return best, true
	}
	best := -1
	if sc, ok := scoreField(q, title); ok {
		best = sc + 200
	}
	if groupOK && groupScore > best {
		best = groupScore
	}
	if best < 0 && group != "" {
		if sc, ok := scoreField(q, title+"  "+group); ok {
			best = sc - 20
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

func fuzzyScoreLowerASCII[Q ~string | ~[]byte](q Q, title, subtitle, group string) (int, bool) {
	hasExtra := subtitle != "" || group != ""
	maxFieldScore := max(1000, 200+60*len(q))
	best := -1
	tASCII := true
	tQi := 0
	if sc, ok, ascii, matchedPrefix := scoreFieldASCII(q, title, hasExtra); ok {
		// Title matches take clear precedence over subtitle or group matches.
		best = sc + 200
	} else {
		tASCII = ascii
		tQi = matchedPrefix
	}
	sASCII := true
	sQi := 0
	if subtitle != "" && best < maxFieldScore+60 {
		if sc, ok, ascii, matchedPrefix := scoreFieldASCII(q, subtitle, best < 0 && group != ""); ok {
			if sc+60 > best {
				best = sc + 60
			}
		} else {
			sASCII = ascii
			sQi = matchedPrefix
		}
	}
	if group != "" && best < maxFieldScore {
		if sc, ok, _, _ := scoreFieldASCII(q, group, false); ok {
			if sc > best {
				best = sc
			}
		}
	}
	if best < 0 && hasExtra {
		if tASCII && sASCII {
			// Since q is trimmed (q[0] != ' '), a cross-field match in "title subtitle group"
			// is impossible if neither title nor subtitle matched q[0], or if the remaining
			// suffix of q after title's maximal prefix cannot be matched across " subtitle group".
			if tQi == 0 && sQi == 0 && q[0] != ' ' {
				return 0, false
			}
			if group == "" || isASCIIString(group) {
				qi := tQi
				if qi < len(q) && q[qi] == ' ' {
					qi++
				}
				if qi < len(q) && subtitle != "" {
					qi = advanceSubseqASCII(q, qi, subtitle)
				}
				if qi < len(q) && q[qi] == ' ' {
					qi++
				}
				if qi < len(q) && group != "" {
					qi = advanceSubseqASCII(q, qi, group)
				}
				if qi < len(q) {
					return 0, false
				}
				combLen := len(title) + len(subtitle) + len(group) + 2
				if combLen <= 256 {
					var comb [256]byte
					n := copy(comb[:], title)
					comb[n] = ' '
					n++
					n += copy(comb[n:], subtitle)
					comb[n] = ' '
					n++
					n += copy(comb[n:], group)
					if sc, ok := scoreFieldASCIIBytes(q, comb[:n]); ok {
						best = sc - 20
					}
				} else if sc, ok := scoreFieldCombined(q, title, subtitle, group); ok {
					best = sc - 20
				}
			} else if sc, ok := scoreFieldCombined(q, title, subtitle, group); ok {
				best = sc - 20
			}
		} else if sc, ok := scoreFieldCombined(q, title, subtitle, group); ok {
			best = sc - 20
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

func advanceSubseqASCII[Q ~string | ~[]byte](q Q, qi int, s string) int {
	qLen := len(q)
	qCur := q[qi]
	qHi := upperASCIIByte(qCur)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != qCur && c != qHi {
			continue
		}
		qi++
		if qi == qLen {
			return qi
		}
		qCur = q[qi]
		qHi = upperASCIIByte(qCur)
	}
	return qi
}

func upperASCIIByte(b byte) byte {
	if b >= 'a' && b <= 'z' {
		return b - ('a' - 'A')
	}
	return b
}

// scoreFieldASCII scores lowercase ASCII query q against target in a single pass for non-matches.
// Returns (score, matched, isASCII, matchedPrefixLen).
// When needPrefix is false, the scan exits early once fewer bytes remain in target than unmatched bytes in q.
func scoreFieldASCII[Q ~string | ~[]byte](q Q, target string, needPrefix bool) (int, bool, bool, int) {
	qLen := len(q)
	tLen := len(target)
	if tLen < qLen {
		if !needPrefix {
			return 0, false, true, 0
		}
		qi := 0
		qCur := q[0]
		qHi := upperASCIIByte(qCur)
		var hiBits byte
		for ti := 0; ti < tLen; ti++ {
			c := target[ti]
			hiBits |= c
			if c != qCur && c != qHi {
				continue
			}
			qi++
			if qi < qLen {
				qCur = q[qi]
				qHi = upperASCIIByte(qCur)
			}
		}
		if hiBits >= utf8.RuneSelf {
			return 0, false, false, qi
		}
		return 0, false, true, qi
	}

	// Phase 1: tight scan for q[0] with branchless UTF-8 detection.
	q0 := q[0]
	q0Hi := upperASCIIByte(q0)
	firstLimit := tLen
	if !needPrefix {
		firstLimit = tLen - qLen + 1
	}
	var hiBits byte
	firstMatch := -1
	for ti := 0; ti < firstLimit; ti++ {
		c := target[ti]
		hiBits |= c
		if c == q0 || c == q0Hi {
			firstMatch = ti
			break
		}
	}
	if firstMatch < 0 {
		if hiBits >= utf8.RuneSelf {
			sc, ok := scoreField(string(q), target)
			return sc, ok, false, 0
		}
		return 0, false, true, 0
	}

	score := 200
	if firstMatch == 0 || wordBoundaryTable[target[firstMatch-1]] {
		score += 36
	}
	if qLen == 1 {
		for k := firstMatch + 1; k < tLen; k++ {
			hiBits |= target[k]
		}
		if hiBits >= utf8.RuneSelf {
			sc, ok := scoreField(string(q), target)
			return sc, ok, false, 1
		}
		if firstMatch == 0 {
			if tLen == 1 {
				return 1000, true, true, 1
			}
			return 850 - min(tLen-1, 80), true, true, 1
		}
		bonus := 0
		if wordBoundaryTable[target[firstMatch-1]] {
			bonus = 80
		}
		return 650 + bonus - min(firstMatch*2, 100), true, true, 1
	}

	// Phase 2: continue matching q[1:] from firstMatch+1.
	qi := 1
	qCur := q[1]
	qHi := upperASCIIByte(qCur)
	prevIdx := firstMatch
	contiguous := true
	for ti := firstMatch + 1; ti < tLen; ti++ {
		if !needPrefix && tLen-ti < qLen-qi {
			break
		}
		c := target[ti]
		hiBits |= c
		if c != qCur && c != qHi {
			continue
		}
		if ti != prevIdx+1 {
			contiguous = false
		}
		if wordBoundaryTable[target[ti-1]] {
			score += 36
		}
		if ti == prevIdx+1 {
			score += 24
		} else {
			score -= min(ti-prevIdx-1, 12)
		}
		prevIdx = ti
		qi++
		if qi == qLen {
			for k := ti + 1; k < tLen; k++ {
				hiBits |= target[k]
			}
			if hiBits >= utf8.RuneSelf {
				sc, ok := scoreField(string(q), target)
				return sc, ok, false, qLen
			}
			if contiguous {
				if firstMatch == 0 {
					if tLen == qLen {
						return 1000, true, true, qLen
					}
					return 850 - min(tLen-qLen, 80), true, true, qLen
				}
				bonus := 0
				if wordBoundaryTable[target[firstMatch-1]] {
					bonus = 80
				}
				return 650 + bonus - min(firstMatch*2, 100), true, true, qLen
			}
			// Check if a contiguous substring exists at or after firstMatch.
			if idx := indexFoldASCIISeq(target[firstMatch:], q); idx >= 0 {
				pos := firstMatch + idx
				bonus := 0
				if pos > 0 && wordBoundaryTable[target[pos-1]] {
					bonus = 80
				}
				return 650 + bonus - min(pos*2, 100), true, true, qLen
			}
			score -= min(tLen-qLen, 60)
			return score, true, true, qLen
		}
		qCur = q[qi]
		qHi = upperASCIIByte(qCur)
	}
	if hiBits >= utf8.RuneSelf {
		sc, ok := scoreField(string(q), target)
		return sc, ok, false, qi
	}
	return 0, false, true, qi
}

func scoreFieldASCIIBytes[Q ~string | ~[]byte](q Q, target []byte) (int, bool) {
	qLen := len(q)
	tLen := len(target)
	if tLen < qLen {
		return 0, false
	}
	qi := 0
	qCur := q[0]
	score := 200
	prevIdx := -2
	firstMatch := -1
	contiguous := true
	for ti := 0; ti < tLen; ti++ {
		c := target[ti]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != qCur {
			continue
		}
		if qi == 0 {
			firstMatch = ti
		} else if ti != prevIdx+1 {
			contiguous = false
		}
		if ti == 0 || wordBoundaryTable[target[ti-1]] {
			score += 36
		}
		if ti == prevIdx+1 {
			score += 24
		} else if prevIdx >= 0 {
			score -= min(ti-prevIdx-1, 12)
		}
		prevIdx = ti
		qi++
		if qi == qLen {
			if contiguous {
				if firstMatch == 0 {
					if tLen == qLen {
						return 1000, true
					}
					return 850 - min(tLen-qLen, 80), true
				}
				bonus := 0
				if wordBoundaryTable[target[firstMatch-1]] {
					bonus = 80
				}
				return 650 + bonus - min(firstMatch*2, 100), true
			}
			if idx := indexFoldASCIISeq(target[firstMatch:], q); idx >= 0 {
				pos := firstMatch + idx
				bonus := 0
				if pos > 0 && wordBoundaryTable[target[pos-1]] {
					bonus = 80
				}
				return 650 + bonus - min(pos*2, 100), true
			}
			score -= min(tLen-qLen, 60)
			return score, true
		}
		qCur = q[qi]
	}
	return 0, false
}

func indexFoldASCIISeq[S, N ~string | ~[]byte](s S, lowerNeedle N) int {
	nLen := len(lowerNeedle)
	if nLen == 0 {
		return 0
	}
	last := len(s) - nLen
	b0 := lowerNeedle[0]
	upper0 := b0
	if b0 >= 'a' && b0 <= 'z' {
		upper0 = b0 - ('a' - 'A')
	}
	for i := 0; i <= last; i++ {
		c := s[i]
		if c != b0 && c != upper0 {
			continue
		}
		matched := true
		for j := 1; j < nLen; j++ {
			if lowerASCIIByte(s[i+j]) != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func lowerASCIIByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func appendLowerUTF8(dst []byte, s string) []byte {
	for _, r := range s {
		if r < utf8.RuneSelf {
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			dst = append(dst, byte(r))
		} else {
			dst = utf8.AppendRune(dst, unicode.ToLower(r))
		}
	}
	return dst
}

func scoreFieldCombined[Q ~string | ~[]byte](q Q, title, subtitle, group string) (int, bool) {
	var tlStack [256]byte
	tl := appendLowerUTF8(tlStack[:0], title)
	tl = append(tl, ' ')
	tl = appendLowerUTF8(tl, subtitle)
	tl = append(tl, ' ')
	tl = appendLowerUTF8(tl, group)
	return scoreLoweredField(q, tl)
}

func scoreField(q, target string) (int, bool) {
	if target == "" {
		return 0, false
	}
	var tlStack [256]byte
	tl := appendLowerUTF8(tlStack[:0], target)
	return scoreLoweredField(q, tl)
}

func scoreLoweredField[Q ~string | ~[]byte](q Q, tl []byte) (int, bool) {
	if len(tl) == 0 {
		return 0, false
	}
	var qStack [128]byte
	var qb []byte
	if len(q) <= len(qStack) {
		n := copy(qStack[:], q)
		qb = qStack[:n]
	} else {
		qb = []byte(q)
	}
	if bytes.Equal(tl, qb) {
		return 1000, true
	}
	if bytes.HasPrefix(tl, qb) {
		return 850 - min(len(tl)-len(qb), 80), true
	}
	if idx := bytes.Index(tl, qb); idx >= 0 {
		bonus := 0
		if idx > 0 && isWordBoundary(rune(tl[idx-1])) {
			bonus = 80
		}
		return 650 + bonus - min(idx*2, 100), true
	}

	// Subsequence scan with word-boundary and contiguous-run bonuses without []rune heap allocations.
	var qrStack [64]rune
	qr := qrStack[:0]
	for off := 0; off < len(qb); {
		if qb[off] < utf8.RuneSelf {
			qr = append(qr, rune(qb[off]))
			off++
		} else {
			r, sz := utf8.DecodeRune(qb[off:])
			qr = append(qr, r)
			off += sz
		}
	}
	if len(qr) == 0 {
		return 200, true
	}
	qi := 0
	score := 200
	prevIdx := -2
	var prevR rune
	ti := 0
	for off := 0; off < len(tl); {
		var r rune
		var sz int
		if tl[off] < utf8.RuneSelf {
			r = rune(tl[off])
			sz = 1
		} else {
			r, sz = utf8.DecodeRune(tl[off:])
		}
		off += sz
		if r == qr[qi] {
			if ti == 0 || isWordBoundary(prevR) {
				score += 36
			}
			if ti == prevIdx+1 {
				score += 24
			} else if prevIdx >= 0 {
				score -= min(ti-prevIdx-1, 12)
			}
			prevIdx = ti
			qi++
			if qi == len(qr) {
				break
			}
		}
		prevR = r
		ti++
	}
	if qi < len(qr) {
		return 0, false
	}
	trLen := utf8.RuneCount(tl)
	score -= min(trLen-len(qr), 60)
	return score, true
}

func isWordBoundary(r rune) bool {
	return unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '.' || r == ':'
}
