package gitstats

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"syscall"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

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

func readWorktreeFile(ctx context.Context, repo *git.Repository, root *os.Root, name string, file trackedFile, hashBinary bool, endings *lineEndingRules) (worktreeFile, error) {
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
		hash := plumbing.ComputeHash(plumbing.BlobObject, text)
		if hash != file.before && bytes.Contains(text, []byte("\r\n")) && endings.normalize(name) {
			text = bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n"))
			hash = plumbing.ComputeHash(plumbing.BlobObject, text)
		}
		return worktreeFile{hash: hash, mode: mode, text: text}, nil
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
	var hasCRLF, trailingCR bool
	for {
		if err := ctx.Err(); err != nil {
			return worktreeFile{}, err
		}
		n, err := r.Read(buf)
		h.Write(buf[:n])
		if !binary && !hasCRLF && n > 0 {
			hasCRLF = (trailingCR && buf[0] == '\n') || bytes.Contains(buf[:n], []byte("\r\n"))
			trailingCR = buf[n-1] == '\r'
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return worktreeFile{}, err
		}
	}
	hash := h.Sum()
	if !binary && hash != file.before {
		if !hasCRLF || file.before.IsZero() || !endings.normalize(name) {
			return worktreeFile{}, errLargeText
		}
		blob, err := repo.BlobObject(file.before)
		if err != nil {
			return worktreeFile{}, err
		}
		if blob.Size >= actual.Size() || blob.Size < (actual.Size()+1)/2 {
			return worktreeFile{}, errLargeText
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return worktreeFile{}, err
		}
		if err := matchNormalizedBlob(ctx, io.LimitReader(f, actual.Size()+1), buf, blob.Size, file.before); err != nil {
			return worktreeFile{}, err
		}
		hash = file.before
	}
	return worktreeFile{hash: hash, mode: mode, binary: binary}, nil
}

// A clean normalized file may exceed the text diff limit on disk. Check it
// against HEAD's blob size and hash without loading the entire file.
func matchNormalizedBlob(ctx context.Context, r io.Reader, buf []byte, size int64, want plumbing.Hash) error {
	h := plumbing.NewHasher(plumbing.BlobObject, size)
	carry := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(r, buf[carry:])
		n += carry
		carry = 0
		done := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !done {
			return err
		}
		if !done && buf[n-1] == '\r' {
			n--
			carry = 1
		}
		chunk := buf[:n]
		if bytes.Contains(chunk, []byte("\r\n")) {
			chunk = bytes.ReplaceAll(chunk, []byte("\r\n"), []byte("\n"))
		}
		size -= int64(len(chunk))
		if size < 0 {
			return errLargeText
		}
		h.Write(chunk)
		if done {
			if size != 0 || h.Sum() != want {
				return errLargeText
			}
			return nil
		}
		if carry != 0 {
			buf[0] = '\r'
		}
	}
}
