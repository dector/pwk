//go:build !js

package main

import (
	"runtime"

	"github.com/go-gui-org/go-gui/gui"
)

func windowDragArea() gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		OnMouseDown: func(ctx gui.EventCtx) {
			if ctx.Event.MouseButton == gui.MouseLeft {
				ctx.Consume()
				ctx.Window.StartWindowDrag()
			}
		},
	})
}

func windowCloseButton(t gui.Theme) gui.View {
	icon := t.TextStyleIconSmall
	icon.Size, icon.Color = 16, t.Cfg.ColorTextSecondary
	return gui.Button(gui.ButtonCfg{
		ID: "close-window", A11YCfg: gui.A11YCfg{A11YLabel: "Close window"}, Variant: gui.ButtonGhost,
		Sizing: gui.FixedFixed, Width: 36, Height: 36, Radius: gui.RadiusPx(18),
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Colors:  gui.ColorSet{Hover: t.ColorInterior, Focus: t.ColorInterior},
		Content: []gui.View{gui.Text(gui.TextCfg{Text: gui.IconClose, TextStyle: icon})},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			ctx.Window.Close()
		},
	})
}

func withWindowResizeGrip(t gui.Theme, page gui.View) gui.View {
	// AppKit keeps native edge resizing on borderless windows.
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return page
	}
	const gripMark = `<svg viewBox="0 0 12 12"><path d="M1 11 11 1v1.5L2.5 11ZM6 11l5-5v1.5L7.5 11Z"/></svg>`
	grip := gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: 20, Height: 20, HAlign: gui.HAlignEnd, VAlign: gui.VAlignBottom,
		Padding: gui.NewPadding(0, 4, 4, 0), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Svg(gui.SvgCfg{
			SvgData: gripMark, Color: t.Cfg.ColorTextPlaceholder,
			Sizing: gui.FixedFixed, Width: 12, Height: 12, Padding: gui.PaddingNone,
		})},
		OnMouseMove: func(ctx gui.EventCtx) { ctx.Window.SetMouseCursorResizeNWSE() },
		OnMouseDown: func(ctx gui.EventCtx) {
			if ctx.Event.MouseButton == gui.MouseLeft {
				ctx.Consume()
				ctx.Window.StartWindowResize(gui.EdgeBottomRight)
			}
		},
	})
	return gui.Stack(gui.ContainerCfg{
		Sizing: gui.FillFill, HAlign: gui.HAlignEnd, VAlign: gui.VAlignBottom,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{page, grip},
	})
}
