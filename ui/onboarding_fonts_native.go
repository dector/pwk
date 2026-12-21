//go:build !js

package main

import (
	"embed"

	"github.com/go-gui-org/go-gui/gui"
)

//go:embed assets/onboarding/*.ttf
var onboardingFonts embed.FS

const (
	instrumentSans = "Instrument Sans"
	// go-glyph groups weights 400 and 500 together; the bundled 500 faces
	// have their own family names so both weights can be selected explicitly.
	instrumentMedium = "PWK Instrument Label"
	redHatMono       = "Red Hat Mono"
	redHatMonoMedium = "PWK Mono Label"
	redHatText       = "Red Hat Text"
	// The six-icon Material Symbols subset uses an alias without a weight suffix.
	materialSymbols = "PWK Material Symbols"

	iconAddLink  = "\ue178"
	iconDNS      = "\ue875"
	iconHub      = "\ue9f4"
	iconLabel    = "\ue893"
	iconLink     = "\ue250"
	iconSettings = "\ue8b8"
)

func registerStartupFonts() {
	const dir = "assets/onboarding"
	files, err := onboardingFonts.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	for _, file := range files {
		data, err := onboardingFonts.ReadFile(dir + "/" + file.Name())
		if err != nil {
			panic(err)
		}
		gui.RegisterAppFontBytes(data)
	}
}
