package toolfs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"

	"github.com/dector/pwk/server/internal/jsbridge"
)

const moeToolChunk = 64 << 10

var errMoeToolUnsupported = errors.New("unsupported file operation")

// FS is trusted-local, like the Bun worker: cwd is a path-resolution
// base, not an access boundary. One instance owns all open handles for a guest
// runtime. It does not own any provider config or launch any subprocesses.
type FS struct {
	mu      sync.Mutex
	closed  bool
	next    uint64
	handles map[string]*os.File
}

func New() *FS { return &FS{handles: make(map[string]*os.File)} }

// Native binds hostToolFS(cwd, op, target, arg), returning a Promise for JSON
// {value} or {code,message}. target is a path, JSON path array (join), or
// handle (reader_info/read/write/close). arg is empty except for open_read
// ("text" or "binary"), read ("offset:length" or "next:length", length <= 64 KiB),
// and write (base64, decoded length <= 64 KiB). read returns base64 bytes.
// Run Close at guest teardown even if no JS finally blocks can run.
func (f *FS) Native(ctx context.Context, loop *eventloop.Loop) moejs.NativeFunc {
	return jsbridge.StringArgs(4, func(a []string) (moejs.Value, error) {
		promise, settle := loop.NewPromise()
		go func() {
			reply := f.call(ctx, a[0], a[1], a[2], a[3])
			settle(func(*moejs.Runtime) (moejs.Value, error) { return moejs.String(reply), nil })
		}()
		return promise, nil
	})
}

func (f *FS) Close() {
	f.mu.Lock()
	f.closed = true
	handles := f.handles
	f.handles = nil
	f.mu.Unlock()
	for _, file := range handles {
		_ = file.Close()
	}
}

func (f *FS) keep(ctx context.Context, file *os.File) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || ctx.Err() != nil {
		_ = file.Close()
		return "", context.Canceled
	}
	f.next++
	id := strconv.FormatUint(f.next, 10)
	f.handles[id] = file
	return id, nil
}

func (f *FS) handle(id string, remove bool) *os.File {
	f.mu.Lock()
	defer f.mu.Unlock()
	file := f.handles[id]
	if remove {
		delete(f.handles, id)
	}
	return file
}

func moeToolHome() string {
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// Match NodeExecutionEnv's lexical resolve before touching the filesystem.
// In particular, do not realpath a write: the OS follows links when it opens
// the destination, including a dangling final link with a creatable target.
func moeToolPath(cwd, path string) (string, error) {
	switch {
	case path == "~":
		path = moeToolHome()
	case strings.HasPrefix(path, "~/"), runtime.GOOS == "windows" && strings.HasPrefix(path, `~\`):
		path = filepath.Join(moeToolHome(), path[2:])
	case strings.HasPrefix(path, "file://"):
		if local, ok := moeToolFileURL(path); ok {
			path = local
		}
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if runtime.GOOS == "windows" {
		// filepath.Join does not implement Windows' drive-relative resolution.
		vol := filepath.VolumeName(path)
		baseVol := filepath.VolumeName(cwd)
		tail := path[len(vol):]
		if len(tail) > 0 && os.IsPathSeparator(tail[0]) {
			return filepath.Clean(baseVol + tail), nil
		}
		if vol != "" {
			if !strings.EqualFold(vol, baseVol) {
				return filepath.Abs(path)
			}
			path = tail
		}
	}
	return filepath.Abs(filepath.Join(cwd, path))
}

func moeToolFileURL(path string) (string, bool) {
	u, err := url.Parse(path)
	if err != nil || u.Opaque != "" || u.User != nil || u.Host != u.Hostname() {
		return "", false
	}
	escaped := strings.ToLower(u.EscapedPath())
	if strings.Contains(escaped, "%2f") || (runtime.GOOS == "windows" && strings.Contains(escaped, "%5c")) {
		return "", false
	}
	p := u.Path
	if p == "" {
		p = "/"
	}
	if runtime.GOOS == "windows" {
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return `\\` + u.Host + filepath.FromSlash(p), true
		}
		p = filepath.FromSlash(strings.TrimPrefix(p, "/"))
		return p, filepath.IsAbs(p)
	}
	return p, u.Host == "" || strings.EqualFold(u.Host, "localhost")
}

type moeToolInfo struct {
	Name    string  `json:"name"`
	Path    string  `json:"path"`
	Kind    string  `json:"kind"`
	Size    int64   `json:"size"`
	MtimeMS float64 `json:"mtimeMs"`
}

func moeToolFileInfo(path string, st os.FileInfo) (moeToolInfo, error) {
	var kind string
	switch {
	case st.Mode().IsRegular():
		kind = "file"
	case st.IsDir():
		kind = "directory"
	case st.Mode()&os.ModeSymlink != 0:
		kind = "symlink"
	default:
		return moeToolInfo{}, syscall.EINVAL
	}
	t := st.ModTime()
	return moeToolInfo{filepath.Base(path), path, kind, st.Size(), float64(t.Unix())*1000 + float64(t.Nanosecond())/1e6}, nil
}

func (f *FS) operate(ctx context.Context, cwd, op, target, arg string) (any, error) {
	// Close must still work when a request or its owner has been canceled.
	if op == "close" {
		if file := f.handle(target, true); file != nil {
			return nil, file.Close()
		}
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	closed := f.closed
	f.mu.Unlock()
	if closed {
		return nil, context.Canceled
	}
	switch op {
	case "reader_info", "read", "write":
		file := f.handle(target, false)
		if file == nil {
			return nil, fmt.Errorf("file handle is closed: %w", syscall.EINVAL)
		}
		switch op {
		case "reader_info":
			st, err := file.Stat()
			if err != nil {
				return nil, err
			}
			return moeToolFileInfo(file.Name(), st)
		case "read":
			off, size, ok := strings.Cut(arg, ":")
			offset, e1 := strconv.ParseUint(off, 10, 53)
			length, e2 := strconv.ParseUint(size, 10, 32)
			if !ok || (off != "next" && e1 != nil) || e2 != nil || length > moeToolChunk {
				return nil, syscall.EINVAL
			}
			data := make([]byte, int(length))
			var n int
			var err error
			if off == "next" {
				n, err = file.Read(data)
			} else {
				n, err = file.ReadAt(data, int64(offset))
			}
			if err != nil && err != io.EOF {
				return nil, err
			}
			return data[:n], nil // JSON encodes []byte as base64.
		case "write":
			if len(arg) > base64.StdEncoding.EncodedLen(moeToolChunk) {
				return nil, syscall.EINVAL
			}
			data, err := base64.StdEncoding.DecodeString(arg)
			if err != nil || len(data) > moeToolChunk {
				return nil, syscall.EINVAL
			}
			_, err = file.Write(data)
			return nil, err
		}
	case "join":
		var parts []string
		if err := json.Unmarshal([]byte(target), &parts); err != nil {
			return nil, syscall.EINVAL
		}
		return filepath.Clean(filepath.Join(parts...)), nil
	}
	path, err := moeToolPath(cwd, target)
	if err != nil {
		return nil, err
	}
	switch op {
	case "absolute":
		return path, nil
	case "canonical":
		return filepath.EvalSymlinks(path)
	case "grep", "find", "ls":
		return discover(ctx, op, path, arg)
	case "info", "exists":
		st, err := os.Lstat(path)
		if op == "exists" && errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return nil, err
		}
		info, err := moeToolFileInfo(path, st)
		if op == "exists" {
			return err == nil, err
		}
		return info, err
	case "open_read":
		if arg != "binary" && arg != "text" {
			return nil, syscall.EINVAL
		}
		if arg == "binary" {
			// Node's binary reader rejects non-regular files (and opens with
			// O_NONBLOCK on Unix). Checking first avoids blocking on a FIFO
			// without platform-specific flags, except in a replacement race.
			if err := moeToolRegular(os.Stat(path)); err != nil {
				return nil, err
			}
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		if arg == "binary" {
			err = moeToolRegular(file.Stat())
		} else {
			st, statErr := file.Stat()
			err = statErr
			if err == nil && st.IsDir() {
				err = syscall.EISDIR
			}
		}
		if err != nil {
			_ = file.Close()
			return nil, err
		}
		return f.keep(ctx, file)
	case "open_write":
		if err := os.MkdirAll(filepath.Dir(path), 0777); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0666)
		if err != nil {
			return nil, err
		}
		return f.keep(ctx, file)
	default:
		return nil, errMoeToolUnsupported
	}
}

func moeToolRegular(st os.FileInfo, err error) error {
	if err != nil {
		return err
	}
	if st.IsDir() {
		return syscall.EISDIR
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %w", syscall.EINVAL)
	}
	return nil
}

func (f *FS) call(ctx context.Context, cwd, op, target, arg string) string {
	value, err := f.operate(ctx, cwd, op, target, arg)
	if err == nil {
		var data []byte
		data, err = json.Marshal(struct {
			Value any `json:"value"`
		}{value})
		if err == nil {
			return string(data)
		}
	}
	code := "unknown"
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		code = "aborted"
	case errors.Is(err, os.ErrNotExist):
		code = "not_found"
	case errors.Is(err, syscall.ENOTDIR):
		code = "not_directory"
	case errors.Is(err, syscall.EISDIR):
		code = "is_directory"
	case errors.Is(err, os.ErrPermission):
		code = "permission_denied"
	case errors.Is(err, syscall.EINVAL), errors.Is(err, os.ErrInvalid):
		code = "invalid"
	case errors.Is(err, errMoeToolUnsupported):
		code = "not_supported"
	}
	data, _ := json.Marshal(map[string]string{"code": code, "message": err.Error()})
	return string(data)
}
