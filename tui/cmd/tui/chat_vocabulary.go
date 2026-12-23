package main

import (
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

type vocabularyPair struct{ word, meaning, sentence string }

var vocabularyEntry = regexp.MustCompile("^`([^`\\r\\n]+)`[ \\t]+\\(([^()\\r\\n]+)\\)")

func parseVocabulary(content string) []vocabularyPair {
	source := []byte(content)
	doc := goldmark.DefaultParser().Parse(text.NewReader(source))
	quote, ok := doc.LastChild().(*ast.Blockquote)
	if !ok {
		return nil
	}
	var pairs []vocabularyPair
	// Parse only a standalone final quote, never a lookalike inside a code block.
	for block := quote.FirstChild(); block != nil; block = block.NextSibling() {
		if block.Kind() != ast.KindParagraph {
			return nil
		}
		var paragraph strings.Builder
		for i := 0; i < block.Lines().Len(); i++ {
			line := block.Lines().At(i)
			paragraph.Write(line.Value(source))
		}
		for rest := strings.TrimSpace(paragraph.String()); rest != ""; {
			entry := vocabularyEntry.FindStringSubmatch(rest)
			if entry == nil {
				return nil
			}
			pair := vocabularyPair{word: strings.TrimSpace(entry[1]), meaning: strings.TrimSpace(entry[2])}
			if pair.word == "" || pair.meaning == "" {
				return nil
			}
			pairs = append(pairs, pair)
			tail := rest[len(entry[0]):]
			rest = strings.TrimLeft(tail, " \t\r\n,;")
			if rest != "" && len(rest) == len(tail) {
				return nil
			}
		}
	}
	if len(pairs) > 0 {
		context := vocabularyContext(doc, quote, source)
		for i := range pairs {
			pairs[i].sentence = vocabularySentence(context, pairs[i].word)
		}
	}
	return pairs
}

type vocabularyDialog struct {
	pairs    []vocabularyPair
	saved    map[vocabularyPair]bool
	selected int
	busy     bool
	err      error
}

func (a *timelineMessageActions) updateVocabulary(key tea.KeyPressMsg) tea.Cmd {
	d := a.vocabulary
	pressed := key.Keystroke()
	if pressed == "esc" && !key.IsRepeat {
		// Let a save finish before the user can reopen and read its state.
		if !d.busy || d.saved == nil {
			a.vocabulary = nil
		}
		return nil
	}
	if d.busy {
		return nil
	}
	if d.err == nil && moveMenuSelection(pressed, &d.selected, len(d.pairs)) {
		return nil
	}
	if pressed != "enter" || key.IsRepeat {
		return nil
	}
	if d.saved == nil {
		return d.run(nil)
	}
	pair := d.pairs[d.selected]
	return d.run(&pair)
}

func (d *vocabularyDialog) render(s *screen, height int, background string) string {
	view := menuView{
		title: "Vocabulary", selected: d.selected, showHints: true,
		extraHint: "Enter Toggle saved · Esc Back",
	}
	switch {
	case d.err != nil:
		view.status = "Vocabulary database: " + plain(d.err.Error())
		view.extraHint = "Enter Retry · Esc Back"
	case d.saved == nil:
		view.status = "Loading vocabulary…"
		view.extraHint = "Esc Back"
	default:
		if d.busy {
			view.section = "Saving…"
		}
		for _, pair := range d.pairs {
			item := menuItem{label: plain(pair.word) + " — " + plain(pair.meaning)}
			if d.saved[pair] {
				item.hotkey = "Saved"
			}
			view.items = append(view.items, item)
		}
	}
	return view.render(s, height, background)
}
