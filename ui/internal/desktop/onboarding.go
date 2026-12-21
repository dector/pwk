//go:build !js

package desktop

import (
	"context"
	"errors"
	"log"
	"strings"

	zen "pwk/ui/internal/graphitezen"
	"pwk/ui/internal/icons"

	"github.com/go-gui-org/go-gui/gui"
)

type desktopApp struct {
	store              *linkedServerStore
	servers            []linkedServer
	serverStatuses     map[string]serverReachability
	cancelServerChecks context.CancelFunc
}

func (app *desktopApp) startupView(w *gui.Window) gui.View {
	heading, message := "Welcome to pwk", "You don't have any linked servers yet"
	linkLabel := "Link Server"
	link := app.openLinkServer
	if app.store == nil {
		message = "Couldn't open the desktop database. Check the application log and restart PWK."
		link = nil
	} else if len(app.servers) > 0 {
		heading, message, linkLabel = "Linked servers", "", "Link more"
	}
	var details []gui.View
	if message != "" {
		details = append(details, zen.Paragraph(w, message, zen.BodyMD, zen.OnSurfaceVariant, 448, gui.TextAlignCenter))
	}
	if len(app.servers) > 0 {
		rows := make([]gui.View, 0, len(app.servers))
		for _, server := range app.servers {
			rows = append(rows, linkedServerRow(w, server, app.serverStatuses[server.uid]))
		}
		details = append(details, gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, MaxWidth: 448,
			Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM),
			Content: rows,
		}))
	}
	return onboardingPage(w, "welcome", false, app.startupView, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 768, HAlign: gui.HAlignCenter,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceLG),
		Content: []gui.View{
			zen.Tile(64, zen.Enso(36, zen.OnPrimaryContainer)),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, HAlign: gui.HAlignCenter,
				Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM),
				Content: append([]gui.View{onboardingHeading(w, heading, gui.TextAlignCenter)}, details...),
			}),
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FitFit, Padding: gui.NewPadding(zen.SpaceXS, 0, 0, 0), SizeBorder: gui.NoBorder,
				Content: []gui.View{linkButton("open-link-server", linkLabel, 42, link)},
			}),
		},
	}))
}

func linkedServerRow(w *gui.Window, server linkedServer, status serverReachability) gui.View {
	label := server.alias
	if label == "" {
		label = server.baseURL
	}
	text, tone := "Checking…", zen.Neutral
	switch status {
	case serverReachable:
		text, tone = "Reachable", zen.Positive
	case serverUnreachable:
		text, tone = "Unreachable", zen.Negative
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM),
		Content: []gui.View{
			zen.Paragraph(w, label, zen.BodyMD, zen.OnSurface, 0, gui.TextAlignLeft),
			zen.Pill(text, tone, true),
		},
	})
}

func (app *desktopApp) openLinkServer(ctx gui.EventCtx) {
	ctx.Consume()
	if app.cancelServerChecks != nil {
		app.cancelServerChecks()
		app.cancelServerChecks = nil
	}
	draft := linkServerDraft{app: app}
	ctx.Window.SetView(draft.view)
}

type linkServerDraft struct {
	app         *desktopApp
	url, alias  string
	verifiedURL string
	cancelPing  context.CancelFunc
	saveError   string
}

func (draft *linkServerDraft) save(ctx gui.EventCtx) {
	ctx.Consume()
	if draft.verifiedURL == "" {
		return
	}
	server, err := draft.app.store.add(draft.verifiedURL, strings.TrimSpace(draft.alias))
	if err != nil {
		if errors.Is(err, errServerAlreadyLinked) {
			draft.saveError = "This server is already linked."
		} else {
			log.Printf("save linked server: %v", err)
			draft.saveError = "Couldn't save this server to the desktop database."
		}
		ctx.Window.InvalidateLayout()
		return
	}
	draft.app.servers = append(draft.app.servers, server)
	draft.app.showStartup(ctx.Window)
}

func (draft *linkServerDraft) view(w *gui.Window) gui.View {
	copyWidth := 65 * w.TextWidth("0", zen.BodyMD.Style(zen.OnSurfaceVariant))
	return onboardingPage(w, "link-server", len(draft.app.servers) == 0, draft.view, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 672,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceXL),
		Content: []gui.View{
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM),
				Content: []gui.View{
					onboardingHeading(w, "Link your PWK servers", gui.TextAlignLeft),
					zen.Paragraph(w, "pwk connects exclusively to PWK servers to run Huddles, stream tool calls, and sync workspace state. Link one or more PWK servers to begin.", zen.BodyMD, zen.OnSurfaceVariant, copyWidth, gui.TextAlignLeft),
				},
			}),
			draft.card(w),
		},
	}))
}

func (draft *linkServerDraft) card(w *gui.Window) gui.View {
	width, _ := w.WindowSize()
	icon := zen.Glyph{Text: icons.Link}.View(zen.Outline)
	description := ""
	if draft.verifiedURL != "" {
		description = "Server responded to the ping"
		icon = gui.Row(gui.ContainerCfg{
			Sizing: gui.FixedFixed, Width: 18, Height: 18, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
			Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
			Content: []gui.View{zen.Dot(8, zen.Success)},
		})
	}
	url := zen.Field(zen.FieldCfg{
		ID: "server-url", Label: "PWK Server URL", Description: description, Prefix: icon,
		Mono: true, Value: draft.url, Placeholder: "https://pwk.your-domain.dev:8443",
		Keyboard: gui.KeyboardURL, OnChange: draft.editURL,
	})
	var aliasWidth float32
	if width >= 768 {
		// The reference uses three equal columns and two gaps; the URL spans two.
		aliasWidth = (min(float32(width)-2*zen.SpaceXL, 672) - 2*zen.SpaceXL - 2*zen.SpaceMD) / 3
	}
	alias := zen.Field(zen.FieldCfg{
		ID: "server-alias", Label: "Server Alias (optional)", Prefix: zen.Glyph{Text: icons.Label}.View(zen.Outline),
		Value: draft.alias, Placeholder: "e.g. prod-west", Keyboard: gui.KeyboardText, Width: aliasWidth,
		OnChange: func(text string, _ gui.EventCtx) { draft.alias = text },
	})
	fieldLayout := gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceMD),
		Content: []gui.View{url, alias},
	}
	fields := gui.Column(fieldLayout)
	if aliasWidth != 0 {
		fields = gui.Row(fieldLayout)
	}
	var submit func(gui.EventCtx)
	if draft.verifiedURL != "" {
		submit = draft.save
	}
	form := []gui.View{fields, linkServerCardActions(submit)}
	if draft.saveError != "" {
		form = append(form, zen.Paragraph(w, draft.saveError, zen.BodySM, zen.Error, 0, gui.TextAlignLeft))
	}
	return zen.Panel(zen.SurfaceLow, gui.ContainerCfg{
		Sizing: gui.FillFit, Spacing: gui.SpacingPx(zen.SpaceXL),
		Content: []gui.View{
			linkServerCardHeader(w),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceLG),
				Content: form,
			}),
		},
	})
}

func linkServerCardHeader(w *gui.Window) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceMD),
		Content: []gui.View{
			zen.Tile(40, zen.Glyph{Text: icons.DNS}.View(zen.OnPrimaryContainer)),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing,
				Content: []gui.View{
					zen.Paragraph(w, "Connect a PWK server", zen.TitleMD, zen.OnSurface, 0, gui.TextAlignLeft),
					zen.Paragraph(w, "Enter your PWK server URL and an optional alias.", zen.BodySM, zen.OnSurfaceVariant, 0, gui.TextAlignLeft),
				},
			}),
			zen.Pill("PWK v2+", zen.Neutral, false),
		},
	})
}

func linkServerCardActions(submit func(gui.EventCtx)) gui.View {
	return gui.Wrap(gui.ContainerCfg{
		Sizing: gui.FillFit, HAlign: gui.HAlignEnd, VAlign: gui.VAlignMiddle,
		Padding: gui.NewPadding(zen.SpaceXS, 0, 0, 0), SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(zen.SpaceSM),
		Content: []gui.View{
			zen.Button(zen.ButtonCfg{ID: "verify-server", Label: "Verify", Height: 36}),
			linkButton("submit-link-server", "Link PWK server", 36, submit),
		},
	})
}

func onboardingPage(w *gui.Window, id string, showStatus bool, returnView func(*gui.Window) gui.View, content gui.View) gui.View {
	var badges []gui.View
	if showStatus {
		badges = append(badges, zen.Pill("No servers linked", zen.Caution, true))
	}
	return desktopPage(desktopPageCfg{
		id: id, badges: badges, verticalAlign: gui.VAlignMiddle,
		actions: []gui.View{settingsMenu(w, returnView)},
	}, content)
}

func onboardingHeading(w *gui.Window, text string, align gui.TextAlignment) gui.View {
	return zen.Paragraph(w, text, zen.HeadlineLG, zen.OnSurface, 0, align)
}

func linkButton(id, label string, height float32, onClick func(gui.EventCtx)) gui.View {
	return zen.Button(zen.ButtonCfg{
		ID: id, Label: label, Height: height, Kind: zen.PrimaryButton,
		Icon: zen.Glyph{Text: icons.AddLink, Size: 15}, OnClick: onClick,
	})
}
