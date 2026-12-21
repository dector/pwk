package main

import (
	"log"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
)

func main() {
	registerStartupFonts()
	app := desktopApp{}
	store, err := openLinkedServerStore()
	if err == nil {
		defer store.Close()
		app.store = store
		app.servers, err = store.list()
	}
	if err != nil {
		log.Printf("load linked servers: %v", err)
		app.store = nil
	}
	cfg := gui.WindowCfg{
		Title:       "PWK",
		Width:       800,
		Height:      600,
		Decorations: gui.DecorationNone,
		OnInit: func(w *gui.Window) {
			w.SetView(app.startupView)
		},
	}
	w := gui.NewWindow(cfg)
	w.SetTheme(warmAmberTheme())
	backend.Run(w)
}
