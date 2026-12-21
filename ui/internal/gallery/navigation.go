//go:build !js

package gallery

import (
	"pwk/ui/internal/chrome"
	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
)

var galleryPages = []struct {
	id, label string
	preview   func(*galleryPreview, *gui.Window, float32) gui.View
}{
	{"all", "All Components", (*galleryPreview).overview},
	{"surfaces", "Surface Elevation", func(_ *galleryPreview, w *gui.Window, width float32) gui.View {
		return surfaceLadder(w, width)
	}},
	{"colors", "Color Roles", func(_ *galleryPreview, w *gui.Window, _ float32) gui.View {
		return colorRoles(w)
	}},
	{"buttons", "Buttons", func(g *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "buttons", g.buttons(w))
	}},
	{"switcher", "Segmented Control", func(g *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "switcher", g.switcher())
	}},
	{"menus", "Menus", func(g *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "menus", g.modelPicker(w, "effort"))
	}},
	{"pills", "Status Pills", func(_ *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "pills", galleryWrap(append(statusPills(), zen.Pill("trunk", zen.Neutral, false))...))
	}},
	{"meter", "Context Meter", func(_ *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "meter", zen.ContextMeter(18_400, 50_000))
	}},
	{"typography", "Typography", func(_ *galleryPreview, w *gui.Window, width float32) gui.View {
		return gallerySection(w, "typography", typography(w, width))
	}},
	{"motifs", "Zen Motifs", func(_ *galleryPreview, w *gui.Window, width float32) gui.View {
		return gallerySection(w, "motifs", motifs(w, width))
	}},
	{"inputs", "Inputs", func(g *galleryPreview, w *gui.Window, width float32) gui.View {
		return gallerySection(w, "inputs", g.fields(width))
	}},
	{"queue", "Huddle Queue", func(_ *galleryPreview, w *gui.Window, _ float32) gui.View {
		return galleryQueue(w)
	}},
	{"tool-call", "Tool Call", func(_ *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "tool-call", galleryToolCall(w))
	}},
	{"approval", "Approval Card", func(g *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "approval", g.approvalCard(w))
	}},
	{"composer", "Composer", func(g *galleryPreview, w *gui.Window, _ float32) gui.View {
		return gallerySection(w, "composer", g.composer(w))
	}},
}

const gallerySidebarWidth = 176

func (g *galleryPreview) view(w *gui.Window) gui.View {
	width, _ := w.WindowSize()
	withSidebar := width >= 740
	inner := float32(width) - 2*zen.SpaceXL
	if withSidebar {
		inner -= gallerySidebarWidth
	}
	inner = min(inner, 1280)

	page := galleryPages[0]
	for _, candidate := range galleryPages {
		if candidate.id == g.page {
			page = candidate
			break
		}
	}
	if page.id != "all" {
		inner = min(inner, 760)
	}
	preview := page.preview(g, w, inner)
	if page.id != "all" {
		preview = galleryColumn(zen.SpaceLG, zen.Text(page.label, zen.HeadlineLG, zen.OnSurface), preview)
	}
	pane := gui.Column(gui.ContainerCfg{
		ID: "gallery", Sizing: gui.FillFill, HAlign: gui.HAlignCenter, VAlign: gui.VAlignTop,
		Padding: gui.NewPadding(zen.SpaceXL, zen.SpaceXL, zen.Section, zen.SpaceXL), SizeBorder: gui.NoBorder,
		Scrollable: true, ScrollMode: gui.ScrollVerticalOnly,
		Content: []gui.View{gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, MaxWidth: inner, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{preview},
		})},
	})

	navigation := g.navigation(withSidebar)
	layout := gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing,
		Content: []gui.View{navigation, pane},
	}
	var body gui.View
	if withSidebar {
		body = gui.Row(layout)
	} else {
		body = gui.Column(layout)
	}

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
	return chrome.Frame([]gui.View{zen.Pill(brand, zen.Neutral, false)}, []gui.View{back}, body)
}

func (g *galleryPreview) navigation(withSidebar bool) gui.View {
	const label = "Preview component"
	onSelect := func(ids []string, ctx gui.EventCtx) {
		if len(ids) == 0 || ids[0] == g.page {
			return
		}
		g.page = ids[0]
		ctx.Window.ScrollVerticalToPct("gallery", 0)
		ctx.Window.InvalidateLayout()
	}
	if !withSidebar {
		options := make([]gui.SelectOption, 0, len(galleryPages))
		for _, page := range galleryPages {
			options = append(options, gui.NewSelectOption(page.label, page.id))
		}
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.NewPadding(zen.SpaceMD, zen.SpaceXL, 0, zen.SpaceXL), SizeBorder: gui.NoBorder,
			Content: []gui.View{gui.Select(gui.SelectCfg{
				ID: "gallery-picker", Label: label, Sizing: gui.FillFit, Options: options,
				Selected: []string{g.page}, OnSelect: onSelect, TextStyle: zen.LabelLG.Style(zen.OnSurface),
			})},
		})
	}

	options := make([]gui.ListBoxOption, 0, len(galleryPages))
	for _, page := range galleryPages {
		options = append(options, gui.NewListBoxOption(page.id, page.label, page.id))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FixedFill, Width: gallerySidebarWidth, Color: zen.SurfaceLow.Color(),
		Padding: gui.NewPadding(zen.SpaceXL, zen.SpaceMD, zen.SpaceMD, zen.SpaceMD), SizeBorder: gui.NoBorder,
		Spacing: gui.SpacingPx(zen.SpaceSM),
		Content: []gui.View{
			zen.Text("COMPONENTS", zen.MonoXS, zen.OnSurfaceVariant),
			gui.ListBox(gui.ListBoxCfg{
				ID: "gallery-tabs", A11YCfg: gui.A11YCfg{A11YLabel: label}, Sizing: gui.FillFill,
				Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(zen.RadiusMD),
				Data: options, SelectedIDs: []string{g.page}, OnSelect: onSelect, TextStyle: zen.LabelLG.Style(zen.OnSurface),
				Colors: gui.ColorSet{
					Base: zen.SurfaceLow.Color(), Hover: zen.SurfaceHigh.Color(), Selected: zen.SecondaryContainer.Color(),
					BorderFocus: zen.Primary.Color(),
				},
			}),
		},
	})
}
