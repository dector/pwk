package om_test

import (
	"errors"
	"testing"

	"github.com/dector/pwk/server/pkg/om"
)

func TestProcessCommandMatching(t *testing.T) {
	const stdout = "ok  \texample.com/project\t(cached)\n"
	for _, tc := range []struct {
		command string
		cut     bool
	}{
		{"go test", true},
		{"go test .", true},
		{"go test ./...", true},
		{" \tgo\ttest  ./pkg/om example.com/project/internal/...\t", true},
		{"go tests", false},
		{"go test -json ./...", false},
		{"go test ./... -v", false},
		{`go test "./..."`, false},
		{`go test $PACKAGES`, false},
		{"go test ./pkg/*", false},
		{"go test ./... | tee out", false},
		{"go test ./... > out", false},
		{"go test ./... && git status", false},
		{"go test ./...\necho done", false},
	} {
		t.Run(tc.command, func(t *testing.T) {
			want := om.Result{Stdout: stdout, Cut: tc.cut}
			if tc.cut {
				want.Stdout = "--- om cut ---\n"
			}
			if got := om.Process(om.Input{Command: tc.command, Stdout: stdout}); got != want {
				t.Fatalf("Process() = %#v; want %#v", got, want)
			}
		})
	}
}

func TestProcessPreservesDiagnosticsBetweenCuts(t *testing.T) {
	input := om.Input{
		Command: "go test ./...",
		Stdout: "ok  \texample.com/first\t0.003s\n" +
			"?   \texample.com/second\t[no test files]\n" +
			"warning: keep this diagnostic\n" +
			"ok  \texample.com/third\t(cached)",
		Stderr: "go: warning on stderr\n",
	}
	want := om.Result{
		Stdout: "--- om cut ---\nwarning: keep this diagnostic\n--- om cut ---",
		Stderr: input.Stderr,
		Cut:    true,
	}
	if got := om.Process(input); got != want {
		t.Fatalf("Process() = %#v; want %#v", got, want)
	}
}

func TestProcessPreservesFailedRuns(t *testing.T) {
	for _, tc := range []struct {
		name     string
		exitCode int
		err      error
	}{
		{name: "nonzero exit", exitCode: 1},
		{name: "execution error", err: errors.New("timed out")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := om.Input{
				Command:  "go test ./...",
				Stdout:   "ok  \texample.com/first\t(cached)\nFAIL\n",
				Stderr:   "test failure details\n",
				ExitCode: tc.exitCode,
				Err:      tc.err,
			}
			want := om.Result{Stdout: input.Stdout, Stderr: input.Stderr}
			if got := om.Process(input); got != want {
				t.Fatalf("Process() = %#v; want %#v", got, want)
			}
		})
	}
}
