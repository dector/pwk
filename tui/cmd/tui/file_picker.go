package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type filePicker struct {
	root, dir string // dir is slash-separated and relative to root.
	entries   []filePickerEntry
	selected  int
	loading   bool
	err       error
}

type filePickerEntry struct {
	name  string
	isDir bool
}

type filePickerLoaded struct {
	picker  *filePicker
	entries []filePickerEntry
	err     error
}

func openFilePicker(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	p := &filePicker{root: c.huddle.CWD, dir: "."}
	c.filePicker = p
	switch {
	case !isLoopbackServer(m.serverURL):
		p.err = errors.New("file picking requires a local server")
	case !filepath.IsAbs(p.root):
		p.err = errors.New("huddle working directory is not an absolute path")
	default:
		return p.load(".")
	}
	return nil
}

func (p *filePicker) load(dir string) tea.Cmd {
	p.dir, p.entries, p.selected, p.loading, p.err = dir, nil, 0, true, nil
	cwd := p.root
	return func() tea.Msg {
		var entries []filePickerEntry
		if dir != "." {
			entries = append(entries, filePickerEntry{"..", true})
		}
		// Keep directory reads inside the workdir, even if an entry changes
		// into a symlink between listing it and opening it.
		root, err := os.OpenRoot(cwd)
		if err != nil {
			return filePickerLoaded{p, entries, err}
		}
		defer root.Close()
		items, err := fs.ReadDir(root.FS(), dir)
		if err != nil {
			return filePickerLoaded{p, entries, err}
		}
		var files []filePickerEntry
		for _, item := range items {
			entry := filePickerEntry{item.Name(), item.IsDir()}
			if entry.isDir {
				entries = append(entries, entry)
			} else {
				files = append(files, entry)
			}
		}
		return filePickerLoaded{p, append(entries, files...), nil}
	}
}

func (c *chatScreen) updateFilePicker(key string) tea.Cmd {
	p := c.filePicker
	if key == "esc" {
		c.filePicker = nil
		return nil
	}
	if p.loading {
		return nil
	}
	if key == "backspace" {
		if p.dir != "." {
			return p.load(path.Dir(p.dir))
		}
		return nil
	}
	count := len(p.entries)
	if count == 0 || moveMenuSelection(key, &p.selected, count) {
		return nil
	}
	entry := p.entries[p.selected]
	switch key {
	case "J", "shift+j", "shift+J":
		p.selected = min(p.selected+5, count-1)
	case "K", "shift+k", "shift+K":
		p.selected = max(p.selected-5, 0)
	case "home":
		p.selected = 0
	case "end":
		p.selected = count - 1
	case "enter":
		if entry.isDir {
			return p.load(path.Join(p.dir, entry.name))
		}
	case "ctrl+enter":
		name := path.Join(p.dir, entry.name)
		if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
			p.err = errors.New("this path cannot be inserted as text")
			return nil
		}
		c.insertPickedPath(name)
		c.filePicker = nil
		c.blurSidebar()
	}
	return nil
}

func (c *chatScreen) insertPickedPath(name string) {
	// A path at the start of a prompt must not turn it into a Bash command.
	if _, shell, _ := parseShellInput(name); shell {
		name = "./" + name
	}
	r, pos := []rune(c.draft), c.cursor
	left := pos > 0 && r[pos-1] != '\n'
	right := pos < len(r) && r[pos] != '\n'
	if left || right {
		if !left || !unicode.IsSpace(r[pos-1]) {
			name = " " + name
		}
		if !right || !unicode.IsSpace(r[pos]) {
			name += " "
		}
	}
	c.insert(name)
}

func (p *filePicker) render(s *screen, height int, background string) string {
	width, height := min(56, s.width), max(1, height)
	boxed := width >= 8 && height >= 5
	room, inner := height, width
	var rows []string
	border := func(text string) string { return s.paint(text, ansi.AttrBrightWhiteForegroundColor) }
	if boxed {
		room, inner = room-2, inner-4
		rows = append(rows, border("╭"+strings.Repeat("━", width-2)+"╮"))
	}
	row := func(text string) {
		text = ansi.Truncate(text, inner, "…")
		text += strings.Repeat(" ", inner-ansi.StringWidth(text))
		if boxed {
			text = border("┃") + " " + text + " " + border("┃")
		}
		rows = append(rows, text)
		room--
	}
	if room > 1 {
		row(s.bold("Attach file: " + plain(p.dir)))
	}
	showHints := room > 1
	if showHints {
		room--
	}
	if p.loading {
		row(s.muted("Loading…"))
	} else if p.err != nil {
		if room > 1 || len(p.entries) == 0 {
			row(s.failure(p.err))
		}
	} else if len(p.entries) == 0 {
		row(s.muted("Empty directory"))
	}
	if room > 0 && len(p.entries) > 0 {
		count := min(room, 12, len(p.entries))
		first := clamp(p.selected-count+1, 0, len(p.entries)-count)
		for i, entry := range p.entries[first : first+count] {
			label := plain(entry.name)
			if entry.isDir {
				label = "[" + label + "]"
			}
			if first+i == p.selected {
				row(s.accent("› " + label))
			} else {
				row("  " + label)
			}
		}
	}
	if showHints {
		row(s.muted("Enter Open · Ctrl+Enter Attach · Esc Cancel"))
	}
	if boxed {
		rows = append(rows, border("╰"+strings.Repeat("━", width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}
