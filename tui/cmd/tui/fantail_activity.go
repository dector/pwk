package main

import (
	"encoding/json"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

type fantailActivity uint8

const (
	fantailThinking fantailActivity = iota
	fantailReading
	fantailWriting
	fantailSearching
	fantailConnecting
	fantailMagic
)

const fantailToolDelay = 250 * time.Millisecond

type fantailTool struct {
	id       string
	activity fantailActivity
	since    time.Time
}

func (a *fantailAnimation) syncTool(state chatState, now time.Time) {
	var first *toolCall
	currentActive := false
	for i := len(state.Messages) - 1; i >= 0; i-- {
		for j := range state.Messages[i].ToolCalls {
			call := &state.Messages[i].ToolCalls[j]
			switch call.Status {
			case "running", "waiting", "sleeping":
			default:
				continue
			}
			if call.ID == "" {
				continue
			}
			if call.ID == a.tool.id {
				currentActive = true
				if a.tool.activity == fantailMagic {
					return
				}
			}
			if call.Name == "bash" && fantailActivityFor(*call) == fantailMagic {
				// A commit takes precedence over ordinary parallel tools.
				a.tool = fantailTool{id: call.ID, activity: fantailMagic, since: now}
				return
			}
			if first == nil {
				first = call
			}
		}
	}
	switch {
	case currentActive:
		// Keep the same tool during ordinary parallel execution.
	case first != nil:
		a.tool = fantailTool{id: first.ID, activity: fantailActivityFor(*first), since: now}
	default:
		a.tool = fantailTool{}
	}
}

func fantailActivityFor(call toolCall) fantailActivity {
	switch call.Name {
	case "read":
		return fantailReading
	case "write", "edit":
		return fantailWriting
	case "grep", "find":
		return fantailSearching
	case "bash":
		var command string
		if json.Unmarshal(call.Arguments["command"], &command) == nil && fantailGitCommit(command) {
			return fantailMagic
		}
		return fantailConnecting
	default:
		return fantailThinking
	}
}

// Inspect shell syntax only. Never expand arguments or execute commands.
func fantailGitCommit(command string) bool {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return false
	}
	found := false
	syntax.Walk(file, func(node syntax.Node) bool {
		if found {
			return false
		}
		call, ok := node.(*syntax.CallExpr)
		if !ok || len(call.Args) < 2 || call.Args[0].Lit() != "git" {
			return true
		}
		for i := 1; i < len(call.Args); i++ {
			arg := call.Args[i].Lit()
			switch {
			case arg == "-C" || arg == "-c" || arg == "--git-dir" || arg == "--work-tree":
				i++
			case arg == "--no-pager" || arg == "--no-optional-locks" || strings.HasPrefix(arg, "--git-dir=") || strings.HasPrefix(arg, "--work-tree="):
			default:
				found = arg == "commit"
				return !found
			}
		}
		return true
	})
	return found
}

func (a *fantailAnimation) enqueue(steps []fantailStep) {
	if len(steps) != 0 && len(a.reactions) < 4 {
		a.reactions = append(a.reactions, steps)
	}
}

func (a *fantailAnimation) bashFailures(before, after chatState) {
	failed := make(map[string]bool)
	for _, msg := range before.Messages {
		for _, call := range msg.ToolCalls {
			if call.Name == "bash" && call.Status == "failed" {
				failed[call.ID] = true
			}
		}
	}
	for _, msg := range after.Messages {
		for _, call := range msg.ToolCalls {
			if call.Name == "bash" && call.Status == "failed" && !failed[call.ID] {
				failed[call.ID] = true
				if rand.IntN(4) == 0 {
					a.enqueue(fantailAngrySteps)
				}
			}
		}
	}
}

var (
	fantailAwesome   = regexp.MustCompile(`(?i)\bawesome\b`)
	fantailProfanity = regexp.MustCompile(`(?i)\b(fuck|wtf)\b`)
)

func (a *fantailAnimation) acknowledge(uid, submissionID string, cmd command) {
	if cmd.Type != "submit" || submissionID == "" {
		return
	}
	if a.greeted == nil {
		a.greeted = make(map[string]bool)
	}
	if !a.greeted[uid] {
		a.greeted[uid] = true
		a.reactions = append(a.reactions, fantailGreetingSteps)
		return
	}
	roll := rand.IntN(100)
	switch {
	case fantailProfanity.MatchString(cmd.Content):
		if roll < 75 {
			a.enqueue(fantailSurprisedSteps)
		} else if roll < 90 {
			a.enqueue(fantailSadSteps)
		}
	case fantailAwesome.MatchString(cmd.Content):
		switch {
		case roll < 25:
			a.enqueue(fantailProudSteps)
		case roll < 40:
			a.enqueue(fantailLoveSteps)
		case roll < 45:
			a.enqueue(fantailDancingSteps)
		}
	}
}
