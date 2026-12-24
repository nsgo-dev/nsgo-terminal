package pane

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// renderSpecialPane renders built-in non-terminal split panes:
// Browser (native core.WebView), live Git Diff, Markdown preview, and File viewer.
func (v View) renderSpecialPane(cx *core.Scope, blk *state.BlockState) core.Node {
	switch blk.Flavor {
	case "browser":
		return v.renderBrowserPane(cx, blk)
	case "diff":
		return v.renderDiffPane(cx, blk)
	case "markdown", "file":
		return v.renderDocumentPane(cx, blk)
	default:
		if kind, ok := v.Store.HostPane(blk.Flavor); ok {
			return v.renderHostPane(cx, blk, kind)
		}
		return core.View{
			Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			Children: []core.Node{
				theme.Text("Unsupported pane flavor: "+blk.Flavor, 12, ui.Regular, func() core.Color { return v.Store.Palette().TextMuted }),
			},
		}
	}
}

// renderHostPane shows a pane of the host app under the header terminals have.
func (v View) renderHostPane(cx *core.Scope, blk *state.BlockState, kind state.HostPane) core.Node {
	store := v.Store
	isFocused := func() bool {
		store.Rev.Get()
		w := store.ActiveWindow()
		return w != nil && w.Layout != nil && w.Layout.FocusedBlockID == v.BlockID
	}
	return core.View{
		TestID: "pane-" + v.BlockID,
		OnPressDown: func(core.PressEvent) {
			if !core.Untracked(cx, isFocused) {
				store.FocusBlock(v.BlockID)
			}
		},
		StyleFunc: func() core.Style { return specialPaneStyle(store, v.BlockID) },
		Children: []core.Node{
			core.Show{
				When: func() bool { return !v.IsFloating && store.Settings.Get().PaneHeaders != "never" },
				Then: func(cx *core.Scope) core.Node { return v.renderHeader(cx, blk, isFocused) },
			},
			kind.Render(cx, blk),
		},
	}
}

func specialPaneStyle(store *state.Store, blockID string) core.Style {
	store.Rev.Get()
	p := store.Palette()
	st := store.Settings.Get()
	focused := false
	multi := false
	if w := store.ActiveWindow(); w != nil && w.Layout != nil {
		focused = w.Layout.FocusedBlockID == blockID
		if w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
			multi = len(w.Layout.Tiled.Tree.BlockOrder()) > 1
		}
	}
	var borders core.Edges
	var borderColors core.EdgeColors
	if focused && st.ActivePaneBorder && multi {
		borders = core.Edges{Top: 1.5}
		borderColors = core.EdgeColors{Top: theme.WithAlpha(p.Accent, 0.72)}
	}
	return core.Style{
		FlexGrow:     1,
		FlexShrink:   core.Shrink(1),
		MinWidth:     core.Pt(0),
		MinHeight:    core.Pt(0),
		Borders:      borders,
		BorderColors: borderColors,
	}
}

func (v View) renderBrowserPane(cx *core.Scope, blk *state.BlockState) core.Node {
	store := v.Store
	initURL := blk.URL
	if initURL == "" {
		initURL = "http://127.0.0.1:3000"
	}
	currentURL := core.NewSignal(cx, initURL)
	urlDraft := core.NewSignal(cx, initURL)
	webRef := &core.Ref{}

	navigate := func(raw string) {
		u := strings.TrimSpace(raw)
		if u == "" {
			return
		}
		if !strings.Contains(u, "://") {
			u = "http://" + u
		}
		blk.URL = u
		blk.Title = u
		currentURL.Set(u)
		urlDraft.Set(u)
		if cx.Env().HasWebView() {
			webRef.Load(core.WebSource{Src: u})
		}
		store.BumpStatus()
		if store.HasRemoteServer() {
			bid := v.BlockID
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_, _ = store.CallServerRPC(ctx, "weft.browser.navigate", map[string]any{"block_id": bid, "url": u})
				cancel()
			}()
		}
	}

	// React to server-pushed URL updates (e.g. from `weft browser` or another client).
	cx.Effect(func() {
		store.StatusRev.Get()
		if blk.URL != "" && blk.URL != currentURL.Get() {
			u := blk.URL
			currentURL.Set(u)
			urlDraft.Set(u)
			if cx.Env().HasWebView() {
				webRef.Load(core.WebSource{Src: u})
			}
		}
	})

	toolBtn := func(testID string, icon func() *core.SVG, onPress func()) core.Node {
		return core.View{
			TestID: testID,
			OnPress: func(core.PressEvent) {
				onPress()
			},
			StyleFunc: func() core.Style {
				p := store.Palette()
				return core.Style{
					Width:          core.Pt(26),
					Height:         core.Pt(26),
					CornerRadius:   6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
					Transition:     motion.FastTransition,
				}
			},
			Children: []core.Node{
				theme.Icon(icon, 13.5, func() core.Color { return store.Palette().TextMuted }),
			},
		}
	}

	return core.View{
		TestID: "pane-browser-" + v.BlockID,
		OnPressDown: func(core.PressEvent) {
			store.FocusBlock(v.BlockID)
		},
		StyleFunc: func() core.Style {
			return specialPaneStyle(store, v.BlockID)
		},
		Children: []core.Node{
			// Browser navigation toolbar
			core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          6,
						Height:       core.Pt(38),
						Padding:      core.Symmetric(0, 10),
						Background:   p.SidebarBG,
						Borders:      core.Edges{Bottom: 1},
						BorderColors: core.EdgeColors{Bottom: p.Hairline},
						FlexShrink:   core.NoShrink,
					}
				},
				Children: []core.Node{
					toolBtn("browser-back-"+v.BlockID, lucide.ArrowLeft, func() { webRef.GoBack() }),
					toolBtn("browser-forward-"+v.BlockID, lucide.ArrowRight, func() { webRef.GoForward() }),
					toolBtn("browser-reload-"+v.BlockID, lucide.RefreshCw, func() { webRef.Reload() }),
					core.Input{
						TestID:      "browser-url-" + v.BlockID,
						Value:       urlDraft.Get,
						Placeholder: "http://127.0.0.1:3000",
						OnChange:    func(s string) { urlDraft.Set(s) },
						OnSubmit:    func(s string) { navigate(s) },
						StyleFunc: func() core.Style {
							p := store.Palette()
							return core.Style{
								FlexGrow:     1,
								FlexShrink:   core.Shrink(1),
								MinWidth:     core.Pt(0),
								Height:       core.Pt(26),
								Padding:      core.Symmetric(0, 8),
								CornerRadius: 6,
								Background:   p.SurfaceBG,
								BorderWidth:  1,
								BorderColor:  p.Hairline,
								FontSize:     12,
								Color:        p.Text,
							}
						},
					},
					toolBtn("browser-external-"+v.BlockID, lucide.ExternalLink, func() {
						cx.OpenURL(currentURL.Get(), nil)
					}),
					toolBtn("browser-close-"+v.BlockID, lucide.X, func() {
						store.Dispatch("pane.close", map[string]any{"block_id": v.BlockID})
					}),
				},
			},
			// Native WebView surface mounted once (uses webRef.Load on URL changes so Back/Forward history persists).
			func() core.Node {
				if !cx.Env().HasWebView() {
					return core.Dynamic(func(cx *core.Scope) core.Node {
						u := currentURL.Get()
						p := store.Palette()
						return core.View{
							TestID: "browser-fallback-" + v.BlockID,
							Style: core.Style{
								FlexGrow:       1,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Gap:            8,
								Padding:        core.All(24),
								Background:     p.TermBG,
							},
							Children: []core.Node{
								theme.Icon(lucide.Globe, 28, theme.Fixed(p.Accent)),
								core.Text{Content: u, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold, Color: p.Text}},
							},
						}
					})
				}
				return core.WebView{
					TestID: "browser-webview-" + v.BlockID,
					Ref:    webRef,
					Source: core.WebSource{Src: initURL},
					OnNavigationStateChange: func(nav core.WebNavigation) {
						if nav.URL != "" {
							blk.URL = nav.URL
							currentURL.Set(nav.URL)
							urlDraft.Set(nav.URL)
						}
					},
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				}
			}(),
		},
	}
}

func (v View) renderDiffPane(cx *core.Scope, blk *state.BlockState) core.Node {
	store := v.Store
	source := core.NewSignal(cx, func() string {
		if blk.DiffSource != "" {
			return blk.DiffSource
		}
		return "unstaged"
	}())
	diffText := core.NewSignal(cx, "")
	loading := core.NewSignal(cx, false)

	reload := func(src string) {
		source.Set(src)
		blk.DiffSource = src
		loading.Set(true)
		dir := blk.Pwd
		bid := v.BlockID
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if store.HasRemoteServer() {
				if res, err := store.CallServerRPC(ctx, "weft.diff.read", map[string]any{"block_id": bid, "source": src}); err == nil {
					if m, ok := res.(map[string]any); ok {
						if txt, ok := m["diff"].(string); ok {
							if len(txt) > 128*1024 {
								txt = txt[:128*1024] + "\n... (truncated)"
							}
							cx.Post(func() {
								diffText.Set(txt)
								loading.Set(false)
							})
							return
						}
					}
				}
			}
			args := []string{"--no-pager", "diff"}
			switch src {
			case "staged":
				args = append(args, "--cached")
			case "branch":
				args = append(args, "HEAD~1..HEAD")
			}
			cmd := exec.CommandContext(ctx, "git", args...)
			if dir != "" && dir != "~" {
				cmd.Dir = dir
			}
			out, err := cmd.CombinedOutput()
			res := string(out)
			if err != nil && strings.TrimSpace(res) == "" {
				res = fmt.Sprintf("git diff failed: %v", err)
			} else if strings.TrimSpace(res) == "" {
				res = "(working tree clean — no changes)"
			}
			if len(res) > 128*1024 {
				res = res[:128*1024] + "\n... (truncated)"
			}
			cx.Post(func() {
				diffText.Set(res)
				loading.Set(false)
			})
		}()
	}

	cx.Post(func() {
		reload(source.Get())
	})

	modePill := func(key, label string) core.Node {
		return core.View{
			TestID: "diff-mode-" + key,
			OnPress: func(core.PressEvent) {
				reload(key)
			},
			StyleFunc: func() core.Style {
				p := store.Palette()
				active := source.Get() == key
				bg := core.RGBA(0, 0)
				if active {
					bg = p.AccentSoft
				}
				return core.Style{
					Padding:      core.Symmetric(3, 8),
					CornerRadius: 6,
					Background:   bg,
					Cursor:       core.CursorPointer,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := store.Palette()
						c := p.TextMuted
						if source.Get() == key {
							c = p.Accent
						}
						return core.Style{FontSize: 11, FontWeight: ui.Medium, Color: c}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "pane-diff-" + v.BlockID,
		OnPressDown: func(core.PressEvent) {
			store.FocusBlock(v.BlockID)
		},
		StyleFunc: func() core.Style {
			return specialPaneStyle(store, v.BlockID)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Height:         core.Pt(36),
						Padding:        core.Symmetric(0, 12),
						Background:     p.SidebarBG,
						Borders:        core.Edges{Bottom: 1},
						BorderColors:   core.EdgeColors{Bottom: p.Hairline},
						FlexShrink:     core.NoShrink,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							theme.Icon(lucide.GitCompare, 13.5, func() core.Color { return store.Palette().Accent }),
							modePill("unstaged", store.Strings().Unstaged),
							modePill("staged", store.Strings().Staged),
							modePill("branch", store.Strings().LastCommit),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								TestID:  "diff-refresh-" + v.BlockID,
								OnPress: func(core.PressEvent) { reload(source.Get()) },
								Style:   core.Style{Padding: core.All(4), Cursor: core.CursorPointer},
								Children: []core.Node{
									theme.Icon(lucide.RefreshCw, 13, func() core.Color { return store.Palette().TextMuted }),
								},
							},
							core.View{
								TestID: "diff-copy-" + v.BlockID,
								OnPress: func(core.PressEvent) {
									cx.SetClipboard(diffText.Get())
									store.Notify("Copied diff")
								},
								Style: core.Style{Padding: core.All(4), Cursor: core.CursorPointer},
								Children: []core.Node{
									theme.Icon(lucide.Copy, 13, func() core.Color { return store.Palette().TextMuted }),
								},
							},
							core.View{
								TestID:  "diff-close-" + v.BlockID,
								OnPress: func(core.PressEvent) { store.Dispatch("pane.close", map[string]any{"block_id": v.BlockID}) },
								Style:   core.Style{Padding: core.All(4), Cursor: core.CursorPointer},
								Children: []core.Node{
									theme.Icon(lucide.X, 13, func() core.Color { return store.Palette().TextMuted }),
								},
							},
						},
					},
				},
			},
			core.Scroll{
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Background: store.Palette().TermBG, Padding: core.Symmetric(10, 14)}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						p := store.Palette()
						if loading.Get() {
							return core.Text{Content: "Loading git diff…", Style: core.Style{FontSize: 12, Color: p.TextMuted}}
						}
						lines := strings.Split(diffText.Get(), "\n")
						if len(lines) > 800 {
							lines = append(lines[:800], "... (truncated at 800 lines)")
						}
						rows := make([]core.Node, 0, len(lines))
						for _, line := range lines {
							fg := p.Text
							bg := core.RGBA(0, 0)
							switch {
							case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
								fg = p.StatusDone
								bg = theme.WithAlpha(p.StatusDone, 0.10)
							case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
								fg = p.StatusError
								bg = theme.WithAlpha(p.StatusError, 0.10)
							case strings.HasPrefix(line, "@@"):
								fg = p.Accent
								bg = theme.WithAlpha(p.Accent, 0.08)
							case strings.HasPrefix(line, "diff ") || strings.HasPrefix(line, "index "):
								fg = p.TextMuted
							}
							rows = append(rows, core.View{
								Style: core.Style{Padding: core.Symmetric(1, 6), Background: bg, CornerRadius: 3},
								Children: []core.Node{
									core.Text{
										Content: line,
										Style: core.Style{
											FontFamily: "monospace",
											FontSize:   12,
											Color:      fg,
										},
									},
								},
							})
						}
						return core.View{Style: core.Style{Gap: 1}, Children: rows}
					}),
				},
			},
		},
	}
}

func (v View) renderDocumentPane(cx *core.Scope, blk *state.BlockState) core.Node {
	store := v.Store
	content := core.NewSignal(cx, "")
	isMD := blk.Flavor == "markdown"

	reload := func() {
		bid := v.BlockID
		method := "weft.file.read"
		if isMD {
			method = "weft.markdown.read"
		}
		if store.HasRemoteServer() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				res, err := store.CallServerRPC(ctx, method, map[string]any{"block_id": bid})
				cancel()
				if err == nil {
					if m, ok := res.(map[string]any); ok {
						if txt, ok := m["content"].(string); ok {
							if len(txt) > 256*1024 {
								txt = txt[:256*1024]
							}
							cx.Post(func() { content.Set(txt) })
							return
						}
					}
				}
				if blk.FilePath == "" {
					cx.Post(func() { content.Set("(no file path specified)") })
					return
				}
				if err != nil {
					cx.Post(func() { content.Set("Error reading file: " + err.Error()) })
				}
			}()
			return
		}
		if blk.FilePath == "" {
			content.Set("(no file path specified)")
			return
		}
		raw, err := os.ReadFile(blk.FilePath)
		if err != nil {
			content.Set("Error reading file: " + err.Error())
			return
		}
		if len(raw) > 256*1024 {
			raw = raw[:256*1024]
		}
		content.Set(string(raw))
	}
	cx.Post(reload)

	return core.View{
		TestID: "pane-" + blk.Flavor + "-" + v.BlockID,
		OnPressDown: func(core.PressEvent) {
			store.FocusBlock(v.BlockID)
		},
		StyleFunc: func() core.Style {
			return specialPaneStyle(store, v.BlockID)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Height:         core.Pt(36),
						Padding:        core.Symmetric(0, 12),
						Background:     p.SidebarBG,
						Borders:        core.Edges{Bottom: 1},
						BorderColors:   core.EdgeColors{Bottom: p.Hairline},
						FlexShrink:     core.NoShrink,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							theme.Icon(lucide.FileText, 13.5, func() core.Color { return store.Palette().Accent }),
							core.Text{
								Content: filepath.Base(blk.FilePath),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: store.Palette().Text}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								TestID:  "doc-reload-" + v.BlockID,
								OnPress: func(core.PressEvent) { reload() },
								Style:   core.Style{Padding: core.All(4), Cursor: core.CursorPointer},
								Children: []core.Node{
									theme.Icon(lucide.RefreshCw, 13, func() core.Color { return store.Palette().TextMuted }),
								},
							},
							core.View{
								TestID:  "doc-close-" + v.BlockID,
								OnPress: func(core.PressEvent) { store.Dispatch("pane.close", map[string]any{"block_id": v.BlockID}) },
								Style:   core.Style{Padding: core.All(4), Cursor: core.CursorPointer},
								Children: []core.Node{
									theme.Icon(lucide.X, 13, func() core.Color { return store.Palette().TextMuted }),
								},
							},
						},
					},
				},
			},
			core.Scroll{
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Background: store.Palette().TermBG, Padding: core.Symmetric(14, 18)}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						p := store.Palette()
						lines := strings.Split(content.Get(), "\n")
						if len(lines) > 800 {
							lines = append(lines[:800], "... (truncated at 800 lines)")
						}
						nodes := make([]core.Node, 0, len(lines))
						inCode := false
						for i, line := range lines {
							if isMD {
								trimmed := strings.TrimSpace(line)
								if strings.HasPrefix(trimmed, "```") {
									inCode = !inCode
									continue
								}
								switch {
								case inCode:
									nodes = append(nodes, core.View{
										Style: core.Style{Padding: core.Symmetric(2, 10), Background: p.SurfaceBG, CornerRadius: 4},
										Children: []core.Node{
											core.Text{Content: line, Style: core.Style{FontFamily: "monospace", FontSize: 12, Color: p.Accent}},
										},
									})
								case strings.HasPrefix(trimmed, "# "):
									nodes = append(nodes, core.Text{Content: strings.TrimPrefix(trimmed, "# "), Style: core.Style{FontSize: 20, FontWeight: ui.Bold, Color: p.Text, Margin: core.Edges{Top: 6, Bottom: 4}}})
								case strings.HasPrefix(trimmed, "## "):
									nodes = append(nodes, core.Text{Content: strings.TrimPrefix(trimmed, "## "), Style: core.Style{FontSize: 16, FontWeight: ui.Semibold, Color: p.Text, Margin: core.Edges{Top: 6, Bottom: 2}}})
								case strings.HasPrefix(trimmed, "### "):
									nodes = append(nodes, core.Text{Content: strings.TrimPrefix(trimmed, "### "), Style: core.Style{FontSize: 14, FontWeight: ui.Semibold, Color: p.Text}})
								default:
									nodes = append(nodes, core.Text{Content: line, Style: core.Style{FontSize: 13, Color: p.TextMuted}})
								}
							} else {
								nodes = append(nodes, core.View{
									Style: core.Style{Direction: core.Row, Gap: 10},
									Children: []core.Node{
										core.Text{Content: fmt.Sprintf("%4d", i+1), Style: core.Style{FontFamily: "monospace", FontSize: 11.5, Color: p.TextFaint, Width: core.Pt(34)}},
										core.Text{Content: line, Style: core.Style{FontFamily: "monospace", FontSize: 12, Color: p.Text}},
									},
								})
							}
						}
						return core.View{Style: core.Style{Gap: 2}, Children: nodes}
					}),
				},
			},
		},
	}
}
