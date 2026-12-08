// Package gitstats reads a session's local Git worktree without changing it.
package gitstats

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/utils/diff"
	"github.com/sergi/go-diff/diffmatchpatch"
)

type Stats struct {
	Added   int  `json:"added"`
	Removed int  `json:"removed"`
	Ahead   *int `json:"ahead"`
	Behind  *int `json:"behind"`
}

// Read returns nil for a directory outside a Git worktree.
func Read(ctx context.Context, cwd string) (*Stats, error) {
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
	if err := stats.countLines(ctx, repo, root, head); err != nil {
		return nil, err
	}
	if err := stats.countCommits(ctx, repo, head); err != nil {
		return nil, err
	}
	return stats, ctx.Err()
}

type trackedFile struct {
	before  plumbing.Hash
	inIndex bool
	// For sparse checkouts, an absent skip-worktree path still has its index content.
	sparse plumbing.Hash
}

func trackedFiles(ctx context.Context, repo *git.Repository, head *plumbing.Reference) (map[string]trackedFile, error) {
	files := make(map[string]trackedFile)
	if head != nil {
		commit, err := repo.CommitObject(head.Hash())
		if err != nil {
			return nil, err
		}
		tree, err := commit.Tree()
		if err != nil {
			return nil, err
		}
		walk := object.NewTreeWalker(tree, true, nil)
		defer walk.Close()
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			name, entry, err := walk.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if entry.Mode.IsFile() {
				files[name] = trackedFile{before: entry.Hash}
			}
		}
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, err
	}
	// Use the index for membership, not as the diff baseline. This counts a
	// path changed both in the index and on disk only once, against HEAD.
	for _, entry := range idx.Entries {
		if entry.Mode.IsFile() {
			file := files[entry.Name]
			file.inIndex = true
			if entry.SkipWorktree {
				file.sparse = entry.Hash
			}
			files[entry.Name] = file
		}
	}
	return files, nil
}

func (s *Stats) countLines(ctx context.Context, repo *git.Repository, root *os.Root, head *plumbing.Reference) error {
	files, err := trackedFiles(ctx, repo, head)
	if err != nil {
		return err
	}
	// Pair identical additions and deletions so a pure rename adds no lines.
	addedFiles, removedFiles := make(map[plumbing.Hash]int), make(map[plumbing.Hash]int)
	for name, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		after, skip, err := worktreeText(ctx, repo, root, name, file)
		if err != nil {
			return err
		}
		if skip || (file.before.IsZero() && len(after) == 0) {
			continue
		}
		afterHash := plumbing.ComputeHash(plumbing.BlobObject, after)
		if afterHash == file.before {
			continue
		}
		if file.before.IsZero() {
			lines := lineCount(string(after))
			s.Added += lines
			addedFiles[afterHash] += lines
			continue
		}
		before, binary, err := blobText(repo, file.before)
		if err != nil {
			return err
		}
		if binary {
			continue
		}
		if after == nil {
			lines := lineCount(string(before))
			s.Removed += lines
			removedFiles[file.before] += lines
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
		changes := diff.DoWithTimeout(string(before), string(after), timeout)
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
	for hash, lines := range addedFiles {
		renameLines := min(lines, removedFiles[hash])
		s.Added -= renameLines
		s.Removed -= renameLines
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

var errLargeText = errors.New("changed Git text file exceeds stats size limit")

// readText checks the same initial byte range as Git for NULs before reading
// the rest. The limit bounds memory used by the line diff on large text files.
func readText(r io.Reader) (text []byte, binary bool, err error) {
	const sniffSize = 8000
	const maxTextSize = 4 << 20
	buf := bufio.NewReaderSize(r, sniffSize)
	prefix, err := buf.Peek(sniffSize)
	if err != nil && err != io.EOF {
		return nil, false, err
	}
	if bytes.IndexByte(prefix, 0) >= 0 {
		return nil, true, nil
	}
	text, err = io.ReadAll(io.LimitReader(buf, maxTextSize+1))
	if err == nil && len(text) > maxTextSize {
		return nil, false, errLargeText
	}
	return text, false, err
}

func blobText(repo *git.Repository, hash plumbing.Hash) ([]byte, bool, error) {
	if hash.IsZero() {
		return nil, false, nil
	}
	blob, err := repo.BlobObject(hash)
	if err != nil {
		return nil, false, err
	}
	r, err := blob.Reader()
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	return readText(r)
}

// The bool reports whether this path can be skipped (unchanged or binary).
func worktreeText(ctx context.Context, repo *git.Repository, root *os.Root, name string, file trackedFile) ([]byte, bool, error) {
	if !file.inIndex {
		// A path removed from the index is deleted even if an untracked
		// replacement exists on disk at the same path.
		return nil, false, nil
	}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		if !file.sparse.IsZero() {
			if file.sparse == file.before {
				return nil, true, nil
			}
			return blobText(repo, file.sparse)
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := root.Readlink(name)
		return []byte(target), false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	text, binary, err := readText(f)
	if !errors.Is(err, errLargeText) || file.before.IsZero() {
		return text, binary, err
	}
	// A large but unchanged file shouldn't hide the badge. Hash it without
	// holding its contents in memory. Large changed text has no line count.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	h := plumbing.NewHasher(plumbing.BlobObject, info.Size())
	r := io.LimitReader(f, info.Size()+1)
	buf := make([]byte, 32<<10)
	var n int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		read, err := r.Read(buf)
		h.Write(buf[:read])
		n += int64(read)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, err
		}
	}
	if n == info.Size() && h.Sum() == file.before {
		return nil, true, nil
	}
	return nil, false, errLargeText
}
