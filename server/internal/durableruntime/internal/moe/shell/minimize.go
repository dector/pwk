package shell

import (
	"context"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/dector/pwk/server/pkg/om"
)

// Include the complete model-facing diagnostic rendered by Durable, plus a
// separator between the output and the note. Keep this in sync with bash's
// full_output diagnostic and the Harness's rendering of it.
const moeShellFullOutputOverhead = len("\n<harness>\n[info] Full output: \n</harness>")

// Buffer only recognized commands whose output still fits the normal shell
// window. Stderr disables minimization so combined output keeps its order.
type moeShellMinimizer struct {
	command  string
	maxBytes int64
	pending  strings.Builder
}

func newMoeShellMinimizer(command string, options Options) *moeShellMinimizer {
	if !options.Minimize || options.Spill == nil || !om.Supports(command) {
		return nil
	}
	return &moeShellMinimizer{command: command, maxBytes: options.Spill.AfterBytes}
}

func (m *moeShellMinimizer) buffer(stream, text string, spilled bool) bool {
	if m == nil || m.command == "" {
		return false
	}
	if spilled || (stream != "stdout" && text != "") || int64(m.pending.Len()+len(text)) > m.maxBytes {
		return false
	}
	m.pending.WriteString(text)
	return true
}

func (m *moeShellMinimizer) flush(ctx context.Context, job *Job) {
	if m != nil && m.command != "" {
		job.emit(ctx, "stdout", m.pending.String())
		m.command = ""
		m.pending.Reset()
	}
}

func (m *moeShellMinimizer) finish(ctx context.Context, job *Job, spill *moeShellSpillFile, result Result) {
	if m == nil || m.command == "" {
		return
	}
	if result.Code != "" || result.ExitCode != 0 || ctx.Err() != nil || spill.path != "" {
		m.flush(ctx, job)
		return
	}

	original := m.pending.String()
	minimized := om.Process(om.Input{Command: m.command, Stdout: original})
	saved := len(original) - len(minimized.Stdout)
	if !minimized.Cut || saved <= moeShellFullOutputOverhead || spill.start() != nil || spill.close() != nil {
		m.flush(ctx, job)
		return
	}
	if !utf8.ValidString(spill.path) || saved <= moeShellFullOutputOverhead+len(spill.path) {
		os.Remove(spill.path)
		spill.path = ""
		m.flush(ctx, job)
		return
	}
	job.emit(ctx, "stdout", minimized.Stdout)
}
