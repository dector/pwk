package toolfs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverList(t *testing.T) {
	dir := t.TempDir()
	if got, err := discover(t.Context(), "ls", dir, `{}`); err != nil || got != "No entries." {
		t.Fatalf("empty ls: %q, %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := discover(t.Context(), "ls", dir, `{}`); err != nil || got != ".hidden\nsub/" {
		t.Fatalf("ls: %q, %v", got, err)
	}
	if got, err := discover(t.Context(), "ls", dir, `{"limit":1}`); err != nil || !strings.Contains(got, "[Output truncated;") {
		t.Fatalf("limited ls: %q, %v", got, err)
	}
}

func TestDiscoverSearch(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep is required")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		".gitignore": "ignored.txt\n", "kept.txt": "first\n--no-ignore\nagain --no-ignore\n",
		"ignored.txt": "--no-ignore\n", "other.md": "unrelated\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ op, input, want string }{
		{"find", `{"pattern":"*.txt"}`, "kept.txt"},
		{"find", `{"pattern":"*.go"}`, "No matches."},
		{"grep", `{"pattern":"--no-ignore","literal":true}`, "./kept.txt:2:--no-ignore\n./kept.txt:3:again --no-ignore"},
		{"grep", `{"pattern":"--no-ignore","literal":true,"limit":1}`, "./kept.txt:2:--no-ignore\n[Output truncated; narrow the path or pattern.]"},
	} {
		t.Run(tc.op+tc.input, func(t *testing.T) {
			got, err := discover(t.Context(), tc.op, dir, tc.input)
			// ripgrep may use platform-specific path separators.
			if err != nil || filepath.ToSlash(got) != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
