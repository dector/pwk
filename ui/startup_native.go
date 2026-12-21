//go:build !js

package main

import "github.com/go-gui-org/go-gui/gui"

const startupWindowDecoration = gui.DecorationNone

func notifyUIReady() {}
