//go:build !js

package desktop

import (
	"errors"
	"testing"

	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/svg"
)

func TestGraphiteZenLinkServerLayout(t *testing.T) {
	for _, tc := range []struct {
		name       string
		width      int
		sideBySide bool
	}{
		{"wide", 800, true},
		{"narrow", 480, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := gui.NewTestWindow(t, gui.WindowCfg{Width: tc.width, Height: 600})
			w.SetTheme(zen.Theme())
			w.SetSvgParser(svg.New())
			// The view only needs to know there is a store; no database or network is used.
			app := desktopApp{store: &linkedServerStore{}}
			w.TestRender(app.startupView)
			if err := w.TestClick("welcome:open-link-server"); err != nil {
				t.Fatal(err)
			}
			layout := w.TestRender(nil)
			url, urlOK := layout.FindByID("link-server:server-url")
			alias, aliasOK := layout.FindByID("link-server:server-alias")
			if !urlOK || !aliasOK {
				t.Fatal("link form fields were not rendered")
			}
			if sideBySide := url.Shape.Y == alias.Shape.Y; sideBySide != tc.sideBySide {
				t.Errorf("form side by side = %t, want %t", sideBySide, tc.sideBySide)
			}
			if err := w.TestClick("link-server:submit-link-server"); !errors.Is(err, gui.ErrTestDisabled) {
				t.Errorf("unverified form submission: got %v, want ErrTestDisabled", err)
			}
		})
	}
}
