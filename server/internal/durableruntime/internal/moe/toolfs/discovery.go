package toolfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const discoveryMaxBytes = 48 << 10

type discoveryOptions struct {
	Pattern    string `json:"pattern"`
	Glob       string `json:"glob"`
	IgnoreCase bool   `json:"ignoreCase"`
	Literal    bool   `json:"literal"`
	Context    int    `json:"context"`
	Limit      *int   `json:"limit"`
}

func discover(ctx context.Context, op, path, input string) (string, error) {
	var options discoveryOptions
	if len(input) > 16<<10 || json.Unmarshal([]byte(input), &options) != nil || options.Context < 0 || options.Context > 20 {
		return "", syscall.EINVAL
	}
	limit := 1000
	if op == "grep" {
		limit = 100
	}
	if options.Limit != nil {
		limit = *options.Limit
	}
	if limit < 1 || limit > 2000 || (op != "ls" && options.Pattern == "") {
		return "", syscall.EINVAL
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() && op != "grep" {
		return "", syscall.ENOTDIR
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", syscall.EINVAL
	}
	if op == "ls" {
		return listDirectory(path, limit)
	}
	if op == "find" {
		return findFiles(ctx, path, options.Pattern, limit)
	}
	return ripgrep(ctx, path, info.IsDir(), options, limit)
}

func listDirectory(path string, limit int) (string, error) {
	dir, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(limit + 1)
	if err != nil && err != io.EOF {
		return "", err
	}
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		lines = append(lines, name)
	}
	slices.Sort(lines)
	out := discoveryOutput{lines: limit}
	for _, line := range lines {
		_, _ = out.Write([]byte(displayPath(line) + "\n"))
		if out.truncated {
			break
		}
	}
	return out.result("No entries."), nil
}

func ripgrep(parent context.Context, path string, directory bool, options discoveryOptions, limit int) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	args := []string{"--no-config", "--color=never", "--no-require-git", "--hidden"}
	args = append(args, "--no-heading", "--with-filename", "--line-number", "--max-columns=500", "--max-columns-preview", "--regexp="+options.Pattern)
	if options.Glob != "" {
		args = append(args, "--glob="+options.Glob)
	}
	if options.Literal {
		args = append(args, "--fixed-strings")
	}
	if options.IgnoreCase {
		args = append(args, "--ignore-case")
	}
	if options.Context > 0 {
		args = append(args, "--context="+strconv.Itoa(options.Context))
	}
	// Never let model input become a shell command or a ripgrep option.
	// Exclude Git metadata even if the user's glob would include it.
	workDir, target := path, "."
	if !directory {
		workDir, target = filepath.Dir(path), filepath.Base(path)
		if target == "-" { // rg interprets a bare hyphen as stdin even after --.
			target = "." + string(filepath.Separator) + target
		}
	}
	args = append(args, "--glob=!.git", "--", target)
	cmd := exec.CommandContext(ctx, "rg", args...)
	cmd.Dir = workDir
	out := &discoveryOutput{lines: limit, stop: cancel}
	stderr := &discoveryOutput{lines: 10}
	cmd.Stdout, cmd.Stderr = out, stderr
	err := cmd.Run()
	if parent.Err() != nil {
		return "", parent.Err()
	}
	if out.truncated {
		return out.result("No matches."), nil
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("grep timed out: %w", ctx.Err())
	}
	var exit *exec.ExitError
	switch {
	case err == nil, errors.As(err, &exit) && exit.ExitCode() == 1:
		return out.result("No matches."), nil
	case errors.Is(err, exec.ErrNotFound):
		return "", fmt.Errorf("grep requires ripgrep (rg) on the PWK server's PATH")
	default:
		detail := strings.TrimSpace(stderr.buf.String())
		if detail != "" {
			return "", fmt.Errorf("grep: %s", detail)
		}
		return "", fmt.Errorf("grep failed: %w", err)
	}
}

func displayPath(path string) string {
	if strings.ContainsAny(path, "\n\r\t") {
		return strconv.Quote(path)
	}
	return path
}

// Stop a search once we have evidence that more than the displayed output
// exists. Bound memory independently of the size and number of matches.
type discoveryOutput struct {
	buf       bytes.Buffer
	lines     int
	stop      func()
	truncated bool
}

func (o *discoveryOutput) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0 && !o.truncated; {
		line, tail := rest, []byte(nil)
		end := bytes.IndexByte(rest, '\n')
		if end >= 0 {
			line, tail = rest[:end+1], rest[end+1:]
		}
		if o.lines == 0 || len(line) > discoveryMaxBytes-o.buf.Len() {
			o.truncated = true
			if o.stop != nil {
				o.stop()
			}
			break
		}
		o.buf.Write(line)
		if end >= 0 {
			o.lines--
		}
		rest = tail
	}
	return len(p), nil
}

func (o *discoveryOutput) result(empty string) string {
	text := strings.TrimRight(o.buf.String(), "\n")
	if o.truncated {
		return strings.TrimPrefix(text+"\n[Output truncated; narrow the path or pattern.]", "\n")
	}
	if text == "" {
		return empty
	}
	return text
}
