package motion

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestAnimateLayoutNilGuards(t *testing.T) {
	anim := core.LayoutAnimation{
		Update: &core.LayoutTransition{Curve: core.LayoutEaseInEaseOut, Duration: 150 * time.Millisecond},
	}
	AnimateLayout(nil, nil, anim)
	AnimateLayout(nil, new(core.Ref), anim)
}

func TestAnimateLayoutRespectsReduceMotion(t *testing.T) {
	anim := core.LayoutAnimation{
		Update: &core.LayoutTransition{Curve: core.LayoutLinear, Duration: 200 * time.Millisecond},
	}

	t.Run("normal motion", func(t *testing.T) {
		boxRef := new(core.Ref)
		var height *core.Signal[core.Points]
		var scope *core.Scope
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			scope = cx
			height = core.NewSignal(cx, core.Points(40))
			return core.View{
				Style: core.Style{Width: core.Pt(200)},
				Children: []core.Node{
					core.View{
						Ref:    boxRef,
						TestID: "box",
						StyleFunc: func() core.Style {
							return core.Style{Height: core.Pt(height.Get())}
						},
					},
					core.View{TestID: "below", Style: core.Style{Height: core.Pt(40)}},
				},
			}
		}, nsgotest.ManualFrames())

		app.Post(func() {
			AnimateLayout(scope, boxRef, anim)
			height.Set(120)
		})
		app.Advance(100 * time.Millisecond)
		y := app.Find("id:below").ShownFrame.Origin.Y
		if y <= 40 || y >= 120 {
			t.Fatalf("expected intermediate frame for below view, got y=%v", y)
		}
	})

	t.Run("reduced motion", func(t *testing.T) {
		boxRef := new(core.Ref)
		var height *core.Signal[core.Points]
		var scope *core.Scope
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			scope = cx
			height = core.NewSignal(cx, core.Points(40))
			return core.View{
				Style: core.Style{Width: core.Pt(200)},
				Children: []core.Node{
					core.View{
						Ref:    boxRef,
						TestID: "box",
						StyleFunc: func() core.Style {
							return core.Style{Height: core.Pt(height.Get())}
						},
					},
					core.View{TestID: "below", Style: core.Style{Height: core.Pt(40)}},
				},
			}
		}, nsgotest.ManualFrames(), nsgotest.Environment(core.Environment{ReduceMotion: true}))

		app.Post(func() {
			AnimateLayout(scope, boxRef, anim)
			height.Set(120)
		})
		app.Settle()
		if got := app.Find("id:below").ShownFrame.Origin.Y; got != 120 {
			t.Fatalf("expected immediate jump under reduced motion, got y=%v", got)
		}
	})
}
