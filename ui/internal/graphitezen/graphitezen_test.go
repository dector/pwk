package graphitezen

import (
	"errors"
	"math"
	"testing"

	"github.com/go-gui-org/go-gui/gui"
)

func TestTextPairContrast(t *testing.T) {
	for _, pair := range []struct {
		name      string
		ink, fill RGB
	}{
		{"body on canvas", OnSurface, Surface},
		{"muted on highest", OnSurfaceVariant, SurfaceHighest},
		{"field placeholder", Outline, SurfaceLowest},
		{"primary", OnPrimary, Primary},
		{"primary action", OnPrimaryContainer, PrimaryContainer},
		{"primary hover", OnPrimaryContainer, PrimaryContainerHover},
		{"secondary", OnSecondary, Secondary},
		{"secondary container", OnSecondaryContainer, SecondaryContainer},
		{"success", OnSuccessContainer, SuccessContainer},
		{"warning", OnWarningContainer, WarningContainer},
		{"error", OnErrorContainer, ErrorContainer},
	} {
		light, dark := luminance(pair.ink), luminance(pair.fill)
		if ratio := (max(light, dark) + 0.05) / (min(light, dark) + 0.05); ratio < 4.5 {
			t.Errorf("%s contrast = %.2f:1, want at least 4.5:1", pair.name, ratio)
		}
	}
}

func luminance(c RGB) float64 {
	linear := func(shift uint) float64 {
		v := float64((c>>shift)&0xff) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(16) + 0.7152*linear(8) + 0.0722*linear(0)
}

func TestMeterReading(t *testing.T) {
	for _, tc := range []struct{ used, capacity, filled, percent int }{
		{0, 100, 0, 0}, {18_000, 50_000, 4, 36}, {18_400, 50_000, 4, 37},
		{100, 100, 10, 100}, {110, 100, 10, 100}, {-2, 100, 0, 0}, {3, 0, 0, 0},
	} {
		if filled, percent := meterReading(tc.used, tc.capacity); filled != tc.filled || percent != tc.percent {
			t.Errorf("reading %d/%d = %d bars, %d%%; want %d bars, %d%%", tc.used, tc.capacity, filled, percent, tc.filled, tc.percent)
		}
	}
}

func TestComponentInteraction(t *testing.T) {
	w := gui.NewTestWindow(t, gui.WindowCfg{})
	w.SetTheme(Theme())
	var input string
	selection, clicks := "Inbox", 0
	w.TestRender(func(*gui.Window) gui.View {
		return Panel(SurfaceLow, gui.ContainerCfg{Sizing: gui.FillFit, Content: []gui.View{
			Field(FieldCfg{ID: "server", Label: "Server URL", Value: input, Prefix: Glyph{Text: "→"}.View(Outline), OnChange: func(v string, _ gui.EventCtx) { input = v }}),
			Button(ButtonCfg{ID: "save", Label: "Save", Kind: PrimaryButton, OnClick: func(gui.EventCtx) { clicks++ }}),
			Button(ButtonCfg{ID: "disabled", Label: "Disabled"}),
			Switcher(gui.SegmentedControlCfg{ID: "switch", Items: []string{"Hierarchy", "Inbox"}, Value: selection, OnSelect: func(v string, _ gui.EventCtx) { selection = v }}),
			ContextMeter(18_000, 50_000),
		}})
	})
	if err := w.TestType("server", "https://example.test"); err != nil || input != "https://example.test" {
		t.Fatalf("field input = %q, err = %v", input, err)
	}
	if field, ok := w.TestRender(nil).FindByID("server"); !ok || field.Shape.ColorBorder != Primary.Color() {
		t.Error("focused input did not get the primary outline")
	}
	if err := w.TestKey("save", gui.KeyEnter, 0); err != nil || clicks != 1 {
		t.Errorf("keyboard activation: clicks = %d, err = %v", clicks, err)
	}
	if err := w.TestClick("disabled"); !errors.Is(err, gui.ErrTestDisabled) {
		t.Errorf("disabled action: got %v, want ErrTestDisabled", err)
	}
	if err := w.TestKey("switch", gui.KeyLeft, 0); err != nil || selection != "Hierarchy" {
		t.Errorf("switcher keyboard selection = %q, err = %v", selection, err)
	}
}
