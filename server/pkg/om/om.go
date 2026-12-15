// Package om minimizes routine command output without changing execution.
package om

import "strings"

const cutMarker = "--- om cut ---"

// Input describes a completed command. Err reports an execution error such
// as a timeout or cancellation. ExitCode is meaningful only if Err is nil.
type Input struct {
	Command  string
	Stdout   string
	Stderr   string
	ExitCode int
	Err      error
}

// Result contains the output to show to the caller. Cut is true if OM omitted
// any stdout. Stderr is always passed through unchanged.
type Result struct {
	Stdout string
	Stderr string
	Cut    bool
}

// Process applies a built-in rule to a completed command's output. Failed
// executions and commands without a matching rule are passed through as-is.
func Process(input Input) Result {
	result := Result{Stdout: input.Stdout, Stderr: input.Stderr}
	if input.Err != nil || input.ExitCode != 0 {
		return result
	}

	var shouldCut func(string) bool
	switch {
	case plainGoTestCommand.MatchString(input.Command):
		shouldCut = routineGoTestLine.MatchString
	case longGitStatusCommand.MatchString(input.Command):
		shouldCut = gitStatusHints()
	default:
		return result
	}

	var output strings.Builder
	inCut := false
	for line := range strings.Lines(input.Stdout) {
		text := strings.TrimSuffix(line, "\n")
		if shouldCut(text) {
			if !inCut {
				output.WriteString(cutMarker)
			}
			inCut = true
			result.Cut = true
			continue
		}
		if inCut {
			output.WriteByte('\n')
			inCut = false
		}
		output.WriteString(line)
	}
	if inCut && strings.HasSuffix(input.Stdout, "\n") {
		output.WriteByte('\n')
	}
	if result.Cut {
		result.Stdout = output.String()
	}
	return result
}
