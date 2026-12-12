package huddles

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/dector/kdly"
)

const projectFile = ".pwk/pwk.kdl"
const maxProjectFile = 64 << 10

func huddleProject(cwd string) (name, warning string) {
	name, err := discoverProject(cwd)
	if err != nil {
		return "", "Warning: " + err.Error()
	}
	return name, ""
}

func discoverProject(cwd string) (string, error) {
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", errors.New("cannot resolve the working directory for project discovery")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot resolve the server account's home directory for project discovery")
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	if cwd == home {
		return "", nil
	}
	name, err := readProject(cwd)
	if err != nil {
		return "", fmt.Errorf("working directory %s: %w", projectFile, err)
	}
	if name != "" {
		return name, nil
	}
	for dir := cwd; dir != home; dir = filepath.Dir(dir) {
		// Git worktrees and submodules have a .git file rather than a directory.
		info, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			if dir == cwd {
				break
			}
			name, err := readProject(dir)
			if err != nil {
				return "", fmt.Errorf("repository root %s: %w", projectFile, err)
			}
			return name, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("cannot check for the Git root for project discovery")
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return "", nil
}

var projectUUIDv4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Store a bounded, filesystem-safe key separate from the UUID namespace.
func directoryKey(cwd string) string {
	return fmt.Sprintf("dir-%x", sha256.Sum256([]byte(filepath.Clean(cwd))))
}

// Only the repository root can declare a UUID. Name discovery still allows a cwd override.
func discoverProjectUUID(cwd string) (string, error) {
	dir, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", errors.New("cannot resolve the working directory for project discovery")
	}
	for ; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			projects, err := readProjectNodes(dir)
			if err != nil {
				return "", err
			}
			var uuid string
			for _, project := range projects {
				for _, prop := range project.Properties {
					if prop.Key != "uuid" {
						continue
					}
					if len(projects) != 1 || uuid != "" {
						return "", errors.New("expected only one project UUID in one project declaration")
					}
					if prop.Value.Type != kdly.ValueTypeString || !projectUUIDv4.MatchString(prop.Value.Value) {
						return "", errors.New("project uuid must be a canonical lowercase UUIDv4 string")
					}
					uuid = prop.Value.Value
				}
			}
			return uuid, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("cannot check for the Git root for project discovery")
		}
		if filepath.Dir(dir) == dir {
			return "", nil
		}
	}
}

func readProjectNodes(dir string) ([]*kdly.Node, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("cannot open project directory")
	}
	defer root.Close()
	info, err := root.Lstat(projectFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("cannot inspect config file")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular config file")
	}
	file, err := root.Open(projectFile)
	if err != nil {
		return nil, errors.New("cannot open config file")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxProjectFile+1))
	if err != nil {
		return nil, errors.New("cannot read config file")
	}
	if len(data) > maxProjectFile || !utf8.Valid(data) {
		return nil, errors.New("expected a UTF-8 config file at most 64 KiB")
	}
	doc, err := kdly.NewParser().WithAllowDuplicateProperties().Parse(string(data))
	if err != nil {
		return nil, errors.New("invalid KDL syntax")
	}
	return doc.NodesByName("project"), nil
}

func readProject(dir string) (string, error) {
	projects, err := readProjectNodes(dir)
	if err != nil {
		return "", err
	}
	if len(projects) > 1 {
		return "", errors.New("expected only one project declaration")
	}
	if len(projects) == 0 {
		return "", nil
	}
	var name string
	for _, prop := range projects[0].Properties {
		if prop.Key != "name" {
			continue
		}
		if name != "" {
			return "", errors.New("expected only one project name")
		}
		name = strings.TrimSpace(prop.Value.Value)
		// Match Ruta's project header rules.
		if prop.Value.Type != kdly.ValueTypeString || len(name) == 0 || len(name) > 64 || strings.IndexFunc(name, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-')
		}) >= 0 {
			return "", errors.New("project name must be a string of 1–64 letters, digits, dots, underscores or hyphens")
		}
	}
	return name, nil
}
