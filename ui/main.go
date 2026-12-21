package main

import (
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
)

func main() {
	window := gui.SimpleWindow("PWK", 800, 600, nil, func(w *gui.Window) {
		w.SetView(func(*gui.Window) gui.View {
			return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill})
		})
	})
	backend.Run(window)
}
