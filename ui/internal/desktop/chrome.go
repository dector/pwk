//go:build !js

package desktop

import (
	"pwk/ui/internal/chrome"
	"pwk/ui/internal/gallery"
	zen "pwk/ui/internal/graphitezen"
	"pwk/ui/internal/icons"

	"github.com/go-gui-org/go-gui/gui"
)

type desktopPageCfg struct {
	id            string
	badges        []gui.View
	actions       []gui.View
	verticalAlign gui.VerticalAlign
}

func desktopPage(cfg desktopPageCfg, content gui.View) gui.View {
	return chrome.Frame(cfg.badges, cfg.actions, gui.Column(gui.ContainerCfg{
		ID: cfg.id, Sizing: gui.FillFill, HAlign: gui.HAlignCenter, VAlign: cfg.verticalAlign,
		Padding: gui.NewPadding(zen.SpaceXL, zen.SpaceXL, zen.Section, zen.SpaceXL), SizeBorder: gui.NoBorder,
		Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Content: []gui.View{content},
	}))
}

func settingsMenu(w *gui.Window, returnView func(*gui.Window) gui.View) gui.View {
	settings := gui.MenuSubmenu("settings", "Settings", []gui.MenuItemCfg{gui.MenuItemText("gallery", "Gallery")})
	// Use a native menu item, with a styled gear as its visual trigger and
	// the Settings label retained for assistive technology.
	settings.CustomView = gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: 36, Height: 36, VAlign: gui.VAlignMiddle, HAlign: gui.HAlignCenter,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{icons.Settings().View(zen.OnSurfaceVariant)},
	})
	return chrome.Menu(w, "onboarding-settings", settings, func(id string, ctx gui.EventCtx) {
		if id == "gallery" {
			ctx.Window.ClearFocus()
			ctx.Window.SetView(gallery.View(returnView))
		}
	})
}
