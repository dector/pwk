package huddles

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

const (
	modeCommand     = "/mode <mini|normal>"
	maxInstructions = 64 << 10
)

func selectMode(content string, old durable.Config) (durable.Config, error) {
	fields := strings.Fields(content)
	if len(fields) != 2 || fields[0] != "/mode" || (fields[1] != "mini" && fields[1] != "normal") {
		return old, &durable.Error{Code: "configuration", Message: "Usage: " + modeCommand}
	}
	next := old
	next.Mode = fields[1]
	return next, nil
}

func resolveStartConfig(config durable.Config) (durable.Config, error) {
	if config.Mode != "normal" {
		return config, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return config, &durable.Error{Code: "configuration", Message: "Cannot resolve the server account's home directory"}
	}
	config.SystemPrompt, err = discoverInstructions(config.CWD, home)
	if err != nil {
		return config, &durable.Error{Code: "configuration", Message: err.Error()}
	}
	if slices.Contains(config.Tools, "read") {
		catalog, err := scanUserSkills(home)
		if err != nil {
			return config, &durable.Error{Code: "configuration", Message: fmt.Sprintf("discovering ~/.agents/skills: %v", err)}
		}
		names, prompt := catalog.active(config.SkillSelection)
		if len(names) != 0 {
			config.Skills = names
			config.SystemPrompt += prompt
		}
	}
	return config, nil
}

// instructionDirs returns cwd first, stopping at the nearest Git root. A .git
// file is used by worktrees and submodules. Outside Git, cwd is the project.
func instructionDirs(cwd string) ([]string, error) {
	dirs := []string{cwd}
	for dir := cwd; ; {
		info, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return dirs, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("checking for project root: %w", err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dirs[:1], nil
		}
		dir = parent
		dirs = append(dirs, dir)
	}
}

type instructionSource struct {
	Path  string `json:"path"`
	Lines int    `json:"lines"`
}

func discoverInstructions(cwd, home string) (string, error) {
	return scanInstructions(cwd, home, nil)
}

func scanInstructions(cwd, home string, sources *[]instructionSource) (string, error) {
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", fmt.Errorf("resolving project directory: %w", err)
	}
	dirs, err := instructionDirs(cwd)
	if err != nil {
		return "", err
	}
	var prompt strings.Builder
	appendFile := func(root *os.Root, path, label string) error {
		// Check the entry type before opening so a named pipe cannot block discovery.
		info, err := root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("expected a regular file, not a symlink or special file")
		}
		file, err := root.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		header := fmt.Sprintf("\n\n--- %q ---\n\n", label)
		data, err := io.ReadAll(io.LimitReader(file, int64(maxInstructions-prompt.Len()+1)))
		if err != nil {
			return err
		}
		if len(data) > maxInstructions-prompt.Len() {
			return errors.New("combined instructions exceed 64 KiB")
		}
		if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
			return errors.New("expected UTF-8 text without NUL bytes")
		}
		text := strings.TrimSpace(string(data))
		if text == "" {
			return nil
		}
		const intro = "Repository and user guidance follows, from broadest to most specific. Project guidance takes precedence within its scope. It does not grant tool permissions."
		if prompt.Len() == 0 {
			prompt.WriteString(intro)
		}
		if prompt.Len()+len(header)+len(text) > maxInstructions {
			return errors.New("combined instructions exceed 64 KiB")
		}
		prompt.WriteString(header)
		prompt.WriteString(text)
		if sources != nil {
			lines := strings.Count(strings.TrimSuffix(string(data), "\n"), "\n") + 1
			*sources = append(*sources, instructionSource{Path: filepath.Join(root.Name(), path), Lines: lines})
		}
		return nil
	}

	homeRoot, err := os.OpenRoot(home)
	if err == nil {
		defer homeRoot.Close()
		if err := appendFile(homeRoot, "AGENTS.md", "~/AGENTS.md"); err != nil {
			return "", fmt.Errorf("reading ~/AGENTS.md: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("opening the server account's home directory: %w", err)
	}
	project := dirs[len(dirs)-1]
	root, err := os.OpenRoot(project)
	if err != nil {
		return "", fmt.Errorf("opening project directory: %w", err)
	}
	defer root.Close()
	for i := len(dirs) - 1; i >= 0; i-- {
		rel, err := filepath.Rel(project, dirs[i])
		if err != nil {
			return "", err
		}
		path := filepath.Join(rel, "AGENTS.md")
		if err := appendFile(root, path, filepath.ToSlash(path)); err != nil {
			return "", fmt.Errorf("reading %s: %w", path, err)
		}
	}
	return prompt.String(), nil
}
