package motion

import (
	"time"

	"github.com/nsgo-dev/nsgo-terminal/internal/theme"
	"github.com/nsgo-dev/nsgo/core"
)

// Standard Apple-grade easing curves and reusable native transitions.
var (
	EaseOutExpo = core.Curve{X1: 0.16, Y1: 1, X2: 0.3, Y2: 1}
	EaseInQuad  = core.Curve{X1: 0.55, Y1: 0.085, X2: 0.68, Y2: 0.53}
	EaseInOut   = core.Curve{X1: 0.4, Y1: 0, X2: 0.2, Y2: 1}

	HoverTransition = core.Transition{
		Duration:   150 * time.Millisecond,
		Easing:     EaseOutExpo,
		Properties: core.TransitionBackground | core.TransitionBorder | core.TransitionOpacity | core.TransitionTransform | core.TransitionShadow,
	}

	FastTransition = core.Transition{
		Duration:   110 * time.Millisecond,
		Easing:     core.EaseOut,
		Properties: core.TransitionBackground | core.TransitionBorder | core.TransitionOpacity | core.TransitionTransform,
	}

	PaneTransition = core.Transition{
		Duration:   190 * time.Millisecond,
		Easing:     EaseOutExpo,
		Properties: core.TransitionOpacity | core.TransitionBorder | core.TransitionShadow,
	}

	FollowTransition = &core.LayoutTransition{
		Curve:        core.LayoutSpring,
		Response:     240 * time.Millisecond,
		DampingRatio: 0.86,
	}

	SidebarLayoutAnim = core.LayoutAnimation{
		Update: &core.LayoutTransition{
			Curve:        core.LayoutSpring,
			Response:     250 * time.Millisecond,
			DampingRatio: 0.88,
		},
	}

	SplitLayoutAnim = core.LayoutAnimation{
		Create: &core.LayoutTransition{
			Curve:    core.LayoutEaseInEaseOut,
			Duration: 170 * time.Millisecond,
		},
		Update: &core.LayoutTransition{
			Curve:        core.LayoutSpring,
			Response:     240 * time.Millisecond,
			DampingRatio: 0.86,
		},
		Delete: &core.LayoutTransition{
			Curve:    core.LayoutEaseInEaseOut,
			Duration: 130 * time.Millisecond,
		},
	}
)

// GPU MotionSpecs for modals, drawers, floating bars, toasts, and pulsing status dots.
var (
	ScrimEnter = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
		},
		Timing: core.KeyframeTiming{Duration: 180 * time.Millisecond, Easing: core.BezierEasing(core.EaseOut)},
	}
	ScrimExit = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
		},
		Timing: core.KeyframeTiming{Duration: 140 * time.Millisecond, Easing: core.BezierEasing(core.EaseIn)},
	}

	ModalEnter = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionScale, Stops: core.Stops(0.955, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(10, 0)},
		},
		Timing: core.KeyframeTiming{Duration: 210 * time.Millisecond, Easing: core.BezierEasing(EaseOutExpo)},
	}
	ModalExit = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionScale, Stops: core.Stops(1, 0.97)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, 6)},
		},
		Timing: core.KeyframeTiming{Duration: 140 * time.Millisecond, Easing: core.BezierEasing(EaseInQuad)},
	}

	DrawerLeftEnter = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionTranslateX, Stops: core.Stops(-260, 0)},
			{Channel: core.MotionOpacity, Stops: core.Stops(0.4, 1)},
		},
		Timing: core.KeyframeTiming{Duration: 230 * time.Millisecond, Easing: core.BezierEasing(EaseOutExpo)},
	}
	DrawerLeftExit = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionTranslateX, Stops: core.Stops(0, -260)},
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0.4)},
		},
		Timing: core.KeyframeTiming{Duration: 160 * time.Millisecond, Easing: core.BezierEasing(EaseInQuad)},
	}

	DrawerRightEnter = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionTranslateX, Stops: core.Stops(310, 0)},
			{Channel: core.MotionOpacity, Stops: core.Stops(0.4, 1)},
		},
		Timing: core.KeyframeTiming{Duration: 230 * time.Millisecond, Easing: core.BezierEasing(EaseOutExpo)},
	}
	DrawerRightExit = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionTranslateX, Stops: core.Stops(0, 310)},
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0.4)},
		},
		Timing: core.KeyframeTiming{Duration: 160 * time.Millisecond, Easing: core.BezierEasing(EaseInQuad)},
	}

	BarSlideDownEnter = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(-10, 0)},
		},
		Timing: core.KeyframeTiming{Duration: 170 * time.Millisecond, Easing: core.BezierEasing(EaseOutExpo)},
	}
	BarSlideDownExit = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, -8)},
		},
		Timing: core.KeyframeTiming{Duration: 120 * time.Millisecond, Easing: core.BezierEasing(core.EaseIn)},
	}

	ToastEnter = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(14, 0)},
			{Channel: core.MotionScale, Stops: core.Stops(0.95, 1)},
		},
		Timing: core.KeyframeTiming{Duration: 220 * time.Millisecond, Easing: core.BezierEasing(EaseOutExpo)},
	}
	ToastExit = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, 8)},
			{Channel: core.MotionScale, Stops: core.Stops(1, 0.96)},
		},
		Timing: core.KeyframeTiming{Duration: 150 * time.Millisecond, Easing: core.BezierEasing(core.EaseIn)},
	}

	PulseRingLoop = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionScale, Stops: core.Stops(1.0, 2.35)},
			{Channel: core.MotionOpacity, Stops: core.Stops(0.62, 0.0)},
		},
		Timing: core.KeyframeTiming{
			Duration:   1500 * time.Millisecond,
			Easing:     core.BezierEasing(EaseOutExpo),
			Iterations: core.Forever,
		},
	}

	BreatheOpacityLoop = core.MotionSpec{
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1.0, 0.45)},
		},
		Timing: core.KeyframeTiming{
			Duration:   1100 * time.Millisecond,
			Easing:     core.BezierEasing(EaseInOut),
			Iterations: core.Forever,
			Direction:  core.PlayAlternate,
		},
	}
)

// PressScale returns a subtle tactile active style for interactive buttons and pills.
func PressScale() *core.Style {
	return &core.Style{
		Transform: core.Transform{Scale: 0.96},
	}
}

// ModalShadows returns crisp multi-layer elevation shadows plus a subtle inset top specular rim.
func ModalShadows(dark bool) []core.BoxShadow {
	if dark {
		return []core.BoxShadow{
			{Color: core.RGBA(0xffffff, 0.09), Offset: core.Point{Y: 1}, Blur: 0, Inset: true},
			{Color: core.RGBA(0x000000, 0.56), Offset: core.Point{Y: 22}, Blur: 52, Spread: -6},
			{Color: core.RGBA(0x000000, 0.34), Offset: core.Point{Y: 6}, Blur: 18},
		}
	}
	return []core.BoxShadow{
		{Color: core.RGBA(0xffffff, 0.85), Offset: core.Point{Y: 1}, Blur: 0, Inset: true},
		{Color: core.RGBA(0x0f172a, 0.16), Offset: core.Point{Y: 18}, Blur: 44, Spread: -6},
		{Color: core.RGBA(0x0f172a, 0.08), Offset: core.Point{Y: 4}, Blur: 12},
	}
}

// CardShadows returns subtle elevation shadows + top specular hairline for floating cards/pills.
func CardShadows(dark bool) []core.BoxShadow {
	if dark {
		return []core.BoxShadow{
			{Color: core.RGBA(0xffffff, 0.07), Offset: core.Point{Y: 1}, Blur: 0, Inset: true},
			{Color: core.RGBA(0x000000, 0.32), Offset: core.Point{Y: 4}, Blur: 14, Spread: -2},
		}
	}
	return []core.BoxShadow{
		{Color: core.RGBA(0xffffff, 0.70), Offset: core.Point{Y: 1}, Blur: 0, Inset: true},
		{Color: core.RGBA(0x0f172a, 0.08), Offset: core.Point{Y: 2}, Blur: 8, Spread: -1},
	}
}

// PulseDot renders a status indicator dot with an optional GPU-animated radiating halo.
type PulseDot struct {
	Color  core.Color
	Size   core.Points
	Active bool
}

// Render implements core.Node.
func (d PulseDot) Render(cx *core.Scope) core.Node {
	sz := d.Size
	if sz <= 0 {
		sz = 7
	}
	children := []core.Node{
		core.View{
			Style: core.Style{
				Width:        core.Pt(sz),
				Height:       core.Pt(sz),
				CornerRadius: sz / 2,
				Background:   d.Color,
			},
		},
	}
	if d.Active {
		ring := core.NewMotion(cx, &PulseRingLoop)
		children = append([]core.Node{
			core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Position:     core.Absolute,
					Width:        core.Pt(sz),
					Height:       core.Pt(sz),
					CornerRadius: sz / 2,
					Background:   theme.WithAlpha(d.Color, 0.55),
					Animated:     ring.Style(),
				},
			},
		}, children...)
	}
	return core.View{
		Style: core.Style{
			Width:          core.Pt(sz),
			Height:         core.Pt(sz),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		Children: children,
	}
}

// AnimateLayout triggers a smooth native layout transition on ref unless reduced motion is enabled.
func AnimateLayout(cx *core.Scope, ref *core.Ref, anim core.LayoutAnimation) {
	if cx == nil || ref == nil || cx.Env().ReduceMotion() {
		return
	}
	ref.AnimateLayout(anim)
}
