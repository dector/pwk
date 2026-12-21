package graphitezen

import "github.com/go-gui-org/go-gui/gui"

// Font family names match the faces bundled and registered by the desktop app.
const (
	HeadingFont = "Red Hat Text"
	BodyFont    = "Instrument Sans"
	LabelFont   = "PWK Instrument Label"
	MonoFont    = "Red Hat Mono"
	MonoMedium  = "PWK Mono Label"
	SymbolFont  = "PWK Material Symbols"
)

// Type identifies a text role from the reference scale.
type Type uint8

const (
	BodyMD Type = iota
	BodySM
	HeadlineLG
	HeadlineMD
	TitleMD
	LabelLG
	LabelSM
	MonoXS
)

type typeSpec struct {
	family             string
	size, line, letter float32
}

var typeScale = [...]typeSpec{
	BodyMD:     {BodyFont, 14, 21, 0},
	BodySM:     {BodyFont, 13, 19, 0},
	HeadlineLG: {HeadingFont, 24, 32, -0.25},
	HeadlineMD: {HeadingFont, 18, 24, -0.1},
	TitleMD:    {HeadingFont, 15, 20, 0},
	LabelLG:    {LabelFont, 13, 18, 0.1},
	LabelSM:    {LabelFont, 11, 16, 0.5},
	MonoXS:     {MonoMedium, 11, 16, 0.4},
}

func (t Type) spec() typeSpec {
	if int(t) >= len(typeScale) {
		return typeScale[BodyMD]
	}
	return typeScale[t]
}

func (t Type) LineHeight() float32 { return t.spec().line }

func (t Type) Style(color RGB) gui.TextStyle {
	s := t.spec()
	return gui.TextStyle{Family: s.family, Size: s.size, LetterSpacing: s.letter, Color: color.Color()}
}

func Text(text string, role Type, color RGB) gui.View {
	return gui.Text(gui.TextCfg{Text: text, TextStyle: role.Style(color)})
}

// Paragraph wraps text and applies the role's line height using the window's
// font metrics. MaxWidth is optional (zero means no extra limit).
func Paragraph(w *gui.Window, text string, role Type, color RGB, maxWidth float32, align gui.TextAlignment) gui.View {
	style, height := role.Style(color), role.LineHeight()
	style.Align = align
	if tm := w.TextMeasurer(); tm != nil {
		style.LineSpacing = max(0, height-tm.FontHeight(style))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MinHeight: height, MaxWidth: maxWidth, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})
}
