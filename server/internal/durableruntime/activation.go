package durable

import (
	"context"
	"errors"
	"slices"
	"time"
)

type activation struct {
	done      chan struct{}
	err       error
	identity  conversationIdentity
	config    Config
	releasing chan struct{}
}

func sameConfig(a, b Config) bool {
	return a.Provider == b.Provider && a.Model == b.Model && a.BaseURL == b.BaseURL &&
		a.CWD == b.CWD && a.ProjectName == b.ProjectName && a.ProjectUUID == b.ProjectUUID && a.DirectoryKey == b.DirectoryKey &&
		a.Mode == b.Mode && a.SystemPrompt == b.SystemPrompt && a.ThinkingLevel == b.ThinkingLevel &&
		slices.Equal(a.Tools, b.Tools) && slices.Equal(a.Skills, b.Skills)
}

func (w *Worker) activate(ctx context.Context, id string, config Config) (*process, conversationIdentity, error) {
	for {
		p, identity, releasing, err := w.beginActivation(ctx, id, config)
		if releasing == nil {
			return p, identity, err
		}
		select {
		case <-releasing:
		case <-ctx.Done():
			return nil, conversationIdentity{}, ctx.Err()
		}
	}
}

func (w *Worker) activateWorker(ctx context.Context, p *process, id string, config Config, resolve RecoveryResolver) (conversationIdentity, error) {
	c := command{Method: "activate", HuddleID: id, Config: &config}
	r, err := w.call(ctx, p, c)
	if err != nil {
		return conversationIdentity{}, err
	}
	if len(r.RecoveryHuddles) != 0 {
		if resolve == nil {
			return conversationIdentity{}, &Error{"configuration", "project recovery requires saved huddle configs"}
		}
		configs, err := resolve(ctx, RecoveryRequest{
			WorkspaceKey: config.WorkspaceKey(),
			RouteIDs:     slices.Clone(r.RecoveryHuddles),
		})
		if err != nil {
			return conversationIdentity{}, err
		}
		c.RecoveryConfigs = make(map[string]Config, len(r.RecoveryHuddles))
		for _, uid := range r.RecoveryHuddles {
			saved, ok := configs[uid]
			if !ok {
				return conversationIdentity{}, &Error{"configuration", "project recovery configuration is incomplete"}
			}
			c.RecoveryConfigs[uid] = saved
		}
		r, err = w.call(ctx, p, c)
		if err != nil {
			return conversationIdentity{}, err
		}
		if len(r.RecoveryHuddles) != 0 {
			return conversationIdentity{}, &Error{"configuration", "project recovery configuration is incomplete"}
		}
	}
	if r.ConversationID == 0 || r.ConversationID >= 1<<53 {
		return conversationIdentity{}, &Error{"engine_error", "worker returned an invalid conversation ID"}
	}
	if r.ActivationGeneration == 0 || r.ActivationGeneration >= 1<<53 {
		return conversationIdentity{}, &Error{"engine_error", "worker returned an invalid activation generation"}
	}
	return r.conversationIdentity, nil
}

func (w *Worker) beginActivation(ctx context.Context, id string, config Config) (*process, conversationIdentity, <-chan struct{}, error) {
	// Own the slices across the asynchronous activation.
	config.Tools = slices.Clone(config.Tools)
	config.Skills = slices.Clone(config.Skills)
	w.mu.Lock()
	p, err := w.startLocked()
	if err != nil {
		w.mu.Unlock()
		return nil, conversationIdentity{}, nil, err
	}
	a := p.active[id]
	if a != nil && a.releasing != nil {
		done := a.releasing
		w.mu.Unlock()
		return nil, conversationIdentity{}, done, nil
	}
	if a != nil && !sameConfig(a.config, config) {
		w.mu.Unlock()
		if w.standalone {
			return nil, conversationIdentity{}, nil, &Error{"configuration", "conversation config differs from active config"}
		}
		return nil, conversationIdentity{}, nil, &Error{"configuration", "huddle config differs from active config"}
	}
	if a == nil {
		a = &activation{done: make(chan struct{}), config: config}
		p.active[id] = a
		w.liveMembershipChangedLocked(id)
		resolve := w.resolveRecoverySet
		go func() {
			activationCtx := w.ctx
			if config.WorkspaceKey() == "" {
				var cancel context.CancelFunc
				activationCtx, cancel = context.WithTimeout(w.ctx, 60*time.Second)
				defer cancel()
			}
			identity, err := w.activateWorker(activationCtx, p, id, config, resolve)
			if err != nil && activationCtx.Err() != nil {
				// The worker may finish opening the root after the call expires.
				// Discard the process rather than forgetting a still-live huddle.
				w.fail(p, err)
			}
			w.mu.Lock()
			a.err = err
			a.identity = identity
			if err != nil && p.active[id] == a {
				delete(p.active, id)
				w.liveMembershipChangedLocked(id)
			}
			close(a.done)
			w.mu.Unlock()
		}()
	}
	w.mu.Unlock()
	select {
	case <-a.done:
		return p, a.identity, nil, a.err
	case <-ctx.Done():
		return nil, conversationIdentity{}, nil, ctx.Err()
	}
}

// Release discards an idle initialized huddle, preserving its durable history.
// Activation outlives Subscribe cancellation, so wait for it before releasing.
func (w *Worker) Release(ctx context.Context, id string, config Config) error {
	return w.release(ctx, id, config, nil)
}

func (w *Worker) release(ctx context.Context, id string, config Config, expected *Conversation) error {
	config.Tools = slices.Clone(config.Tools)
	config.Skills = slices.Clone(config.Skills)
	w.mu.Lock()
	p := w.process
	if expected != nil && (w.closed || p == nil || p != expected.process || p.active[id] == nil || p.active[id].identity != expected.identity) {
		w.mu.Unlock()
		return &Error{"stale_conversation", "Conversation activation is no longer active"}
	}
	if p == nil {
		w.mu.Unlock()
		return nil
	}
	a := p.active[id]
	if a == nil && !p.live[id] {
		w.mu.Unlock()
		return nil
	}
	recovered := a == nil
	if recovered {
		// The worker will check config for a huddle recovered before Go subscribed.
		a = &activation{done: make(chan struct{}), config: config}
		close(a.done)
		p.active[id] = a
	} else if !sameConfig(a.config, config) {
		w.mu.Unlock()
		return &Error{"configuration", "huddle config differs from active config"}
	} else if a.releasing != nil {
		w.mu.Unlock()
		if expected != nil {
			return &Error{"busy", "conversation release is in progress"}
		}
		return &Error{"busy", "huddle release is in progress"}
	}
	releasing := make(chan struct{})
	a.releasing = releasing
	w.mu.Unlock()
	// Finish activation and the cache transition even if the caller stops
	// waiting. A release must not restart the worker and abort other huddles.
	result := make(chan error, 1)
	go func() {
		<-a.done
		var err error
		if a.err == nil {
			cmd := command{Method: "release", HuddleID: id, Config: &config}
			if expected != nil {
				cmd.conversationIdentity = expected.identity
			}
			_, err = w.call(w.ctx, p, cmd)
		}
		w.mu.Lock()
		if p.active[id] == a && (err == nil || recovered) {
			delete(p.active, id)
			w.liveMembershipChangedLocked(id)
			if err == nil {
				delete(p.live, id)
				if s := w.huddles[id]; s != nil {
					s.endScopedListeners(p)
				}
				if w.standalone {
					delete(w.huddles, id)
				}
			}
		}
		a.releasing = nil
		close(releasing)
		w.mu.Unlock()
		result <- err
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Configure activates the stored configuration before atomically applying runtime settings.
func (w *Worker) Configure(ctx context.Context, id string, oldConfig, newConfig Config) error {
	p, _, err := w.activate(ctx, id, oldConfig)
	if err != nil {
		var engineErr *Error
		if errors.As(err, &engineErr) && engineErr.Code == "model_unavailable" {
			return &Error{"saved_model_unavailable", engineErr.Message}
		}
		return err
	}
	newConfig.Tools = slices.Clone(newConfig.Tools)
	newConfig.Skills = slices.Clone(newConfig.Skills)
	_, err = w.call(ctx, p, command{Method: "configure", HuddleID: id, Config: &newConfig})
	if err != nil {
		// Cancellation may race a committed worker reply. Restart so activation
		// reconciles durable agent settings with the authoritative huddle store.
		if ctx.Err() != nil {
			w.fail(p, err)
		}
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.process != p {
		return &Error{"worker_unavailable", "worker unavailable"}
	}
	if a := p.active[id]; a != nil {
		a.config = newConfig
	}
	return nil
}

func (w *Worker) liveMembershipChangedLocked(id string) {
	w.liveStateChangedLocked(id)
	if s := w.huddles[id]; s != nil && runBadge(s.state.Status) != "" {
		w.runStatusesChangedLocked()
	}
}
