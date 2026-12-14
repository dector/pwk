package toolfs

import (
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

func TestCompileFindIgnoreParity(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		fast    bool
	}{
		{"cache", true}, {"cache/", true}, {"!cache/   ", true},
		{"*.log", true}, {"!keep*.log", true}, {"temp*", true},
		{"a*a", true}, {"*", true}, {"*/", true}, {"café*.log", true},
		{"/cache", false}, {"sub/cache", false}, {"a**a", false},
		{"keep?.log", false}, {"[ab].log", false}, {`\!cache`, false},
		{`cache\ `, false},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			for _, domain := range [][]string{nil, {"project"}} {
				got := compileFindIgnore(tc.pattern, domain)
				if _, fast := got.(*findBasenameRule); fast != tc.fast {
					t.Fatalf("uses fast path: %t; want %t", fast, tc.fast)
				}
				want := gitignore.ParsePattern(tc.pattern, domain)
				for _, name := range []string{
					"cache", "cache ", "cache/cache", "cache/file.txt", "sub/cache", "sub/cache/item",
					"!cache", ".log", "keep.log", "keep1.log", "log/.log/child", "a.log", "b.log",
					"temp", "temp1", "a", "aa", "aba", "ab", "readme", "café.log", "café-☕.log",
				} {
					for _, prefix := range []string{"", "project/", "other/"} {
						parts := strings.Split(prefix+name, "/")
						for _, dir := range []bool{false, true} {
							if actual, expected := got.Match(parts, dir), want.Match(parts, dir); actual != expected {
								t.Errorf("domain=%v path=%q isDir=%t: got %v, want %v", domain, prefix+name, dir, actual, expected)
							}
						}
					}
				}
			}
		})
	}
}
