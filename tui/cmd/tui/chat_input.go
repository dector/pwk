package main

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

func (cmd command) matchesDraft(draft string) bool {
	if cmd.Type == "shell" {
		return !cmd.keepDraft && cmd.shellDraft == draft
	}
	if cmd.Type == "worker" {
		return !cmd.keepDraft && cmd.workerDraft == draft
	}
	return !cmd.keepDraft && cmd.Type != "toggle_preset" && cmd.Content == draft
}

// Positive lines scroll down; chat offsets are measured from the bottom.
func (c *chatScreen) scrollBy(lines int) {
	if c.composerSize == composerMax && !c.composerListOpen() {
		return
	}
	if c.showInfo || c.showHelp || c.showTools {
		c.infoScroll = max(0, c.infoScroll+lines)
	} else if offset := max(0, c.scroll-lines); c.scrollMax > 0 {
		c.setManualTranscriptScroll(offset)
	} else {
		c.scroll = offset
	}
}

func (m model) updateChatKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	c := m.chat
	stroke := key.Keystroke()
	attention := attentionJumpScope(stroke)
	if c.attentionJump != nil && c.attentionJump.scope != attention {
		c.cancelAttentionJump()
	}
	if c.recentDialog != nil {
		if attention != noAttentionJump && !key.IsRepeat {
			return m, m.jumpToAttention(attention)
		}
		return m.updateRecentHuddles(key)
	}
	if c.vimGReady && stroke != "g" {
		c.vimGReady = false
	}
	if c.subs != nil && key.String() != "ctrl+d" {
		cmd := m.updateChatSubHuddles(key)
		return m, cmd
	}
	pressed := key.String()
	if stroke == "alt+enter" || stroke == "ctrl+alt+enter" || stroke == "alt+r" {
		pressed = stroke
	}
	if (pressed == "ctrl+enter" || pressed == "alt+enter" || pressed == "ctrl+alt+enter" || pressed == "alt+r") && key.IsRepeat {
		return m, nil
	}
	if pressed != "ctrl+x" {
		c.interruptUntil = time.Time{}
	}
	if pressed != "ctrl+enter" {
		c.steerUntil = time.Time{}
	}
	if c.completing {
		return m, nil
	}
	if q := c.queueView; q != nil && q.edit != nil {
		if pressed == "ctrl+r" && !q.edit.discard {
			q.notice = ""
			return m.connectChat()
		}
		return m, m.updateQueueEditor(key)
	}
	if c.filePicker != nil {
		return m, c.updateFilePicker(key.Keystroke())
	}
	if c.sidebarDialog {
		switch key.String() {
		case "enter", "esc":
			c.sidebarDialog = false
		}
		return m, nil
	}
	if c.timelineAction != nil {
		return m, m.updateTimelineKey(key)
	}
	if c.palette != nil || isMenuKey(key) {
		cmd := m.updateChatPalette(key)
		return m, cmd
	}
	if c.timeline {
		return m, m.updateTimelineKey(key)
	}
	if key.String() == "ctrl+x" && !c.showShortcuts && (c.questions == nil || !c.questions.focused) {
		if key.IsRepeat {
			return m, nil
		}
		return m, c.tapInterrupt()
	}
	if m.handleShortcutKey(key) {
		return m, nil
	}
	if e := c.questions; e != nil && e.focused {
		switch stroke {
		case "ctrl+r":
			return m.connectChat()
		case "alt+r":
			if c.pending != nil && c.pending.questionBatchID != "" && !key.IsRepeat {
				return m, c.sendChatInput("alt+r", "", true)
			}
			return m, nil
		default:
			return m, c.updateQuestionKey(key)
		}
	}
	if stroke == questionFocusKey && c.queueView == nil && !key.IsRepeat && c.focusQuestions() {
		return m, nil
	}
	if stroke == recentHuddleKey || attention != noAttentionJump {
		if key.IsRepeat {
			return m, nil
		}
		if attention != noAttentionJump {
			return m, m.jumpToAttention(attention)
		}
		c.recentDialog = &recentHuddleDialog{}
		return m, nil
	}
	if c.queueView != nil {
		switch key.Keystroke() {
		case "esc":
			if !key.IsRepeat {
				c.closeQueue()
			}
			return m, nil
		case "enter":
			if !key.IsRepeat {
				return m, m.openQueuedPrompt()
			}
			return m, nil
		case "ctrl+enter":
			if !key.IsRepeat {
				return m, m.sendQueuedPrompt()
			}
			return m, nil
		case "up":
			return m, m.scrollQueue(-1)
		case "down":
			return m, m.scrollQueue(1)
		case "pgup":
			c.scrollBy(-max(1, m.height/3))
			return m, nil
		case "pgdown":
			c.scrollBy(max(1, m.height/3))
			return m, nil
		case "ctrl+d", "ctrl+q", "ctrl+r", "alt+r":
			// Keep normal quit, reconnect and retry shortcuts.
		default:
			return m, nil
		}
	}
	switch key.Keystroke() {
	case "ctrl+t":
		if !key.IsRepeat {
			c.cycleTone(primaryTones)
		}
		return m, nil
	case "ctrl+alt+t":
		if !key.IsRepeat {
			c.cycleTone(secondaryTones)
		}
		return m, nil
	case "alt+t":
		return m, openTimeline(&m)
	case "ctrl+alt+e":
		if !key.IsRepeat && !m.editorDisabled && !c.sidebarFocused {
			if c.composerEditor == nil {
				c.openComposerEditor()
			} else {
				c.closeComposerEditor()
			}
		}
		return m, nil
	case "alt+e":
		if !key.IsRepeat {
			c.composerSize = (c.composerSize + 1) % (composerMax + 1)
			c.blurSidebar()
		}
		return m, nil
	case "alt+o":
		if !m.sidebarExclusive() && c.composerSize != composerMax && !c.showInfo && !c.showHelp && !c.showTools {
			c.jumpToTop, c.jumpToLatest = false, true
		}
		return m, nil
	}
	if c.composerEditor != nil && !c.sidebarFocused && stroke != "shift+tab" && stroke != "ctrl+q" {
		cmd := m.updateComposerEditorKey(key)
		return m, cmd
	}
	if key.String() == "tab" && key.IsRepeat && m.width < sidebarMinimumWidth {
		return m, nil
	}
	if m.handleSidebarKey(key.String()) {
		return m, nil
	}
	draft, cursor := c.draft, c.cursor
	defer func() {
		if c.draft != draft || c.cursor != cursor {
			c.composerManualScroll = false
		}
	}()
	if pressed == "esc" && (c.showInfo || c.showHelp || c.showTools) {
		c.showInfo, c.showHelp, c.showTools = false, false, false
		return m, nil
	}
	if m.vimModeEnabled && !c.composerListOpen() && m.handleVimModeKey(stroke, key.IsRepeat) {
		return m, nil
	}
	send := !c.vimNormalMode && (pressed == "enter" || pressed == "ctrl+enter")
	if send && strings.TrimSpace(c.draft) == "/new" {
		if c.pending != nil || c.writing {
			c.notice = "Wait for the current request before using /new"
			return m, nil
		}
		c.completing = true
		c.notice = "Completing huddle…"
		return m, m.completeHuddle(c.huddle.UID)
	}
	if send && strings.TrimSpace(c.draft) == "/info" {
		c.showInfo = !c.showInfo
		c.showHelp, c.showTools = false, false
		c.infoScroll = 0
		c.draft, c.cursor = "", 0
		return m, nil
	}
	if send && strings.TrimSpace(c.draft) == "/tools" {
		c.showTools = !c.showTools
		c.showHelp, c.showInfo, c.infoScroll = false, false, 0
		c.tools.follow = true
		c.draft, c.cursor = "", 0
		return m, nil
	}
	if c.showTools && c.composerSize != composerMax {
		switch key.String() {
		case "up", "down":
			c.moveToolSelection(key.String() == "down")
			return m, nil
		case "enter", "ctrl+enter":
			if strings.TrimSpace(c.draft) == "" {
				return m, m.expandTool()
			}
		}
	}
	switch pressed {
	case "ctrl+d":
		if m.draftSaveOutstanding(c) {
			m.retryDraftBeforeLeaving(c, func(m *model) tea.Cmd { return c.quitChat() })
			return m, nil
		}
		return m, c.quitChat()
	case "ctrl+q":
		if c.ready {
			for i, h := range m.historyCandidates {
				if h.UID == c.huddle.UID {
					m.historyCandidates[i].hasMessages = new(len(c.state.Messages) != 0)
					break
				}
			}
		}
		c.closeQueue()
		c.disconnect()
		m.chat = nil
		// A handoff can add a new list entry without changing the source's chain ID.
		if m.subHuddleParent() != "" || m.showArchived || m.showCompleted || c.huddle.Completed || c.huddle.ChainID != "" || m.historyDirty || m.inActiveView() || m.needsDraftHistory(c.huddle.UID) {
			return m.refreshHistory()
		}
		if m.inCurrentHistory() && m.err == nil && !m.loading {
			m.applyHistoryFilter()
		}
		cmd := m.loadHistorySelection()
		return m, cmd
	case "ctrl+r":
		return m.connectChat()
	case "pgup":
		c.scrollBy(-max(1, m.height/3))
	case "pgdown":
		c.scrollBy(max(1, m.height/3))
	case "right":
		if !c.vimNormalMode && (m.width <= 0 || !m.leaveWrappedDraftEnd()) {
			c.editDraftKey(key)
		}
	case "up", "down":
		if !c.vimNormalMode {
			if m.width <= 0 {
				c.editDraftKey(key)
			} else if pressed == "up" {
				m.moveWrappedDraftCursor(-1)
			} else {
				m.moveWrappedDraftCursor(1)
			}
		}
	case "home", "end":
		if c.vimNormalMode {
			c.jumpTranscriptEdge(pressed == "home")
		} else if m.width > 0 {
			m.moveWrappedDraftEdge(pressed == "end")
		} else {
			c.editDraftKey(key)
		}
	case "ctrl+home", "ctrl+end":
		if c.vimNormalMode {
			c.jumpTranscriptEdge(pressed == "ctrl+home")
		} else {
			c.jumpDraftEdge(pressed == "ctrl+end")
			c.composerManualScroll = false
		}
	case "alt+r", "ctrl+p", "ctrl+alt+p":
		return m, c.sendChatInput(pressed, c.draft, false)
	case "enter", "ctrl+enter", "alt+enter", "ctrl+alt+enter":
		// Holding Enter must not send a template immediately after expanding it.
		if !c.vimNormalMode && !key.IsRepeat && !m.invokeTemplate(pressed) {
			return m, c.sendChatInput(pressed, c.draft, false)
		}
	default:
		if !c.vimNormalMode {
			c.editDraftKey(key)
		}
	}
	return m, nil
}

func (m model) handleVimModeKey(pressed string, repeat bool) bool {
	c := m.chat
	if pressed == "esc" {
		if !repeat {
			c.vimNormalMode = true
		}
		return true
	}
	// Holding Enter to leave normal mode must not also send the draft.
	if pressed == "enter" && repeat {
		return true
	}
	if !c.vimNormalMode {
		return false
	}
	switch pressed {
	case "i", "enter", "o":
		if !repeat {
			if pressed == "o" {
				c.cursor = draftLineEnd([]rune(c.draft), c.cursor)
				c.insert("\n")
			}
			c.vimNormalMode = false
		}
	case "j":
		c.scrollBy(1)
	case "k":
		c.scrollBy(-1)
	case "J", "shift+j", "shift+J":
		c.scrollBy(5)
	case "K", "shift+k", "shift+K":
		c.scrollBy(-5)
	case "g":
		if !repeat {
			if c.vimGReady {
				c.jumpTranscriptEdge(true)
			}
			c.vimGReady = !c.vimGReady
		}
	case "G", "shift+g", "shift+G":
		c.jumpTranscriptEdge(false)
	case "ctrl+d", "ctrl+u", "ctrl+f", "ctrl+b":
		room, _ := m.chatLayout()
		if pressed == "ctrl+d" || pressed == "ctrl+u" {
			room /= 2
		}
		delta := max(1, room)
		if pressed == "ctrl+u" || pressed == "ctrl+b" {
			delta = -delta
		}
		c.scrollBy(delta)
	default:
		return false
	}
	return true
}

func (c *chatScreen) shellRunning() bool {
	return c.pending != nil && c.pending.Type == "shell"
}

func parseShellInput(input string) (script string, shell, private bool) {
	input = strings.TrimLeftFunc(input, unicode.IsSpace)
	input, shell = strings.CutPrefix(input, "!")
	if !shell {
		return "", false, false
	}
	input, private = strings.CutPrefix(input, "!")
	return strings.TrimLeftFunc(input, unicode.IsSpace), true, private
}

func (c *chatScreen) isUFO() bool {
	return c != nil && c.huddle.Config != nil && c.huddle.Config.Backend == "ufo"
}

func (c *chatScreen) canContinue() bool {
	return c.ready && c.activity != "preparing" && c.pending == nil && c.activeWorker() == "" &&
		c.state.Status == "failed" && c.state.ContinueFailureID != ""
}

func (c *chatScreen) sendChatInput(key, input string, keepDraft bool) tea.Cmd {
	steerConfirmed := false
	if key == "ctrl+enter" {
		steerConfirmed = time.Now().Before(c.steerUntil)
		c.steerUntil = time.Time{}
		if steerConfirmed && (c.steerRunEnded || !c.composerBusy()) {
			c.notice = "Run ended; input kept."
			return nil
		}
	}
	if key == "ctrl+p" && c.huddle.Lifecycle != "created" {
		c.notice = "Presets can only be switched before /start"
		return nil
	}
	if key == "ctrl+alt+p" && c.huddle.Lifecycle != "created" {
		c.notice = "Backends can only be switched before /start"
		return nil
	}
	if c.activity == "preparing" {
		c.notice = "Huddle is preparing; wait before sending. Input kept."
		return nil
	}
	if !c.ready || c.conn == nil {
		c.notice = "Not connected; Ctrl+R reconnect"
		return nil
	}
	if c.writing {
		c.notice = "Write in progress; wait before sending"
		return nil
	}
	if c.shellRunning() {
		c.notice = "Waiting for Bash to finish"
		return nil
	}
	text := strings.TrimSpace(input)
	parts := strings.Fields(text)
	if c.modelUnavailable() {
		if key == "alt+r" && c.pending != nil && c.pending.Type == "set" && isModelSelection(strings.Fields(c.pending.Content)) {
			c.notice = "Retrying model selection…"
			return writeSocket(c, *c.pending)
		}
		if key != "enter" || (text != "/help" && !isModelSelection(parts)) {
			c.notice = "Choose a replacement in Ctrl+, → Models. Input kept."
			return nil
		}
		if c.pending != nil && isModelSelection(parts) {
			// Repair the model without losing an earlier unacknowledged request.
			c.notice = "Validating replacement model…"
			return writeSocket(c, command{wireCommand: wireCommand{Type: "set", RequestID: newRequestID(), Content: text}})
		}
	}
	if key == "alt+r" {
		if c.pending != nil {
			if (len(c.pending.ToolChanges) > 0 && !c.toolChangesOnSend) || (len(c.pending.SkillChanges) > 0 && c.skillMenu == nil) {
				c.notice = "Tool or skill changes can’t be sent in this huddle. Draft kept."
				return nil
			}
			if c.pending.Spanish != nil && c.serverSpanish == nil {
				c.notice = "Server does not support the pending Spanish setting. Draft kept."
				return nil
			}
			// Replays are safe even while running: the server deduplicates requestId.
			c.notice = "Retrying original request…"
			return writeSocket(c, *c.pending)
		}
		if !c.canContinue() {
			c.notice = "No failed run or unacknowledged request to retry"
			return nil
		}
		c.pending = &command{keepDraft: true, wireCommand: wireCommand{
			Type: "continue", RequestID: newRequestID(), FailureID: c.state.ContinueFailureID,
		}}
		c.notice = "Continuing failed run…"
		return writeSocket(c, *c.pending)
	}
	if c.pending != nil {
		c.notice = "Awaiting acknowledgement; Alt+R retries the same request"
		return nil
	}
	if key == "ctrl+alt+p" {
		c.pending = &command{keepDraft: true, wireCommand: wireCommand{Type: "toggle_backend", RequestID: newRequestID()}}
		c.notice = "Switching backend…"
		return writeSocket(c, *c.pending)
	}
	if key == "ctrl+p" {
		c.pending = &command{wireCommand: wireCommand{Type: "toggle_preset", RequestID: newRequestID()}}
		c.notice = "Switching preset…"
		return writeSocket(c, *c.pending)
	}
	if c.activeWorker() != "" {
		c.notice = "Worker is running; press Ctrl+X for interrupt options. Input kept."
		return nil
	}
	if text == "" {
		return nil
	}
	autoSend := key == "ctrl+alt+enter"
	enqueue := key == "alt+enter" || autoSend
	kind, tool := "submit", ""
	script, shell, private := parseShellInput(input)
	if key == "ctrl+enter" && !shell && !strings.HasPrefix(text, "/") {
		if steerConfirmed {
			kind = "steer"
		} else if c.composerBusy() {
			deadline := time.Now().Add(interruptWindow)
			c.steerUntil, c.steerRunEnded = deadline, false
			return tea.Tick(time.Until(deadline), func(time.Time) tea.Msg { return steerExpired{deadline} })
		}
	}
	if c.state.Status == "running" && kind != "steer" && !enqueue {
		c.notice = "Huddle is running; press Ctrl+X for interrupt options. Input kept."
		return nil
	}
	if enqueue {
		switch {
		case c.huddle.Config.WorkspaceKey() == "":
			c.notice = "Prompt queues require a V2 huddle"
			return nil
		case c.huddle.Lifecycle != "started":
			c.notice = "Use /start before queueing prompts"
			return nil
		case shell || strings.HasPrefix(text, "/"):
			c.notice = "Only plain prompts can be queued"
			return nil
		}
		kind = "enqueue"
		if autoSend {
			kind = "enqueue_auto"
		}
	} else if shell {
		if script == "" {
			c.notice = "Usage: ! <command> or !! <command>"
			return nil
		}
		if c.huddle.Lifecycle == "created" {
			c.notice = "Use /start before running Bash. Input kept."
			return nil
		}
		kind = "shell"
	} else if parts[0] == "/worker" {
		if len(parts) == 1 {
			c.notice = "Usage: /worker <prompt>"
			return nil
		}
		if c.huddle.Lifecycle != "started" {
			c.notice = "Use /start before launching a worker"
			return nil
		}
		kind = "worker"
	} else if parts[0] == "/set" {
		kind = "set"
	} else if text == "/help" {
		kind = "help"
	} else if parts[0] == "/+tool" {
		const supported = "read|bash|edit|write|grep|find|ls|worker|codemode_js|codemode_py|web_search|web_fetch"
		if len(parts) != 2 || !slices.Contains(strings.Split(supported, "|"), parts[1]) {
			c.notice = "Usage: /+tool <" + supported + ">"
			return nil
		}
		kind, tool = "add_tool", parts[1]
	} else if parts[0] == "/++basic" {
		if len(parts) != 1 {
			c.notice = "Usage: /++basic"
			return nil
		}
		kind = "add_basic"
	} else if text == "/start" {
		kind = "start"
	} else if strings.HasPrefix(text, "/") && c.huddle.Lifecycle == "created" && !slices.Contains([]string{"/mode", "/t", "/tool"}, parts[0]) {
		c.notice = "Choose Start in the Ctrl+, menu or type /start. Draft kept."
		return nil
	}
	cmd := command{
		wireCommand:  wireCommand{Type: kind, RequestID: newRequestID(), Content: input, Tool: tool},
		keepDraft:    keepDraft,
		startsHuddle: c.huddle.Lifecycle == "created" && (kind == "start" || kind == "submit" && !strings.HasPrefix(text, "/")),
	}
	if kind == "submit" && !strings.HasPrefix(text, "/") && !c.isUFO() {
		cmd.Spanish = c.spanishOnSend()
		cmd.ToolChanges = stagedSwitchDiff(c.stagedTools)
		if c.huddle.Config != nil && c.huddle.Config.Mode == "normal" {
			cmd.SkillChanges = stagedSwitchDiff(c.stagedSkills)
			if len(cmd.SkillChanges) > 0 {
				if c.skillMenu == nil || c.skillMenu.Unavailable {
					c.notice = "Skill catalog unavailable. Draft kept."
					return nil
				}
				if !c.skillReadEnabled() {
					c.notice = "Enable read to change skills. Draft kept."
					return nil
				}
			}
		}
		if len(cmd.ToolChanges) > 0 && !c.toolChangesOnSend {
			c.notice = "Server does not support tool changes on send. Draft kept."
			return nil
		}
		cmd.Tone = c.toneSelection
		if cmd.Tone != "" && c.state.Tone == "" {
			c.notice = "Server does not support chat modes; switch back or update the server. Draft kept."
			return nil
		}
	}
	if kind == "shell" {
		cmd.Content, cmd.Private, cmd.shellDraft = script, private, input
	} else if kind == "worker" {
		cmd.Content, cmd.workerDraft = strings.TrimSpace(strings.TrimPrefix(text, "/worker")), input
	}
	encoded, err := json.Marshal(cmd.wireCommand)
	if err != nil || len(encoded) > 64<<10 {
		c.notice = "Message is too large (64 KiB limit); shorten the draft before sending"
		return nil
	}
	c.pending = &cmd
	if enqueue {
		c.notice = "Queueing prompt…"
		return writeSocket(c, cmd)
	}
	c.showInfo, c.showHelp, c.showTools = false, false, false
	c.ghost = ""
	c.notice = "Sending…"
	c.scrollToBottom(autoScroll)
	return writeSocket(c, *c.pending)
}

func isModelSelection(fields []string) bool {
	return len(fields) >= 2 && fields[0] == "/set" && slices.Contains([]string{"model", "model-id", "default", "mod"}, fields[1])
}

func (c *chatScreen) quitChat() tea.Cmd {
	c.closeChatSubHuddles()
	c.disconnect()
	return tea.Quit
}
