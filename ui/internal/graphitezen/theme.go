// Package graphitezen implements PWK's dark, tonal design system for go-gui.
package graphitezen

import "github.com/go-gui-org/go-gui/gui"

const Name = "Graphite Zen"

// RGB is an opaque 24-bit sRGB design token.
type RGB uint32

func (c RGB) Color() gui.Color { return gui.Hex(int(c)) }

const (
	Primary               RGB = 0xC8D0DC
	OnPrimary             RGB = 0x16191D
	PrimaryContainer      RGB = 0x4E5B6E
	OnPrimaryContainer    RGB = 0xF4F7FA
	PrimaryContainerHover RGB = 0x5B697E
	Secondary             RGB = 0xB8C0CC
	OnSecondary           RGB = 0x1D2128
	SecondaryContainer    RGB = 0x2F353E
	OnSecondaryContainer  RGB = 0xECEEF1
	Tertiary              RGB = 0xD5DCE6

	Success            RGB = 0x86B89A
	SuccessContainer   RGB = 0x1F3027
	OnSuccessContainer RGB = 0xB6DEC6
	Warning            RGB = 0xE5B567
	WarningContainer   RGB = 0x3B301E
	OnWarningContainer RGB = 0xF5D8A3
	Error              RGB = 0xE57A72
	ErrorContainer     RGB = 0x361F1E
	OnErrorContainer   RGB = 0xF5B7B1
)

const (
	Surface          RGB = 0x111214
	Background           = Surface
	SurfaceLowest    RGB = 0x0A0B0C
	SurfaceLow       RGB = 0x191B1E
	SurfaceContainer RGB = 0x23262A
	SurfaceHigh      RGB = 0x2E3237
	SurfaceHighest   RGB = 0x3A3F46
	OnSurface        RGB = 0xECEEF1
	OnSurfaceVariant RGB = 0xB4BAC2
	Outline          RGB = 0x848B95
	OutlineVariant   RGB = 0x32373F
)

const (
	SpaceXS = 4
	SpaceSM = 8
	SpaceMD = 12
	SpaceLG = 16
	SpaceXL = 24
	Section = 32

	RadiusSM = 6
	Radius   = 10
	RadiusMD = 14
	RadiusLG = 18
)

// Theme adapts the role palette to go-gui's built-in widgets. The shared
// components use the more specific Graphite Zen tokens directly.
func Theme() gui.Theme {
	cfg := gui.ThemeDark.Cfg
	cfg.Name = Name
	cfg.ColorBackground = Background.Color()
	cfg.ColorPanel = SurfaceLow.Color()
	cfg.ColorInterior = SurfaceContainer.Color()
	cfg.ColorHover = SurfaceHigh.Color()
	cfg.ColorActive = SurfaceHighest.Color()
	cfg.ColorBorder = OutlineVariant.Color()
	cfg.ColorSeparator = OutlineVariant.Color()
	cfg.ColorAccent = Primary.Color()
	cfg.ColorFocus = Primary.Color()
	cfg.ColorBorderFocus = Primary.Color()
	cfg.ColorTextOnAccent = OnPrimary.Color()
	cfg.ColorAccentSubtle = PrimaryContainer.Color()
	cfg.ColorSelect = SecondaryContainer.Color()
	cfg.ColorTextOnSelect = OnSecondaryContainer.Color()
	cfg.TextStyleDef = BodyMD.Style(OnSurface)
	cfg.MonoFontFamily = MonoFont
	cfg.ColorTextSecondary = OnSurfaceVariant.Color()
	cfg.ColorTextLabel = OnSurfaceVariant.Color()
	cfg.ColorTextPlaceholder = Outline.Color()
	cfg.ColorSuccess = Success.Color()
	cfg.ColorWarning = Warning.Color()
	cfg.ColorError = Error.Color()
	cfg.Radius, cfg.RadiusSmall, cfg.RadiusMedium, cfg.RadiusLarge = Radius, RadiusSM, RadiusMD, RadiusLG
	cfg.SpacingTight, cfg.SpacingSmall, cfg.SpacingMedium, cfg.SpacingLarge = SpaceXS, SpaceSM, SpaceLG, SpaceXL
	return gui.ThemeMaker(cfg)
}
