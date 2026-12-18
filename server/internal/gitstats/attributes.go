package gitstats

import (
	"bufio"
	"io"
	"os"
	"path"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitattributes"
)

// Cache rules for just the ancestors of candidate files, not the whole worktree.
type lineEndingRules struct {
	root *os.Root
	dirs map[string][]gitattributes.MatchAttribute
}

func (r *lineEndingRules) rules(dir string) []gitattributes.MatchAttribute {
	if rules, ok := r.dirs[dir]; ok {
		return rules
	}
	var rules []gitattributes.MatchAttribute
	var domain []string
	if dir != "." {
		rules = r.rules(path.Dir(dir))
		domain = strings.Split(dir, "/")
	}
	if f, _ := openRegular(r.root, path.Join(dir, ".gitattributes")); f != nil {
		defer f.Close()
		scanner := bufio.NewScanner(io.LimitReader(f, 1<<20))
		local := rules[:len(rules):len(rules)] // Don't overwrite the parent's cached rules.
		for scanner.Scan() {
			rule, err := gitattributes.ParseAttributesLine(scanner.Text(), domain, dir == ".")
			if err == nil && rule.Pattern != nil && !strings.HasPrefix(rule.Name, "!") && !strings.HasSuffix(rule.Name, "/") {
				local = append(local, rule)
			}
		}
		rules = local
	}
	if r.dirs == nil {
		r.dirs = make(map[string][]gitattributes.MatchAttribute)
	}
	r.dirs[dir] = rules
	return rules
}

func (r *lineEndingRules) normalize(name string) bool {
	rules := r.rules(path.Dir(name))
	if len(rules) == 0 {
		return false
	}
	parts := strings.Split(name, "/")
	var text, eol gitattributes.Attribute
	var textDisabled bool
	// Apply rules in order: the last match wins independently for each attribute.
	// go-git's Matcher in v5.19.4 can let an earlier rule overwrite a later one.
	for _, rule := range rules {
		if !rule.Pattern.Match(parts) {
			continue
		}
		for _, attr := range rule.Attributes {
			switch attr.Name() {
			case "text":
				text, textDisabled = attr, attr.IsUnset()
			case "eol":
				eol = attr
			case "binary": // Git's built-in macro includes -text.
				if attr.IsSet() {
					text, textDisabled = nil, true
				}
			}
		}
	}
	if textDisabled {
		return false
	}
	if text != nil && !text.IsUnspecified() {
		return text.IsSet() // Automatic text detection is outside this reader's scope.
	}
	return eol != nil && (eol.Value() == "lf" || eol.Value() == "crlf")
}
