package toolfs

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

func findFiles(parent context.Context, dir, glob string, limit int) (string, error) {
	for _, part := range strings.Split(glob, "/") {
		if _, err := path.Match(part, ""); err != nil {
			return "", fmt.Errorf("invalid find glob: %w", syscall.EINVAL)
		}
	}
	var match func(string) bool
	if strings.Contains(glob, "/") {
		pattern := gitignore.ParsePattern(glob, nil)
		match = func(name string) bool { return pattern.Match(strings.Split(name, "/"), false) != gitignore.NoMatch }
	} else {
		match = func(name string) bool {
			matched, _ := path.Match(glob, path.Base(name))
			return matched
		}
	}

	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	out := &discoveryOutput{lines: limit}
	err := walkFind(ctx, dir, func(name string) bool {
		if match(name) {
			_, _ = out.Write([]byte(displayPath(name) + "\n"))
		}
		return !out.truncated
	})
	if err := parent.Err(); err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("find timed out: %w", ctx.Err())
	}
	if err != nil {
		return "", err
	}
	return out.result("No matches."), nil
}

// Higher-priority ignore files win even when found higher in the tree.
var findIgnoreFiles = [...]string{".gitignore", ".ignore", ".rgignore"}

type findRules [len(findIgnoreFiles)][]gitignore.Pattern

func (r findRules) ignores(parts []string, isDir bool) bool {
	for i := len(r) - 1; i >= 0; i-- {
		for j := len(r[i]) - 1; j >= 0; j-- {
			if result := r[i][j].Match(parts, isDir); result != gitignore.NoMatch {
				return result == gitignore.Exclude
			}
		}
	}
	return false
}

func (r *findRules) load(ctx context.Context, i int, filename string, domain []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(filename)
	if os.IsNotExist(err) || err == nil && !info.Mode().IsRegular() {
		return nil
	}
	if err != nil {
		return err
	}
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "#") && strings.TrimSpace(line) != "" {
			// A trailing /** matches the directory's contents, not the directory itself.
			if strings.HasSuffix(strings.TrimRight(line, " "), "/**") {
				line = strings.TrimRight(line, " ") + "/*"
			}
			r[i] = append(r[i], gitignore.ParsePattern(line, domain))
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read %s: %w", filename, err)
	}
	return nil
}

func walkFind(ctx context.Context, dir string, visit func(string) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	// Like using this directory as rg's working directory, follow an explicit
	// symlink at the root, but don't follow symlinks found during traversal.
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	var domains, ancestors []string
	for current := root; ; {
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		domains = append(domains, filepath.Base(current))
		ancestors = append(ancestors, parent)
		current = parent
	}
	slices.Reverse(domains)
	slices.Reverse(ancestors)
	var rules findRules
	for depth, dir := range ancestors {
		for i, name := range findIgnoreFiles {
			if err := rules.load(ctx, i, filepath.Join(dir, name), domains[:depth]); err != nil {
				return err
			}
		}
	}

	// Report early termination separately from an error. ReadDir sorts each
	// directory, so capped output is stable across searches.
	var walk func(string, string, []string, findRules) (bool, error)
	walk = func(dir, prefix string, domain []string, rules findRules) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false, err
		}
		for _, entry := range entries {
			if i := slices.Index(findIgnoreFiles[:], entry.Name()); i >= 0 && entry.Type().IsRegular() {
				if err := rules.load(ctx, i, filepath.Join(dir, entry.Name()), domain); err != nil {
					return false, err
				}
			}
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			name := entry.Name()
			if name == ".git" || !entry.IsDir() && !entry.Type().IsRegular() {
				continue
			}
			parts := append(domain, name)
			if rules.ignores(parts, entry.IsDir()) {
				continue
			}
			rel := prefix + name
			if entry.IsDir() {
				if more, err := walk(filepath.Join(dir, name), rel+"/", parts, rules); !more || err != nil {
					return more, err
				}
			} else if !visit(rel) {
				return false, nil
			}
		}
		return true, nil
	}
	_, err = walk(root, "", domains, rules)
	return err
}
