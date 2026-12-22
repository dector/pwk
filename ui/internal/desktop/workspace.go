//go:build !js

package desktop

import (
	"pwk/ui/internal/chrome"
	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
)

func (app *desktopApp) workspaceView(w *gui.Window) gui.View {
	width, _ := w.WindowSize()
	return chrome.Frame(nil, []gui.View{settingsMenu(w, app.startupView)}, gui.Row(gui.ContainerCfg{
		ID: "workspace", Sizing: gui.FillFill,
		Padding: gui.PadAll(zen.SpaceSM), Spacing: gui.SpacingPx(zen.SpaceSM), SizeBorder: gui.NoBorder,
		Content: []gui.View{
			app.workspaceSidebar(w, min(320, float32(width)*0.4)),
			zen.Panel(zen.SurfaceLow, gui.ContainerCfg{
				ID: "conversation-pane", Sizing: gui.FillFill, VAlign: gui.VAlignMiddle,
				Padding: gui.PadAll(zen.SpaceMD),
				Content: []gui.View{
					zen.Paragraph(w, "No conversation open", zen.BodyMD, zen.OnSurfaceVariant, 0, gui.TextAlignCenter),
				},
			}),
			gui.Rectangle(gui.RectangleCfg{
				ID: "inspector-rail", Sizing: gui.FixedFill, Width: 56,
				Color: zen.SurfaceLow.Color(), Radius: zen.RadiusLG,
			}),
		},
	}))
}

func (app *desktopApp) workspaceSidebar(w *gui.Window, width float32) gui.View {
	servers := []gui.View{
		zen.Paragraph(w, "Linked servers", zen.TitleMD, zen.OnSurface, 0, gui.TextAlignLeft),
		linkButton("open-link-server", "Link more", 36, app.openLinkServer),
	}
	for _, server := range app.servers {
		servers = append(servers, linkedServerStatus(w, server, app.serverStatuses[server.uid]))
	}
	return zen.Panel(zen.SurfaceLow, gui.ContainerCfg{
		ID: "huddles-sidebar", Sizing: gui.FixedFill, Width: width,
		Padding: gui.PadAll(zen.SpaceSM), Scrollable: true, ScrollMode: gui.ScrollVerticalOnly,
		Content: []gui.View{
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceXS),
				Content: []gui.View{
					zen.Paragraph(w, "Huddles", zen.TitleMD, zen.OnSurface, 0, gui.TextAlignLeft),
					zen.Paragraph(w, "No Huddles to display", zen.BodySM, zen.OnSurfaceVariant, 0, gui.TextAlignLeft),
				},
			}),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM),
				Content: servers,
			}),
		},
	})
}

func linkedServerStatus(w *gui.Window, server linkedServer, status serverReachability) gui.View {
	label := server.alias
	if label == "" {
		label = server.baseURL
	}
	text, tone := "Checking…", zen.Neutral
	switch status {
	case serverReachable:
		text, tone = "Reachable", zen.Positive
	case serverUnreachable:
		text, tone = "Unreachable", zen.Negative
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceXS),
		Content: []gui.View{
			zen.Paragraph(w, label, zen.BodyMD, zen.OnSurface, 0, gui.TextAlignLeft),
			zen.Pill(text, tone, true),
		},
	})
}
