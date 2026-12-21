//go:build !js

package main

import (
	"fmt"

	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
)

// galleryPreview holds disposable specimen state. None of its actions reach
// the server store, open files, send messages, or execute the sample commands.
type galleryPreview struct {
	returnView             func(*gui.Window) gui.View
	url, alias, message    string
	section, effort        string
	buttonResult           string
	approval, sendFeedback string
	attached               bool
}

func newGallery(returnView func(*gui.Window) gui.View) *galleryPreview {
	return &galleryPreview{
		returnView: returnView, url: "https://pwk-core-01.example:8443", alias: "core-01",
		section: "Inbox", effort: "HIGH", buttonResult: "Try a button to preview its state.",
		attached: true,
	}
}

func (g *galleryPreview) view(w *gui.Window) gui.View {
	width, _ := w.WindowSize()
	const maxWidth = 1280
	// The vertical scrollbar uses the page gutter.
	inner := min(float32(width)-2*zen.SpaceXL, maxWidth)
	wide := inner >= 710
	intro := galleryColumn(zen.SpaceXS,
		zen.Text(zen.Name, zen.HeadlineLG, zen.OnSurface),
		zen.Paragraph(w, "Design system and components. Try the controls without changing your workspace.", zen.BodyMD, zen.OnSurfaceVariant, 0, gui.TextAlignLeft),
	)
	if inner >= 960 {
		intro = galleryRow(intro, zen.Pill("Graphite Neutral · Zen Nature", zen.Neutral, false), zen.Pill("Borderless · M3 Tonal", zen.Neutral, false))
	}
	colors := galleryPair(wide, (inner-zen.SpaceLG)*0.58, surfaceLadder(w, inner), colorRoles(w))
	controlWidth := inner
	if wide {
		controlWidth = (inner - zen.SpaceLG) / 2
	}
	controls := galleryPair(wide, controlWidth, g.controls(w), g.typographyAndInputs(w, controlWidth))
	workspace := galleryPair(inner >= 1060, (inner-zen.SpaceLG)/3, galleryQueue(w), g.execution(w, inner >= 650))
	brand := "Gallery"
	if width >= 480 {
		brand = "Design System & Components"
	}
	back := zen.Button(zen.ButtonCfg{
		ID: "gallery-back", Label: "Back", Height: 36,
		Icon: zen.Glyph{Text: gui.IconArrowLeft, Family: gui.IconFontName, Size: 14},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			ctx.Window.ClearFocus()
			ctx.Window.SetView(g.returnView)
		},
	})
	return desktopPage(desktopPageCfg{
		id: "gallery", badges: []gui.View{zen.Pill(brand, zen.Neutral, false)}, actions: []gui.View{back},
		verticalAlign: gui.VAlignTop,
	}, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: inner, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Spacing: gui.SpacingPx(zen.SpaceLG), Content: []gui.View{intro, colors, controls, workspace},
	}))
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
	buttonPreview := func(message string) func(gui.EventCtx) {
		return func(ctx gui.EventCtx) {
			ctx.Consume()
			g.buttonResult = message
			ctx.Window.InvalidateLayout()
		}
	}
	return gallerySection(w, "controls", galleryTitle(w, "Buttons, Controls & Status Pills"),
		galleryWrap(
			zen.Button(zen.ButtonCfg{ID: "primary", Label: "APPROVE & RUN ↗", Kind: zen.PrimaryButton, OnClick: buttonPreview("Primary action selected.")}),
			zen.Button(zen.ButtonCfg{ID: "quiet", Label: "DECLINE", Kind: zen.QuietButton, OnClick: buttonPreview("Quiet action selected.")}),
			zen.Button(zen.ButtonCfg{ID: "secondary", Label: "SECONDARY", OnClick: buttonPreview("Secondary action selected.")}),
			zen.Button(zen.ButtonCfg{ID: "icon", Label: "Workspace settings preview", Icon: zen.Glyph{Text: iconSettings}, IconOnly: true, OnClick: buttonPreview("Icon button selected.")}),
		),
		galleryCopy(w, g.buttonResult),
		galleryWrap(zen.Switcher(gui.SegmentedControlCfg{
			ID: "switch", Items: []string{"Hierarchy", "Inbox"}, Value: g.section,
			A11YCfg:  gui.A11YCfg{A11YLabel: "Workspace view"},
			OnSelect: func(value string, ctx gui.EventCtx) { g.section = value; ctx.Window.InvalidateLayout() },
		}), g.modelPicker(w, "effort"), zen.Pill("trunk", zen.Neutral, false)),
		galleryColumn(zen.SpaceSM, galleryMono("STATUS PILLS & CONTEXT METER", zen.OnSurfaceVariant),
			galleryWrap(zen.Pill("WORKING", zen.Positive, true), zen.Pill("APPROVAL", zen.Caution, false),
				galleryMono("BLOCKED", zen.Warning), zen.Pill("@rateLimit.ts", zen.Neutral, false), zen.ContextMeter(18_400, 50_000))),
	)
}

func (g *galleryPreview) modelPicker(w *gui.Window, id string) gui.View {
	model := gui.MenuSubmenu("model", "Model effort", []gui.MenuItemCfg{
		gui.MenuItemText("LOW", "Low effort"), gui.MenuItemText("MEDIUM", "Medium effort"), gui.MenuItemText("HIGH", "High effort"),
	})
	model.CustomView = zen.Pill("6.2-sol+auto · "+g.effort+"  ▾", zen.Neutral, false)
	return galleryMenu(w, id, model, func(value string, ctx gui.EventCtx) {
		switch value {
		case "LOW", "MEDIUM", "HIGH":
			g.effort = value
			ctx.Window.InvalidateLayout()
		}
	})
}

func (g *galleryPreview) typographyAndInputs(w *gui.Window, width float32) gui.View {
	fonts := []gui.View{
		galleryColumn(zen.SpaceXS, zen.Paragraph(w, "Red Hat Text", zen.HeadlineMD, zen.OnSurface, 0, gui.TextAlignLeft), zen.Paragraph(w, "Headings · 600", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft)),
		galleryColumn(zen.SpaceXS, zen.Paragraph(w, "Instrument Sans", zen.BodyMD, zen.OnSurface, 0, gui.TextAlignLeft), zen.Paragraph(w, "Body · 400 / 500", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft)),
		galleryColumn(zen.SpaceXS, galleryMono("Red Hat Mono", zen.OnSurface), zen.Paragraph(w, "Telemetry · 400 / 500", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft)),
	}
	var typeSamples, motifs gui.View
	enso := specimen(zen.SurfaceContainer, galleryWrap(zen.Tile(24, zen.Enso(16, zen.OnPrimaryContainer)), galleryMono("Ensō Reticle", zen.OnSurfaceVariant)))
	motif := func(text string) gui.View {
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, MinHeight: 48, Padding: gui.PadAll(zen.SpaceMD), VAlign: gui.VAlignMiddle,
			SizeBorder: gui.NoBorder, Content: []gui.View{zen.Paragraph(w, text, zen.BodySM, zen.OnSurfaceVariant, 0, gui.TextAlignCenter)}})
	}
	brackets := zen.WithBrackets(gui.FillFit, zen.SecondaryContainer, motif("Corner Brackets"))
	contours := zen.ContourSurface(gui.FillFit, zen.SurfaceContainer, motif("Contour Waves"))
	if width >= 360 {
		typeSamples, motifs = galleryRow(fonts...), galleryRow(enso, brackets, contours)
	} else {
		typeSamples, motifs = galleryColumn(zen.SpaceSM, fonts...), galleryColumn(zen.SpaceSM, enso, brackets, contours)
	}
	url := zen.Field(zen.FieldCfg{ID: "url", Label: "PWK Server URL", Value: g.url, Mono: true, Keyboard: gui.KeyboardURL,
		Prefix: zen.Glyph{Text: iconLink}.View(zen.Outline), OnChange: func(text string, _ gui.EventCtx) { g.url = text }})
	alias := zen.Field(zen.FieldCfg{ID: "alias", Label: "Alias", Value: g.alias, Prefix: zen.Glyph{Text: iconLabel}.View(zen.Outline),
		OnChange: func(text string, _ gui.EventCtx) { g.alias = text }})
	fields := galleryColumn(zen.SpaceMD, url, alias)
	if width >= 360 {
		fields = galleryRow(url, alias)
	}
	return gallerySection(w, "typography", galleryTitle(w, "Typography, Zen Motifs & Inputs"), specimen(zen.SurfaceContainer, typeSamples), motifs, fields)
}
