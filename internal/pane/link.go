package pane

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-terminal/internal/hostconn"
	"github.com/nsgo-dev/nsgo-terminal/internal/motion"
	"github.com/nsgo-dev/nsgo-terminal/internal/state"
	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func exitedText(store *state.Store, blk *state.BlockState) string {
	if blk.ExitCode == hostconn.GoneCode && blk.Conn != nil {
		return store.Strings().Exited
	}
	return fmt.Sprintf("%s (%d)", store.Strings().Exited, blk.ExitCode)
}

// renderLinkBar tells that the session the host app provides is out of reach. The terminal keeps what it shows.
func (v View) renderLinkBar(blk *state.BlockState) core.Node {
	store := v.Store
	return core.Show{
		When: func() bool {
			store.StatusRev.Get()
			return blk.Link == hostconn.Reconnecting || blk.Link == hostconn.Failed
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "pane-link-bar-" + v.BlockID,
				StyleFunc: func() core.Style {
					p := store.Palette()
					return core.Style{
						Position:     core.Absolute,
						Left:         core.Pt(12),
						Right:        core.Pt(12),
						Bottom:       core.Pt(12),
						ZIndex:       35,
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Padding:      core.Symmetric(7, 12),
						CornerRadius: 10,
						BorderCurve:  core.BorderCurveContinuous,
						Background:   p.SurfaceBG,
						BorderWidth:  1,
						BorderColor:  p.Border,
					}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						store.StatusRev.Get()
						p := store.Palette()
						if blk.Link == hostconn.Failed {
							return motion.PulseDot{Color: p.StatusError, Size: 7}
						}
						return motion.PulseDot{Color: p.StatusBlocked, Size: 7, Active: true}
					}),
					core.Text{
						ContentFunc: func() string {
							store.StatusRev.Get()
							tr := store.Strings()
							if blk.Link == hostconn.Failed {
								return blk.LinkError // There was no connection to lose.
							}
							return tr.ConnectionLost + " · " + tr.Reconnecting
						},
						MaxLines: 2,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontWeight: ui.Medium, Color: store.Palette().Text, FlexGrow: 1, FlexShrink: core.Shrink(1)}
						},
					},
					core.View{
						TestID:  "pane-reconnect-" + v.BlockID,
						OnPress: func(core.PressEvent) { store.ReconnectBlock(v.BlockID) },
						StyleFunc: func() core.Style {
							return core.Style{
								Padding:      core.Symmetric(3, 9),
								CornerRadius: 6,
								FlexShrink:   core.NoShrink,
								Background:   store.Palette().Accent,
								Cursor:       core.CursorPointer,
								Transition:   motion.FastTransition,
								Active:       motion.PressScale(),
							}
						},
						Children: []core.Node{
							theme.Textf(func() string { return store.Strings().Reconnect }, 11, ui.Semibold, func() core.Color { return store.Palette().OnAccent }),
						},
					},
				},
			}
		},
	}
}
