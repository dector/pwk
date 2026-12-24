package huddles

import (
	"context"
	"slices"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

const basicReasoning = "medium"

var basicTools = []string{"read", "bash", "edit", "write", "codemode_js", "codemode_py", "web_search", "web_fetch"}

func isBasic(config durable.Config) bool {
	// Model choice is independent of the preset's mode, tools, and reasoning.
	if config.Mode != "normal" || config.ThinkingLevel != basicReasoning || len(config.Tools) != len(basicTools) {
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
	if usesUFO(&config) {
		return ""
	}
	if isBasic(config) {
		return "Basic"
	}
	if (config.Mode == "mini" || config.Mode == "") && len(config.Tools) == 0 && len(config.Skills) == 0 && config.SystemPrompt == "" && config.ThinkingLevel == "off" {
		return "Bare"
	}
	return "Custom"
}

func withBasicPreset(config durable.Config) durable.Config {
	config.Mode, config.ThinkingLevel = "normal", basicReasoning
	config.Tools = slices.Clone(basicTools)
	return config
}

func resolveBasicModel(ctx context.Context, engine Engine, fallback string) (string, error) {
	if catalog, ok := engine.(interface {
		AdvertisedDefaultModel(context.Context) (string, error)
	}); ok {
		model, err := catalog.AdvertisedDefaultModel(ctx)
		if err != nil {
			return "", &durable.Error{Code: "configuration", Message: "could not resolve Basic preset model: " + err.Error()}
		}
		if model != "" {
			return model, nil
		}
	}
	return fallback, nil
}

// The caller holds the huddle lock, so the toggle uses the latest saved config.
func (h *Chat) togglePreset(ctx context.Context, old durable.Config) (durable.Config, error) {
	defaults, err := h.engine.Preview(ctx, old.CWD)
	if err != nil {
		return old, err
	}
	next := old
	if isBasic(old) {
		next.Mode, next.Model, next.ThinkingLevel = defaults.Mode, defaults.Model, defaults.ThinkingLevel
		next.Tools, next.Skills, next.SystemPrompt = defaults.Tools, defaults.Skills, defaults.SystemPrompt
	} else {
		model, err := resolveBasicModel(ctx, h.engine, defaults.Model)
		if err != nil {
			return old, err
		}
		next = withBasicPreset(old)
		next.Model = model
	}
	return next, nil
}
