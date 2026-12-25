package pwkapi

import "encoding/json"

type ChatEvent struct {
	QueueSummary
	Lifecycle         string          `json:"lifecycle"`
	Commands          []HelpCommand   `json:"commands"`
	ToolChangesOnSend bool            `json:"toolChangesOnSend,omitempty"`
	Spanish           *bool           `json:"spanish,omitempty"`
	Type              string          `json:"type"`
	Huddle            Huddle          `json:"huddle"`
	Revision          uint64          `json:"revision"`
	State             ChatState       `json:"state"`
	RequestID         string          `json:"requestId"`
	SubmissionID      string          `json:"submissionId"`
	Tone              ChatTone        `json:"tone"`
	Code              string          `json:"code"`
	Message           string          `json:"message"`
	Content           string          `json:"content"`
	Timestamp         int64           `json:"timestamp"`
	Activity          string          `json:"activity"`
	Startup           *StartupPreview `json:"startup"`
	SkillMenu         *SkillMenu      `json:"skillMenu,omitempty"`
	Worker            WorkerEntry     `json:"worker"`
	Workers           []WorkerEntry   `json:"workers"`
}

// Command types used by the TUI and its headless mode.
const (
	CommandSubmit        = "submit"
	CommandSteer         = "steer"
	CommandStart         = "start"
	CommandInterrupt     = "interrupt"
	CommandMarkReplySeen = "mark_reply_seen"
	CommandEnqueue       = "enqueue"
	CommandEnqueueAuto   = "enqueue_auto"
	CommandSendQueued    = "send_queued"
	CommandRecallQueued  = "recall_queued"
	CommandEditQueued    = "edit_queued"
	CommandShell         = "shell"
	CommandWorker        = "worker"
	CommandCancelWorker  = "cancel_worker"
	CommandSet           = "set"
	CommandHelp          = "help"
	CommandAddTool       = "add_tool"
	CommandAddBasic      = "add_basic"
	CommandTogglePreset  = "toggle_preset"
)

type ChatCommand struct {
	FailureID    string   `json:"failureId,omitempty"`
	ReplyID      uint64   `json:"replyId,omitempty"`
	Type         string   `json:"type"`
	RequestID    string   `json:"requestId"`
	Content      string   `json:"content,omitempty"`
	Tone         ChatTone `json:"tone,omitempty"`
	Tool         string   `json:"tool,omitempty"`
	ToolChanges  []string `json:"toolChanges,omitempty"`
	SkillChanges []string `json:"skillChanges,omitempty"`
	Spanish      *bool    `json:"spanish,omitempty"`
	Private      bool     `json:"private,omitempty"`
	QueueItemID  string   `json:"queueItemId,omitempty"`
	QueueVersion int      `json:"queueVersion,omitempty"`
}

type ChatMessage struct {
	ID             string         `json:"id"`
	ForkEntryID    string         `json:"forkEntryId"`
	Role           string         `json:"role"`
	Content        string         `json:"content"`
	AttemptStatus  string         `json:"attemptStatus,omitempty"`
	AttemptFailure string         `json:"attemptFailure,omitempty"`
	ToneChange     ChatTone       `json:"toneChange"`
	Thinking       string         `json:"thinking"`
	Timestamp      int64          `json:"timestamp"`
	ToolCalls      []ToolCall     `json:"toolCalls,omitempty"`
	QuestionBatch  *QuestionBatch `json:"questionBatch,omitempty"`
}

type QuestionBatch struct {
	ID        string     `json:"id"`
	Questions []Question `json:"questions"`
	Skipped   bool       `json:"skipped,omitempty"`
}

type Question struct {
	Prompt      string   `json:"prompt"`
	Options     []string `json:"options"`
	Recommended []int    `json:"recommended,omitempty"` // Zero-based option indexes.
	Reason      string   `json:"reason,omitempty"`
	Assumptions []string `json:"assumptions,omitempty"`
}

// QuestionAnswerPrefix identifies the batch in an ordinary user submission.
const QuestionAnswerPrefix = "Answers to question batch #"

type ContextUsage struct {
	Tokens        int64 `json:"tokens"`
	ContextWindow int64 `json:"contextWindow"`
}

type SessionUsage struct {
	Input            int64  `json:"input"`
	Output           int64  `json:"output"`
	CacheRead        *int64 `json:"cacheRead"`
	CacheReadPartial bool   `json:"cacheReadPartial,omitempty"` // Some counted input has no cache data.
}

type ModelThinkingLevels struct {
	Model  string   `json:"model"`
	Levels []string `json:"levels"`
}

type ChatModelRetry struct {
	Attempt       int   `json:"attempt"`
	MaxAttempts   int   `json:"maxAttempts"`
	RetryAtUnixMs int64 `json:"retryAtUnixMs,omitempty"`
}

type ChatState struct {
	Tone                  ChatTone             `json:"tone"`
	FinishedReplyID       uint64               `json:"finishedReplyId"`
	SteeringQueued        bool                 `json:"steeringQueued"`
	Messages              []ChatMessage        `json:"messages"`
	PendingQuestionID     string               `json:"pendingQuestionId,omitempty"`
	Status                string               `json:"status"`
	Error                 string               `json:"error"`
	ContinueFailureID     string               `json:"continueFailureId,omitempty"`
	Retry                 *ChatModelRetry      `json:"retry,omitempty"`
	UsageLimitResetAtUnix int64                `json:"usageLimitResetAtUnix"`
	ContextUsage          *ContextUsage        `json:"contextUsage"`
	SessionUsage          *SessionUsage        `json:"sessionUsage"`
	RateLimits            *RateLimits          `json:"rateLimits"`
	ThinkingLevels        *ModelThinkingLevels `json:"thinkingLevels"`
}

type HelpCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

type QueueSummary struct {
	Count         int  `json:"count"`
	AutoAdvance   bool `json:"autoAdvance"`
	AutoSendCount int  `json:"autoSendCount"`
}

type SkillMenu struct {
	Path        string   `json:"path"`
	Names       []string `json:"names,omitempty"`
	Unavailable bool     `json:"unavailable,omitempty"`
}

type StartupPreview struct {
	Instructions []struct {
		Path  string `json:"path"`
		Lines int    `json:"lines"`
	} `json:"instructions"`
	SkillsPath        string   `json:"skillsPath"`
	SkillsCount       int      `json:"skillsCount"`
	SkillNames        []string `json:"skillNames"`
	SkillPromptLines  *int     `json:"skillPromptLines"`
	InstructionsError bool     `json:"instructionsError"`
	SkillsError       bool     `json:"skillsError"`
}

type RateLimitWindow struct {
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int     `json:"windowMinutes"`
	ResetAtUnix   int64   `json:"resetAtUnix"`
}

type RateLimits struct {
	Model   string            `json:"model"`
	Windows []RateLimitWindow `json:"windows"`
}

type WorkerEntry struct {
	RequestID string `json:"requestId"`
	Prompt    string `json:"prompt"`
	Timestamp int64  `json:"timestamp"`
	ChildUID  string `json:"childUid"`
	Status    string `json:"status"`
	Output    string `json:"output"`
}

type ToolCall struct {
	ID                 string                     `json:"id"`
	Name               string                     `json:"name"`
	Arguments          map[string]json.RawMessage `json:"arguments"`
	ArgumentsTruncated bool                       `json:"argumentsTruncated,omitempty"`
	Status             string                     `json:"status"`
	ResultEntryID      string                     `json:"resultEntryId,omitempty"`
}

type ChatTone string

const (
	ToneRaw      ChatTone = "raw"
	ToneIterate  ChatTone = "iterate"
	ToneTell     ChatTone = "tell"
	ToneAskMe    ChatTone = "askme"
	ToneAskMeMk2 ChatTone = "askme-mk2"
)
