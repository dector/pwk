package huddles

import (
	"fmt"
	"slices"
	"strings"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

// A path switch is separate from the switches of its skills. Changing the
// path only gates the catalog; it doesn't reset the individual preferences.
func applySkillChanges(config *durable.Config, changes []string) error {
	invalid := &durable.Error{Code: "invalid_command", Message: "Invalid, unknown, or repeated skill change"}
	if config.Mode != "normal" {
		return &durable.Error{Code: "invalid_command", Message: "Skill changes require normal mode"}
	}
	if !slices.Contains(config.Tools, "read") {
		return &durable.Error{Code: "invalid_command", Message: "Enable read to change skills"}
	}
	catalog, err := loadSkillCatalog()
	if err != nil {
		return &durable.Error{Code: "configuration", Message: fmt.Sprintf("discovering %s: %v", userSkillsPath, err)}
	}
	selection := durable.SkillSelection{}
	if config.SkillSelection != nil {
		selection = *config.SkillSelection
		selection.Disabled = slices.Clone(selection.Disabled)
	}
	known := make(map[string]bool, len(catalog))
	for _, skill := range catalog {
		known[skill.name] = true
	}
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		if len(change) < 2 || (change[0] != '+' && change[0] != '-') || seen[change[1:]] {
			return invalid
		}
		key, disabled := change[1:], change[0] == '-'
		seen[key] = true
		switch {
		case key == userSkillsPath:
			selection.PathDisabled = disabled
		case !known[key]:
			return invalid
		case disabled && !slices.Contains(selection.Disabled, key):
			selection.Disabled = append(selection.Disabled, key)
		case !disabled:
			selection.Disabled = slices.DeleteFunc(selection.Disabled, func(name string) bool { return name == key })
		}
	}
	slices.Sort(selection.Disabled)
	config.SkillSelection = &selection
	// The previous catalog, if present, was appended after the startup
	// instructions. Leave those instructions frozen when replacing it.
	if len(config.Skills) > 0 {
		if start := strings.LastIndex(config.SystemPrompt, skillCatalogIntro); start >= 0 {
			config.SystemPrompt = config.SystemPrompt[:start]
		}
	}
	names, prompt := catalog.active(&selection)
	config.Skills = append([]string{}, names...)
	config.SystemPrompt += prompt
	return nil
}
