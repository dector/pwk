package huddles

import (
	"context"
	"slices"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

const (
	basicModel     = "sol-6.2+auto"
	basicReasoning = "medium"
)

var basicTools = []string{"read", "bash", "edit", "write", "codemode"}

func isBasic(config durable.Config) bool {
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

func previewPreset(huddle Huddle) string {
	if huddle.Lifecycle != "created" || huddle.Config == nil {
		return ""
	}
	config := *huddle.Config
	if isBasic(config) {
		return "Basic"
	}
	if (config.Mode == "mini" || config.Mode == "") && len(config.Tools) == 0 && len(config.Skills) == 0 && config.SystemPrompt == "" && config.ThinkingLevel == "off" {
		return "Bare"
	}
	return "Custom"
}

func withBasicPreset(config durable.Config) durable.Config {
	config.Mode, config.Model, config.ThinkingLevel = "normal", basicModel, basicReasoning
	config.Tools = slices.Clone(basicTools)
	return config
}

// The caller holds the huddle lock, so the toggle uses the latest saved config.
func (h *Chat) togglePreset(ctx context.Context, old durable.Config) (durable.Config, error) {
	next := old
	if isBasic(old) {
		defaults, err := h.engine.Preview(ctx, old.CWD)
		if err != nil {
			return old, err
		}
		next.Mode, next.Model, next.ThinkingLevel = defaults.Mode, defaults.Model, defaults.ThinkingLevel
		next.Tools, next.Skills, next.SystemPrompt = defaults.Tools, defaults.Skills, defaults.SystemPrompt
	} else {
		next = withBasicPreset(old)
	}
	return next, nil
}
