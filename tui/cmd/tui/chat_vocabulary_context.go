package main

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/sentences"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"
)

type vocabularySpan struct{ start, end int }

type vocabularyParagraph struct {
	text         string
	italic, code []vocabularySpan
}

func vocabularyContext(doc, glossary ast.Node, source []byte) []vocabularyParagraph {
	var paragraphs []vocabularyParagraph
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if node == glossary {
			return ast.WalkSkipChildren, nil
		}
		switch node.Kind() {
		case ast.KindParagraph, ast.KindTextBlock:
			var paragraph vocabularyParagraph
			var out strings.Builder
			paragraph.appendText(&out, node, source, false)
			paragraph.text = out.String()
			paragraphs = append(paragraphs, paragraph)
			return ast.WalkSkipChildren, nil
		case ast.KindCodeBlock, ast.KindFencedCodeBlock:
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return paragraphs
}

func (p *vocabularyParagraph) appendText(out *strings.Builder, node ast.Node, source []byte, inCode bool) {
	start := out.Len()
	var italic, code bool
	switch n := node.(type) {
	case *ast.Text:
		value := n.Value(source)
		if inCode || n.IsRaw() {
			out.Write(value)
		} else {
			out.WriteString(html.UnescapeString(string(util.UnescapePunctuations(value))))
		}
		if n.HardLineBreak() {
			out.WriteByte('\n')
		} else if n.SoftLineBreak() {
			out.WriteByte(' ')
		}
	case *ast.String:
		out.Write(n.Value)
	case *ast.AutoLink:
		out.Write(n.Label(source))
	case *ast.Image:
		return
	case *ast.CodeSpan:
		code = true
	case *ast.Emphasis:
		italic = n.Level == 1
	}
	for child := node.FirstChild(); child != nil; child = child.NextSibling() {
		p.appendText(out, child, source, inCode || code)
	}
	if code {
		p.code = append(p.code, vocabularySpan{start, out.Len()})
	}
	if italic {
		p.italic = append(p.italic, vocabularySpan{start, out.Len()})
	}
}

func vocabularySentence(paragraphs []vocabularyParagraph, word string) string {
	pattern, err := regexp.Compile("(?i)" + regexp.QuoteMeta(word))
	if err != nil {
		return ""
	}
	var first string
	for _, paragraph := range paragraphs {
		for iter := sentences.FromString(paragraph.text); iter.Next(); {
			for _, match := range pattern.FindAllStringIndex(iter.Value(), -1) {
				start, end := iter.Start()+match[0], iter.Start()+match[1]
				before, _ := utf8.DecodeLastRuneInString(paragraph.text[:start])
				after, _ := utf8.DecodeRuneInString(paragraph.text[end:])
				if vocabularyWordRune(before) || vocabularyWordRune(after) {
					continue
				}
				inCode := false
				for _, span := range paragraph.code {
					inCode = inCode || (start < span.end && end > span.start)
				}
				if inCode {
					continue
				}
				for _, span := range paragraph.italic {
					if start >= span.start && end <= span.end {
						return strings.Join(strings.Fields(iter.Value()), " ")
					}
				}
				if first == "" {
					first = strings.Join(strings.Fields(iter.Value()), " ")
				}
			}
		}
	}
	return first
}

func vocabularyWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_'
}
