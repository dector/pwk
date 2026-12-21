//go:build !js

package main

import (
	"runtime"

	zen "pwk/ui/internal/graphitezen"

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

func windowCloseButton() gui.View {
	return zen.Button(zen.ButtonCfg{
		ID: "close-window", Label: "Close window", IconOnly: true, Height: 36,
		Icon: zen.Glyph{Text: gui.IconClose, Family: gui.IconFontName, Size: 16},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			ctx.Window.Close()
		},
	})
}

func withWindowResizeGrip(page gui.View) gui.View {
	// AppKit keeps native edge resizing on borderless windows.
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return page
	}
	const gripMark = `<svg viewBox="0 0 12 12"><path d="M1 11 11 1v1.5L2.5 11ZM6 11l5-5v1.5L7.5 11Z"/></svg>`
	grip := gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: 20, Height: 20, HAlign: gui.HAlignEnd, VAlign: gui.VAlignBottom,
		Padding: gui.NewPadding(0, 4, 4, 0), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Svg(gui.SvgCfg{
			SvgData: gripMark, Color: zen.Outline.Color(),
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

type desktopPageCfg struct {
	id            string
	badges        []gui.View
	actions       []gui.View
	verticalAlign gui.VerticalAlign
}

func desktopPage(cfg desktopPageCfg, content gui.View) gui.View {
	return desktopFrame(cfg.badges, cfg.actions, gui.Column(gui.ContainerCfg{
		ID: cfg.id, Sizing: gui.FillFill, HAlign: gui.HAlignCenter, VAlign: cfg.verticalAlign,
		Padding: gui.NewPadding(zen.SpaceXL, zen.SpaceXL, zen.Section, zen.SpaceXL), SizeBorder: gui.NoBorder,
		Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Content: []gui.View{content},
	}))
}

func desktopFrame(badges, actions []gui.View, body gui.View) gui.View {
	brand := append([]gui.View{zen.Enso(20, zen.Primary), zen.Text("PWK", zen.MonoXS, zen.OnSurface)}, badges...)
	actions = append(append([]gui.View(nil), actions...), windowCloseButton())
	page := gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFixed, Height: 56, VAlign: gui.VAlignMiddle, Color: zen.SurfaceLow.Color(),
				Padding: gui.NewPadding(0, zen.SpaceLG, 0, zen.SpaceLG), SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing,
				Content: []gui.View{
					gui.Row(gui.ContainerCfg{
						Sizing: gui.FitFit, VAlign: gui.VAlignMiddle, Padding: gui.PaddingNone,
						SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM), Content: brand,
					}),
					windowDragArea(),
					gui.Row(gui.ContainerCfg{
						Sizing: gui.FitFit, VAlign: gui.VAlignMiddle, Padding: gui.PaddingNone,
						SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM), Content: actions,
					}),
				},
			}),
			body,
		},
	})
	return withWindowResizeGrip(zen.WithContours(page))
}

func settingsMenu(w *gui.Window, returnView func(*gui.Window) gui.View) gui.View {
	settings := gui.MenuSubmenu("settings", "Settings", []gui.MenuItemCfg{gui.MenuItemText("gallery", "Gallery")})
	// Use a native menu item, with a styled gear as its visual trigger and
	// the Settings label retained for assistive technology.
	settings.CustomView = gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: 36, Height: 36, VAlign: gui.VAlignMiddle, HAlign: gui.HAlignCenter,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{zen.Glyph{Text: iconSettings}.View(zen.OnSurfaceVariant)},
	})
	return galleryMenu(w, "onboarding-settings", settings, func(id string, ctx gui.EventCtx) {
		if id == "gallery" {
			ctx.Window.ClearFocus()
			gallery := newGallery(returnView)
			ctx.Window.SetView(gallery.view)
		}
	})
}

// galleryMenu styles action dropdowns with the same palette as the gallery
// and lets go-gui handle anchoring, keyboard navigation and dismissal.
func galleryMenu(w *gui.Window, id string, trigger gui.MenuItemCfg, action func(string, gui.EventCtx)) gui.View {
	return gui.Menubar(w, gui.MenubarCfg{
		ID: id, Items: []gui.MenuItemCfg{trigger}, Action: action, Sizing: gui.FitFit,
		Padding: gui.PaddingNone, PaddingMenuItem: gui.NewPadding(zen.SpaceSM, zen.SpaceMD, zen.SpaceSM, zen.SpaceMD),
		PaddingSubmenu: gui.PadAll(zen.SpaceXS), SizeBorder: gui.NoBorder,
		RadiusBorder: gui.RadiusPx(18), RadiusSubmenu: gui.RadiusPx(zen.RadiusMD), RadiusMenuItem: gui.RadiusPx(zen.Radius),
		TextStyle: zen.LabelLG.Style(zen.OnSurface), Color: zen.SurfaceHigh.Color(),
		ColorSelect: zen.SecondaryContainer.Color(), ColorTextOnSelect: zen.OnSecondaryContainer.Color(),
	})
}
