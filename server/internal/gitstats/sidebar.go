package gitstats

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

type SidebarStats struct {
	Branch   string `json:"branch"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Modified int    `json:"modified"`
}

func branchLabel(repo *git.Repository, head *plumbing.Reference) string {
	if raw, err := repo.Reference(plumbing.HEAD, false); err == nil && raw.Type() == plumbing.SymbolicReference {
		return raw.Target().Short()
	}
	if head != nil {
		return head.Hash().String()[:7]
	}
	return ""
}

// Only the sidebar scans untracked files. Bound content reads, not file counts.
func (s *Stats) countUntracked(ctx context.Context, root *os.Root, tracked map[string]trackedFile) error {
	const fileLimit, perFile, byteLimit = 100, 256 << 10, 1 << 20
	filesLeft, bytesLeft := fileLimit, byteLimit
	var walk func(string, []string, []gitignore.Pattern) error
	walk = func(dir string, path []string, patterns []gitignore.Pattern) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		patterns = append(patterns, ignorePatterns(root, filepath.Join(dir, ".gitignore"), path)...)
		matcher := gitignore.NewMatcher(patterns)
		entries, err := fs.ReadDir(root.FS(), dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Name() == ".git" {
				continue
			}
			parts := append(path[:len(path):len(path)], entry.Name())
			if matcher.Match(parts, entry.IsDir()) {
				continue
			}
			name := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				if _, err := root.Lstat(filepath.Join(name, ".git")); err == nil {
					continue // Never walk into another worktree or a submodule.
				}
				if err := walk(name, parts, patterns[:len(patterns):len(patterns)]); err != nil {
					return err
				}
				continue
			}
			if tracked[name].inIndex || !(entry.Type().IsRegular() || entry.Type()&os.ModeSymlink != 0) {
				continue
			}
			s.Sidebar.Added++
			if filesLeft == 0 || bytesLeft == 0 || !entry.Type().IsRegular() {
				continue
			}
			filesLeft--
			f, size := openRegular(root, name)
			if f == nil {
				continue
			}
			text, err := io.ReadAll(io.LimitReader(f, int64(min(perFile, bytesLeft))))
			f.Close()
			bytesLeft -= len(text)
			if err != nil || bytes.IndexByte(text[:min(8000, len(text))], 0) >= 0 {
				continue
			}
			if int64(len(text)) < size {
				s.Added += bytes.Count(text, []byte{'\n'})
			} else {
				s.Added += lineCount(string(text))
			}
		}
		return nil
	}
	return walk(".", nil, ignorePatterns(root, ".git/info/exclude", nil))
}

func openRegular(root *os.Root, name string) (*os.File, int64) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, 0
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, 0
	}
	return f, info.Size()
}

func ignorePatterns(root *os.Root, name string, path []string) []gitignore.Pattern {
	f, _ := openRegular(root, name)
	if f == nil {
		return nil
	}
	defer f.Close()
	var patterns []gitignore.Pattern
	scanner := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "#") && strings.TrimSpace(line) != "" {
			patterns = append(patterns, gitignore.ParsePattern(line, path))
		}
	}
	return patterns
}
