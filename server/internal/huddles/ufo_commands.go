package huddles

import (
	"context"
	"slices"
	"strings"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func (h *Chat) toggleBackend(ctx context.Context, huddle Huddle, cmd chatCommand, send func(any)) {
	ack := ackFrame{Type: "ack", RequestID: cmd.RequestID}
	exists, err := h.store.hasNotice(ctx, huddle.UID, cmd.RequestID)
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if exists {
		send(ack)
		h.notifyChanged(huddle.UID)
		return
	}
	if huddle.Lifecycle != "created" {
		send(engineError(cmd.RequestID, &durable.Error{Code: "config_frozen", Message: "Backends can only be switched before /start"}))
		return
	}
	next := *huddle.Config
	if usesUFO(&next) {
		next.Backend, next.Tools = "", append([]string{}, next.PiPreviewTools...)
		next.PiPreviewTools = nil
	} else {
		if h.store.ufo == nil {
			send(engineError(cmd.RequestID, ufoUnavailable()))
			return
		}
		next.Backend, next.PiPreviewTools = ufoBackend, slices.Clone(next.Tools)
		next.Tools = slices.Clone(ufoToolNames)
	}
	if err := h.store.saveConfigNotice(ctx, huddle.UID, cmd.RequestID, next, ""); err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	send(ack)
	h.notifyChanged(huddle.UID)
}

func (h *Chat) processUFO(ctx context.Context, huddle Huddle, cmd chatCommand, send func(any)) {
	uid := huddle.UID
	ack := ackFrame{Type: "ack", RequestID: cmd.RequestID}
	text := strings.TrimSpace(cmd.Content)
	prompt := cmd.Type == "submit" && text != "" && !strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "!")
	if cmd.Type == "toggle_preset" {
		send(engineError(cmd.RequestID, &durable.Error{Code: "configuration", Message: "Pi Durable presets are not available on UFO"}))
		return
	}
	if cmd.changesSettings() || cmd.Tone != "" || (!prompt && cmd.Type != "start" && cmd.Type != "interrupt") {
		send(engineError(cmd.RequestID, &durable.Error{Code: "invalid_command", Message: "UFO supports plain prompts, /start, and stopping a turn"}))
		return
	}
	e := h.store.ufo
	if e == nil {
		send(engineError(cmd.RequestID, ufoUnavailable()))
		return
	}
	if huddle.Lifecycle == "created" {
		if cmd.Type == "interrupt" {
			send(ack)
			return
		}
		if prompt {
			defer h.prepareActivity(uid)()
		}
		config, err := resolveStartConfig(*huddle.Config)
		if err == nil {
			config.PiPreviewTools = nil
			config.UFOConversation, err = e.create(ctx, config)
		}
		if err == nil {
			huddle, err = h.store.Start(ctx, uid, config)
		}
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		h.notifyChanged(uid)
	}
	switch cmd.Type {
	case "interrupt":
		e.interrupt(uid)
	case "submit":
		var err error
		ack.SubmissionID, err = h.submitUFO(ctx, huddle, cmd)
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		if huddle.Archived || huddle.Completed {
			if err := h.store.Reactivate(ctx, uid); err != nil {
				send(engineError(cmd.RequestID, err))
				return
			}
			h.notifyChanged(uid)
		}
	}
	send(ack)
	if prompt {
		h.maybeAutoTitle(huddle, text)
	}
}
