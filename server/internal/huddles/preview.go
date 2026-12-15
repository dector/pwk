package huddles

import (
	"os"
	"slices"
	"strings"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

type skillMenu struct {
	Path        string   `json:"path"`
	Names       []string `json:"names,omitempty"`
	Unavailable bool     `json:"unavailable,omitempty"`
}

type startupPreview struct {
	Instructions      []instructionSource `json:"instructions,omitempty"`
	SkillsPath        string              `json:"skillsPath,omitempty"`
	SkillsCount       int                 `json:"skillsCount"`
	SkillNames        []string            `json:"skillNames,omitempty"`
	SkillPromptLines  *int                `json:"skillPromptLines,omitempty"`
	InstructionsError bool                `json:"instructionsError,omitempty"`
	SkillsError       bool                `json:"skillsError,omitempty"`
}

// Only report metadata. Starting the huddle discovers the files again.
func previewStartup(config durable.Config, catalog skillCatalog, skillErr error) *startupPreview {
	preview := &startupPreview{}
	if config.Mode != "normal" {
		return preview
	}
	withSkills := slices.Contains(config.Tools, "read")
	home, err := os.UserHomeDir()
	if err != nil {
		preview.InstructionsError, preview.SkillsError = true, withSkills
		return preview
	}
	var sources []instructionSource
	if _, err := scanInstructions(config.CWD, home, &sources); err != nil {
		preview.InstructionsError = true
	} else {
		preview.Instructions = sources
	}
	if withSkills {
		preview.SkillsPath = userSkillsPath
		preview.SkillsError = skillErr != nil
		if skillErr == nil {
			names, prompt := catalog.active(config.SkillSelection)
			slices.Sort(names)
			preview.SkillNames, preview.SkillsCount = names, len(names)
			lines := 0
			for line := range strings.Lines(prompt) {
				if strings.TrimSpace(line) != "" {
					lines++
				}
			}
			preview.SkillPromptLines = &lines
		}
	}
	return preview
}
