package om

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
