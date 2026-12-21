//go:build !js

package gallery

import (
	"testing"

	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/svg"
)

func TestGalleryPreviewControls(t *testing.T) {
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 1280, Height: 1800})
	w.SetTheme(zen.Theme())
	w.SetSvgParser(svg.New())
	gallery := newGallery(nil)
	w.TestRender(gallery.view)

	if err := w.TestClick("gallery:controls:primary"); err != nil || gallery.buttonResult != "Primary action selected." {
		t.Fatalf("primary result = %q, err = %v", gallery.buttonResult, err)
	}
	if err := w.TestKey("gallery:controls:switch", gui.KeyLeft, 0); err != nil || gallery.section != "Hierarchy" {
		t.Fatalf("switcher selected %q, err = %v", gallery.section, err)
	}
	if err := w.TestClick("gallery:execution:approve"); err != nil || gallery.approval != "Approved in preview. Nothing was run." {
		t.Fatalf("approval result = %q, err = %v", gallery.approval, err)
	}
	if err := w.TestType("gallery:execution:message", "Test draft"); err != nil || gallery.message != "Test draft" {
		t.Fatalf("composer draft = %q, err = %v", gallery.message, err)
	}
	if err := w.TestClick("gallery:execution:send"); err != nil || gallery.message != "" || gallery.sendFeedback == "" {
		t.Fatalf("composer preview left draft %q and feedback %q, err = %v", gallery.message, gallery.sendFeedback, err)
	}
}
