//go:build !js

package desktop

import (
	"log"

	"pwk/ui/assets"
	"pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
)

// Run starts the native desktop application.
func Run() {
	assets.RegisterFonts()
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
			if err := w.RegisterCommand(gui.Command{
				ID:       "quit",
				Label:    "Quit",
				Shortcut: gui.Shortcut{Key: gui.KeyQ, Modifiers: gui.ModCtrl},
				Global:   true,
				Execute:  func(_ *gui.Event, w *gui.Window) { w.Close() },
			}); err != nil {
				log.Printf("register quit shortcut: %v", err)
			}
			app.showStartup(w)
		},
	}
	w := gui.NewWindow(cfg)
	w.SetTheme(graphitezen.Theme())
	backend.Run(w)
}
