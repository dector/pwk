package main

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi/kitty"
)

//go:embed assets/logo.png
var logoPNG []byte

//go:embed assets/main-page-logo.png
var mainPageLogoPNG []byte

// An indexed color encodes the image ID in each placeholder.
const kittyLogoID, kittyMainLogoID = 236, 237

type kittyHeaderGraphic struct {
	id, cols, rows int
	png            []byte
}

var mascotGraphic = kittyHeaderGraphic{kittyLogoID, 6, 3, logoPNG}
var mainPageGraphic = kittyHeaderGraphic{kittyMainLogoID, 6, 3, mainPageLogoPNG}

const (
	kittyLogoReplyTimeout = 500 * time.Millisecond
	kittyLogoResizeDelay  = 200 * time.Millisecond
	kittyLogoMaxTries     = 2
)

type kittyLogoTimeout struct {
	epoch   uint64
	attempt uint8
}

func (t kittyLogoTimeout) wait() tea.Cmd {
	return tea.Tick(kittyLogoReplyTimeout, func(time.Time) tea.Msg { return t })
}

type kittyLogoUpload struct {
	reply    kittyLogoTimeout
	sequence string
}

func (u kittyLogoUpload) String() string { return u.sequence }

type kittyLogoRefresh uint64

func (m *model) scheduleKittyLogoRefresh() tea.Cmd {
	if !m.kittyLogo || m.kittyLogoTries == 0 {
		return nil
	}
	// Let the resize redraw settle before restoring the virtual placements.
	// Newer resizes supersede older refresh and retry timers.
	m.kittyLogoEpoch++
	refresh := kittyLogoRefresh(m.kittyLogoEpoch)
	return tea.Tick(kittyLogoResizeDelay, func(time.Time) tea.Msg { return refresh })
}

func kittyLogoSupported() bool {
	// Use terminals known to support Unicode image placeholders. Don't send
	// graphics through multiplexers that need a separate passthrough wrapper.
	if !terminalStylesEnabled() || os.Getenv("TMUX") != "" || os.Getenv("STY") != "" {
		return false
	}
	term := os.Getenv("TERM")
	return term == "xterm-kitty" || term == "xterm-ghostty" || os.Getenv("TERM_PROGRAM") == "ghostty"
}

func (m *model) queueKittyLogo() tea.Cmd {
	if !m.kittyLogo || (m.kittyLogoReady && m.kittyMainLogoReady) {
		return nil
	}
	m.kittyLogoTries++
	var seq strings.Builder
	if !m.kittyLogoReady {
		mascotGraphic.appendUpload(&seq)
	}
	if !m.kittyMainLogoReady {
		mainPageGraphic.appendUpload(&seq)
	}
	return tea.Raw(kittyLogoUpload{
		reply:    kittyLogoTimeout{epoch: m.kittyLogoEpoch, attempt: m.kittyLogoTries},
		sequence: seq.String(),
	})
}

func (g kittyHeaderGraphic) appendUpload(seq *strings.Builder) {
	// Send the placement options on the first chunk only, and keep the
	// chunks together so no other terminal output can interrupt the upload.
	payload := base64.StdEncoding.EncodeToString(g.png)
	fmt.Fprintf(seq, "\x1b_Ga=T,f=100,q=0,U=1,i=%d,c=%d,r=%d,", g.id, g.cols, g.rows)
	for len(payload) > kitty.MaxChunkSize {
		seq.WriteString("m=1;")
		seq.WriteString(payload[:kitty.MaxChunkSize])
		seq.WriteString("\x1b\\\x1b_G")
		payload = payload[kitty.MaxChunkSize:]
	}
	seq.WriteString("m=0;")
	seq.WriteString(payload)
	seq.WriteString("\x1b\\")
}

func (g kittyHeaderGraphic) fits(width, rows int) bool {
	return terminalStylesEnabled() && width >= g.cols+6 && rows >= g.rows
}

func (g kittyHeaderGraphic) slotRows(s *screen, indent string, ready, failed bool) []string {
	if ready {
		return g.placeholderRows(indent)
	}
	rows := make([]string, g.rows)
	for i := range rows {
		rows[i] = indent + strings.Repeat(" ", g.cols)
	}
	if failed {
		left := (g.cols - 1) / 2
		rows[g.rows/2] = indent + strings.Repeat(" ", left) + s.brandPurple("✧") + strings.Repeat(" ", g.cols-left-1)
	}
	return rows
}

func (g kittyHeaderGraphic) placeholderRows(indent string) []string {
	// Each placeholder encodes its row and column within the virtual placement.
	rows := make([]string, g.rows)
	for row := range rows {
		var cells strings.Builder
		for col := range g.cols {
			cells.WriteRune('\U0010EEEE')
			cells.WriteRune(kitty.Diacritic(row))
			cells.WriteRune(kitty.Diacritic(col))
		}
		rows[row] = fmt.Sprintf("%s\x1b[38;5;%dm%s\x1b[39m", indent, g.id, cells.String())
	}
	return rows
}
