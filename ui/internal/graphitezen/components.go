package graphitezen

import (
	"fmt"
	"math"

	"github.com/go-gui-org/go-gui/gui"
)

// Panel gives a column a borderless tonal surface. Explicit geometry in cfg
// wins, so the same primitive can host a form, a queue item or a composer.
func Panel(fill RGB, cfg gui.ContainerCfg) gui.View {
	cfg.Color = fill.Color()
	cfg.SizeBorder = gui.NoBorder
	if !cfg.Padding.IsSet() {
		cfg.Padding = gui.PadAll(SpaceXL)
	}
	if !cfg.Radius.IsSet() {
		cfg.Radius = gui.RadiusPx(RadiusLG)
	}
	if !cfg.Spacing.IsSet() {
		cfg.Spacing = gui.SpacingPx(SpaceLG)
	}
	return gui.Column(cfg)
}

// Glyph renders an inline SVG or a font icon. Font icons default to Material
// Symbols. Label the surrounding control, not the glyph.
type Glyph struct {
	Text, Family string
	Size         float32
	SVG          string // Takes precedence over Text and Family.
}

func (g Glyph) View(color RGB) gui.View {
	size := g.Size
	if size <= 0 {
		size = 18
	}
	if g.SVG != "" {
		return gui.Svg(gui.SvgCfg{
			SvgData: g.SVG, Color: color.Color(), Sizing: gui.FixedFixed,
			Width: size, Height: size, Padding: gui.PaddingNone,
		})
	}
	family := g.Family
	if family == "" {
		family = SymbolFont
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: size, Height: size,
		HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{
			Text: g.Text, TextStyle: gui.TextStyle{Family: family, Size: size, Color: color.Color()},
		})},
	})
}

func Tile(size float32, icon gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: size, Height: size,
		HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Color: PrimaryContainer.Color(), Radius: gui.RadiusPx(RadiusLG), Content: []gui.View{icon},
	})
}

// ButtonKind describes the action hierarchy, not the action's meaning.
type ButtonKind uint8

const (
	SecondaryButton ButtonKind = iota
	PrimaryButton
	QuietButton
)

type ButtonCfg struct {
	ID, Label string
	Kind      ButtonKind
	Icon      Glyph
	IconOnly  bool // Label remains required for accessibility.
	Height    float32
	OnClick   func(gui.EventCtx) // nil shows a disabled action.
}

func Button(cfg ButtonCfg) gui.View {
	fill, hover, pressed, ink := SurfaceContainer, SurfaceHigh, SurfaceHighest, OnSurface
	inset := SpaceLG
	switch cfg.Kind {
	case PrimaryButton:
		fill, hover, pressed, ink = PrimaryContainer, PrimaryContainerHover, SecondaryContainer, OnPrimaryContainer
		inset = SpaceXL
	case QuietButton:
		fill, hover, pressed, ink = SurfaceHighest, SurfaceHigh, SurfaceContainer, OnSurfaceVariant
	}
	height := cfg.Height
	if height <= 0 {
		height = 32
	}
	disabled := cfg.OnClick == nil
	if cfg.IconOnly && cfg.Kind == SecondaryButton {
		ink = OnSurfaceVariant
	}
	if disabled {
		ink = Outline
	}
	sizing, width, padding := gui.FitFixed, float32(0), gui.NewPadding(0, float32(inset), 0, float32(inset))
	if cfg.IconOnly {
		sizing, width, padding = gui.FixedFixed, height, gui.PaddingNone
	}
	parts := make([]gui.View, 0, 2)
	if cfg.Icon.Text != "" || cfg.Icon.SVG != "" {
		parts = append(parts, cfg.Icon.View(ink))
	}
	if !cfg.IconOnly {
		parts = append(parts, Text(cfg.Label, MonoXS, ink))
	}
	return gui.Button(gui.ButtonCfg{
		ID: cfg.ID, A11YCfg: gui.A11YCfg{A11YLabel: cfg.Label},
		OnClick: cfg.OnClick, Disabled: disabled, FocusDisabled: disabled,
		Sizing: sizing, Width: width, Height: height, Padding: padding,
		Radius: gui.RadiusPx(height / 2), SizeBorder: gui.BorderPx(2),
		Colors: gui.ColorSet{
			Base: fill.Color(), Hover: hover.Color(), Click: pressed.Color(), Focus: fill.Color(), Disabled: SurfaceContainer.Color(),
			Border: gui.ColorTransparent, BorderFocus: Primary.Color(),
		},
		Content: []gui.View{gui.Row(gui.ContainerCfg{
			Sizing: gui.FitFit, VAlign: gui.VAlignMiddle, Padding: gui.PaddingNone,
			SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(SpaceSM), Content: parts,
		})},
	})
}

// Tone couples a semantic accent to its matching container/text pair.
type Tone uint8

const (
	Neutral Tone = iota
	Positive
	Caution
	Negative
)

func (t Tone) colors() (fill, ink, accent RGB) {
	switch t {
	case Positive:
		return SuccessContainer, OnSuccessContainer, Success
	case Caution:
		return WarningContainer, OnWarningContainer, Warning
	case Negative:
		return ErrorContainer, OnErrorContainer, Error
	default:
		return SurfaceContainer, OnSurfaceVariant, Outline
	}
}

func Dot(size float32, color RGB) gui.View {
	return gui.Rectangle(gui.RectangleCfg{
		Sizing: gui.FixedFixed, Width: size, Height: size, Radius: size / 2, Color: color.Color(),
	})
}

// Pill is a static label. Keep the status in the text, not just its color.
func Pill(label string, tone Tone, dot bool) gui.View {
	fill, ink, accent := tone.colors()
	parts := make([]gui.View, 0, 2)
	if dot {
		parts = append(parts, Dot(6, accent))
	}
	parts = append(parts, Text(label, MonoXS, ink))
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFixed, Height: 24, VAlign: gui.VAlignMiddle,
		Color: fill.Color(), Radius: gui.RadiusPx(12), SizeBorder: gui.NoBorder,
		Padding: gui.NewPadding(0, SpaceMD, 0, SpaceMD), Spacing: gui.SpacingPx(SpaceXS), Content: parts,
	})
}

// Switcher uses go-gui's native single-tab-stop segmented control and its
// arrow-key selection. Callers keep Value in their own view state.
func Switcher(cfg gui.SegmentedControlCfg) gui.View {
	cfg.TextStyle = MonoXS.Style(OnSurfaceVariant)
	cfg.Padding = gui.NewPadding(SpaceXS, SpaceSM, SpaceXS, SpaceSM)
	cfg.Radius = gui.RadiusPx(16)
	cfg.SizeBorder = gui.BorderPx(2)
	cfg.Colors = gui.ColorSet{Base: SurfaceLowest.Color(), Border: gui.ColorTransparent, BorderFocus: Primary.Color()}
	cfg.ColorsSegment = gui.ColorSet{Hover: SurfaceContainer.Color(), Click: SurfaceHigh.Color(), Selected: SecondaryContainer.Color()}
	return gui.SegmentedControl(cfg)
}

const meterSegments = 10

func meterReading(used, capacity int) (filled, percent int) {
	fraction := 0.0
	if capacity > 0 {
		fraction = float64(min(max(used, 0), capacity)) / float64(capacity)
	}
	return int(math.Round(fraction * meterSegments)), int(math.Round(fraction * 100))
}

// ContextMeter displays usage as ten segments and a separate numeric readout.
// A non-positive capacity is shown as unavailable, not as measured zero usage.
func ContextMeter(used, capacity int) gui.View {
	filled, percent := meterReading(used, capacity)
	readout, description := "—", "Capacity unavailable"
	var value gui.AccessValue
	if capacity > 0 {
		readout = fmt.Sprintf("%d%%", percent)
		description = fmt.Sprintf("%d of %d tokens", max(used, 0), capacity)
		value = gui.AccessValue{Now: float32(percent), Max: 100}
	}
	bars := make([]gui.View, 0, meterSegments)
	for i := range meterSegments {
		fill := SurfaceHighest
		if i < filled {
			fill = Primary
		}
		bars = append(bars, gui.Rectangle(gui.RectangleCfg{
			Sizing: gui.FixedFixed, Width: 6, Height: 12, Radius: 3, Color: fill.Color(),
		}))
	}
	return gui.Row(gui.ContainerCfg{
		A11YRole: gui.AccessRoleProgressBar, A11YValue: value,
		A11YCfg: gui.A11YCfg{A11YLabel: "Context usage", A11YDescription: description},
		Sizing:  gui.FitFit, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(SpaceSM),
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(2), Content: bars}),
			Text(readout, MonoXS, OnSurfaceVariant),
		},
	})
}
