// Package gitstats reads a huddle's local Git worktree without changing it.
package gitstats

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/utils/diff"
	"github.com/sergi/go-diff/diffmatchpatch"
)

type Stats struct {
	Added   int           `json:"added"`
	Removed int           `json:"removed"`
	Ahead   *int          `json:"ahead"`
	Behind  *int          `json:"behind"`
	Sidebar *SidebarStats `json:"sidebar,omitempty"`
}

// Read returns nil for a directory outside a Git worktree.
func Read(ctx context.Context, cwd string) (*Stats, error) {
	return read(ctx, cwd, false)
}

// ReadSidebar also counts changed files and scans untracked files for the chat sidebar.
func ReadSidebar(ctx context.Context, cwd string) (*Stats, error) {
	return read(ctx, cwd, true)
}

func read(ctx context.Context, cwd string, sidebar bool) (*Stats, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, err
	}
	repo, err := git.PlainOpenWithOptions(path, &git.PlainOpenOptions{
		DetectDotGit: true, EnableDotGitCommonDir: true,
	})
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if closer, ok := repo.Storer.(io.Closer); ok {
		defer closer.Close()
	}
	wt, err := repo.Worktree()
	if errors.Is(err, git.ErrIsBareRepository) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(wt.Filesystem.Root())
	if err != nil {
		return nil, err
	}
	defer root.Close()

	head, err := repo.Head()
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, err
	}
	stats := &Stats{}
	if sidebar {
		stats.Sidebar = &SidebarStats{Branch: branchLabel(repo, head)}
	}
	files, err := trackedFiles(ctx, repo, head)
	if err != nil {
		return nil, err
	}
	if err := stats.countLines(ctx, repo, root, files); err != nil {
		return nil, err
	}
	if sidebar {
		if err := stats.countUntracked(ctx, root, files); err != nil {
			return nil, err
		}
	}
	if err := stats.countCommits(ctx, repo, head); err != nil {
		return nil, err
	}
	return stats, ctx.Err()
}

func (s *Stats) countLines(ctx context.Context, repo *git.Repository, root *os.Root, files map[string]trackedFile) error {
	// Pair identical additions and deletions so a pure rename adds no lines.
	type fileTotal struct{ files, lines int }
	addedFiles, removedFiles := make(map[plumbing.Hash]fileTotal), make(map[plumbing.Hash]fileTotal)
	endings := lineEndingRules{root: root}
	for name, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		after, err := readWorktreeFile(ctx, repo, root, name, file, s.Sidebar != nil, &endings)
		if err != nil {
			return err
		}
		switch {
		case after.hash == file.before:
			if s.Sidebar != nil && after.mode != file.mode && !after.hash.IsZero() {
				s.Sidebar.Modified++
			}
			continue
		case file.before.IsZero():
			lines := lineCount(string(after.text))
			s.Added += lines
			entry := addedFiles[after.hash]
			entry.files++
			entry.lines += lines
			addedFiles[after.hash] = entry
			if s.Sidebar != nil {
				s.Sidebar.Added++
			}
			continue
		case after.hash.IsZero():
			if s.Sidebar != nil {
				s.Sidebar.Removed++
			}
		default:
			if s.Sidebar != nil {
				s.Sidebar.Modified++
			}
			if after.binary {
				continue
			}
		}
		before, binary, err := blobText(repo, file.before)
		if err != nil {
			return err
		}
		if after.hash.IsZero() {
			lines := lineCount(string(before))
			s.Removed += lines
			entry := removedFiles[file.before]
			entry.files++
			entry.lines += lines
			removedFiles[file.before] = entry
			continue
		}
		if binary {
			continue
		}

		// go-git returns an approximate diff if it times out. Don't publish
		// approximate counts when the request runs out of time.
		deadline, hasDeadline := ctx.Deadline()
		timeout := time.Second
		if hasDeadline {
			timeout = min(timeout, time.Until(deadline))
		}
		if timeout <= 0 {
			return context.DeadlineExceeded
		}
		start := time.Now()
		changes := diff.DoWithTimeout(string(before), string(after.text), timeout)
		if time.Since(start) >= timeout {
			return context.DeadlineExceeded
		}
		for _, change := range changes {
			switch change.Type {
			case diffmatchpatch.DiffInsert:
				s.Added += lineCount(change.Text)
			case diffmatchpatch.DiffDelete:
				s.Removed += lineCount(change.Text)
			}
		}
	}
	for hash, added := range addedFiles {
		removed := removedFiles[hash]
		renameLines := min(added.lines, removed.lines)
		s.Added -= renameLines
		s.Removed -= renameLines
		if s.Sidebar != nil {
			renames := min(added.files, removed.files)
			s.Sidebar.Added -= renames
			s.Sidebar.Removed -= renames
			s.Sidebar.Modified += renames
		}
	}
	return nil
}

func lineCount(text string) int {
	n := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		n++
	}
	return n
}
