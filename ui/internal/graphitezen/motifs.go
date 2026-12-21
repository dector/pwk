package graphitezen

import (
	"math"

	"github.com/go-gui-org/go-gui/gui"
)

// Enso is the decorative reticle used in the title bar and emblem tile.
func Enso(size float32, color RGB) gui.View {
	return gui.DrawCanvas(gui.DrawCanvasCfg{
		Sizing: gui.FixedFixed, Width: size, Height: size, Padding: gui.PaddingNone,
		OnDraw: func(dc *gui.DrawContext) {
			u := min(dc.Width, dc.Height) / 24
			c := color.Color()
			dc.Arc(12*u, 12*u, 9*u, 9*u, -math.Pi/2, -5.05, c, 1.5*u)
			dc.Circle(12*u, 12*u, 2.5*u, c, 1.5*u)
		},
	})
}

// WithContours places a decorative wave layer behind a fill-sized view.
// The view should leave its own background transparent so the waves show.
func WithContours(content gui.View) gui.View {
	return ContourSurface(gui.FillFill, Background, content)
}

// ContourSurface places waves behind transparent content on a tonal surface.
func ContourSurface(sizing gui.Sizing, fill RGB, content gui.View) gui.View {
	return behind(sizing, fill.Color(), contourWaves, content)
}

// WithBrackets marks a selected or attention-worthy surface. Supply the
// surface background via fill and keep the content's background transparent.
func WithBrackets(sizing gui.Sizing, fill RGB, content gui.View) gui.View {
	return behind(sizing, fill.Color(), func(dc *gui.DrawContext) {
		const inset float32 = 6
		right, bottom := dc.Width-inset, dc.Height-inset
		length := min(8, (right-inset)/2, (bottom-inset)/2)
		if length <= 0 {
			return
		}
		ink := Outline.Color()
		for _, x := range []float32{inset, right} {
			for _, y := range []float32{inset, bottom} {
				dx, dy := length, length
				if x == right {
					dx = -dx
				}
				if y == bottom {
					dy = -dy
				}
				dc.Line(x, y, x+dx, y, ink, 1)
				dc.Line(x, y, x, y+dy, ink, 1)
			}
		}
	}, content)
}

func behind(sizing gui.Sizing, fill gui.Color, draw func(*gui.DrawContext), content gui.View) gui.View {
	return gui.Stack(gui.ContainerCfg{
		Sizing: sizing, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{
			gui.DrawCanvas(gui.DrawCanvasCfg{
				Sizing: gui.FillFill, Padding: gui.PaddingNone, Radius: RadiusMD, Clip: true, Color: fill, OnDraw: draw,
			}),
			content,
		},
	})
}

func contourWaves(dc *gui.DrawContext) {
	w := min(dc.Width, 560)
	x := dc.Width - w
	scale := min(dc.Height/220, 1)
	for i := range 3 {
		y := float32(65+i*32) * scale
		ink := Primary.Color().WithOpacity(0.04 + float32(i)*0.01)
		dc.CubicBezier(x, y+62*scale, x+w*0.18, y+12*scale, x+w*0.38, y+103*scale, x+w*0.58, y+45*scale, ink, 1)
		dc.CubicBezier(x+w*0.58, y+45*scale, x+w*0.78, y-13*scale, x+w*0.89, y+51*scale, x+w, y+13*scale, ink, 1)
	}
}
