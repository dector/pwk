//go:build !js

package gallery

import (
	"strings"

	zen "pwk/ui/internal/graphitezen"

	"github.com/go-gui-org/go-gui/gui"
)

func galleryQueue(w *gui.Window) gui.View {
	return gallerySection(w, "queue",
		galleryRow(zen.Paragraph(w, "Huddle Queue Items", zen.TitleMD, zen.OnSurface, 0, gui.TextAlignLeft), galleryMono("[02]", zen.Warning)),
		zen.WithBrackets(gui.FillFit, zen.SecondaryContainer, gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.PadAll(zen.SpaceMD), SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceXS),
			Content: []gui.View{
				galleryRow(zen.Paragraph(w, "Redis rate limiter", zen.LabelLG, zen.OnSurface, 0, gui.TextAlignLeft), zen.Pill("APPROVAL", zen.Caution, false)),
				galleryRow(zen.Paragraph(w, "pwk-core-01", zen.MonoXS, zen.Primary, 0, gui.TextAlignLeft), galleryMono("NOW", zen.OnSurfaceVariant)),
			},
		})),
		specimen(zen.SurfaceContainer,
			galleryRow(zen.Paragraph(w, "Keyboard nav in table", zen.LabelLG, zen.OnSurface, 0, gui.TextAlignLeft), zen.Pill("RUN", zen.Positive, true)),
			galleryRow(zen.Paragraph(w, "web-console · 3/8", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft), galleryMono("2M", zen.OnSurfaceVariant))),
	)
}

func (g *galleryPreview) execution(w *gui.Window, columns bool) gui.View {
	toolCall := galleryToolCall(w)
	approval := g.approvalCard(w)
	cards := galleryColumn(zen.SpaceMD, toolCall, approval)
	if columns {
		cards = galleryRow(toolCall, approval)
	}
	return gallerySection(w, "execution", galleryHeading(w, "Execution, Approval & Composer", "Sample data and local interactions only."), cards, g.composer(w))
}

func galleryToolCall(w *gui.Window) gui.View {
	return specimen(zen.SurfaceLowest,
		galleryWrap(galleryMono("02  run_tests", zen.OnSurface), galleryMono("EXIT 0 · 1.28S", zen.Success)),
		zen.Paragraph(w, "$ vitest run rateLimit.test.ts\n✓ 8 tests passed", zen.MonoXS, zen.OnSurfaceVariant, 0, gui.TextAlignLeft),
	)
}

func (g *galleryPreview) approvalCard(w *gui.Window) gui.View {
	result := func(text string) func(gui.EventCtx) {
		return func(ctx gui.EventCtx) {
			ctx.Consume()
			g.approval = text
			ctx.Window.InvalidateLayout()
		}
	}
	footer := []gui.View{galleryWrap(
		zen.Button(zen.ButtonCfg{ID: "approve", Label: "APPROVE & RUN ↗", Kind: zen.PrimaryButton, OnClick: result("Approved in preview. Nothing was run.")}),
		zen.Button(zen.ButtonCfg{ID: "decline", Label: "DECLINE", Kind: zen.QuietButton, OnClick: result("Declined in preview.")}),
	)}
	if g.approval != "" {
		footer = append(footer, galleryCopy(w, g.approval))
	}
	return zen.WithBrackets(gui.FillFit, zen.SurfaceHigh, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PadAll(zen.SpaceLG), SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceMD),
		Content: append([]gui.View{
			galleryWrap(zen.Dot(8, zen.Warning), galleryMono("APPROVAL REQUIRED", zen.OnSurface), zen.Pill("SHELL", zen.Caution, false)),
			specimen(zen.SurfaceLowest, zen.Paragraph(w, "kubectl apply -f k8s/redis-rate-limit.yaml", zen.MonoXS, zen.OnSurface, 0, gui.TextAlignLeft)),
		}, footer...),
	}))
}

func (g *galleryPreview) composer(w *gui.Window) gui.View {
	attachment := []gui.View{zen.Button(zen.ButtonCfg{
		ID: "attachment", Label: "Toggle sample attachment", Icon: zen.Glyph{Text: "+", Family: zen.BodyFont}, IconOnly: true,
		OnClick: func(ctx gui.EventCtx) { ctx.Consume(); g.attached = !g.attached; ctx.Window.InvalidateLayout() },
	})}
	if g.attached {
		attachment = append(attachment, zen.Pill("@rateLimit.ts", zen.Neutral, false))
	}
	var send func(gui.EventCtx)
	if strings.TrimSpace(g.message) != "" {
		send = func(ctx gui.EventCtx) {
			ctx.Consume()
			g.message, g.sendFeedback = "", "Message previewed. Nothing was sent."
			ctx.Window.InvalidateLayout()
		}
	}
	fill := zen.SurfaceHigh.Color()
	content := []gui.View{
		gui.Input(gui.InputCfg{
			ID: "message", A11YCfg: gui.A11YCfg{A11YLabel: "Sample composer"}, Text: g.message,
			Placeholder: "Steer agent, @mention files, or queue the next task…", Mode: gui.InputMultiline,
			Sizing: gui.FillFixed, Height: 54, TextStyle: zen.BodySM.Style(zen.OnSurface), PlaceholderStyle: zen.BodySM.Style(zen.OnSurfaceVariant),
			Padding: gui.PadAll(zen.SpaceSM), Radius: gui.RadiusPx(zen.Radius), SizeBorder: gui.BorderPx(2),
			Colors: gui.ColorSet{Base: fill, Hover: fill, Click: fill, Focus: fill, Border: gui.ColorTransparent, BorderFocus: zen.Primary.Color()},
			OnTextChanged: func(text string, ctx gui.EventCtx) {
				g.message = text
				g.sendFeedback = ""
				ctx.Window.InvalidateLayout()
			},
		}),
		galleryWrap(attachment...),
		galleryWrap(g.modelPicker(w, "composer-effort"), zen.ContextMeter(18_400, 50_000),
			zen.Button(zen.ButtonCfg{ID: "send", Label: "SEND ↗", Kind: zen.PrimaryButton, OnClick: send})),
	}
	if g.sendFeedback != "" {
		content = append(content, galleryCopy(w, g.sendFeedback))
	}
	return zen.Panel(zen.SurfaceHigh, gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PadAll(zen.SpaceLG), Spacing: gui.SpacingPx(zen.SpaceSM), Content: content})
}
