package toolfs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDiscoverList(t *testing.T) {
	dir := t.TempDir()
	if got, err := discover(t.Context(), "ls", dir, `{}`); err != nil || got != "No entries." {
		t.Fatalf("empty ls: %q, %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := discover(t.Context(), "ls", dir, `{}`); err != nil || got != ".hidden\nsub/" {
		t.Fatalf("ls: %q, %v", got, err)
	}
	if got, err := discover(t.Context(), "ls", dir, `{"limit":1}`); err != nil || !strings.Contains(got, "[Output truncated;") {
		t.Fatalf("limited ls: %q, %v", got, err)
	}
}

func TestDiscoverGrep(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep is required")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		".gitignore": "ignored.txt\n", "kept.txt": "first\n--no-ignore\nagain --no-ignore\n",
		"ignored.txt": "--no-ignore\n", "other.md": "unrelated\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ input, want string }{
		{`{"pattern":"--no-ignore","literal":true}`, "./kept.txt:2:--no-ignore\n./kept.txt:3:again --no-ignore"},
		{`{"pattern":"--no-ignore","literal":true,"limit":1}`, "./kept.txt:2:--no-ignore\n[Output truncated; narrow the path or pattern.]"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := discover(t.Context(), "grep", dir, tc.input)
			// ripgrep may use platform-specific path separators.
			if err != nil || filepath.ToSlash(got) != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestDiscoverFind(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // find does not need rg (or any other executable).
	parent := t.TempDir()
	dir := filepath.Join(parent, "search")
	for name, text := range map[string]string{
		".gitignore":                     "/search/parent.txt\n",
		"search/.gitignore":              "*.tmp\nblocked/\ncache/**\n!cache/keep.txt\n",
		"search/.ignore":                 "*.skip\n",
		"search/.rgignore":               "!allowed.skip\n",
		"search/.git/hidden.txt":         "",
		"search/.hidden.txt":             "",
		"search/allowed.skip":            "",
		"search/blocked/.gitignore":      "!inside.txt\n",
		"search/blocked/inside.txt":      "",
		"search/cache/drop.txt":          "",
		"search/cache/keep.txt":          "",
		"search/folder/.gitignore":       "!keep.tmp\n/local.txt\n!blocked.skip\n",
		"search/folder/blocked.skip":     "",
		"search/folder/drop.tmp":         "",
		"search/folder/keep.tmp":         "",
		"search/folder/local.txt":        "",
		"search/folder/nested/local.txt": "",
		"search/local.txt":               "",
		"search/parent.txt":              "",
	} {
		file := filepath.Join(parent, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ input, want string }{
		{`{"pattern":"*.txt"}`, ".hidden.txt\ncache/keep.txt\nfolder/nested/local.txt\nlocal.txt"},
		{`{"pattern":"folder/**/*.txt"}`, "folder/nested/local.txt"},
		{`{"pattern":"*.tmp"}`, "folder/keep.tmp"},
		{`{"pattern":"*.skip"}`, "allowed.skip"},
		{`{"pattern":"*.go"}`, "No matches."},
		{`{"pattern":"*.tmp","limit":1}`, "folder/keep.tmp"},
		{`{"pattern":"*.txt","limit":1}`, ".hidden.txt\n[Output truncated; narrow the path or pattern.]"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got, err := discover(t.Context(), "find", dir, tc.input); err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	if _, err := discover(t.Context(), "find", dir, `{"pattern":"folder/["}`); !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("invalid glob: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := discover(ctx, "find", dir, `{"pattern":"*.txt"}`); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled find: %v", err)
	}
}

func TestDiscoverFindSymlinks(t *testing.T) {
	root := t.TempDir()
	dir, target := filepath.Join(root, "search"), filepath.Join(root, "target")
	for _, name := range []string{dir, target} {
		if err := os.Mkdir(name, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(name, "actual.txt"), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "linked-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(target, "actual.txt"), filepath.Join(dir, "linked-file.txt")); err != nil {
		t.Fatal(err)
	}
	if got, err := discover(t.Context(), "find", link, `{"pattern":"*.txt"}`); err != nil || got != "actual.txt" {
		t.Fatalf("find through root symlink: %q, %v", got, err)
	}
}
