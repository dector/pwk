# Graphite Zen

Graphite Zen is PWK's dark desktop design system. Its source of truth is the Go package `pwk/ui/internal/graphitezen`. The desktop registers the bundled fonts and installs `graphitezen.Theme()` at startup. No HTML, Tailwind, or network-loaded fonts are needed.

## Preview in the app

Open the gear menu in the title bar and choose **Gallery**. The gallery follows the reference: color roles and surface elevation first, controls and type specimens next, then the Huddle queue, tool call, approval card, and composer. At narrow widths the panels stack vertically. Inputs and controls update only the preview and do not touch server settings or execute commands. **Back** returns to the screen you opened it from, including any unsaved link-server draft.

## Color roles

| Surface | Token | Value | Use |
| --- | --- | --- | --- |
| Lowest | `SurfaceLowest` | `#0A0B0C` | Inputs and command output |
| Base | `Surface` / `Background` | `#111214` | App canvas |
| Low | `SurfaceLow` | `#191B1E` | Panes and panels |
| Container | `SurfaceContainer` | `#23262A` | Neutral pills and controls |
| High | `SurfaceHigh` | `#2E3237` | Composer and approval cards |
| Highest | `SurfaceHighest` | `#3A3F46` | Hover and inactive meter segments |

Use `OnSurface` for regular text and `OnSurfaceVariant` for secondary text. Use `PrimaryContainer` with `OnPrimaryContainer` for primary actions and `SecondaryContainer` with `OnSecondaryContainer` for selected content. For status pills, use `Positive`, `Caution`, or `Negative`; each pairs a semantic accent with its own container and text colors. Status labels should still make sense without color.

Tonal steps separate passive surfaces without outlines. Those steps are deliberately subtle and aren't suitable as the only way to identify an interactive target or state. Keep field labels and focus outlines visible. Reserve `Outline` for glyphs and muted details on dark surfaces; use `OnSurfaceVariant` for small text on raised surfaces. Tested text pairs meet 4.5:1 contrast; that doesn't imply all possible token combinations do.

## Building views

| Component | Use |
| --- | --- |
| `Panel`, `Text`, `Paragraph` | Tonal layout and the headline/body/label/mono type scale |
| `Button` | Primary, secondary, quiet, and labeled icon-only actions; a nil callback disables the button |
| `Field` | Labeled native input with optional leading decoration and monospace treatment |
| `Pill`, `Dot` | Status, version, branch, and file labels |
| `Switcher` | A single-selection segmented control with keyboard navigation |
| `ContextMeter` | Ten segments, computed percentage and accessible usage; pass counts, not a separately formatted percentage |
| `Enso`, `Tile`, `WithBrackets`, `WithContours` | Decorative motifs; use brackets sparingly for selection or attention |

Build workspace patterns from these primitives: use `SurfaceLowest` with mono text for a tool call, `SurfaceHigh` with a warning pill and caller-owned actions for an approval card, and `SurfaceHigh` with an input, meter, and send button for a composer. Components render state and dispatch callbacks; they don't verify servers, run commands, or submit messages themselves.

The welcome, link-server, and window chrome views show the live integration. From `ui/`, run the app with `go run ./cmd/desktop` and run the full UI suite with `go test ./...`.

## Check a visual change

Shared settings and font icons live in `internal/icons`. Run `go test ./internal/gallery` for the gallery's visual and interaction checks without compiling the desktop app or SQLite. To check just the icon-only button:

```sh
go test ./internal/gallery -run '^TestGalleryGoldens$/^components$/^button-icon-only$'
```

To regenerate the gallery images and preview under `docs/design` after an intentional visual change:

```sh
go test ./internal/gallery -run '^TestGalleryGoldens$' -update-gallery-goldens
```
