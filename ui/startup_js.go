package main

import "syscall/js"

func notifyUIReady() {
	document := js.Global().Get("document")
	document.Call("dispatchEvent", js.Global().Get("Event").New("pwk:ui-ready"))
}
