package pages

import (
	"net/url"
	"slices"

	apiv2 "github.com/dector/pwk/api/v2"
)

type SessionFilters struct {
	view     string
	headless string
}

func ParseSessionFilters(query url.Values) SessionFilters {
	var filters SessionFilters
	switch view := query.Get("view"); view {
	case "archived", "completed":
		filters.view = view
	}
	switch headless := query.Get("headless"); headless {
	case "include", "only":
		filters.headless = headless
	}
	return filters
}

func (f SessionFilters) Apply(huddles []apiv2.HuddleListItem) []apiv2.HuddleListItem {
	return slices.DeleteFunc(huddles, func(huddle apiv2.HuddleListItem) bool {
		switch f.view {
		case "archived":
			return !huddle.IsArchived
		case "completed":
			return huddle.IsArchived || !huddle.IsCompleted
		default:
			return huddle.IsArchived || (f.headless != "include" && huddle.IsHeadless != (f.headless == "only"))
		}
	})
}

func sessionFilterURL(view, headless string) string {
	query := url.Values{}
	if view != "" {
		query.Set("view", view)
	}
	if headless != "" {
		query.Set("headless", headless)
	}
	if len(query) == 0 {
		return "/app"
	}
	return "/app?" + query.Encode()
}
