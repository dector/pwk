//go:build !js

package main

import (
	"context"

	"github.com/go-gui-org/go-gui/gui"
)

func startupView(w *gui.Window) gui.View {
	t := w.Theme()
	return onboardingPage(t, "welcome", false, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 768, HAlign: gui.HAlignCenter,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(16),
		Content: []gui.View{
			onboardingTile(t, iconHub, 64, 36, 20),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, HAlign: gui.HAlignCenter,
				Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(8),
				Content: []gui.View{
					onboardingHeading(w, "Welcome to pwk", gui.TextAlignCenter),
					onboardingCopy(w, "You don't have any linked servers yet", 14, 21, 448, gui.TextAlignCenter),
				},
			}),
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FitFit, Padding: gui.NewPadding(4, 0, 0, 0), SizeBorder: gui.NoBorder,
				Content: []gui.View{onboardingLinkButton(t, "open-link-server", "Link Server", 42, openLinkServer)},
			}),
		},
	}))
}

func openLinkServer(ctx gui.EventCtx) {
	ctx.Consume()
	draft := linkServerDraft{}
	ctx.Window.SetView(draft.view)
}

type linkServerDraft struct {
	url, alias string
	verified   bool
	cancelPing context.CancelFunc
}

func (draft *linkServerDraft) view(w *gui.Window) gui.View {
	t := w.Theme()
	copyWidth := 65 * w.TextWidth("0", onboardingStyle(instrumentSans, 14, t.Cfg.ColorTextSecondary))
	return onboardingPage(t, "link-server", true, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 672,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(24),
		Content: []gui.View{
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(8),
				Content: []gui.View{
					onboardingStatus(t, "First launch · PWK server required", t.ColorAccent),
					onboardingHeading(w, "Link your PWK servers", gui.TextAlignLeft),
					onboardingCopy(w, "pwk connects exclusively to PWK servers to run Huddles, stream tool calls, and sync workspace state. Link one or more PWK servers to begin.", 14, 21, copyWidth, gui.TextAlignLeft),
				},
			}),
			draft.card(w),
		},
	}))
}

func (draft *linkServerDraft) card(w *gui.Window) gui.View {
	t := w.Theme()
	width, _ := w.WindowSize()
	url := onboardingField(t, "server-url", "PWK Server URL", iconLink, redHatMono, draft.url, "https://pwk.your-domain.dev:8443", gui.KeyboardURL, 0, draft.verified, draft.editURL)
	var aliasWidth float32
	if width >= 768 {
		// The reference uses three equal columns and two gaps; the URL spans two.
		aliasWidth = (min(float32(width)-48, 672) - 48 - 24) / 3
	}
	alias := onboardingField(t, "server-alias", "Server Alias (optional)", iconLabel, instrumentSans, draft.alias, "e.g. prod-west", gui.KeyboardText, aliasWidth, false, func(text string, _ gui.EventCtx) {
		draft.alias = text
	})
	fieldLayout := gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(12),
		Content: []gui.View{url, alias},
	}
	fields := gui.Column(fieldLayout)
	if aliasWidth != 0 {
		fields = gui.Row(fieldLayout)
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PadAll(24), SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(24),
		Color: t.ColorPanel, Radius: gui.RadiusPx(20),
		Content: []gui.View{
			linkServerCardHeader(w),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(16),
				Content: []gui.View{fields, linkServerCardActions(t)},
			}),
		},
	})
}

func linkServerCardHeader(w *gui.Window) gui.View {
	t := w.Theme()
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(12),
		Content: []gui.View{
			onboardingTile(t, iconDNS, 40, 18, 16),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing,
				Content: []gui.View{
					onboardingCopyStyled(w, "Connect a PWK server", onboardingStyle(redHatText, 15, t.Cfg.TextStyleDef.Color), 20, 0),
					onboardingCopy(w, "Enter your PWK endpoint and pairing token, or link from the PWK CLI.", 13, 19, 0, gui.TextAlignLeft),
				},
			}),
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FitFixed, Height: 24, VAlign: gui.VAlignMiddle,
				Padding: gui.NewPadding(0, 12, 0, 12), SizeBorder: gui.NoBorder,
				Color: gui.Hex(0x272018), Radius: gui.RadiusPx(12),
				Content: []gui.View{onboardingText("PWK v2+", onboardingStyle(redHatMonoMedium, 12, t.Cfg.ColorTextSecondary))},
			}),
		},
	})
}

func onboardingField(t gui.Theme, id, label, icon, family, value, placeholder string, keyboard gui.KeyboardKind, width float32, verified bool, onChange func(string, gui.EventCtx)) gui.View {
	sizing := gui.FillFit
	if width > 0 {
		sizing = gui.FixedFit
	}
	outline := gui.Hex(0x9E9080)
	fill := gui.Hex(0x0B0906)
	indicator := onboardingIcon(icon, 18, outline)
	accessibility := gui.A11YCfg{A11YLabel: label}
	if verified {
		accessibility.A11YDescription = "Server responded to the ping"
		indicator = gui.Row(gui.ContainerCfg{
			Sizing: gui.FixedFixed, Width: 18, Height: 18, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
			Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
			Content: []gui.View{gui.Rectangle(gui.RectangleCfg{Sizing: gui.FixedFixed, Width: 8, Height: 8, Radius: 4, Color: t.Cfg.ColorSuccess})},
		})
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: sizing, Width: width, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(4),
		Content: []gui.View{
			onboardingLine(label, onboardingLabelStyle(t.Cfg.ColorTextSecondary), 16),
			gui.Stack(gui.ContainerCfg{
				Sizing: gui.FillFixed, Height: 37, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
				Content: []gui.View{
					gui.Input(gui.InputCfg{
						ID: id, A11YCfg: accessibility, Text: value, Placeholder: placeholder,
						Sizing: gui.FillFill, Keyboard: keyboard, OnTextChanged: onChange,
						TextStyle:        onboardingStyle(family, 14, t.Cfg.TextStyleDef.Color),
						PlaceholderStyle: onboardingStyle(family, 14, outline),
						Colors:           gui.ColorSet{Base: fill, Hover: fill, Click: fill, Focus: fill, BorderFocus: t.ColorAccent},
						Padding:          gui.NewPadding(0, 12, 0, 38), Radius: gui.RadiusPx(16), SizeBorder: gui.NoBorder,
					}),
					gui.Row(gui.ContainerCfg{
						Sizing: gui.FitFill, VAlign: gui.VAlignMiddle,
						Padding: gui.NewPadding(0, 0, 0, 12), SizeBorder: gui.NoBorder,
						Content: []gui.View{indicator},
					}),
				},
			}),
		},
	})
}

func linkServerCardActions(t gui.Theme) gui.View {
	return gui.Wrap(gui.ContainerCfg{
		Sizing: gui.FillFit, HAlign: gui.HAlignEnd, VAlign: gui.VAlignMiddle,
		Padding: gui.NewPadding(4, 0, 0, 0), SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(8),
		Content: []gui.View{
			gui.Button(gui.ButtonCfg{
				ID: "verify-server", FocusDisabled: true, A11YState: gui.AccessStateDisabled,
				A11YCfg: gui.A11YCfg{A11YLabel: "Verify"},
				Sizing:  gui.FitFixed, Height: 34, Radius: gui.RadiusPx(17), SizeBorder: gui.NoBorder,
				Color: t.ColorInterior, Padding: gui.NewPadding(0, 16, 0, 16),
				Content: []gui.View{onboardingText("Verify", onboardingStyle(instrumentSans, 13, t.Cfg.TextStyleDef.Color))},
			}),
			onboardingLinkButton(t, "submit-link-server", "Link PWK server", 36, nil),
		},
	})
}

func onboardingPage(t gui.Theme, id string, showStatus bool, content gui.View) gui.View {
	brand := []gui.View{gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(8),
		Content: []gui.View{
			onboardingIcon(iconHub, 18, t.ColorAccent),
			onboardingLine("pwk", onboardingStyle(redHatText, 15, t.Cfg.TextStyleDef.Color), 20),
		},
	})}
	if showStatus {
		brand = append(brand, onboardingStatus(t, "No servers linked", t.Cfg.ColorWarning))
	}
	page := gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: t.ColorBackground,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFixed, Height: 56, VAlign: gui.VAlignMiddle, Color: t.ColorPanel,
				Padding: gui.NewPadding(0, 16, 0, 16), SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing,
				Content: []gui.View{
					gui.Row(gui.ContainerCfg{
						Sizing: gui.FitFit, VAlign: gui.VAlignMiddle,
						Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(12), Content: brand,
					}),
					windowDragArea(),
					gui.Row(gui.ContainerCfg{
						Sizing: gui.FitFit, VAlign: gui.VAlignMiddle,
						Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(8),
						Content: []gui.View{
							gui.Button(gui.ButtonCfg{
								ID: "onboarding-settings", Variant: gui.ButtonGhost, FocusDisabled: true, A11YState: gui.AccessStateDisabled,
								A11YCfg: gui.A11YCfg{A11YLabel: "Application settings"},
								Sizing:  gui.FixedFixed, Width: 36, Height: 36, Radius: gui.RadiusPx(18),
								Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
								Content: []gui.View{onboardingIcon(iconSettings, 18, t.Cfg.ColorTextSecondary)},
							}),
							windowCloseButton(t),
						},
					}),
				},
			}),
			gui.Column(gui.ContainerCfg{
				ID: id, Sizing: gui.FillFill, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
				Padding: gui.NewPadding(32, 24, 32, 24), SizeBorder: gui.NoBorder,
				Scrollable: true, ScrollMode: gui.ScrollVerticalOnly,
				Content: []gui.View{content},
			}),
		},
	})
	return withWindowResizeGrip(t, page)
}

func onboardingHeading(w *gui.Window, text string, align gui.TextAlignment) gui.View {
	const height = 44
	width, _ := w.WindowSize()
	style := onboardingStyle(redHatText, 36, w.Theme().Cfg.TextStyleDef.Color)
	style.LetterSpacing, style.Align = -0.5, align
	if w.TextWidth(text, style) <= float32(width)-48 {
		return onboardingLine(text, style, height)
	}
	return onboardingCopyStyled(w, text, style, height, 0)
}

func onboardingCopy(w *gui.Window, text string, size, height, maxWidth float32, align gui.TextAlignment) gui.View {
	style := onboardingStyle(instrumentSans, size, w.Theme().Cfg.ColorTextSecondary)
	style.Align = align
	return onboardingCopyStyled(w, text, style, height, maxWidth)
}

func onboardingCopyStyled(w *gui.Window, text string, style gui.TextStyle, height, maxWidth float32) gui.View {
	if tm := w.TextMeasurer(); tm != nil {
		style.LineSpacing = max(0, height-tm.FontHeight(style))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MinHeight: height, MaxWidth: maxWidth, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})
}

func onboardingStyle(family string, size float32, color gui.Color) gui.TextStyle {
	return gui.TextStyle{Family: family, Size: size, Color: color}
}

func onboardingLabelStyle(color gui.Color) gui.TextStyle {
	style := onboardingStyle(instrumentMedium, 12, color)
	style.LetterSpacing = 0.2
	return style
}

func onboardingText(text string, style gui.TextStyle) gui.View {
	return gui.Text(gui.TextCfg{Text: text, TextStyle: style})
}

func onboardingLine(text string, style gui.TextStyle, height float32) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFixed, Height: height, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{onboardingText(text, style)},
	})
}

func onboardingIcon(symbol string, size float32, color gui.Color) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: size, Height: size, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{onboardingText(symbol, onboardingStyle(materialSymbols, size, color))},
	})
}

func onboardingTile(t gui.Theme, symbol string, boxSize, iconSize, radius float32) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: boxSize, Height: boxSize,
		HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(radius), Color: t.ColorAccentSubtle,
		Content: []gui.View{onboardingIcon(symbol, iconSize, gui.Hex(0xFFDEBA))},
	})
}

func onboardingStatus(t gui.Theme, text string, dot gui.Color) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFixed, Height: 24, VAlign: gui.VAlignMiddle, Color: t.ColorInterior, Radius: gui.RadiusPx(12),
		Padding: gui.NewPadding(0, 12, 0, 12), SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(4),
		Content: []gui.View{
			gui.Rectangle(gui.RectangleCfg{Sizing: gui.FixedFixed, Width: 6, Height: 6, Radius: 3, Color: dot}),
			onboardingText(text, onboardingLabelStyle(t.Cfg.ColorTextSecondary)),
		},
	})
}

func onboardingLinkButton(t gui.Theme, id, label string, height float32, onClick func(gui.EventCtx)) gui.View {
	style := onboardingStyle(instrumentMedium, 13, t.ColorTextOnAccent)
	style.LetterSpacing = 0.1
	state := gui.AccessState(0)
	if onClick == nil {
		state = gui.AccessStateDisabled
	}
	return gui.Button(gui.ButtonCfg{
		ID: id, Variant: gui.ButtonPrimary, OnClick: onClick, FocusDisabled: onClick == nil, A11YState: state,
		A11YCfg: gui.A11YCfg{A11YLabel: label},
		Sizing:  gui.FitFixed, Height: height, Radius: gui.RadiusPx(height / 2),
		Colors:  gui.ColorSet{Base: t.ColorAccent, Hover: gui.Hex(0xFFDEBA)},
		Padding: gui.NewPadding(0, 24, 0, 24), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Row(gui.ContainerCfg{
			Sizing: gui.FitFit, VAlign: gui.VAlignMiddle,
			Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.SpacingPx(8),
			Content: []gui.View{onboardingIcon(iconAddLink, 15, t.ColorTextOnAccent), onboardingText(label, style)},
		})},
	})
}
