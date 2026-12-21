# Desktop UI instructions

Use go-gui's built-in headless support first when verifying desktop UI changes:

- Use `gui.NewTestWindow` for layout and interaction checks. See `gallery_native_test.go` for examples.
- Use `soft.RenderToPNG` from `github.com/go-gui-org/go-gui/gui/backend/soft` for screenshots.

Use a native window, Xvfb, or external capture tools only when the check depends on behavior the headless backend cannot reproduce.
