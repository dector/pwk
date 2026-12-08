package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

func TestKittyLogoUpload(t *testing.T) {
	msg := uploadKittyLogo()().(tea.RawMsg)
	seq := string(msg.Msg.(kittyLogoUpload))
	header, payload, ok := strings.Cut(seq, ";")
	if !ok || header != "\x1b_Ga=T,f=100,q=0,U=1,i=236,c=2,r=1" || !strings.HasSuffix(payload, "\x1b\\") {
		t.Fatalf("unexpected Kitty graphics sequence header %q", header)
	}
	payload = strings.TrimSuffix(payload, "\x1b\\")
	if len(payload) > 4096 {
		t.Fatal("logo must fit in one Kitty graphics chunk")
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	icon, err := png.Decode(bytes.NewReader(data))
	if err != nil || icon.Bounds().Dx() != 48 || icon.Bounds().Dy() != 48 {
		t.Fatalf("expected a 48×48 PNG, decode error: %v", err)
	}
}

func TestKittyLogoInChatAndSidebar(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TERM", "xterm-kitty")
	m := model{kittyLogo: true, width: 90, height: 24, chat: &chatScreen{huddle: huddle{UID: "test-id"}}}
	if view := ansi.Strip(m.chatView().Content); !strings.Contains(view, "  ✧ pwk") || strings.ContainsRune(view, '\U0010EEEE') {
		t.Fatalf("expected text fallback before the upload:\n%s", view)
	}
	m.kittyLogoReady = true
	view := m.chatView().Content
	const cells = "\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030d"
	const logo = "\x1b[38;5;236m" + cells + "\x1b[39m"
	if strings.Count(view, logo) != 2 || strings.Contains(view, "\x1b_G") {
		t.Fatalf("view should render both logos as styled placeholder cells, not resend the upload: %q", view)
	}
	const limeSlash = "\x1b[38;2;184;243;74m/\x1b[m"
	const wordmark = "\x1b[38;2;255;92;92mp\x1b[m\x1b[38;2;107;152;255mw\x1b[m\x1b[38;2;185;103;255mk\x1b[m"
	if strings.Count(view, wordmark) != 2 || !strings.Contains(view, limeSlash+wordmark) {
		t.Fatalf("chat and sidebar should use the same wordmark colors, with a lime slash in chat: %q", view)
	}
	rows := strings.Split(ansi.Strip(view), "\n")
	if !strings.HasPrefix(rows[1], " "+cells+" /pwk") {
		t.Fatalf("expected the galaxy logo before the chat wordmark: %q", rows[1])
	}
	if !strings.HasSuffix(rows[0], " pwk") || !strings.HasSuffix(rows[1], " /pwk") || !strings.HasSuffix(rows[2], "  test-id ID") {
		t.Fatalf("expected logo and title above the ID, separated by a blank row: %q", rows[:3])
	}
	m.chat.showInfo = true
	if view := m.chatView().Content; strings.ContainsRune(view, '\U0010EEEE') {
		t.Fatal("logos should disappear in the full-width info panel")
	}
}

func TestKittyLogoOnMainScreen(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TERM", "xterm-kitty")
	m := model{kittyLogo: true, width: 90, height: 24, loading: true, serverURL: "http://localhost:10789"}
	header, _, _ := strings.Cut(ansi.Strip(m.View().Content), "\n")
	if !strings.HasPrefix(header, "✧ /pwk ") || !strings.HasSuffix(header, " :10789") {
		t.Fatalf("expected the branded header before the upload: %q", header)
	}
	updated, upload := m.Update(tea.KeyboardEnhancementsMsg{Flags: 1})
	m = updated.(model)
	if upload == nil {
		t.Fatal("expected an upload after the first frame's keyboard query")
	}
	if _, repeat := m.Update(tea.KeyboardEnhancementsMsg{Flags: 1}); repeat != nil {
		t.Fatal("should not queue another upload")
	}
	updated, _ = m.Update(upload())
	updated, _ = updated.Update(uv.KittyGraphicsEvent{Options: kitty.Options{ID: kittyLogoID}, Payload: []byte("OK")})
	m = updated.(model)
	const cells = "\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030d"
	view := m.View().Content
	header, _, _ = strings.Cut(ansi.Strip(view), "\n")
	if !strings.HasPrefix(header, cells+" /pwk ") || !strings.HasSuffix(header, " :10789") {
		t.Fatalf("expected the galaxy logo on the main screen: %q", header)
	}
	const hints = "Ctrl+R refresh · Ctrl+Q quit"
	if !strings.HasSuffix(view, "\x1b[2m"+hints+"\x1b[m") {
		t.Fatalf("expected a muted footer while loading: %q", view)
	}
}
