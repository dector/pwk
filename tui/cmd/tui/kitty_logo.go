package main

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Rasterized from assets/galaxy.svg: rsvg-convert -w 48 -h 48 galaxy.svg > galaxy.png.
//
//go:embed assets/galaxy.png
var galaxyPNG []byte

const kittyLogoID = 236 // An indexed color encodes the image ID in each placeholder.
const kittyLogoReplyTimeout = 500 * time.Millisecond

type kittyLogoUpload string
type kittyLogoTimeout struct{}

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
	if !m.kittyLogo || m.kittyLogoReady {
		return nil
	}
	m.kittyLogoTries++
	return uploadKittyLogo()
}

func uploadKittyLogo() tea.Cmd {
	// The embedded PNG fits in a single 4096-byte Base64 chunk. Transmit it
	// and create a virtual placement two columns wide and one row high.
	payload := base64.StdEncoding.EncodeToString(galaxyPNG)
	seq := fmt.Sprintf("\x1b_Ga=T,f=100,q=0,U=1,i=%d,c=2,r=1;%s\x1b\\", kittyLogoID, payload)
	return tea.Raw(kittyLogoUpload(seq))
}

func (s *screen) galaxyLogo(logoReady bool) string {
	if !logoReady || !s.styled {
		return s.brandPurple("✧")
	}
	// Virtual placements follow text cells, so the logo clears naturally
	// when the sidebar is hidden. The marks select row 0, columns 0 and 1.
	const cells = "\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030d"
	return fmt.Sprintf("\x1b[38;5;%dm%s\x1b[39m", kittyLogoID, cells)
}
