package graphitezen

import "github.com/go-gui-org/go-gui/gui"

// FieldCfg describes a labeled input with an optional leading decoration.
// Prefix is visual only; convey any meaning it adds in Description.
type FieldCfg struct {
	ID, Label, Description string
	Value, Placeholder     string
	Prefix                 gui.View
	Keyboard               gui.KeyboardKind
	Mono                   bool
	Width                  float32 // Zero fills the available width.
	OnChange               func(string, gui.EventCtx)
}

func Field(cfg FieldCfg) gui.View {
	sizing := gui.FillFit
	if cfg.Width > 0 {
		sizing = gui.FixedFit
	}
	ink, placeholder := BodySM.Style(OnSurface), BodySM.Style(Outline)
	if cfg.Mono {
		ink.Family, placeholder.Family = MonoFont, MonoFont
	}
	left := float32(SpaceMD)
	if cfg.Prefix != nil {
		left += 18 + SpaceSM
	}
	fill := SurfaceLowest.Color()
	layers := []gui.View{gui.Input(gui.InputCfg{
		ID: cfg.ID, A11YCfg: gui.A11YCfg{A11YLabel: cfg.Label, A11YDescription: cfg.Description},
		Text: cfg.Value, Placeholder: cfg.Placeholder, OnTextChanged: cfg.OnChange, Keyboard: cfg.Keyboard,
		Sizing: gui.FillFill, TextStyle: ink, PlaceholderStyle: placeholder,
		Colors:  gui.ColorSet{Base: fill, Hover: fill, Click: fill, Focus: fill, Border: gui.ColorTransparent, BorderFocus: Primary.Color()},
		Padding: gui.NewPadding(0, SpaceMD, 0, left), Radius: gui.RadiusPx(RadiusMD), SizeBorder: gui.BorderPx(2),
	})}
	if cfg.Prefix != nil {
		layers = append(layers, gui.Row(gui.ContainerCfg{
			Sizing: gui.FixedFill, Width: left, HAlign: gui.HAlignEnd, VAlign: gui.VAlignMiddle,
			Padding: gui.NewPadding(0, SpaceSM, 0, 0), SizeBorder: gui.NoBorder,
			Content: []gui.View{cfg.Prefix},
		}))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: sizing, Width: cfg.Width, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(SpaceXS),
		Content: []gui.View{
			Text(cfg.Label, LabelSM, OnSurfaceVariant),
			gui.Stack(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 37, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: layers}),
		},
	})
}
