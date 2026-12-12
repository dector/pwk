package main

import (
	"math/rand/v2"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Startup mottos copied verbatim from pi-x's pi-ui extension.
var startupMottos = [...]string{
	"stay in flow",
	"make room for the next idea",
	"small steps, sharp tools",
	"turn curiosity into code",
	"less noise, more signal",
	"build at the speed of thought",
	"one good change at a time",
	"keep the loop short",
	"find the simple path",
	"think clearly, build gently",
	"your next idea starts here",
	"let the terminal breathe",
	"focus is a superpower",
	"follow the useful question",
	"make the next step obvious",
	"a quiet place to build",
	"keep what matters close",
	"start small, go deep",
	"clarity before cleverness",
	"leave space for discovery",
	"neon dreams, working code",
	"ride the synthwave",
	"follow the glowing cursor",
	"bright pixels, clear intent",
	"a little neon, a lot of focus",
	"tune into the signal",
	"build beyond the static",
	"midnight ideas welcome",
	"keep your future editable",
	"light up the next line",
	"cyberpunk outside, calm inside",
	"the console is your cockpit",
	"find your frequency",
	"dream in pixels, ship in steps",
	"a softer glow, a sharper edge",
	"cross the noise floor",
	"the cursor is your compass",
	"keep the night productive",
	"bright ideas need no spotlight",
	"next stop: something useful",
	"ask first, guess less",
	"read the code, then the room",
	"measure twice, patch once",
	"make bugs tell their story",
	"test the edge, trust the evidence",
	"let the tests do the talking",
	"simple code ages well",
	"understand before you optimize",
	"make it work, make it clear",
	"leave the code kinder",
	"a good name saves a paragraph",
	"trace the cause, not the blame",
	"keep the diff worth reading",
	"fix the root, not the shadow",
	"small commits, steady progress",
	"make failure informative",
	"check assumptions at the door",
	"the happy path needs neighbors",
	"refactor with a reason",
	"correctness has good taste",
	"make something worth keeping",
	"ideas deserve a first draft",
	"prototype the possibility",
	"try the smaller experiment",
	"give the weird idea a chance",
	"build a bridge to what if",
	"a blank line is an invitation",
	"start where your curiosity points",
	"rough drafts move things forward",
	"make the invisible tangible",
	"sketch first, polish later",
	"create a little more possibility",
	"let the question lead",
	"explore without the hurry",
	"turn maybe into a prototype",
	"bring your unfinished ideas",
	"find delight in the details",
	"a tiny tool can open a big door",
	"build the thing you wish existed",
	"useful can be beautiful",
	"progress, not performance",
	"one task, one clear next step",
	"take the pressure off the prompt",
	"you can begin before you know",
	"slow is smooth, smooth is fast",
	"rest is part of the process",
	"keep your pace human",
	"the next step is enough",
	"a little progress still counts",
	"pause, notice, continue",
	"you do not need every answer",
	"make space for a better question",
	"finish a thought, not a marathon",
	"today can start with one line",
	"work with your attention",
	"breathe between the builds",
	"gentle focus goes a long way",
	"there is room to change your mind",
	"momentum starts smaller than you think",
	"let good enough unlock the next step",
	"hello, possibility",
	"ready when you are",
	"less ceremony, more making",
	"your shell, your rhythm",
	"a pocket-sized launchpad",
	"put the tools to work",
	"the terminal has good company",
	"keep your hands near the ideas",
	"from prompt to possibility",
	"a tiny cursor, a wide horizon",
	"think outside the text box",
	"every huddle is a fresh canvas",
	"bring intent, leave with a diff",
	"make the useful thing easy",
	"keep the magic inspectable",
	"good tools get out of the way",
	"a shortcut to your next question",
	"more room for the interesting bits",
	"build with the lights on",
	"onward, one line at a time",
}

func pickStartupMotto() string {
	return startupMottos[rand.IntN(len(startupMottos))]
}

func (s *screen) brandColor(text string, r, g, b uint8) string {
	if !s.styled {
		return text
	}
	return ansi.NewStyle().ForegroundColor(ansi.RGBColor{R: r, G: g, B: b}).Styled(text)
}

func (s *screen) brandPurple(text string) string {
	return s.brandColor(text, 0xb9, 0x67, 0xff)
}

func (s *screen) pwkWordmark() string {
	return s.brandColor("p", 0xff, 0x5c, 0x5c) + s.brandColor("w", 0x6b, 0x98, 0xff) + s.brandPurple("k")
}

func (s *screen) slashedWordmark() string {
	return s.brandColor("/", 0xb8, 0xf3, 0x4a) + s.pwkWordmark()
}

func (s *screen) mottoColor(text string) string {
	return s.brandColor(text, 0xa9, 0x9a, 0xc2)
}

func (s *screen) rainbowMotto(text string) string {
	if !s.styled || text == "" {
		return text
	}
	stops := [...][3]uint8{
		{0xff, 0x9a, 0x9e}, // coral
		{0xff, 0xd5, 0x8a}, // gold
		{0x9a, 0xe6, 0xbd}, // mint
		{0x97, 0xc6, 0xff}, // blue
		{0xc9, 0xae, 0xff}, // violet
	}
	letters := []rune(text)
	span := max(1, len(letters)-strings.Count(text, "\n")-1)
	var styled strings.Builder
	position := 0
	for _, letter := range letters {
		if letter == '\n' {
			styled.WriteByte('\n')
			continue
		}
		stop := min(position/span, len(stops)-2)
		offset := position - stop*span
		mix := func(channel int) uint8 {
			return uint8((int(stops[stop][channel])*(span-offset) + int(stops[stop+1][channel])*offset) / span)
		}
		styled.WriteString(s.brandColor(string(letter), mix(0), mix(1), mix(2)))
		position += len(stops) - 1
	}
	return styled.String()
}

func (m model) startupBanner(s *screen, width, room int) []string {
	title := s.slashedWordmark()
	if motto := m.chat.motto; motto != "" {
		title += s.mottoColor(" · " + motto)
	}
	if !m.kittyLogo || !mascotGraphic.fits(width, room) {
		return []string{" " + s.brandPurple("✧") + " " + title}
	}
	rows := mascotGraphic.slotRows(s, " ", m.kittyLogoReady, m.kittyLogoFailed)
	rows[len(rows)/2] += " " + title
	return rows
}
