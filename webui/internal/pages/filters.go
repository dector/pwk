package pages

import (
	"net/url"
	"slices"

	pwkapi "github.com/dector/pwk/api"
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

func (f SessionFilters) ListOptions() pwkapi.ListHuddlesOptions {
	switch f.view {
	case "archived":
		return pwkapi.ListHuddlesOptions{Archived: pwkapi.ArchivedOnly}
	case "completed":
		return pwkapi.ListHuddlesOptions{Completed: true}
	default:
		return pwkapi.ListHuddlesOptions{}
	}
}

func (f SessionFilters) Apply(huddles []pwkapi.Huddle) []pwkapi.Huddle {
	// Like the TUI, include both kinds of huddles in Archived and Completed.
	if f.view != "" || f.headless == "include" {
		return huddles
	}
	return slices.DeleteFunc(huddles, func(huddle pwkapi.Huddle) bool {
		return huddle.Headless != (f.headless == "only")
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
		return "/"
	}
	return "/?" + query.Encode()
}
