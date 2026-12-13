package main

import (
	"errors"
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

const draftWriteDelay = 150 * time.Millisecond

var errDraftWriteSuperseded = errors.New("draft changed before save completed")

type draftWrites struct {
	queued      map[string]draftSave // Latest snapshot per UID.
	active      *draftWriteBatch
	tickPending bool
	stopping    bool
}

type draftSave struct {
	chat     *chatScreen
	snapshot localDraft
	after    func(*model, error) tea.Cmd // Event-loop only; nil for ordinary edits.
}

type draftWriteBatch struct {
	saves map[string]draftSave
	run   func() draftWritesDone
}

type draftWritesDone struct {
	batch *draftWriteBatch
	errs  map[string]error
}

type draftWriteTick struct{}

func (c *chatScreen) localDraft() localDraft {
	d := localDraft{
		UID: c.huddle.UID, Title: c.huddle.Title, CWD: c.huddle.CWD, Text: c.draft, Tone: c.toneSelection,
		Revision: c.draftSync.revision, Pending: c.draftSync.pending,
	}
	if c.recoveryCopy != nil {
		d.Recovery = new(*c.recoveryCopy)
	}
	return d
}

func (m *model) rememberDraft(uid, text string) {
	if text == "" {
		delete(m.savedDrafts, uid)
		return
	}
	if m.savedDrafts == nil {
		m.savedDrafts = make(map[string]string)
	}
	m.savedDrafts[uid] = text
}

func (m *model) saveDraft(c *chatScreen) {
	if m.draftStore == "" || c.huddle.UID == "" {
		return
	}
	m.rememberDraft(c.huddle.UID, c.draft)
	m.queueDraftWrite(c, c.localDraft(), nil)
}

func (m *model) queueDraftWrite(c *chatScreen, snapshot localDraft, after func(*model, error) tea.Cmd) {
	w := &m.draftWrites
	if w.queued == nil {
		w.queued = make(map[string]draftSave)
	}
	if previous := w.queued[snapshot.UID]; previous.after != nil {
		previous.after(m, errDraftWriteSuperseded)
	}
	w.queued[snapshot.UID] = draftSave{chat: c, snapshot: snapshot, after: after}
}

func (m model) draftSaveOutstanding(c *chatScreen) bool {
	uid := c.huddle.UID
	return c.draftDirty || m.draftWrites.queued[uid].chat != nil ||
		m.draftWrites.active != nil && m.draftWrites.active.saves[uid].chat != nil
}

// Wait for local durability before leaving. A new edit supersedes the
// requested navigation rather than unexpectedly leaving after another edit.
func (m *model) retryDraftBeforeLeaving(c *chatScreen, leave func(*model) tea.Cmd) {
	generation := c.generation
	m.queueDraftWrite(c, c.localDraft(), func(m *model, err error) tea.Cmd {
		if err == nil && !m.draftWrites.stopping && m.chat == c && c.generation == generation && c.draftReview == nil {
			return leave(m)
		}
		return nil
	})
}

func (m *model) scheduleDraftWrites() tea.Cmd {
	w := &m.draftWrites
	if w.active != nil || len(w.queued) == 0 || w.tickPending {
		return nil
	}
	// Use a short window rather than postponing indefinitely while typing.
	w.tickPending = true
	return tea.Tick(draftWriteDelay, func(time.Time) tea.Msg { return draftWriteTick{} })
}

func (m *model) startDraftWrites() tea.Cmd {
	w := &m.draftWrites
	if w.active != nil || len(w.queued) == 0 {
		return nil
	}
	batch := &draftWriteBatch{saves: w.queued}
	w.active, w.queued = batch, nil
	store := m.draftStore
	// Bubble Tea commands may run late or never run during shutdown. The
	// shutdown path can join this write or run it itself, exactly once.
	batch.run = sync.OnceValue(func() draftWritesDone {
		result := draftWritesDone{batch: batch}
		for uid, save := range batch.saves {
			// Only read immutable snapshots, never the live chat or model.
			if err := store.save(save.snapshot); err != nil {
				if result.errs == nil {
					result.errs = make(map[string]error)
				}
				result.errs[uid] = err
			}
		}
		return result
	})
	return func() tea.Msg { return batch.run() }
}

func (m *model) finishDraftWrites(result draftWritesDone) tea.Cmd {
	w := &m.draftWrites
	if w.active == nil || w.active != result.batch {
		return nil
	}
	w.active = nil
	var cmds []tea.Cmd
	for uid, save := range result.batch.saves {
		err := result.errs[uid]
		if _, newer := w.queued[uid]; newer {
			err = errDraftWriteSuperseded
		} else {
			if err != nil {
				err = fmt.Errorf("save local draft: %w", err)
			} else {
				m.rememberDraft(uid, save.snapshot.Text)
			}
			save.chat.draftErr, save.chat.draftDirty = err, err != nil
		}
		if save.after != nil {
			cmds = append(cmds, save.after(m, err))
		}
	}
	return tea.Batch(cmds...)
}

func (m *model) drainDraftWrites() {
	for m.draftWrites.active != nil || len(m.draftWrites.queued) != 0 {
		m.startDraftWrites()
		m.finishDraftWrites(m.draftWrites.active.run())
	}
}

func (m *model) shutdownDrafts() error {
	m.draftWrites.stopping = true
	m.drainDraftWrites()
	m.flushDrafts() // Applying server results can queue new local snapshots.
	m.drainDraftWrites()

	var retry []*chatScreen
	if m.chat != nil && m.chat.draftDirty {
		retry = append(retry, m.chat)
	}
	for _, c := range m.drafts {
		if c != m.chat && c.draftDirty {
			retry = append(retry, c)
		}
	}
	for _, c := range retry {
		m.saveDraft(c)
	}
	m.drainDraftWrites()
	var err error
	for _, c := range retry {
		err = errors.Join(err, c.draftErr)
	}
	return err
}
