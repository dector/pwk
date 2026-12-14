package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func currentRepoRoot() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return ""
	}
	root := strings.TrimSuffix(string(out), "\n")
	if !filepath.IsAbs(root) {
		return ""
	}
	return filepath.Clean(root)
}

func (m model) inRepoView() bool {
	return m.repoRoot != "" && !m.showAllRepos && !m.showCompleted
}

func (m model) includesRepoHuddle(h huddle) bool {
	return !m.inRepoView() || huddleInRepo(h, m.repoRoot)
}

func huddleInRepo(h huddle, root string) bool {
	return directoryInRepo(h.CWD, root)
}

func directoryInRepo(cwd, root string) bool {
	// CWD is a server-side path, so compare paths without opening it locally.
	if root == "" || !filepath.IsAbs(cwd) {
		return false
	}
	rel, err := filepath.Rel(root, cwd)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
