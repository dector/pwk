package gitstats

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Use Git to build real repository layouts. Stats are always read by go-git.
func gitFixture(t *testing.T) (string, func(string, ...string) string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is needed to create test fixtures")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), git, append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	root := t.TempDir()
	run(root, "init", "-b", "main")
	return root, run
}

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func snapshot(t *testing.T, dir string) *Stats {
	t.Helper()
	s, err := Read(t.Context(), dir)
	if err != nil || s == nil {
		t.Fatalf("Read: got %+v, %v", s, err)
	}
	return s
}

func TestNetWorktreeLines(t *testing.T) {
	root, git := gitFixture(t)
	put(t, root, "a.txt", "same\nold\n")
	put(t, root, "reverted.txt", "original\n")
	put(t, root, "removed.txt", "delete me")
	put(t, root, "renamed.txt", "same content after rename\n")
	put(t, root, "binary.dat", "\x00before")
	git(root, "add", ".")
	git(root, "commit", "-m", "initial")

	put(t, root, "a.txt", "same\nstaged\n")
	put(t, root, "reverted.txt", "staged\n")
	put(t, root, "new.txt", "staged\n")
	git(root, "add", "a.txt", "reverted.txt", "new.txt")
	put(t, root, "a.txt", "same\nnew\nmore")
	put(t, root, "reverted.txt", "original\n")
	put(t, root, "new.txt", "staged then edited\n")
	git(root, "rm", "removed.txt")
	git(root, "mv", "renamed.txt", "now-here.txt")
	put(t, root, "removed.txt", "now untracked\n")
	put(t, root, "binary.dat", "\x00after\n")
	put(t, root, "untracked.txt", "ignore me\n")
	nested := filepath.Join(root, "subdir")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, nested)
	if s.Added != 3 || s.Removed != 2 || s.Ahead != nil || s.Behind != nil {
		t.Fatalf("unexpected line stats from a nested cwd: %+v", s)
	}
}

func TestDivergenceUsesLocalTrackingRef(t *testing.T) {
	root, git := gitFixture(t)
	commit := func(message string) { git(root, "commit", "--allow-empty", "-m", message) }
	commit("base")
	git(root, "remote", "add", "custom", "https://example.invalid/repo")
	git(root, "config", "remote.custom.fetch", "+refs/heads/*:refs/remotes/tracking/*")
	git(root, "config", "branch.main.remote", "custom")
	git(root, "config", "branch.main.merge", "refs/heads/another")
	if s := snapshot(t, root); s.Ahead != nil || s.Behind != nil {
		t.Fatalf("missing tracking ref should not imply zero divergence: %+v", s)
	}
	git(root, "update-ref", "refs/remotes/tracking/another", "HEAD")
	if s := snapshot(t, root); s.Ahead == nil || *s.Ahead != 0 || s.Behind == nil || *s.Behind != 0 {
		t.Fatalf("equal refs should have known zero divergence: %+v", s)
	}
	git(root, "switch", "-c", "remote-side")
	commit("remote only")
	git(root, "update-ref", "refs/remotes/tracking/another", "HEAD")
	git(root, "switch", "main")
	git(root, "switch", "-c", "topic")
	commit("topic only")
	git(root, "switch", "main")
	commit("local only")
	git(root, "merge", "--no-edit", "topic")
	s := snapshot(t, root)
	if s.Ahead == nil || *s.Ahead != 3 || s.Behind == nil || *s.Behind != 1 {
		t.Fatalf("want three local and one upstream commit, got %+v", s)
	}
	git(root, "switch", "--detach")
	if s := snapshot(t, root); s.Ahead != nil || s.Behind != nil {
		t.Fatalf("detached HEAD should omit divergence: %+v", s)
	}
}

func TestLinkedWorktreeAndEmptyRepository(t *testing.T) {
	root, git := gitFixture(t)
	put(t, root, "tracked.txt", "first\n")
	git(root, "add", "tracked.txt")
	if s := snapshot(t, root); s.Added != 1 || s.Removed != 0 || s.Ahead != nil || s.Behind != nil {
		t.Fatalf("incorrect unborn HEAD stats: %+v", s)
	}
	git(root, "commit", "-m", "first")
	linked := filepath.Join(t.TempDir(), "linked")
	git(root, "worktree", "add", "-b", "linked", linked)
	put(t, linked, "tracked.txt", "first\nsecond\n")
	if s := snapshot(t, linked); s.Added != 1 || s.Removed != 0 {
		t.Fatalf("linked worktree stats: %+v", s)
	}
	if s := snapshot(t, root); s.Added != 0 || s.Removed != 0 {
		t.Fatalf("main worktree should be clean: %+v", s)
	}
}

func TestTrackedBinaryAndOversizedFiles(t *testing.T) {
	root, git := gitFixture(t)
	const limit = 4 << 20
	put(t, root, "large.txt", strings.Repeat("x", limit+1))
	put(t, root, "binary.dat", "\x00before")
	git(root, "add", ".")
	git(root, "commit", "-m", "initial")
	put(t, root, "binary.dat", "\x00after\n")
	if s := snapshot(t, root); s.Added != 0 || s.Removed != 0 {
		t.Fatalf("binary change counted as lines: %+v", s)
	}
	sidebar, err := ReadSidebar(t.Context(), root)
	if err != nil || sidebar.Added != 0 || sidebar.Removed != 0 || sidebar.Sidebar.Modified != 1 {
		t.Fatalf("binary sidebar stats: %+v, %v", sidebar, err)
	}
	put(t, root, "large.txt", strings.Repeat("y", limit+1))
	if _, err := Read(t.Context(), root); !errors.Is(err, errLargeText) {
		t.Fatalf("changed oversized text: %v", err)
	}
}
