package toolfs

import (
	"slices"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// Avoid reparsing the most common basename rules for every path. Keep go-git
// for path globs, escapes, character classes, and multiple wildcards.
func compileFindIgnore(line string, domain []string) gitignore.Pattern {
	name, negated := strings.CutPrefix(line, "!")
	name, dirOnly := strings.CutSuffix(strings.TrimRight(name, " "), "/")
	prefix, suffix, star := strings.Cut(name, "*")
	if name == "" || strings.ContainsAny(name, "/\\[?") || strings.Contains(suffix, "*") {
		return gitignore.ParsePattern(line, domain)
	}
	decision := gitignore.Exclude
	if negated {
		decision = gitignore.Include
	}
	return &findBasenameRule{
		domain: slices.Clone(domain), prefix: prefix, suffix: suffix,
		star: star, dirOnly: dirOnly, decision: decision,
	}
}

type findBasenameRule struct {
	domain   []string
	prefix   string
	suffix   string
	star     bool
	dirOnly  bool
	decision gitignore.MatchResult
}

func (r *findBasenameRule) Match(parts []string, isDir bool) gitignore.MatchResult {
	if len(parts) <= len(r.domain) || !slices.Equal(parts[:len(r.domain)], r.domain) {
		return gitignore.NoMatch
	}
	names := parts[len(r.domain):]
	if r.dirOnly && !isDir {
		names = names[:len(names)-1]
	}
	if r.star {
		minLen := len(r.prefix) + len(r.suffix)
		for _, name := range names {
			if len(name) >= minLen && strings.HasPrefix(name, r.prefix) && strings.HasSuffix(name, r.suffix) {
				return r.decision
			}
		}
	} else {
		for _, name := range names {
			if name == r.prefix {
				return r.decision
			}
		}
	}
	return gitignore.NoMatch
}
