package main

import "github.com/go-gui-org/go-gui/gui"

func workspaceView(w *gui.Window) gui.View {
	theme := w.Theme()
	return gui.Column(gui.ContainerCfg{
		Sizing:     gui.FillFill,
		Padding:    gui.PaddingNone,
		Spacing:    gui.NoSpacing,
		SizeBorder: gui.NoBorder,
		Content: []gui.View{
			gui.Rectangle(gui.RectangleCfg{
				ID: "workspace-bar", Sizing: gui.FillFixed, Height: 56,
				Color: theme.ColorPanel,
			}),
			gui.Row(gui.ContainerCfg{
				Sizing:     gui.FillFill,
				Padding:    gui.PadAll(8),
				Spacing:    gui.SpacingPx(8),
				SizeBorder: gui.NoBorder,
				Content: []gui.View{
					gui.Rectangle(gui.RectangleCfg{
						ID: "huddles-sidebar", Sizing: gui.FixedFill, Width: 320,
						Color: theme.ColorPanel, Radius: theme.RadiusLarge,
					}),
					gui.Column(gui.ContainerCfg{
						ID:         "conversation-pane",
						Sizing:     gui.FillFill,
						Padding:    gui.PadAll(24),
						Spacing:    gui.SpacingPx(16),
						SizeBorder: gui.NoBorder,
						Radius:     gui.RadiusLarge,
						Color:      theme.ColorPanel,
						HAlign:     gui.HAlignCenter,
						Content: []gui.View{
							gui.Rectangle(gui.RectangleCfg{ID: "conversation-body", Sizing: gui.FillFill}),
							gui.Column(gui.ContainerCfg{
								ID: "composer", Sizing: gui.FillFixed, Height: 120, MaxWidth: 768,
								Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
								Color: theme.ColorInterior, Radius: gui.RadiusLarge,
							}),
						},
					}),
					gui.Rectangle(gui.RectangleCfg{
						ID: "inspector-rail", Sizing: gui.FixedFill, Width: 56,
						Color: theme.ColorPanel, Radius: theme.RadiusLarge,
					}),
				},
			}),
		},
	})
}
