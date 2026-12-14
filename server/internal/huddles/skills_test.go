package huddles

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestDiscoverUserSkills(t *testing.T) {
	home := t.TempDir()
	if names, prompt, err := discoverUserSkills(home); err != nil || len(names) != 0 || prompt != "" {
		t.Fatalf("missing skills directory: %v, %q, %v", names, prompt, err)
	}
	base := filepath.Join(home, ".agents", "skills")
	write := func(rel, text string) { writeModeTestFile(t, filepath.Join(base, rel), text) }
	write("a/nested/SKILL.md", "---\nname: pdf-tools\ndescription: >-\n  Work with PDF\n  documents\n---\nPrivate body text")
	write("b/SKILL.md", "---\nname: pdf-tools\ndescription: Duplicate description\n---\n")
	write("c/SKILL.md", "---\nname: notes\ndescription: Handle notes\n---\n"+strings.Repeat("x", maxSkillFrontmatter))
	write("d/SKILL.md", "---\nname: command-only\ndescription: Hidden from model\ndisable-model-invocation: true\n---\n")
	write("e/SKILL.md", "---\nname: invalid-yaml\ndescription: [invalid\n---\n")
	write("f/SKILL.md", "---\nname: too-large\ndescription: "+strings.Repeat("x", maxSkillFrontmatter)+"\n---\n")
	write(".hidden/SKILL.md", "---\nname: hidden-dir\ndescription: Hidden directory\n---\n")
	write("g/SKILL.md", "---\nname: lets\ndescription: Lets workflow\n---\n")
	write("h/SKILL.md", "---\nname: why\ndescription: Why workflow\n---\n")
	write("i/SKILL.md", "---\nname: askme\ndescription: Interview workflow\n---\n")
	write("j/SKILL.md", "---\nname: askme-tree\ndescription: Decision tree workflow\n---\n")
	outside := filepath.Join(home, ".pi", "agent", "skills", "outside")
	writeModeTestFile(t, filepath.Join(outside, "SKILL.md"), "---\nname: outside\ndescription: Outside skills directory\n---\n")
	if err := os.Symlink(outside, filepath.Join(base, "linked")); err != nil {
		t.Fatal(err)
	}

	names, prompt, err := discoverUserSkills(home)
	if err != nil || !slices.Equal(names, []string{"pdf-tools", "notes"}) {
		t.Fatalf("unexpected skills: %v, %v", names, err)
	}
	for _, want := range []string{"Work with PDF documents", filepath.Join(base, "a", "nested", "SKILL.md"), "Handle notes"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("catalog missing %q: %s", want, prompt)
		}
	}
	for _, unwanted := range []string{"Duplicate description", "Private body text", "Hidden from model", "Outside skills directory", "Lets workflow", "Why workflow", "Interview workflow", "Decision tree workflow"} {
		if strings.Contains(prompt, unwanted) {
			t.Errorf("catalog unexpectedly contains %q: %s", unwanted, prompt)
		}
	}
}

func TestDiscoverUserSkillsThroughAgentsAlias(t *testing.T) {
	home := t.TempDir()
	writeModeTestFile(t, filepath.Join(home, ".agent", "skills", "notes", "SKILL.md"), "---\nname: notes\ndescription: Handle notes\n---\n")
	if err := os.Symlink(".agent", filepath.Join(home, ".agents")); err != nil {
		t.Fatal(err)
	}

	names, prompt, err := discoverUserSkills(home)
	if err != nil || !slices.Equal(names, []string{"notes"}) {
		t.Fatalf("unexpected skills through alias: %v, %v", names, err)
	}
	if path := filepath.Join(home, ".agents", "skills", "notes", "SKILL.md"); !strings.Contains(prompt, path) {
		t.Errorf("catalog missing alias path %q: %s", path, prompt)
	}
}

func TestDiscoverUserSkillsRejectsAgentsAliasOutsideHome(t *testing.T) {
	parent := t.TempDir()
	home := filepath.Join(parent, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	writeModeTestFile(t, filepath.Join(parent, "outside", "skills", "notes", "SKILL.md"), "---\nname: notes\ndescription: Handle notes\n---\n")
	if err := os.Symlink(filepath.Join("..", "outside"), filepath.Join(home, ".agents")); err != nil {
		t.Fatal(err)
	}

	if names, prompt, err := discoverUserSkills(home); err == nil || len(names) != 0 || prompt != "" {
		t.Fatalf("expected alias outside home to be rejected: %v, %q, %v", names, prompt, err)
	}
}

func TestDiscoverUserSkillsSkipsSymlinkedSkillsDirectory(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".agents")
	writeModeTestFile(t, filepath.Join(base, "other", "notes", "SKILL.md"), "---\nname: notes\ndescription: Handle notes\n---\n")
	if err := os.Symlink("other", filepath.Join(base, "skills")); err != nil {
		t.Fatal(err)
	}

	if names, prompt, err := discoverUserSkills(home); err != nil || len(names) != 0 || prompt != "" {
		t.Fatalf("expected symlinked skills directory to be skipped: %v, %q, %v", names, prompt, err)
	}
}

func TestResolveStartConfigSkillDiscoveryRequiresRead(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	writeModeTestFile(t, filepath.Join(home, ".agents", "skills", "user", "SKILL.md"), "---\nname: user-skill\ndescription: From home\n---\n")
	writeModeTestFile(t, filepath.Join(cwd, ".agents", "skills", "project", "SKILL.md"), "---\nname: project-skill\ndescription: From project\n---\n")
	config := durable.Config{CWD: cwd, Mode: "normal", Tools: []string{"bash"}}
	next, err := resolveStartConfig(config)
	if err != nil || len(next.Skills) != 0 || next.SystemPrompt != "" {
		t.Fatalf("normal mode without read should not discover skills: %+v, %v", next, err)
	}
	config.Tools = []string{"read"}
	next, err = resolveStartConfig(config)
	if err != nil || !slices.Equal(next.Skills, []string{"user-skill"}) || strings.Contains(next.SystemPrompt, "project-skill") {
		t.Fatalf("discovery should only use home: %+v, %v", next, err)
	}
}
