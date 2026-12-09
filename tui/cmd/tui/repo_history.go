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
	return m.repoRoot != "" && !m.showAllRepos && !m.showArchived && !m.showCompleted
}

func (m model) includesHuddle(h huddle) bool {
	if !m.inRepoView() {
		return true
	}
	// CWD is a server-side path, so compare paths without opening it locally.
	if !filepath.IsAbs(h.CWD) {
		return false
	}
	rel, err := filepath.Rel(m.repoRoot, h.CWD)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
