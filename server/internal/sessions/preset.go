package sessions

import (
	"context"
	"slices"

	"pwk/server/internal/engine"
)

const (
	basicModel     = "sol"
	basicReasoning = "medium"
)

var basicTools = []string{"read", "bash", "edit", "write"}

func isBasic(config engine.Config) bool {
	if config.Mode != "normal" || config.Model != basicModel || config.ThinkingLevel != basicReasoning || len(config.Tools) != len(basicTools) {
		return false
	}
	for _, tool := range basicTools {
		if !slices.Contains(config.Tools, tool) {
			return false
		}
	}
	return true
}

func previewPreset(session Session) string {
	if session.Lifecycle != "created" || session.Config == nil {
		return ""
	}
	config := *session.Config
	if isBasic(config) {
		return "Basic"
	}
	if (config.Mode == "mini" || config.Mode == "") && len(config.Tools) == 0 && len(config.Skills) == 0 && config.SystemPrompt == "" && config.ThinkingLevel == "off" {
		return "Bare"
	}
	return "Custom"
}

// The caller holds the session lock, so the toggle uses the latest saved config.
func (h *Chat) togglePreset(ctx context.Context, old engine.Config) (engine.Config, error) {
	next := old
	if isBasic(old) {
		defaults, err := h.engine.Preview(ctx, old.CWD)
		if err != nil {
			return old, err
		}
		next.Mode, next.Model, next.ThinkingLevel = defaults.Mode, defaults.Model, defaults.ThinkingLevel
		next.Tools, next.Skills, next.SystemPrompt = defaults.Tools, defaults.Skills, defaults.SystemPrompt
	} else {
		next.Mode, next.Model, next.ThinkingLevel = "normal", basicModel, basicReasoning
		next.Tools = slices.Clone(basicTools)
	}
	return next, nil
}
