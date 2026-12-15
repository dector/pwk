package om

import "regexp"

var longGitStatusCommand = regexp.MustCompile(`^[ \t]*git[ \t]+status(?:[ \t]+--long)?[ \t]*$`)

// Match only known hints immediately under their usual section heading. This
// leaves conflict guidance, summaries, and file entries alone.
func gitStatusHints() func(string) bool {
	const (
		staged    = "Changes to be committed:"
		unstaged  = "Changes not staged for commit:"
		untracked = "Untracked files:"
	)
	var section string
	return func(line string) bool {
		switch section {
		case staged:
			switch line {
			case `  (use "git restore --staged <file>..." to unstage)`,
				`  (use "git rm --cached <file>..." to unstage)`:
				return true
			}
		case unstaged:
			switch line {
			case `  (use "git add <file>..." to update what will be committed)`,
				`  (use "git add/rm <file>..." to update what will be committed)`,
				`  (use "git restore <file>..." to discard changes in working directory)`:
				return true
			}
		case untracked:
			if line == `  (use "git add <file>..." to include in what will be committed)` {
				return true
			}
		}
		switch line {
		case staged, unstaged, untracked:
			section = line
		default:
			section = ""
		}
		return false
	}
}
