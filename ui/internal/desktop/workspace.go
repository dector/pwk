package desktop

import (
	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
)

func workspaceView(_ *gui.Window) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing:     gui.FillFill,
		Padding:    gui.PaddingNone,
		Spacing:    gui.NoSpacing,
		SizeBorder: gui.NoBorder,
		Content: []gui.View{
			gui.Rectangle(gui.RectangleCfg{
				ID: "workspace-bar", Sizing: gui.FillFixed, Height: 56,
				Color: zen.SurfaceLow.Color(),
			}),
			gui.Row(gui.ContainerCfg{
				Sizing:     gui.FillFill,
				Padding:    gui.PadAll(zen.SpaceSM),
				Spacing:    gui.SpacingPx(zen.SpaceSM),
				SizeBorder: gui.NoBorder,
				Content: []gui.View{
					gui.Rectangle(gui.RectangleCfg{
						ID: "huddles-sidebar", Sizing: gui.FixedFill, Width: 320,
						Color: zen.SurfaceLow.Color(), Radius: zen.RadiusLG,
					}),
					zen.Panel(zen.SurfaceLow, gui.ContainerCfg{
						ID: "conversation-pane", Sizing: gui.FillFill, HAlign: gui.HAlignCenter,
						Content: []gui.View{
							gui.Rectangle(gui.RectangleCfg{ID: "conversation-body", Sizing: gui.FillFill}),
							zen.Panel(zen.SurfaceHigh, gui.ContainerCfg{
								ID: "composer", Sizing: gui.FillFixed, Height: 120, MaxWidth: 768,
								Padding: gui.PaddingNone,
							}),
						},
					}),
					gui.Rectangle(gui.RectangleCfg{
						ID: "inspector-rail", Sizing: gui.FixedFill, Width: 56,
						Color: zen.SurfaceLow.Color(), Radius: zen.RadiusLG,
					}),
				},
			}),
		},
	})
}
