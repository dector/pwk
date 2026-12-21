//go:build !js

package assets

import (
	"embed"

	"github.com/go-gui-org/go-gui/gui"
)

//go:embed onboarding/*.ttf
var fonts embed.FS

// RegisterFonts registers the bundled desktop font faces.
func RegisterFonts() {
	const dir = "onboarding"
	files, err := fonts.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	for _, file := range files {
		data, err := fonts.ReadFile(dir + "/" + file.Name())
		if err != nil {
			panic(err)
		}
		gui.RegisterAppFontBytes(data)
	}
}
