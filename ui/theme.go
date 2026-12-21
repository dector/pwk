package main

import "github.com/go-gui-org/go-gui/gui"

func warmAmberTheme() gui.Theme {
	cfg := gui.ThemeDark.Cfg
	cfg.Name = "Warm Amber — High Contrast"
	cfg.ColorBackground = gui.Hex(0x110D09)
	cfg.ColorPanel = gui.Hex(0x1C1610)
	cfg.ColorInterior = gui.Hex(0x342B20)
	cfg.ColorHover = cfg.ColorInterior
	cfg.ColorActive = gui.Hex(0x42372A)
	cfg.ColorBorder = gui.Hex(0x574B3E)
	cfg.ColorSeparator = cfg.ColorBorder
	cfg.ColorAccent = gui.Hex(0xF0C48D)
	cfg.ColorFocus = cfg.ColorAccent
	cfg.ColorBorderFocus = cfg.ColorAccent
	cfg.ColorTextOnAccent = gui.Hex(0x472C08)
	cfg.ColorAccentSubtle = gui.Hex(0x6D4C22)
	cfg.ColorSelect = gui.Hex(0x57422A)
	cfg.ColorTextOnSelect = gui.Hex(0xF5DFC4)
	cfg.TextStyleDef.Color = gui.Hex(0xF5E8DA)
	cfg.ColorTextSecondary = gui.Hex(0xC9BCAD)
	cfg.ColorTextLabel = cfg.ColorTextSecondary
	cfg.ColorTextPlaceholder = gui.Hex(0x9E9080)
	cfg.ColorSuccess = gui.Hex(0x8FB88A)
	cfg.ColorWarning = gui.Hex(0xF5B849)
	cfg.ColorError = gui.Hex(0xF97758)
	cfg.RadiusLarge = 20
	return gui.ThemeMaker(cfg)
}
