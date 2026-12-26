// Package toast shows the brief messages of a Store.
package toast

import (
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// View is the animated banner of Store.ToastMessage.
type View struct {
	Store *state.Store
}

func (v View) Render(*core.Scope) core.Node {
	store := v.Store
	return core.Presence{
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
						Children: []core.Node{theme.Textf(store.ToastMessage.Get, 12, ui.Medium, func() core.Color { return store.Palette().Text })},
					},
				},
			}
		},
	}
}
