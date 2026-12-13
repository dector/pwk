//go:build unix

package durable

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startMoeShellTest(t *testing.T, runner *moeShellRunner, command, cwd string, options moeShellOptions) *moeShellJob {
	t.Helper()
	job, err := runner.Start(command, cwd, options)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func pollMoeShellTest(t *testing.T, job *moeShellJob, until func([]moeShellChunk) bool) ([]moeShellChunk, *moeShellResult) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got []moeShellChunk
	for time.Now().Before(deadline) {
		chunks, result := job.Poll()
		got = append(got, chunks...)
		if result != nil || until != nil && until(got) {
			return got, result
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out polling shell job")
	return nil, nil
}

func moeShellTestText(chunks []moeShellChunk, stream string) string {
	var out strings.Builder
	for _, chunk := range chunks {
		if stream == "" || stream == chunk.Stream {
			out.WriteString(chunk.Text)
		}
	}
	return out.String()
}

func TestMoeShellBashEnvironmentAndCwd(t *testing.T) {
	runner := newMoeShellRunner(context.Background())
	t.Cleanup(runner.Close)
	dir := t.TempDir()
	work := filepath.Join(dir, "work space")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWK_PROVIDER_API_KEY", "fake-only")
	t.Setenv("OPENAI_API_KEY", "fake-only")
	t.Setenv("PWK_MOEJS_ENV_FILE", "fake-only")
	t.Setenv("PWK_TEST_INHERITED", "inherited")
	t.Setenv("PWK_TEST_OVERRIDE", "old")
	script := `[[ -n $BASH_VERSION ]] || exit 99
read -r line && exit 98
printf '%s\n' "${PWD##*/}" "${PWK_TEST_INHERITED-unset}" "$PWK_TEST_OVERRIDE" "${PWK_PROVIDER_API_KEY-unset}" "${OPENAI_API_KEY-unset}" "${PWK_MOEJS_ENV_FILE-unset}"
printf 'stderr' >&2
exit 7`
	options := moeShellOptions{Cwd: "work space", Env: map[string]string{
		"PWK_TEST_OVERRIDE": "new value", "PWK_PROVIDER_API_KEY": "fake-override",
	}}
	for _, inherit := range []bool{true, false} {
		if !inherit {
			options.InheritEnv = &inherit
		}
		job := startMoeShellTest(t, runner, script, dir, options)
		chunks, result := pollMoeShellTest(t, job, nil)
		wantInherited := "unset"
		if inherit {
			wantInherited = "inherited"
		}
		if result.Code != "" || result.ExitCode != 7 || moeShellTestText(chunks, "stderr") != "stderr" ||
			moeShellTestText(chunks, "stdout") != "work space\n"+wantInherited+"\nnew value\nunset\nunset\nunset\n" {
			t.Fatalf("inherit=%v: chunks=%+v result=%+v", inherit, chunks, result)
		}
	}
	job := startMoeShellTest(t, runner, "kill -TERM $$", dir, moeShellOptions{})
	if _, result := pollMoeShellTest(t, job, nil); result.Code != "" || result.ExitCode != 143 {
		t.Fatalf("signaled result = %+v", result)
	}
	job = startMoeShellTest(t, runner, "exit 0", dir, moeShellOptions{Cwd: "missing"})
	if _, result := pollMoeShellTest(t, job, nil); result.Code != "spawn_error" {
		t.Fatalf("bad cwd result = %+v", result)
	}
}

func TestMoeShellStreamsAndSpillsRawOutput(t *testing.T) {
	runner := newMoeShellRunner(context.Background())
	t.Cleanup(runner.Close)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	options := moeShellOptions{Spill: &moeShellSpill{AfterBytes: 32, AfterLines: 2}}
	job := startMoeShellTest(t, runner, `printf '\357\273\277first\n\342\202'
printf 'second\n' >&2
while [[ ! -e resume ]]; do sleep .01; done
printf '\254\377\n'`, dir, options)
	chunks, result := pollMoeShellTest(t, job, func(chunks []moeShellChunk) bool {
		return moeShellTestText(chunks, "stdout") == "first\n" && moeShellTestText(chunks, "stderr") == "second\n"
	})
	if result != nil {
		t.Fatalf("expected output before exit, got %+v", result)
	}
	if err := os.WriteFile(filepath.Join(dir, "resume"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	tail, result := pollMoeShellTest(t, job, nil)
	if result.Code != "" || result.ExitCode != 0 || result.SpillPath == "" || moeShellTestText(tail, "stdout") != "€�\n" {
		t.Fatalf("chunks=%+v tail=%+v result=%+v", chunks, tail, result)
	}
	raw, err := os.ReadFile(result.SpillPath)
	if err != nil {
		t.Fatal(err)
	}
	// The pipes have no globally defined ordering; a read from stderr can
	// even fall between two raw reads that form one stdout character.
	if !strings.Contains(string(raw), "second\n") || strings.Replace(string(raw), "second\n", "", 1) != "\ufefffirst\n\xe2\x82\xac\xff\n" {
		t.Fatalf("raw spill = %q", raw)
	}
	info, err := os.Stat(result.SpillPath)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("spill file is not private: %v, %v", info, err)
	}

	for _, after := range []int64{3, 4} {
		job := startMoeShellTest(t, runner, "printf 'abc\\n'", dir, moeShellOptions{
			Spill: &moeShellSpill{AfterBytes: after, AfterLines: 1},
		})
		_, result := pollMoeShellTest(t, job, nil)
		if result.Code != "" || (result.SpillPath != "") != (after == 3) {
			t.Fatalf("byte threshold %d result = %+v", after, result)
		}
	}
}

func TestMoeShellBackpressureAndClose(t *testing.T) {
	runner := newMoeShellRunner(context.Background())
	t.Cleanup(runner.Close)
	dir := t.TempDir()
	command := `printf '%01048576d' 0; : > finished`
	job := startMoeShellTest(t, runner, command, dir, moeShellOptions{})
	waitFull := func(job *moeShellJob) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for len(job.output) != cap(job.output) {
			if time.Now().After(deadline) {
				t.Fatal("queue never filled")
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFull(job)
	finished := filepath.Join(dir, "finished")
	if _, err := os.Stat(finished); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("producer was not backpressured: %v", err)
	}
	chunks, result := pollMoeShellTest(t, job, nil)
	if result.Code != "" || moeShellTestText(chunks, "stdout") != strings.Repeat("0", 1<<20) {
		t.Fatalf("output was lost: result=%+v", result)
	}
	if err := os.Remove(finished); err != nil {
		t.Fatal(err)
	}

	job = startMoeShellTest(t, runner, command, dir, moeShellOptions{})
	waitFull(job)
	closed := make(chan struct{})
	go func() { runner.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked on a full output queue")
	}
	if _, result := pollMoeShellTest(t, job, nil); result.Code != "aborted" {
		t.Fatalf("closed job result = %+v", result)
	}
	if _, err := runner.Start(":", dir, moeShellOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start after Close = %v", err)
	}
}

func TestMoeShellTimeoutCancelAndExitGrace(t *testing.T) {
	runner := newMoeShellRunner(context.Background())
	t.Cleanup(runner.Close)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	for _, invalid := range []float64{0, -1, math.NaN(), math.Inf(1), moeShellMaxTimeout + 1} {
		job := startMoeShellTest(t, runner, "exit 12", dir, moeShellOptions{Timeout: &invalid})
		if _, result := pollMoeShellTest(t, job, nil); result.Code != "timeout" || !strings.HasPrefix(result.Message, "Invalid timeout:") {
			t.Fatalf("timeout %v result = %+v", invalid, result)
		}
	}
	// Cancellation must kill the command's children, not just its Bash parent.
	job := startMoeShellTest(t, runner, `(printf 'ready\n'; sleep 1; : > survived) & wait`, dir, moeShellOptions{})
	if _, result := pollMoeShellTest(t, job, func(chunks []moeShellChunk) bool { return len(chunks) != 0 }); result != nil {
		t.Fatalf("command exited before cancel: %+v", result)
	}
	job.Cancel()
	job.Cancel()
	if _, result := pollMoeShellTest(t, job, nil); result.Code != "aborted" {
		t.Fatalf("cancel result = %+v", result)
	}

	timeout := 1.1
	job = startMoeShellTest(t, runner, `printf 'before timeout'; sleep 15`, dir, moeShellOptions{
		Timeout: &timeout, Spill: &moeShellSpill{AfterBytes: 1, AfterLines: 1},
	})
	chunks, result := pollMoeShellTest(t, job, nil)
	if result.Code != "timeout" || result.Message != "timeout:1.1" || result.SpillPath == "" || moeShellTestText(chunks, "") != "before timeout" {
		t.Fatalf("timeout chunks=%+v result=%+v", chunks, result)
	}
	if data, err := os.ReadFile(result.SpillPath); err != nil || string(data) != "before timeout" {
		t.Fatalf("timeout spill = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "survived")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled descendant survived: %v", err)
	}

	// A descendant inherits stdio but does not keep a successful shell job open.
	timeout = 0.6
	job = startMoeShellTest(t, runner, `sleep 1 & exit 4`, dir, moeShellOptions{Timeout: &timeout})
	if _, result := pollMoeShellTest(t, job, nil); result.Code != "" || result.ExitCode != 4 {
		t.Fatalf("post-exit grace result = %+v", result)
	}
}

func TestMoeShellDecoder(t *testing.T) {
	var d moeShellDecoder
	if got := d.decode([]byte("\xef\xbb"), false); got != "" {
		t.Fatalf("partial BOM = %q", got)
	}
	if got := d.decode([]byte("\xbf\xe2\x82X\xef\xbb\xbf\xf0\x9f"), false); got != "�X\ufeff" {
		t.Fatalf("decoded = %q", got)
	}
	if got := d.decode(nil, true); got != "�" {
		t.Fatalf("incomplete terminal rune = %q", got)
	}
}
