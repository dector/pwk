//go:build !js

package gallery

import (
	"fmt"

	"pwk/ui/internal/chrome"
	zen "pwk/ui/internal/graphitezen"
	"pwk/ui/internal/icons"

	"github.com/go-gui-org/go-gui/gui"
)

// galleryPreview holds disposable specimen state. None of its actions reach
// the server store, open files, send messages, or execute the sample commands.
type galleryPreview struct {
	returnView             func(*gui.Window) gui.View
	page                   string
	url, alias, message    string
	section, effort        string
	buttonResult           string
	approval, sendFeedback string
	attached               bool
}

// View creates an independent gallery view with a return destination.
func View(returnView func(*gui.Window) gui.View) func(*gui.Window) gui.View {
	return newGallery(returnView).view
}

func newGallery(returnView func(*gui.Window) gui.View) *galleryPreview {
	return &galleryPreview{
		returnView: returnView, page: "all", url: "https://pwk-core-01.example:8443", alias: "core-01",
		section: "Inbox", effort: "HIGH", buttonResult: "Try a button to preview its state.",
		attached: true,
	}
}

func (g *galleryPreview) overview(w *gui.Window, inner float32) gui.View {
	intro := galleryColumn(zen.SpaceXS,
		zen.Text(zen.Name, zen.HeadlineLG, zen.OnSurface),
		zen.Paragraph(w, "Design system and components. Try the controls without changing your workspace.", zen.BodyMD, zen.OnSurfaceVariant, 0, gui.TextAlignLeft),
	)
	if inner >= 960 {
		intro = galleryRow(intro, zen.Pill("Graphite Neutral · Zen Nature", zen.Neutral, false), zen.Pill("Borderless · M3 Tonal", zen.Neutral, false))
	}
	paletteWide := inner >= 550
	surfaceWidth := inner
	if paletteWide {
		surfaceWidth = (inner - zen.SpaceLG) * 0.55
	}
	colors := galleryPair(paletteWide, surfaceWidth, surfaceLadder(w, surfaceWidth), colorRoles(w))
	controlWidth := inner
	controlsWide := inner >= 710
	if controlsWide {
		controlWidth = (inner - zen.SpaceLG) / 2
	}
	controls := galleryPair(controlsWide, controlWidth, g.controls(w), g.typographyAndInputs(w, controlWidth))
	workspace := galleryPair(inner >= 1060, (inner-zen.SpaceLG)/3, galleryQueue(w), g.execution(w, inner >= 650))
	return galleryColumn(zen.SpaceLG, intro, colors, controls, workspace)
}

func galleryColumn(gap float32, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Spacing: gui.SpacingPx(gap), Content: content,
	})
}

func galleryRow(content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, VAlign: gui.VAlignMiddle, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Spacing: gui.SpacingPx(zen.SpaceSM), Content: content,
	})
}

func galleryWrap(content ...gui.View) gui.View {
	return gui.Wrap(gui.ContainerCfg{
		Sizing: gui.FillFit, VAlign: gui.VAlignMiddle, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Spacing: gui.SpacingPx(zen.SpaceSM), Content: content,
	})
}

func galleryPair(wide bool, leftWidth float32, left, right gui.View) gui.View {
	if !wide {
		return galleryColumn(zen.SpaceLG, left, right)
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceLG),
		Content: []gui.View{gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: leftWidth, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{left},
		}), right},
	})
}

func gallerySection(w *gui.Window, id string, content ...gui.View) gui.View {
	width, _ := w.WindowSize()
	padding := float32(zen.SpaceXL)
	if width < 500 {
		padding = zen.SpaceMD
	}
	return zen.Panel(zen.SurfaceLow, gui.ContainerCfg{ID: id, Sizing: gui.FillFit, Padding: gui.PadAll(padding), Content: content})
}

func specimen(fill zen.RGB, content ...gui.View) gui.View {
	return zen.Panel(fill, gui.ContainerCfg{
		Sizing: gui.FillFit, Radius: gui.RadiusPx(zen.RadiusMD), Padding: gui.PadAll(zen.SpaceMD),
		Spacing: gui.SpacingPx(zen.SpaceXS), Content: content,
	})
}

func galleryTitle(w *gui.Window, text string) gui.View {
	return zen.Paragraph(w, text, zen.TitleMD, zen.OnSurface, 0, gui.TextAlignLeft)
}

func galleryCopy(w *gui.Window, text string) gui.View {
	return zen.Paragraph(w, text, zen.BodySM, zen.OnSurfaceVariant, 0, gui.TextAlignLeft)
}

func galleryMono(text string, color zen.RGB) gui.View { return zen.Text(text, zen.MonoXS, color) }

func galleryHeading(w *gui.Window, title, caption string) gui.View {
	return galleryColumn(zen.SpaceXS, galleryTitle(w, title), galleryCopy(w, caption))
}

func surfaceLadder(w *gui.Window, width float32) gui.View {
	steps := []struct {
		label, usage string
		color        zen.RGB
	}{
		{"Lowest", "Code, inputs", zen.SurfaceLowest},
		{"Base surface", "App canvas", zen.Surface},
		{"Low", "Panes, panels", zen.SurfaceLow},
		{"Container", "Prompts, pills", zen.SurfaceContainer},
		{"High", "Composer, approval", zen.SurfaceHigh},
		{"Highest", "Hover, meter track", zen.SurfaceHighest},
	}
	cards := make([]gui.View, 0, len(steps))
	for _, step := range steps {
		cards = append(cards, specimen(step.color,
			zen.Text(step.label, zen.LabelLG, zen.OnSurface), galleryMono(fmt.Sprintf("#%06X", step.color), zen.OnSurfaceVariant),
			galleryCopy(w, step.usage),
		))
	}
	var tiles gui.View
	if width >= 420 {
		tiles = galleryColumn(zen.SpaceSM, galleryRow(cards[:3]...), galleryRow(cards[3:]...))
	} else {
		tiles = galleryColumn(zen.SpaceSM, galleryRow(cards[:2]...), galleryRow(cards[2:4]...), galleryRow(cards[4:]...))
	}
	return gallerySection(w, "surfaces", galleryHeading(w, "Surface Elevation Ladder", "Six graphite tones separate surfaces without borders."), tiles)
}

func colorRoles(w *gui.Window) gui.View {
	pairs := []struct {
		label           string
		fill, ink, chip zen.RGB
	}{
		{"Primary", zen.Primary, zen.OnPrimary, zen.Primary},
		{"Primary container", zen.PrimaryContainer, zen.OnPrimaryContainer, zen.PrimaryContainer},
		{"Secondary container", zen.SecondaryContainer, zen.OnSecondaryContainer, zen.SecondaryContainer},
		{"Success", zen.SuccessContainer, zen.OnSuccessContainer, zen.Success},
		{"Warning", zen.WarningContainer, zen.OnWarningContainer, zen.Warning},
		{"Error", zen.ErrorContainer, zen.OnErrorContainer, zen.Error},
	}
	cards := make([]gui.View, 0, len(pairs))
	for _, pair := range pairs {
		cards = append(cards, specimen(pair.fill, zen.Paragraph(w, pair.label, zen.LabelLG, pair.ink, 0, gui.TextAlignLeft),
			galleryRow(zen.Dot(6, pair.chip), galleryMono(fmt.Sprintf("#%06X", pair.chip), pair.ink))))
	}
	return gallerySection(w, "roles", galleryHeading(w, "Brand & Semantic Roles", "Slate accents paired with calm status colors."),
		galleryColumn(zen.SpaceSM, galleryRow(cards[:2]...), galleryRow(cards[2:4]...), galleryRow(cards[4:]...)))
}

func (g *galleryPreview) controls(w *gui.Window) gui.View {
	return gallerySection(w, "controls", galleryTitle(w, "Buttons, Controls & Status Pills"),
		g.buttons(w), galleryWrap(g.switcher(), g.modelPicker(w, "effort"), zen.Pill("trunk", zen.Neutral, false)),
		galleryColumn(zen.SpaceSM, galleryMono("STATUS PILLS & CONTEXT METER", zen.OnSurfaceVariant),
			galleryWrap(append(statusPills(), zen.ContextMeter(18_400, 50_000))...)),
	)
}

func (g *galleryPreview) buttons(w *gui.Window) gui.View {
	buttonPreview := func(message string) func(gui.EventCtx) {
		return func(ctx gui.EventCtx) {
			ctx.Consume()
			g.buttonResult = message
			ctx.Window.InvalidateLayout()
		}
	}
	return galleryColumn(zen.SpaceMD, galleryWrap(
		zen.Button(zen.ButtonCfg{ID: "primary", Label: "APPROVE & RUN ↗", Kind: zen.PrimaryButton, OnClick: buttonPreview("Primary action selected.")}),
		zen.Button(zen.ButtonCfg{ID: "quiet", Label: "DECLINE", Kind: zen.QuietButton, OnClick: buttonPreview("Quiet action selected.")}),
		zen.Button(zen.ButtonCfg{ID: "secondary", Label: "SECONDARY", OnClick: buttonPreview("Secondary action selected.")}),
		zen.Button(zen.ButtonCfg{ID: "icon", Label: "Workspace settings preview", Icon: icons.Settings(), IconOnly: true, OnClick: buttonPreview("Icon button selected.")}),
	), galleryCopy(w, g.buttonResult))
}

func (g *galleryPreview) switcher() gui.View {
	return zen.Switcher(gui.SegmentedControlCfg{
		ID: "switch", Items: []string{"Hierarchy", "Inbox"}, Value: g.section,
		A11YCfg:  gui.A11YCfg{A11YLabel: "Workspace view"},
		OnSelect: func(value string, ctx gui.EventCtx) { g.section = value; ctx.Window.InvalidateLayout() },
	})
}

func statusPills() []gui.View {
	return []gui.View{zen.Pill("WORKING", zen.Positive, true), zen.Pill("APPROVAL", zen.Caution, false),
		galleryMono("BLOCKED", zen.Warning), zen.Pill("@rateLimit.ts", zen.Neutral, false)}
}

func (g *galleryPreview) modelPicker(w *gui.Window, id string) gui.View {
	model := gui.MenuSubmenu("model", "Model effort", []gui.MenuItemCfg{
		gui.MenuItemText("LOW", "Low effort"), gui.MenuItemText("MEDIUM", "Medium effort"), gui.MenuItemText("HIGH", "High effort"),
	})
	model.CustomView = zen.Pill("6.2-sol+auto · "+g.effort+"  ▾", zen.Neutral, false)
	return chrome.Menu(w, id, model, func(value string, ctx gui.EventCtx) {
		switch value {
		case "LOW", "MEDIUM", "HIGH":
			g.effort = value
			ctx.Window.InvalidateLayout()
		}
	})
}

func (g *galleryPreview) typographyAndInputs(w *gui.Window, width float32) gui.View {
	return gallerySection(w, "typography", galleryTitle(w, "Typography, Zen Motifs & Inputs"),
		typography(w, width), motifs(w, width), g.fields(width))
}

func typography(w *gui.Window, width float32) gui.View {
	fonts := []gui.View{
		galleryColumn(zen.SpaceXS, zen.Paragraph(w, "Red Hat Text", zen.HeadlineMD, zen.OnSurface, 0, gui.TextAlignLeft), zen.Paragraph(w, "Headings · 600", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft)),
		galleryColumn(zen.SpaceXS, zen.Paragraph(w, "Instrument Sans", zen.BodyMD, zen.OnSurface, 0, gui.TextAlignLeft), zen.Paragraph(w, "Body · 400 / 500", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft)),
		galleryColumn(zen.SpaceXS, galleryMono("Red Hat Mono", zen.OnSurface), zen.Paragraph(w, "Telemetry · 400 / 500", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft)),
	}
	samples := galleryColumn(zen.SpaceSM, fonts...)
	if width >= 360 {
		samples = galleryRow(fonts...)
	}
	return specimen(zen.SurfaceContainer, samples)
}

func motifs(w *gui.Window, width float32) gui.View {
	enso := specimen(zen.SurfaceContainer, galleryWrap(zen.Tile(24, zen.Enso(16, zen.OnPrimaryContainer)), galleryMono("Ensō Reticle", zen.OnSurfaceVariant)))
	motif := func(text string) gui.View {
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, MinHeight: 48, Padding: gui.PadAll(zen.SpaceMD), VAlign: gui.VAlignMiddle,
			SizeBorder: gui.NoBorder, Content: []gui.View{zen.Paragraph(w, text, zen.BodySM, zen.OnSurfaceVariant, 0, gui.TextAlignCenter)}})
	}
	brackets := zen.WithBrackets(gui.FillFit, zen.SecondaryContainer, motif("Corner Brackets"))
	contours := zen.ContourSurface(gui.FillFit, zen.SurfaceContainer, motif("Contour Waves"))
	if width >= 360 {
		return galleryRow(enso, brackets, contours)
	}
	return galleryColumn(zen.SpaceSM, enso, brackets, contours)
}

func (g *galleryPreview) fields(width float32) gui.View {
	url := zen.Field(zen.FieldCfg{ID: "url", Label: "PWK Server URL", Value: g.url, Mono: true, Keyboard: gui.KeyboardURL,
		Prefix: zen.Glyph{Text: icons.Link}.View(zen.Outline), OnChange: func(text string, _ gui.EventCtx) { g.url = text }})
	alias := zen.Field(zen.FieldCfg{ID: "alias", Label: "Alias", Value: g.alias, Prefix: zen.Glyph{Text: icons.Label}.View(zen.Outline),
		OnChange: func(text string, _ gui.EventCtx) { g.alias = text }})
	if width >= 360 {
		return galleryRow(url, alias)
	}
	return galleryColumn(zen.SpaceMD, url, alias)
}
