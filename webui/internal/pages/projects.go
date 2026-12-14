package pages

import (
	"sort"
	"strings"

	apiv2 "github.com/dector/pwk/api/v2"
)

type projectGroup struct {
	name    string
	huddles []apiv2.HuddleListItem
}

func groupByProject(huddles []apiv2.HuddleListItem) []projectGroup {
	var groups []projectGroup
	indices := make(map[string]int)
	for _, huddle := range huddles {
		var id, name string
		if huddle.Project != nil {
			id = huddle.Project.ID
			name = strings.TrimSpace(huddle.Project.Name)
		}
		idx, exists := indices[id]
		if !exists {
			idx = len(groups)
			indices[id] = idx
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
