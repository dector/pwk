package huddles

import (
	"encoding/json"
	"strings"

	"github.com/dector/pwk/server/internal/askuser"
	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

type chatStateFrame struct {
	Type     string    `json:"type"`
	Revision uint64    `json:"revision"`
	State    chatState `json:"state"`
}

// Queue summaries are sent separately as queue frames.
type chatState struct {
	Tone                  string                   `json:"tone,omitempty"`
	FinishedReplyID       uint64                   `json:"finishedReplyId,omitempty"`
	SteeringQueued        bool                     `json:"steeringQueued,omitempty"`
	Messages              []chatMessage            `json:"messages"`
	PendingQuestionID     string                   `json:"pendingQuestionId,omitempty"`
	Status                string                   `json:"status"`
	Error                 string                   `json:"error,omitempty"`
	ContinueFailureID     string                   `json:"continueFailureId,omitempty"`
	Retry                 *chatModelRetry          `json:"retry,omitempty"`
	UsageLimitResetAtUnix int64                    `json:"usageLimitResetAtUnix,omitempty"`
	ContextUsage          *chatContextUsage        `json:"contextUsage,omitempty"`
	SessionUsage          *chatSessionUsage        `json:"sessionUsage,omitempty"`
	RateLimits            *chatRateLimits          `json:"rateLimits,omitempty"`
	ThinkingLevels        *chatModelThinkingLevels `json:"thinkingLevels,omitempty"`
}

type chatMessage struct {
	ID             string         `json:"id"`
	ForkEntryID    string         `json:"forkEntryId,omitempty"`
	Role           string         `json:"role"`
	Content        string         `json:"content"`
	AttemptStatus  string         `json:"attemptStatus,omitempty"`
	AttemptFailure string         `json:"attemptFailure,omitempty"`
	ToneChange     string         `json:"toneChange,omitempty"`
	Thinking       string         `json:"thinking,omitempty"`
	LatestActivity string         `json:"latestActivity,omitempty"`
	Timestamp      int64          `json:"timestamp,omitempty"`
	ToolCalls      []chatToolCall `json:"toolCalls,omitempty"`
	QuestionBatch  *questionBatch `json:"questionBatch,omitempty"`
}

type questionBatch struct {
	ID        string             `json:"id"`
	Questions []askuser.Question `json:"questions"`
	Skipped   bool               `json:"skipped,omitempty"`
}

type chatToolCall struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Arguments          json.RawMessage `json:"arguments"`
	ArgumentsTruncated bool            `json:"argumentsTruncated,omitempty"`
	Status             string          `json:"status"`
	ResultEntryID      string          `json:"resultEntryId,omitempty"`
}

type chatModelRetry struct {
	Attempt       int   `json:"attempt"`
	MaxAttempts   int   `json:"maxAttempts"`
	RetryAtUnixMs int64 `json:"retryAtUnixMs,omitempty"`
}

type chatContextUsage struct {
	Tokens        int64 `json:"tokens"`
	ContextWindow int64 `json:"contextWindow"`
}

type chatSessionUsage struct {
	Input            int64  `json:"input"`
	Output           int64  `json:"output"`
	CacheRead        *int64 `json:"cacheRead,omitempty"`
	CacheReadPartial bool   `json:"cacheReadPartial,omitempty"` // Some counted input has no cache data.
}

type chatRateLimitWindow struct {
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int     `json:"windowMinutes"`
	ResetAtUnix   int64   `json:"resetAtUnix,omitempty"`
}

type chatRateLimits struct {
	Model   string                `json:"model"`
	Windows []chatRateLimitWindow `json:"windows"`
}

type chatModelThinkingLevels struct {
	Model  string   `json:"model"`
	Levels []string `json:"levels"`
}

func projectChatState(kind string, version durable.VersionedState, policy pwkpolicy.LiveState) chatStateFrame {
	s := version.State
	state := chatState{
		Tone:                  string(policy.Tone),
		FinishedReplyID:       s.FinishedReplyID,
		SteeringQueued:        s.SteeringQueued,
		Messages:              make([]chatMessage, len(s.Messages)), // Encode an empty transcript as [].
		Status:                s.Status,
		Error:                 s.Error,
		ContinueFailureID:     s.ContinueFailureID,
		Retry:                 (*chatModelRetry)(s.Retry),
		UsageLimitResetAtUnix: s.UsageLimitResetAtUnix,
		ContextUsage:          (*chatContextUsage)(s.ContextUsage),
		SessionUsage:          (*chatSessionUsage)(s.SessionUsage),
		ThinkingLevels:        (*chatModelThinkingLevels)(s.ThinkingLevels),
	}
	var pending *questionBatch
	for i, m := range s.Messages {
		if m.Role == "user" && pending != nil {
			// A user message advances the conversation whether it answers the
			// picker or not. Drafts and queued prompts are not transcript entries.
			first, _, _ := strings.Cut(m.Content, "\n")
			pending.Skipped = first != askuser.AnswerPrefix+pending.ID
			pending = nil
		}
		message := chatMessage{
			ID: m.ID, ForkEntryID: m.ForkEntryID, Role: m.Role, Content: m.Content,
			AttemptStatus: m.AttemptStatus, AttemptFailure: m.AttemptFailure,
			ToneChange: string(policy.MessageTones[i]), Thinking: m.Thinking, LatestActivity: m.LatestActivity, Timestamp: m.Timestamp,
		}
		if len(m.ToolCalls) != 0 {
			message.ToolCalls = make([]chatToolCall, len(m.ToolCalls))
			for j, call := range m.ToolCalls {
				message.ToolCalls[j] = chatToolCall(call)
				if call.Name == askuser.Tool && call.Status == "succeeded" && !call.ArgumentsTruncated && call.ResultEntryID != "" {
					var args struct{ Questions string }
					if json.Unmarshal(call.Arguments, &args) == nil {
						if questions, err := askuser.Parse(args.Questions); err == nil {
							if pending != nil {
								pending.Skipped = true
							}
							pending = &questionBatch{ID: call.ResultEntryID, Questions: questions}
							message.QuestionBatch = pending
						}
					}
				}
			}
		}
		state.Messages[i] = message
	}
	if pending != nil {
		state.PendingQuestionID = pending.ID
	}
	if limits := s.RateLimits; limits != nil {
		state.RateLimits = &chatRateLimits{Model: limits.Model}
		if limits.Windows != nil {
			state.RateLimits.Windows = make([]chatRateLimitWindow, len(limits.Windows))
			for i, window := range limits.Windows {
				state.RateLimits.Windows[i] = chatRateLimitWindow(window)
			}
		}
	}
	return chatStateFrame{Type: kind, Revision: version.Revision, State: state}
}

type queueFrame struct {
	Type          string `json:"type"`
	Revision      uint64 `json:"revision,omitempty"`
	AutoSendCount int    `json:"autoSendCount,omitempty"`
	Count         int    `json:"count"`
	AutoAdvance   bool   `json:"autoAdvance"`
}

func projectQueue(summary pwkpolicy.QueueSummary) queueFrame {
	return queueFrame{
		Type: "queue", Revision: summary.Revision, AutoSendCount: summary.AutoSendCount,
		Count: summary.Count, AutoAdvance: summary.AutoAdvance,
	}
}
