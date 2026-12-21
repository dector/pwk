//go:build !js

package gallery

import (
	zen "pwk/ui/internal/graphitezen"
	"pwk/ui/internal/icons"

	"github.com/go-gui-org/go-gui/gui"
)

func componentGoldenGroups() []galleryGoldenGroup {
	button := galleryGoldenFamily{Label: "Button"}
	input := galleryGoldenFamily{Label: "Input"}
	switcher := galleryGoldenFamily{Label: "Segmented Control"}
	pill := galleryGoldenFamily{Label: "Status Pill"}
	dot := galleryGoldenFamily{Label: "Status Dot"}
	meter := galleryGoldenFamily{Label: "Context Meter"}
	panel := galleryGoldenFamily{Label: "Panel"}
	text := galleryGoldenFamily{Label: "Text"}
	paragraph := galleryGoldenFamily{Label: "Paragraph"}
	glyph := galleryGoldenFamily{Label: "Glyph"}
	tile := galleryGoldenFamily{Label: "Icon Tile"}
	enso := galleryGoldenFamily{Label: "Ensō Reticle"}
	contours := galleryGoldenFamily{Label: "Contours"}
	brackets := galleryGoldenFamily{Label: "Brackets"}
	add := func(family *galleryGoldenFamily, id, label string, view func(*gui.Window) gui.View) {
		family.Cases = append(family.Cases, galleryGoldenCase{
			ID: id, Label: label, PNG: "golden/components/" + id + ".png",
			Width: 360, Height: 140, background: gui.Hex(0x151619), view: view,
		})
	}
	addView := func(family *galleryGoldenFamily, id, label string, view func() gui.View) {
		add(family, id, label, func(*gui.Window) gui.View { return view() })
	}
	noop := func(gui.EventCtx) {}
	settingsGlyph := icons.Settings()

	for _, variant := range []struct {
		id, label string
		kind      zen.ButtonKind
	}{
		{"primary", "Primary", zen.PrimaryButton},
		{"secondary", "Secondary", zen.SecondaryButton},
		{"quiet", "Quiet", zen.QuietButton},
	} {
		addView(&button, "button-"+variant.id, "Button · "+variant.label, func() gui.View {
			return zen.Button(zen.ButtonCfg{ID: "button", Label: "CONTINUE", Kind: variant.kind, OnClick: noop})
		})
	}
	addView(&button, "button-icon-only", "Button · Icon only", func() gui.View {
		return zen.Button(zen.ButtonCfg{ID: "button", Label: "Settings", IconOnly: true, Icon: settingsGlyph, OnClick: noop})
	})
	addView(&button, "button-disabled", "Button · Disabled", func() gui.View {
		return zen.Button(zen.ButtonCfg{ID: "button", Label: "CONTINUE", Kind: zen.PrimaryButton})
	})

	for _, variant := range []struct {
		id, label, text string
		tone            zen.Tone
	}{
		{"neutral", "Neutral", "QUEUED", zen.Neutral},
		{"positive", "Positive", "WORKING", zen.Positive},
		{"caution", "Caution", "APPROVAL", zen.Caution},
		{"negative", "Negative", "FAILED", zen.Negative},
	} {
		addView(&pill, "pill-"+variant.id, "Pill · "+variant.label, func() gui.View {
			return zen.Pill(variant.text, variant.tone, false)
		})
	}
	addView(&pill, "pill-with-dot", "Pill · With dot", func() gui.View { return zen.Pill("WORKING", zen.Positive, true) })
	addView(&dot, "dot", "Status Dot", func() gui.View { return zen.Dot(8, zen.Success) })

	for _, variant := range []struct {
		id, label      string
		used, capacity int
	}{
		{"empty", "Empty", 0, 50_000},
		{"partial", "Partial", 18_400, 50_000},
		{"full", "Full", 50_000, 50_000},
		{"unavailable", "Unavailable", 0, 0},
	} {
		addView(&meter, "meter-"+variant.id, "Context Meter · "+variant.label, func() gui.View {
			return zen.ContextMeter(variant.used, variant.capacity)
		})
	}
	addView(&switcher, "switcher", "Segmented Control", func() gui.View {
		return zen.Switcher(gui.SegmentedControlCfg{ID: "switcher", Items: []string{"Hierarchy", "Inbox"}, Value: "Inbox"})
	})

	addView(&input, "field-text", "Input · Text", func() gui.View {
		return zen.Field(zen.FieldCfg{ID: "field", Label: "Alias", Value: "core-01"})
	})
	addView(&input, "field-monospace", "Input · Monospace", func() gui.View {
		return zen.Field(zen.FieldCfg{ID: "field", Label: "PWK Server URL", Value: "https://core-01.example", Mono: true})
	})
	addView(&input, "field-leading-icon", "Input · Leading icon", func() gui.View {
		icon := zen.Glyph{Text: icons.Label}
		return zen.Field(zen.FieldCfg{ID: "field", Label: "Alias", Value: "core-01", Prefix: icon.View(zen.Outline)})
	})
	addView(&input, "field-placeholder", "Input · Placeholder", func() gui.View {
		return zen.Field(zen.FieldCfg{ID: "field", Label: "Alias", Placeholder: "e.g. core-01"})
	})

	for _, variant := range []struct {
		id, label string
		fill      zen.RGB
	}{
		{"lowest", "Lowest", zen.SurfaceLowest},
		{"base", "Base", zen.Surface},
		{"low", "Low", zen.SurfaceLow},
		{"container", "Container", zen.SurfaceContainer},
		{"high", "High", zen.SurfaceHigh},
		{"highest", "Highest", zen.SurfaceHighest},
	} {
		addView(&panel, "panel-"+variant.id, "Panel · "+variant.label, func() gui.View {
			return zen.Panel(variant.fill, gui.ContainerCfg{
				Sizing: gui.FillFit, HAlign: gui.HAlignCenter,
				Content: []gui.View{zen.Text(variant.label+" surface", zen.LabelLG, zen.OnSurface)},
			})
		})
	}

	for _, variant := range []struct {
		id, label string
		role      zen.Type
	}{
		{"headline-lg", "Headline LG", zen.HeadlineLG},
		{"headline-md", "Headline MD", zen.HeadlineMD},
		{"title-md", "Title MD", zen.TitleMD},
		{"body-md", "Body MD", zen.BodyMD},
		{"body-sm", "Body SM", zen.BodySM},
		{"label-lg", "Label LG", zen.LabelLG},
		{"label-sm", "Label SM", zen.LabelSM},
		{"mono-xs", "Mono XS", zen.MonoXS},
	} {
		addView(&text, "text-"+variant.id, "Text · "+variant.label, func() gui.View {
			return zen.Text("The quick brown fox", variant.role, zen.OnSurface)
		})
		add(&paragraph, "paragraph-"+variant.id, "Paragraph · "+variant.label, func(w *gui.Window) gui.View {
			return zen.Paragraph(w, "The quick brown fox jumps over the lazy dog.", variant.role, zen.OnSurface, 230, gui.TextAlignLeft)
		})
	}

	addView(&glyph, "glyph-material", "Glyph · Material Symbols", func() gui.View { return (zen.Glyph{Text: icons.Label}).View(zen.OnSurface) })
	addView(&glyph, "glyph-feather", "Glyph · Feather", func() gui.View {
		return zen.Glyph{Text: gui.IconArrowLeft, Family: gui.IconFontName}.View(zen.OnSurface)
	})
	addView(&tile, "tile", "Icon Tile", func() gui.View { return zen.Tile(36, settingsGlyph.View(zen.OnPrimaryContainer)) })
	addView(&enso, "enso", "Ensō Reticle", func() gui.View { return zen.Enso(32, zen.OnSurface) })
	addView(&contours, "with-contours", "WithContours · Background", func() gui.View {
		return zen.WithContours(goldenMotifContent("Contour background"))
	})
	addView(&contours, "contour-surface", "ContourSurface · Tonal panel", func() gui.View {
		return zen.ContourSurface(gui.FillFit, zen.SurfaceContainer, goldenMotifContent("Contour waves"))
	})
	addView(&brackets, "with-brackets", "WithBrackets · Corners", func() gui.View {
		return zen.WithBrackets(gui.FillFit, zen.SecondaryContainer, goldenMotifContent("Corner brackets"))
	})
	return []galleryGoldenGroup{
		{ID: "controls", Label: "Controls", Families: []galleryGoldenFamily{button, input, switcher}},
		{ID: "status", Label: "Status", Families: []galleryGoldenFamily{pill, dot, meter}},
		{ID: "surfaces", Label: "Surfaces", Families: []galleryGoldenFamily{panel}},
		{ID: "typography", Label: "Typography", Families: []galleryGoldenFamily{text, paragraph}},
		{ID: "icons-motifs", Label: "Icons & Motifs", Families: []galleryGoldenFamily{glyph, tile, enso, contours, brackets}},
	}
}

func goldenMotifContent(label string) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: 80, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{zen.Text(label, zen.BodySM, zen.OnSurface)},
	})
}
