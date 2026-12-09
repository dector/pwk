// Package gitstats reads a huddle's local Git worktree without changing it.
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
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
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
	mode    filemode.FileMode
	inIndex bool
	// For sparse checkouts, an absent skip-worktree path still has its index content.
	sparse     plumbing.Hash
	sparseMode filemode.FileMode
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
				files[name] = trackedFile{before: entry.Hash, mode: entry.Mode}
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
				file.sparse, file.sparseMode = entry.Hash, entry.Mode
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
	type fileTotal struct{ files, lines int }
	addedFiles, removedFiles := make(map[plumbing.Hash]fileTotal), make(map[plumbing.Hash]fileTotal)
	for name, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		after, err := readWorktreeFile(ctx, repo, root, name, file, s.Sidebar != nil)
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
	if s.Sidebar != nil {
		return s.countUntracked(ctx, root, files)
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

type worktreeFile struct {
	hash   plumbing.Hash
	mode   filemode.FileMode
	text   []byte
	binary bool
}

func readWorktreeFile(ctx context.Context, repo *git.Repository, root *os.Root, name string, file trackedFile, hashBinary bool) (worktreeFile, error) {
	if !file.inIndex {
		// An untracked replacement for a staged deletion doesn't affect the tracked diff.
		return worktreeFile{}, nil
	}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		if !file.sparse.IsZero() {
			result := worktreeFile{hash: file.sparse, mode: file.sparseMode}
			if file.sparse != file.before {
				result.text, result.binary, err = blobText(repo, file.sparse)
				return result, err
			}
			return result, nil
		}
		return worktreeFile{}, nil
	}
	if err != nil {
		return worktreeFile{}, err
	}
	mode, err := filemode.NewFromOSFileMode(info.Mode())
	if err != nil || !mode.IsFile() {
		return worktreeFile{}, nil
	}
	if mode == filemode.Symlink {
		target, err := root.Readlink(name)
		text := []byte(target)
		return worktreeFile{hash: plumbing.ComputeHash(plumbing.BlobObject, text), mode: mode, text: text}, err
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return worktreeFile{}, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return worktreeFile{}, err
	}
	if !actual.Mode().IsRegular() {
		return worktreeFile{}, nil
	}
	text, binary, err := readText(f)
	if binary && !hashBinary {
		return worktreeFile{hash: file.before}, nil // The list badge ignores binary contents.
	}
	if err == nil && !binary {
		return worktreeFile{hash: plumbing.ComputeHash(plumbing.BlobObject, text), mode: mode, text: text}, nil
	}
	if !binary && !errors.Is(err, errLargeText) {
		return worktreeFile{}, err
	}
	// Hash binary and oversized blobs without holding them in memory.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return worktreeFile{}, err
	}
	h := plumbing.NewHasher(plumbing.BlobObject, actual.Size())
	r := io.LimitReader(f, actual.Size()+1)
	buf := make([]byte, 32<<10)
	for {
		if err := ctx.Err(); err != nil {
			return worktreeFile{}, err
		}
		n, err := r.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return worktreeFile{}, err
		}
	}
	hash := h.Sum()
	if !binary && hash != file.before {
		return worktreeFile{}, errLargeText
	}
	return worktreeFile{hash: hash, mode: mode, binary: binary}, nil
}
