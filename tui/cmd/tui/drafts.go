package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// One file per server URL and huddle, including the base revision for offline edits.
type draftStore string

type localDraft struct {
	UID      string   `json:"uid"`
	Title    string   `json:"title"`
	CWD      string   `json:"cwd"`
	Text     string   `json:"text"`
	Tone     chatTone `json:"tone,omitempty"`
	Revision int64    `json:"revision,omitempty"`
	Pending  bool     `json:"pending,omitempty"`
	Recovery *string  `json:"recovery,omitempty"`
}

func draftKey(value string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

func newDraftStore(serverURL string) (draftStore, error) {
	config, err := userConfigPath()
	if err != nil {
		return "", err
	}
	return draftStore(filepath.Join(filepath.Dir(config), "drafts", draftKey(serverURL))), nil
}

func draftFilename(uid string) string {
	return draftKey(uid) + ".json"
}

func (s draftStore) filename(uid string) string {
	return filepath.Join(string(s), draftFilename(uid))
}

type draftIndex struct {
	saved       map[string]string
	pending     []localDraft
	recovery    []huddle
	recoveryErr error
}

// Read each draft once for the history list, queued edits (including offline
// clears), and, if the server is unavailable, the recovery list.
func (s draftStore) index(recoverOffline bool) draftIndex {
	var index draftIndex
	if s == "" {
		return index
	}
	entries, err := os.ReadDir(string(s))
	if err != nil {
		if recoverOffline && !errors.Is(err, os.ErrNotExist) {
			index.recoveryErr = err
		}
		return index
	}
	index.saved = make(map[string]string, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		draft, err := readLocalDraft(filepath.Join(string(s), entry.Name()))
		if err != nil {
			if recoverOffline && !errors.Is(err, os.ErrNotExist) {
				index.recoveryErr = errors.Join(index.recoveryErr, err)
			}
			continue
		}
		if draft.Text != "" {
			index.saved[draft.UID] = draft.Text
		}
		if draft.needsSync() {
			index.pending = append(index.pending, draft)
		}
		if recoverOffline && (draft.Text != "" || draft.Recovery != nil && *draft.Recovery != "") {
			var savedAt time.Time
			if info, err := entry.Info(); err == nil {
				savedAt = info.ModTime()
			}
			index.recovery = append(index.recovery, huddle{wireHuddle: wireHuddle{
				UID: draft.UID, Title: draft.Title, CWD: draft.CWD, UpdatedAt: savedAt,
			}})
		}
	}
	slices.SortStableFunc(index.recovery, func(a, b huddle) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return index
}

func (d localDraft) needsSync() bool {
	// Stage 1 drafts have no revision and have never been synced.
	return d.Pending || d.Revision == 0 && d.Text != ""
}

func (d localDraft) restore(c *chatScreen) {
	c.draft, c.cursor = d.Text, len([]rune(d.Text))
	c.draftSync.revision, c.draftSync.pending = d.Revision, d.needsSync()
	c.recoveryCopy = d.Recovery
	if validTone(d.Tone) {
		c.toneSelection = d.Tone
	}
}

func readLocalDraft(path string) (localDraft, error) {
	var draft localDraft
	data, err := os.ReadFile(path)
	if err != nil {
		return draft, err
	}
	if err := json.Unmarshal(data, &draft); err != nil {
		return localDraft{}, err
	}
	if draft.UID == "" || filepath.Base(path) != draftFilename(draft.UID) {
		return localDraft{}, fmt.Errorf("invalid huddle ID in local draft")
	}
	return draft, nil
}

func (s draftStore) load(uid string) (localDraft, error) {
	draft, err := readLocalDraft(s.filename(uid))
	if errors.Is(err, os.ErrNotExist) {
		return localDraft{}, nil
	}
	return draft, err
}

func (s draftStore) save(draft localDraft) error {
	path := s.filename(draft.UID)
	if draft.Text == "" && draft.Tone == "" && draft.Revision == 0 && !draft.Pending && draft.Recovery == nil {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := json.Marshal(draft)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(string(s), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(string(s), ".draft-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	// Rename only after the private temporary file is fully written.
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (m model) loadDraft(c *chatScreen, uid string) {
	draft, err := m.draftStore.load(uid)
	if err != nil {
		c.draftErr = fmt.Errorf("load local draft: %w", err)
		return
	}
	draft.restore(c)
}

func (m *model) applyDraftIndex(index draftIndex) {
	m.savedDrafts = index.saved
	// The history load may have read disk before a queued write finished.
	for uid, c := range m.drafts {
		m.rememberDraft(uid, c.draft)
	}
	for _, draft := range index.pending {
		if m.drafts[draft.UID] != nil {
			continue
		}
		if m.drafts == nil {
			m.drafts = make(map[string]*chatScreen)
		}
		c := &chatScreen{
			huddle: huddle{wireHuddle: wireHuddle{UID: draft.UID, Title: draft.Title, CWD: draft.CWD}},
			motto:  pickStartupMotto(),
		}
		draft.restore(c)
		m.drafts[draft.UID] = c
	}
}

// A disk index can lag behind live editors, including newly created drafts
// and clears that have not yet been written.
func (m model) localRecoveryHuddles(saved []huddle) []huddle {
	hasDraft := func(c *chatScreen) bool {
		return c.draft != "" || c.recoveryCopy != nil && *c.recoveryCopy != ""
	}
	seen := make(map[string]bool, len(saved))
	saved = slices.DeleteFunc(saved, func(h huddle) bool {
		seen[h.UID] = true
		c := m.drafts[h.UID]
		return c != nil && !hasDraft(c)
	})
	for uid, c := range m.drafts {
		if !seen[uid] && hasDraft(c) {
			saved = append(saved, c.huddle)
		}
	}
	slices.SortStableFunc(saved, func(a, b huddle) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return saved
}
