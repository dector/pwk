// Package om minimizes routine command output without changing execution.
package om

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

	if shouldCut := ruleFor(input.Command); shouldCut != nil {
		result.Stdout, result.Cut = cutLines(input.Stdout, shouldCut)
	}
	return result
}
