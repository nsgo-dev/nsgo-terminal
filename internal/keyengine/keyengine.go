package keyengine

import (
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Binder hooks NSGo keyboard shortcuts dynamically from config.Matcher.PassKeys()
// and feeds every matched stroke into the Weft key chord / modal engine.
type Binder struct {
	Store *state.Store
}

func (b Binder) Render(cx *core.Scope) core.Node {
	store := b.Store
	return core.Dynamic(func(cx *core.Scope) core.Node {
		store.KeymapRev.Get()
		// Yield plain keys while modal overlays are open.
		if store.HasModalOpen() {
			if store.Embedded() {
				return nil
			}
			cx.OnKeyWith("shift+mod+p", core.KeyOptions{When: core.KeyAlways}, func() {
				store.Dispatch("client.palette.toggle", nil)
			})
			cx.OnKeyWith("mod+k", core.KeyOptions{When: core.KeyAlways}, func() {
				store.Dispatch("client.palette.toggle", nil)
			})
			return nil
		}

		matcher := store.Matcher()
		if matcher == nil {
			return nil
		}
		keys := matcher.PassKeys()
		for _, stroke := range keys {
			stroke := stroke
			// Bind with KeyAlways because the focused terminal uses an invisible text-input sink.
			cx.OnKeyWith(stroke, store.Keys(), func() {
				res := matcher.Feed(stroke)
				store.SyncMatcherHUD()
				if res.Status == config.MatchAction && res.Action != "" && !config.IsModeAction(res.Action) {
					store.Dispatch(res.Action, res.Args)
				}
			})
		}
		return nil
	})
}

// HUD renders the bottom-right floating Key Sequence Hints & active Mode indicator card.
type HUD struct {
	Store *state.Store
}

func (h HUD) Render(cx *core.Scope) core.Node {
	store := h.Store
	return core.Presence{
		When: func() bool {
			return len(store.PendingChord.Get()) > 0 || store.ActiveMode.Get() != ""
		},
		Then: func(cx *core.Scope) core.Node {
			hudMotion := core.NewMotion(cx, &motion.ToastEnter)
			hudMotion.Exit(motion.ToastExit)
			return core.Dynamic(func(cx *core.Scope) core.Node {
				prefix := store.PendingChord.Get()
				mode := store.ActiveMode.Get()
				hints := store.KeyHints.Get()
				p := store.Palette()
				tr := store.Strings()

				headerText := ""
				if mode != "" {
					headerText = tr.ModePrefix + ": " + strings.ToUpper(mode)
				}
				if len(prefix) > 0 {
					disp := make([]string, len(prefix))
					for i, s := range prefix {
						disp[i] = config.FormatStrokeDisplay(s)
					}
					if headerText != "" {
						headerText += " · "
					}
					headerText += strings.Join(disp, " ")
				}

				var hintRows []core.Node
				limit := min(len(hints), 10)
				for _, hint := range hints[:limit] {
					hintRows = append(hintRows, core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            12,
							Height:         core.Pt(22),
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Padding:      core.Symmetric(1, 6),
									CornerRadius: 4,
									Background:   p.InputBG,
									BorderWidth:  1,
									BorderColor:  p.Border,
								},
								Children: []core.Node{
									core.Text{
										Content: hint.Display,
										Style:   core.Style{FontSize: 11, FontFamily: ui.Mono, FontWeight: ui.Semibold, Color: p.Accent},
									},
								},
							},
							core.Text{
								Content:  hint.Label,
								MaxLines: 1,
								Style:    core.Style{FontSize: 11, Color: p.Text},
							},
						},
					})
				}

				return core.View{
					TestID: "key-hints-hud",
					Style: core.Style{
						Position:        core.Absolute,
						Right:           core.Pt(16),
						Bottom:          core.Pt(16),
						ZIndex:          80,
						MinWidth:        core.Pt(240),
						MaxWidth:        core.Pt(330),
						Padding:         core.All(12),
						Gap:             7,
						CornerRadius:    12,
						BorderCurve:     core.BorderCurveContinuous,
						Background:      p.GlassBG,
						BackdropFilters: []core.Filter{core.Blur(24)},
						BorderWidth:     1,
						BorderColor:     p.PaneBorder,
						Shadows:         motion.ModalShadows(p.Dark),
						Animated:        hudMotion.Style(),
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Padding:        core.Edges{Bottom: 4},
								Borders:        core.Edges{Bottom: 1},
								BorderColors:   core.EdgeColors{Bottom: p.Hairline},
							},
							Children: []core.Node{
								core.Text{
									TestID:  "key-hints-header",
									Content: headerText,
									Style:   core.Style{FontSize: 11, FontWeight: ui.Bold, FontFamily: ui.Mono, Color: p.Accent},
								},
								core.Text{
									Content: tr.CancelHint,
									Style:   core.Style{FontSize: 10, Color: p.TextFaint},
								},
							},
						},
						core.View{Style: core.Style{Gap: 2}, Children: hintRows},
					},
				}
			})
		},
	}
}
