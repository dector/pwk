package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/dector/kdly"
)

const (
	projectConfigDir  = ".pwk"
	projectConfigFile = ".pwk/pwk.kdl"
	maxProjectConfig  = 64 << 10
)

// Match the server's project discovery rules.
var (
	projectNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	projectUUIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

// localProjectName checks the launch directory before falling back to the Git root.
func localProjectName(repoRoot string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	home, _ := os.UserHomeDir()
	if cwd == home {
		return ""
	}
	name, err := readProjectName(cwd)
	if err != nil || name != "" || repoRoot == "" || repoRoot == cwd || repoRoot == home {
		return name
	}
	name, _ = readProjectName(repoRoot)
	return name
}

func readProjectName(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, _, err := readProjectConfig(root)
	if err != nil || data == "" {
		return "", err
	}
	doc, err := parseProjectConfig(data)
	if err != nil {
		return "", err
	}
	var project *kdly.Node
	for i := range doc.Nodes {
		if doc.Nodes[i].Name != "project" {
			continue
		}
		if project != nil {
			return "", errors.New("expected only one project declaration")
		}
		project = &doc.Nodes[i]
	}
	if project == nil {
		return "", nil
	}
	var name string
	for _, prop := range project.Properties {
		if prop.Key != "name" {
			continue
		}
		value := strings.TrimSpace(prop.Value.Value)
		if name != "" || prop.Value.Type != kdly.ValueTypeString || !projectNamePattern.MatchString(value) {
			return "", errors.New("expected one project name with 1–64 letters, digits, dots, underscores or hyphens")
		}
		name = value
	}
	return name, nil
}

func initProjectConfig(noUUID bool) (string, error) {
	repo := currentRepoRoot()
	if repo == "" {
		return "", errors.New("pwk +init must be run inside a Git working tree")
	}
	path := filepath.Join(repo, projectConfigFile)
	root, err := os.OpenRoot(repo)
	if err != nil {
		return "", fmt.Errorf("open repository: %w", err)
	}
	defer root.Close()
	if err := fillProjectConfig(root, filepath.Base(repo), noUUID); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return path, nil
}

func fillProjectConfig(root *os.Root, defaultName string, noUUID bool) error {
	data, mode, err := readProjectConfig(root)
	if err != nil {
		return err
	}
	doc, err := parseProjectConfig(data)
	if err != nil {
		return err
	}
	var project *kdly.Node
	for i := range doc.Nodes {
		if doc.Nodes[i].Name != "project" {
			continue
		}
		if project != nil {
			return errors.New("expected only one project declaration")
		}
		project = &doc.Nodes[i]
	}
	newProject := project == nil
	if newProject {
		project = &kdly.Node{Name: "project"}
	}

	var hasName, hasUUID bool
	for _, prop := range project.Properties {
		switch prop.Key {
		case "name":
			if hasName || prop.Value.Type != kdly.ValueTypeString || !projectNamePattern.MatchString(strings.TrimSpace(prop.Value.Value)) {
				return errors.New("expected one project name with 1–64 letters, digits, dots, underscores or hyphens")
			}
			hasName = true
		case "uuid":
			if hasUUID || prop.Value.Type != kdly.ValueTypeString || !projectUUIDPattern.MatchString(prop.Value.Value) {
				return errors.New("expected one project uuid as a canonical lowercase UUIDv4 string")
			}
			hasUUID = true
		}
	}
	if hasName && (hasUUID || noUUID) {
		return nil
	}
	if !hasName {
		if !projectNamePattern.MatchString(defaultName) {
			return fmt.Errorf("repository folder %q is not a valid project name; set project name manually in this file", defaultName)
		}
		project.Properties = append(project.Properties, projectProperty("name", defaultName))
	}
	if !hasUUID && !noUUID {
		var id [16]byte
		rand.Read(id[:])
		id[6] = id[6]&0x0f | 0x40 // UUID version 4
		id[8] = id[8]&0x3f | 0x80 // RFC 9562 variant
		uuid := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
		project.Properties = append(project.Properties, projectProperty("uuid", uuid))
	}

	var updated string
	if newProject {
		// Appending avoids reformatting unrelated config and comments.
		updated = data
		if data != "" && !strings.HasSuffix(data, "\n") {
			updated += "\n"
		}
		updated += "project"
		for _, prop := range project.Properties {
			// Both generated values contain only characters that need no escaping.
			updated += fmt.Sprintf(" %s=%q", prop.Key, prop.Value.Value)
		}
		doc.Nodes = append(doc.Nodes, *project)
	} else {
		updated = kdly.ToKDL(doc)
	}
	updated += "\n"
	reparsed, err := parseProjectConfig(updated)
	if err != nil || !sameProjectConfigNodes(doc.Nodes, reparsed.Nodes) {
		return errors.New("could not update the KDL without changing existing settings")
	}
	return writeProjectConfig(root, updated, mode)
}

func projectProperty(key, value string) kdly.Property {
	return kdly.Property{Key: key, Value: kdly.Value{Type: kdly.ValueTypeString, Value: value}}
}

func parseProjectConfig(data string) (*kdly.Document, error) {
	if len(data) > maxProjectConfig || !utf8.ValidString(data) {
		return nil, errors.New("expected a UTF-8 config file at most 64 KiB")
	}
	doc, err := kdly.NewParser().WithAllowDuplicateProperties().Parse(data)
	if err != nil {
		return nil, fmt.Errorf("invalid KDL syntax: %w", err)
	}
	return &kdly.Document{Document: doc}, nil
}

func sameProjectConfigNodes(want, got []kdly.Node) bool {
	// The serializer normalizes numeric bases. All semantic values must survive.
	sameValue := func(a, b kdly.Value) bool {
		a.OriginalBase, b.OriginalBase = 0, 0
		return a == b
	}
	sameProperty := func(a, b kdly.Property) bool {
		return a.Key == b.Key && sameValue(a.Value, b.Value)
	}
	return slices.EqualFunc(want, got, func(a, b kdly.Node) bool {
		return a.Name == b.Name && a.TypeAnnotation == b.TypeAnnotation &&
			slices.EqualFunc(a.Arguments, b.Arguments, sameValue) &&
			slices.EqualFunc(a.Properties, b.Properties, sameProperty) &&
			sameProjectConfigNodes(a.Children, b.Children)
	})
}

func readProjectConfig(root *os.Root) (string, os.FileMode, error) {
	info, err := root.Lstat(projectConfigFile)
	if errors.Is(err, os.ErrNotExist) {
		return "", 0644, nil
	}
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, errors.New("expected a regular config file")
	}
	file, err := root.Open(projectConfigFile)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxProjectConfig+1))
	return string(data), info.Mode().Perm(), err
}

func writeProjectConfig(root *os.Root, data string, mode os.FileMode) error {
	if err := root.MkdirAll(projectConfigDir, 0755); err != nil {
		return err
	}
	tmp := filepath.Join(projectConfigDir, ".pwk-"+rand.Text())
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, writeErr := file.WriteString(data)
	if err := errors.Join(writeErr, file.Chmod(mode), file.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, projectConfigFile)
}
