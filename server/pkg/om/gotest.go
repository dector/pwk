package om

import "regexp"

// Only recognize bare commands with literal package arguments. In particular,
// no argument can start with a dash, and no shell syntax is accepted.
var plainGoTestCommand = regexp.MustCompile(`^[ \t]*go[ \t]+test(?:[ \t]+[A-Za-z0-9_./][A-Za-z0-9_./+-]*)*[ \t]*$`)

var routineGoTestLine = regexp.MustCompile(`^(ok[ \t]+[^\s]+[ \t]+([0-9]+\.[0-9]+s|\(cached\))|\?[ \t]+[^\s]+[ \t]+\[no test files\])$`)
