package main

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

type headlessOptions struct {
	prompt     string
	parentUID  string
	title      string
	tuning     *string
	jsonOutput bool
	noHeadless bool
}

func parseHeadlessArgs(args []string) (headlessOptions, error) {
	var options headlessOptions
	var hasPrompt bool
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-p":
			if hasPrompt || i+1 == len(args) {
				return headlessOptions{}, errors.New("-p requires a single prompt argument")
			}
			i++
			options.prompt, hasPrompt = args[i], true
		case "-m":
			if options.tuning != nil || i+1 == len(args) || strings.HasPrefix(args[i+1], "-") {
				return headlessOptions{}, errors.New("-m requires a single tuning argument")
			}
			i++
			options.tuning = &args[i]
		case "--in":
			if options.parentUID != "" || i+1 == len(args) || strings.TrimSpace(args[i+1]) == "" || strings.HasPrefix(args[i+1], "-") {
				return headlessOptions{}, errors.New("--in requires a single parent huddle ID")
			}
			i++
			options.parentUID = args[i]
		case "--title":
			if options.title != "" || i+1 == len(args) || strings.TrimSpace(args[i+1]) == "" || strings.HasPrefix(args[i+1], "-") {
				return headlessOptions{}, errors.New("--title requires a single non-empty title")
			}
			i++
			options.title = args[i]
		case "--no-headless":
			if options.noHeadless {
				return headlessOptions{}, errors.New("--no-headless may only be specified once")
			}
			options.noHeadless = true
		case "--json":
			if options.jsonOutput {
				return headlessOptions{}, errors.New("--json may only be specified once")
			}
			options.jsonOutput = true
		default:
			return headlessOptions{}, fmt.Errorf("unexpected argument %q", args[i])
		}
	}
	if !hasPrompt {
		return headlessOptions{}, errors.New("headless options require -p PROMPT")
	}
	return options, nil
}

type headlessTuning struct {
	model  string
	reason string
}

func parseHeadlessTuning(input string) (headlessTuning, error) {
	model, settings, hasSettings := strings.Cut(input, ",")
	if model == "" && !hasSettings {
		return headlessTuning{}, errors.New("-m requires a model or a tuning setting")
	}
	if len(model) > 512 || strings.IndexFunc(model, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return headlessTuning{}, errors.New("-m model must be at most 512 bytes without spaces or control characters")
	}
	tuning := headlessTuning{model: model}
	if !hasSettings {
		return tuning, nil
	}
	for _, setting := range strings.Split(settings, ",") {
		key, value, ok := strings.Cut(setting, "=")
		if !ok || key == "" || value == "" {
			return headlessTuning{}, errors.New("-m settings must be non-empty key=value pairs")
		}
		switch key {
		case "r":
			if tuning.reason != "" {
				return headlessTuning{}, errors.New("-m reasoning setting r may only be specified once")
			}
			switch value {
			case "off", "minimal", "low", "medium", "high", "xhigh", "max":
				tuning.reason = value
			default:
				return headlessTuning{}, fmt.Errorf("invalid reasoning level %q: use off, minimal, low, medium, high, xhigh, or max", value)
			}
		default:
			return headlessTuning{}, fmt.Errorf("unknown -m tuning key %q", key)
		}
	}
	return tuning, nil
}
