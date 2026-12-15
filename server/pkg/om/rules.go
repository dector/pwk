package om

// Supports reports whether Process has a rule for command. It does not
// guarantee a cut: that depends on the output and execution status.
func Supports(command string) bool {
	return ruleFor(command) != nil
}

// ruleFor selects a line filter for one command run, or nil if unsupported.
func ruleFor(command string) func(string) bool {
	switch {
	case plainGoTestCommand.MatchString(command):
		return routineGoTestLine.MatchString
	case longGitStatusCommand.MatchString(command):
		return gitStatusHints()
	default:
		return nil
	}
}
