package main

import (
	"runtime"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
)

func main() {
	cfg := gui.WindowCfg{
		Title:  "PWK",
		Width:  800,
		Height: 600,
		OnInit: func(w *gui.Window) {
			w.SetView(func(*gui.Window) gui.View {
				return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill})
			})
		},
	}
	if runtime.GOOS == "js" {
		cfg.BgColor = gui.RGBA(0x24, 0x24, 0x24, 0xff) // Match the loading page.
	}
	backend.Run(gui.NewWindow(cfg))
}
