package main

import (
	"syscall/js"

	"github.com/go-gui-org/go-gui/gui"
)

const startupWindowDecoration = gui.DecorationDefault

func startupView(w *gui.Window) gui.View { return workspaceView(w) }

func registerStartupFonts() {}

func notifyUIReady() {
	document := js.Global().Get("document")
	document.Call("dispatchEvent", js.Global().Get("Event").New("pwk:ui-ready"))
}
