//go:build !js

package main

import (
	"embed"

	"github.com/go-gui-org/go-gui/gui"
)

//go:embed assets/onboarding/*.ttf
var onboardingFonts embed.FS

const (
	// The app registers the bundled faces, including separate 500-weight
	// family aliases and the Material Symbols subset used by Graphite Zen.
	iconAddLink  = "\ue178"
	iconDNS      = "\ue875"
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
