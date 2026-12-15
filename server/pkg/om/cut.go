package om

import "strings"

const cutMarker = "--- om cut ---"

// cutLines replaces each consecutive block of selected lines with a marker.
func cutLines(stdout string, shouldCut func(string) bool) (string, bool) {
	var output strings.Builder
	inCut, cut := false, false
	for line := range strings.Lines(stdout) {
		text := strings.TrimSuffix(line, "\n")
		if shouldCut(text) {
			if !inCut {
				output.WriteString(cutMarker)
			}
			inCut, cut = true, true
			continue
		}
		if inCut {
			output.WriteByte('\n')
			inCut = false
		}
		output.WriteString(line)
	}
	if inCut && strings.HasSuffix(stdout, "\n") {
		output.WriteByte('\n')
	}
	if !cut {
		return stdout, false
	}
	return output.String(), true
}
