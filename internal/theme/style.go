package theme

import "github.com/nsgo-dev/nsgo/core"

// Text is a line in the color c, which it follows.
func Text(content string, size core.Points, weight core.FontWeight, c func() core.Color) core.Text {
	return core.Text{
		Content:   content,
		Style:     core.Style{FontSize: size, FontWeight: weight},
		StyleFunc: func() core.Style { return core.Style{Color: c()} },
	}
}

// Textf is a line whose content follows fn.
func Textf(fn func() string, size core.Points, weight core.FontWeight, c func() core.Color) core.Text {
	t := Text("", size, weight, c)
	t.ContentFunc = fn
	return t
}

// Icon draws a Lucide glyph size points square in the tint, which it follows; nothing for nil.
func Icon(svg func() *core.SVG, size core.Points, tint func() core.Color) core.Node {
	i := core.Icon{
		Style:     core.Style{Width: core.Pt(size), Height: core.Pt(size)},
		StyleFunc: func() core.Style { return core.Style{Color: tint()} },
	}
	if svg != nil {
		i.SVG = svg()
	}
	return i
}

// Fixed hands the color c to what takes one that may change.
func Fixed(c core.Color) func() core.Color { return func() core.Color { return c } }
