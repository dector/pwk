package om_test

import (
	"strings"
	"testing"

	"github.com/dector/pwk/server/pkg/om"
)

func TestProcessLongGitStatus(t *testing.T) {
	const stdout = `On branch main
Your branch is ahead of 'origin/main' by 1 commit.
  (use "git push" to publish your local commits)

Changes to be committed:
  (use "git restore --staged <file>..." to unstage)
	renamed:    old -> new

Changes not staged for commit:
  (use "git add/rm <file>..." to update what will be committed)
  (use "git restore <file>..." to discard changes in working directory)
	deleted:    removed.txt

Untracked files:
  (use "git add <file>..." to include in what will be committed)
	new.txt
`
	const minimized = `On branch main
Your branch is ahead of 'origin/main' by 1 commit.
  (use "git push" to publish your local commits)

Changes to be committed:
--- om cut ---
	renamed:    old -> new

Changes not staged for commit:
--- om cut ---
	deleted:    removed.txt

Untracked files:
--- om cut ---
	new.txt
`
	modifiedOnly := strings.NewReplacer("git add/rm", "git add", "deleted:    removed.txt", "modified:   changed.txt")
	for _, tc := range []struct{ command, stdout, minimized string }{
		{"git status", stdout, minimized},
		{"git status --long", stdout, minimized},
		{" \tgit\tstatus  --long\t", modifiedOnly.Replace(stdout), modifiedOnly.Replace(minimized)},
	} {
		t.Run(tc.command, func(t *testing.T) {
			input := om.Input{Command: tc.command, Stdout: tc.stdout, Stderr: "warning on stderr\n"}
			want := om.Result{Stdout: tc.minimized, Stderr: input.Stderr, Cut: true}
			if got := om.Process(input); got != want {
				t.Fatalf("Process() = %#v; want %#v", got, want)
			}
		})
	}
}

func TestProcessGitStatusKeepsConflictAndRebaseGuidance(t *testing.T) {
	const guidance = `Unmerged paths:
  (use "git add <file>..." to mark resolution)
	both modified:   conflict.txt

Untracked files:
`
	const hint = `  (use "git add <file>..." to include in what will be committed)` + "\n"
	const tail = "\tnew.txt\n\n" + `no changes added to commit (use "git add" and/or "git commit -a")` + "\n"
	for _, tc := range []struct{ name, header string }{
		{"merge", `On branch main
You have unmerged paths.
  (fix conflicts and run "git commit")
  (use "git merge --abort" to abort the merge)

`},
		{"rebase", `You are currently rebasing branch 'topic' on 'deadbee'.
  (fix conflicts and then run "git rebase --continue")
  (use "git rebase --skip" to skip this patch)
  (use "git rebase --abort" to check out the original branch)

`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := om.Input{Command: "git status", Stdout: tc.header + guidance + hint + tail}
			want := om.Result{Stdout: tc.header + guidance + "--- om cut ---\n" + tail, Cut: true}
			if got := om.Process(input); got != want {
				t.Fatalf("Process() = %#v; want %#v", got, want)
			}
		})
	}
}

func TestProcessGitStatusPassThrough(t *testing.T) {
	const untracked = "Untracked files:\n" + `  (use "git add <file>..." to include in what will be committed)` + "\n\tnew.txt\n"
	for _, tc := range []struct {
		name, command, stdout string
		exitCode              int
	}{
		{"short", "git status --short", untracked, 0},
		{"porcelain", "git status --porcelain=v2", untracked, 0},
		{"extra flag", "git status --long --branch", untracked, 0},
		{"pipe", "git status | cat", untracked, 0},
		{"failed", "git status", untracked, 1},
		{"clean", "git status", "On branch main\nnothing to commit, working tree clean\n", 0},
		{"localized", "git status", "Archivos sin seguimiento:\n  (usa \"git add <archivo>...\" para incluirlo)\n\tnuevo.txt\n", 0},
		{"unknown heading", "git status", strings.Replace(untracked, "Untracked files:", "Other files:", 1), 0},
		{"colored heading", "git status", strings.Replace(untracked, "Untracked files:", "\x1b[34mUntracked files:\x1b[m", 1), 0},
		{"hint after file entry", "git status", "Untracked files:\n\tfirst.txt\n" + strings.TrimPrefix(untracked, "Untracked files:\n"), 0},
		{"unknown hint", "git status", strings.Replace(untracked, "to include in what will be committed", "to track the file", 1), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := om.Input{Command: tc.command, Stdout: tc.stdout, ExitCode: tc.exitCode}
			want := om.Result{Stdout: tc.stdout}
			if got := om.Process(input); got != want {
				t.Fatalf("Process() = %#v; want %#v", got, want)
			}
		})
	}
}
