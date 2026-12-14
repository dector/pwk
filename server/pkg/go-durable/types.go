package durable

import core "github.com/dector/pwk/server/internal/durableruntime"

type (
	ConversationID = core.ConversationID
	InputWhenBusy  = core.InputWhenBusy
	InputWhenIdle  = core.InputWhenIdle
	Submission     = core.Submission
	SubmissionID   = core.SubmissionID

	Subscription        = core.Subscription
	VersionedState      = core.VersionedState
	State               = core.State
	Message             = core.Message
	ToolCall            = core.ToolCall
	ContextUsage        = core.ContextUsage
	SessionUsage        = core.SessionUsage
	RateLimitWindow     = core.RateLimitWindow
	RateLimits          = core.RateLimits
	ModelThinkingLevels = core.ModelThinkingLevels
	ModelRetry          = core.ModelRetry

	EntryReader = core.EntryReader
	EntryRecord = core.EntryRecord
	EntryQuery  = core.EntryQuery
	EntryCursor = core.EntryCursor
	EntryPage   = core.EntryPage
	Error       = core.Error
)

const (
	RejectWhenBusy = core.RejectWhenBusy
	SteerWhenBusy  = core.SteerWhenBusy
	RejectWhenIdle = core.RejectWhenIdle
)
