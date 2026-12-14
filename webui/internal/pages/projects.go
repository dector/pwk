package pages

import (
	"sort"
	"strings"

	pwkapi "github.com/dector/pwk/api"
)

type projectGroup struct {
	name    string
	huddles []pwkapi.Huddle
}

func groupByProject(huddles []pwkapi.Huddle) []projectGroup {
	type projectKey struct {
		workspace string
		name      string
	}

	var groups []projectGroup
	indices := make(map[projectKey]int)
	for _, huddle := range huddles {
		var name string
		if huddle.Config != nil {
			name = strings.TrimSpace(huddle.Config.ProjectName)
		}
		var key projectKey
		if name != "" {
			key.workspace = huddle.Config.WorkspaceKey()
			if key.workspace == "" {
				key.name = name
			}
		}
		idx, exists := indices[key]
		if !exists {
			idx = len(groups)
			indices[key] = idx
			groups = append(groups, projectGroup{name: name})
		}
		// Keep the API order, as the TUI's normal list does.
		groups[idx].huddles = append(groups[idx].huddles, huddle)
	}

	sort.SliceStable(groups, func(i, j int) bool {
		if groups[j].name == "" {
			return groups[i].name != ""
		}
		return groups[i].name != "" && strings.ToLower(groups[i].name) < strings.ToLower(groups[j].name)
	})
	return groups
}
