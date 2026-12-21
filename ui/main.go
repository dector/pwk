package main

import (
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
)

func main() {
	cfg := gui.WindowCfg{
		Title:  "PWK",
		Width:  800,
		Height: 600,
		OnInit: func(w *gui.Window) {
			w.SetView(workspaceView)
			notifyUIReady()
		},
	}
	w := gui.NewWindow(cfg)
	w.SetTheme(warmAmberTheme())
	backend.Run(w)
}
