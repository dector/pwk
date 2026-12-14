package huddles

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	userSkillsDir       = ".agents/skills"
	maxSkillFrontmatter = 16 << 10
	maxSkillCatalog     = 64 << 10
	skillCatalogIntro   = "\n\nAvailable skills: if the read tool is enabled, use it on a listed SKILL.md when its description matches the task. Skills do not grant tool permissions.\n"
)

var skillNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type skillMetadata struct {
	Name                   string `yaml:"name"`
	Description            string `yaml:"description"`
	DisableModelInvocation bool   `yaml:"disable-model-invocation"`
}

// Read only the bounded YAML header. The model loads the body on demand.
func readSkillMetadata(r io.Reader) (skillMetadata, error) {
	scanner := bufio.NewScanner(io.LimitReader(r, maxSkillFrontmatter+1))
	if !scanner.Scan() || scanner.Text() != "---" {
		return skillMetadata{}, errors.New("missing skill frontmatter")
	}
	var header strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "---" {
			if !utf8.ValidString(header.String()) {
				return skillMetadata{}, errors.New("skill frontmatter is not UTF-8")
			}
			var meta skillMetadata
			if err := yaml.Unmarshal([]byte(header.String()), &meta); err != nil {
				return skillMetadata{}, errors.New("invalid skill frontmatter YAML")
			}
			meta.Description = strings.TrimSpace(meta.Description)
			if len(meta.Name) > 64 || !skillNamePattern.MatchString(meta.Name) ||
				meta.Description == "" || utf8.RuneCountInString(meta.Description) > 1024 {
				return skillMetadata{}, errors.New("expected a valid skill name and description")
			}
			return meta, nil
		}
		header.WriteString(line)
		header.WriteByte('\n')
	}
	return skillMetadata{}, errors.New("skill frontmatter is incomplete or too large")
}

// WalkDir visits entries in lexical order and does not follow symlinks.
// First valid, model-invocable skill per name wins.
func discoverUserSkills(home string) (names []string, prompt string, err error) {
	home, err = filepath.Abs(home)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(home)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	// Allow a relative .agents alias that stays inside home.
	info, err := root.Stat(".agents")
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	// The skills directory itself must not be a symlink.
	info, err = root.Lstat(userSkillsDir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}

	seen := make(map[string]string)
	var catalog strings.Builder
	err = fs.WalkDir(root.FS(), userSkillsDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Name() != "SKILL.md" || !entry.Type().IsRegular() {
			return nil
		}
		file, err := root.Open(path)
		if err != nil {
			return err
		}
		meta, err := readSkillMetadata(file)
		file.Close()
		if err != nil {
			slog.Warn("skipping invalid skill", "path", path, "error", err)
			return nil
		}
		if meta.DisableModelInvocation || meta.Name == "lets" || meta.Name == "why" ||
			meta.Name == "askme" || strings.HasPrefix(meta.Name, "askme-") {
			return nil
		}
		location := filepath.Join(home, filepath.FromSlash(path))
		if kept, ok := seen[meta.Name]; ok {
			slog.Warn("skipping duplicate skill", "name", meta.Name, "kept", kept, "skipped", location)
			return nil
		}
		line, err := json.Marshal(struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Path        string `json:"path"`
		}{meta.Name, meta.Description, location})
		if err != nil {
			return err
		}
		if catalog.Len()+len(line)+1 > maxSkillCatalog {
			return errors.New("skill catalog exceeds 64 KiB")
		}
		seen[meta.Name] = location
		names = append(names, meta.Name)
		catalog.Write(line)
		catalog.WriteByte('\n')
		return nil
	})
	if err != nil || len(names) == 0 {
		return nil, "", err
	}
	return names, skillCatalogIntro + catalog.String(), nil
}
