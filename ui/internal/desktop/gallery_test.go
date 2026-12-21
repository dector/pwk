//go:build !js

package desktop

import (
	"testing"

	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/svg"
)

func TestSettingsGallery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		mouse bool
	}{
		{"mouse-wide", 800, true},
		{"keyboard-narrow", 480, false},
		{"small-window", 350, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := gui.NewTestWindow(t, gui.WindowCfg{Width: tc.width, Height: 600})
			w.SetTheme(zen.Theme())
			w.SetSvgParser(svg.New())
			app := desktopApp{store: &linkedServerStore{}}
			draft := linkServerDraft{app: &app, alias: "unsaved alias"}
			w.TestRender(draft.view)
			if tc.mouse {
				if err := w.TestClick("onboarding-settings:settings"); err != nil {
					t.Fatal(err)
				}
				if err := w.TestClick("onboarding-settings:settings:gallery"); err != nil {
					t.Fatal(err)
				}
			} else {
				if focus, err := w.TestTab(gui.TabForward); err != nil || focus != "onboarding-settings" {
					t.Fatalf("first tab stop = %q, err = %v", focus, err)
				}
				for _, key := range []gui.KeyCode{gui.KeyDown, gui.KeyEnter} {
					if err := w.TestKey("onboarding-settings", key, 0); err != nil {
						t.Fatal(err)
					}
				}
			}
			root := w.TestRender(nil)
			for _, id := range []string{"surfaces", "roles", "controls", "typography", "queue", "execution"} {
				if section, ok := root.FindByID("gallery:" + id); !ok {
					t.Errorf("gallery section %q missing", id)
				} else if section.Shape.X+section.Shape.Width > float32(tc.width) {
					t.Errorf("gallery section %q exceeds window width: %v", id, section.Shape.X+section.Shape.Width)
				}
			}
			surfaces, left := root.FindByID("gallery:surfaces")
			roles, right := root.FindByID("gallery:roles")
			if left && right && (surfaces.Shape.Y == roles.Shape.Y) != tc.mouse {
				t.Errorf("unexpected palette layout at width %d", tc.width)
			}
			if err := w.TestScroll("gallery", 0, -1000); err != nil {
				t.Fatal(err)
			}
			if _, y, err := w.TestScrollOffset("gallery"); err != nil || y == 0 {
				t.Errorf("gallery scroll offset = %v, err = %v", y, err)
			}
			if err := w.TestClick("gallery-back"); err != nil {
				t.Fatal(err)
			}
			if _, ok := w.TestRender(nil).FindByID("link-server:server-alias"); !ok || draft.alias != "unsaved alias" {
				t.Fatal("Back did not restore the link-server draft")
			}
		})
	}
}
