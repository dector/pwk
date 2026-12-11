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

const firstLogoRow = "\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030d\U0010EEEE\u0305\u030e\U0010EEEE\u0305\u0310\U0010EEEE\u0305\u0312\U0010EEEE\u0305\u033d"

func TestKittyLogoUpload(t *testing.T) {
	var upload strings.Builder
	mascotGraphic.appendUpload(&upload)
	seq := upload.String()
	seq, ok := strings.CutSuffix(seq, "\x1b\\")
	if !ok {
		t.Fatal("unterminated Kitty graphics sequence")
	}
	chunks := strings.Split(seq, "\x1b\\")
	var payload strings.Builder
	for i, chunk := range chunks {
		wantHeader := "\x1b_G"
		if i == 0 {
			wantHeader += "a=T,f=100,q=0,U=1,i=236,c=6,r=3,"
		}
		if i == len(chunks)-1 {
			wantHeader += "m=0"
		} else {
			wantHeader += "m=1"
		}
		header, part, ok := strings.Cut(chunk, ";")
		if !ok || header != wantHeader || len(part) == 0 || len(part) > kitty.MaxChunkSize {
			t.Fatalf("unexpected Kitty graphics chunk %d: header %q, payload length %d", i, header, len(part))
		}
		payload.WriteString(part)
	}
	data, err := base64.StdEncoding.DecodeString(payload.String())
	if err != nil {
		t.Fatal(err)
	}
	icon, err := png.Decode(bytes.NewReader(data))
	if err != nil || icon.Bounds().Dx() != 188 || icon.Bounds().Dy() != 188 {
		t.Fatalf("expected a 188×188 PNG, decode error: %v", err)
	}
}

func TestKittyLogoInChatAndSidebar(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TERM", "xterm-kitty")
	m := model{kittyLogo: true, width: 90, height: 24, chat: &chatScreen{huddle: huddle{wireHuddle: wireHuddle{UID: "test-id"}}}}
	pending := ansi.Strip(m.chatView().Content)
	pendingRows := strings.SplitN(pending, "\n", 4)
	if !strings.HasPrefix(pendingRows[2], strings.Repeat(" ", 8)+"/pwk") || strings.ContainsAny(pending, "✧\U0010EEEE") {
		t.Fatalf("expected a blank logo slot beside the chat title before upload:\n%s", pending)
	}
	m.kittyLogoReady = true
	view := m.chatView().Content
	const logo = "\x1b[38;5;236m" + firstLogoRow + "\x1b[39m"
	if strings.Count(view, logo) != 1 || strings.Contains(view, "\x1b_G") {
		t.Fatalf("view should render only the chat logo as styled placeholder cells, not resend the upload: %q", view)
	}
	const limeSlash = "\x1b[38;2;184;243;74m/\x1b[m"
	const wordmark = "\x1b[38;2;255;92;92mp\x1b[m\x1b[38;2;107;152;255mw\x1b[m\x1b[38;2;185;103;255mk\x1b[m"
	if strings.Count(view, wordmark) != 1 || !strings.Contains(view, limeSlash+wordmark) {
		t.Fatalf("only the chat should show the wordmark with a lime slash: %q", view)
	}
	rows := strings.Split(ansi.Strip(view), "\n")
	chatWidth := m.width - huddleSidebarWidth - huddleSidebarGap
	chatRow := func(row int) string { return strings.TrimRight(ansi.Truncate(rows[row], chatWidth, ""), " ") }
	if chatRow(1) != " "+firstLogoRow || !strings.HasSuffix(chatRow(2), " /pwk") {
		t.Fatalf("expected the chat wordmark beside the middle row of the logo: %q", rows[1:3])
	}
	if !strings.HasSuffix(strings.TrimRight(rows[0], " "), " Untitled huddle") || !strings.HasSuffix(rows[2], "  test-id ID") {
		t.Fatalf("expected the sidebar title above the huddle ID with a blank row between: %q", rows[:3])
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
	m := model{kittyLogo: true, width: 90, height: 24, loading: true, serverURL: "http://localhost:10789", historyMotto: "stay in flow"}
	pending := strings.SplitN(ansi.Strip(m.View().Content), "\n", 5)
	indent := strings.Repeat(" ", 12)
	if !strings.HasPrefix(pending[1], indent+strings.Repeat(" ", 8)+"/pwk") || !strings.HasSuffix(pending[0], " :10789") ||
		pending[3] != indent+"stay in flow" {
		t.Fatalf("expected the history header to reserve the logo slot before upload: %q", pending[:4])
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
	retrying, retry := updated.Update(kittyLogoTimeout{attempt: 1})
	if retry == nil {
		t.Fatal("expected a retry after the first upload timed out")
	}
	failed, _ := retrying.Update(kittyLogoTimeout{attempt: 2})
	fallback := strings.SplitN(ansi.Strip(failed.View().Content), "\n", 5)
	if fallback[1] != indent+"  ✧     /pwk" || fallback[3] != pending[3] || fallback[4] != pending[4] {
		t.Fatalf("expected the fallback to use the same slot without moving the content below: %q", fallback[:4])
	}
	updated, _ = updated.Update(uv.KittyGraphicsEvent{Options: kitty.Options{ID: kittyMainLogoID}, Payload: []byte("OK")})
	m = updated.(model)
	view := m.View().Content
	rows := strings.SplitN(view, "\n", 5)
	if !strings.HasPrefix(rows[0], indent+"\x1b[38;5;237m"+firstLogoRow) || !strings.HasSuffix(ansi.Strip(rows[0]), " :10789") ||
		!strings.HasPrefix(rows[1], indent+"\x1b[38;5;237m") || !strings.HasSuffix(ansi.Strip(rows[1]), "  /pwk") ||
		ansi.Strip(rows[3]) != indent+"stay in flow" {
		t.Fatalf("expected a centered logo and /pwk group with a centered motto underneath: %q", rows[:4])
	}
	footer := view[strings.LastIndexByte(view, '\n')+1:]
	if footer != "\x1b[2mCtrl+, menu · Ctrl+R refresh · Ctrl+Q quit\x1b[m" {
		t.Fatalf("expected a muted footer while loading: %q", view)
	}
}
