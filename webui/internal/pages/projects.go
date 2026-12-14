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

func groupByProjectOrDirectory(huddles []apiv2.HuddleListItem) []projectGroup {
	type groupKey struct {
		projectID string
		cwd       string
	}
	var groups []projectGroup
	indices := make(map[groupKey]int)
	for _, huddle := range huddles {
		var key groupKey
		var name string
		if huddle.Project != nil {
			key.projectID = huddle.Project.ID
			name = strings.TrimSpace(huddle.Project.Name)
			if name == "" {
				name = key.projectID
			}
		} else {
			key.cwd = huddle.Location.CWD
			name = key.cwd
			if name == "" {
				name = "Unknown working directory"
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
		return strings.ToLower(groups[i].name) < strings.ToLower(groups[j].name)
	})
	return groups
}
