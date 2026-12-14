package pages

import (
	"sort"
	"strings"

	apiv2 "github.com/dector/pwk/api/v2"
)

type projectGroup struct {
	key     string
	name    string
	huddles []apiv2.HuddleListItem
}

func groupByProjectOrDirectory(huddles []apiv2.HuddleListItem) []projectGroup {
	var groups []projectGroup
	indices := make(map[string]int)
	for _, huddle := range huddles {
		var key, name string
		if huddle.Project != nil {
			key = "project:" + huddle.Project.ID
			name = strings.TrimSpace(huddle.Project.Name)
			if name == "" {
				name = huddle.Project.ID
			}
		} else {
			key = "directory:" + huddle.Location.CWD
			name = huddle.Location.CWD
			if name == "" {
				name = "Unknown working directory"
			}
		}
		idx, exists := indices[key]
		if !exists {
			idx = len(groups)
			indices[key] = idx
			groups = append(groups, projectGroup{key: key, name: name})
		}
		// Keep the API order, as the TUI's normal list does.
		groups[idx].huddles = append(groups[idx].huddles, huddle)
	}

	sort.SliceStable(groups, func(i, j int) bool {
		return strings.ToLower(groups[i].name) < strings.ToLower(groups[j].name)
	})
	return groups
}
