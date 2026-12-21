# Desktop UI instructions

Use go-gui's built-in headless support first when verifying desktop UI changes:

- Use `gui.NewTestWindow` for layout and interaction checks. See `internal/gallery/gallery_test.go` for isolated component checks and `internal/desktop/gallery_test.go` for app integration.
- Use `soft.RenderToPNG` from `github.com/go-gui-org/go-gui/gui/backend/soft` for screenshots.

Use a native window, Xvfb, or external capture tools only when the check depends on behavior the headless backend cannot reproduce.

Keep visual checks that don't need desktop startup or storage in `internal/gallery` or `internal/graphitezen`. Run `go test ./internal/gallery` to check the gallery without building the SQLite-backed desktop app.
