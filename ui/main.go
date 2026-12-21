package main

import (
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
)

func main() {
	registerStartupFonts()
	cfg := gui.WindowCfg{
		Title:       "PWK",
		Width:       800,
		Height:      600,
		Decorations: startupWindowDecoration,
		OnInit: func(w *gui.Window) {
			w.SetView(startupView)
			notifyUIReady()
		},
	}
	w := gui.NewWindow(cfg)
	w.SetTheme(warmAmberTheme())
	backend.Run(w)
}
