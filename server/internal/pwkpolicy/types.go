package pwkpolicy

type Tone string

func (t Tone) Valid() bool {
	return t == "raw" || t == "iterate" || t == "tell" || t == "askme" || t == "askme-mk2"
}

// ToneTransition carries the caller's instruction, applied only when the tone changes.
type ToneTransition struct {
	Tone        Tone   `json:"tone"`
	Instruction string `json:"toneInstruction"`
}

type SubmissionReceipt struct {
	ID   string
	Tone Tone // Current active tone when the submission requested a tone, including replays.
}

type QueueSummary struct {
	Revision      uint64 `json:"revision,omitempty"`
	AutoSendCount int    `json:"autoSendCount,omitempty"`
	Count         int    `json:"count"`
	AutoAdvance   bool   `json:"autoAdvance"`
}

type QueuePreview struct {
	AutoSend bool   `json:"autoSend,omitempty"`
	ID       string `json:"id"`
	Version  int    `json:"version"`
	Preview  string `json:"preview"`
}

type QueueItem struct {
	Version int    `json:"version"`
	Content string `json:"content"`
}

// LiveState is PWK metadata from the same revision as the conversation state.
// Treat Queue and MessageTones as read-only. MessageTones is keyed by message index.
type LiveState struct {
	Queue        *QueueSummary
	Tone         Tone
	MessageTones map[int]Tone
}
