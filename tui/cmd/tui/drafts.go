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

// One file per server URL and huddle. An empty composer has no file.
type draftStore string

type localDraft struct {
	UID   string `json:"uid"`
	Title string `json:"title"`
	CWD   string `json:"cwd"`
	Text  string `json:"text"`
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

// Index filenames without reading draft text into the history list.
func (s draftStore) savedFiles() map[string]bool {
	if s == "" {
		return nil
	}
	entries, err := os.ReadDir(string(s))
	if err != nil {
		return nil
	}
	files := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Type().IsRegular() && filepath.Ext(entry.Name()) == ".json" {
			files[entry.Name()] = true
		}
	}
	return files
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

func (s draftStore) load(uid string) (string, error) {
	draft, err := readLocalDraft(s.filename(uid))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return draft.Text, err
}

func (s draftStore) save(h huddle, text string) error {
	path := s.filename(h.UID)
	if text == "" {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := json.Marshal(localDraft{UID: h.UID, Title: h.Title, CWD: h.CWD, Text: text})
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

func (s draftStore) recoveryHuddles() ([]huddle, error) {
	entries, err := os.ReadDir(string(s))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var huddles []huddle
	var readErr error
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		draft, err := readLocalDraft(filepath.Join(string(s), entry.Name()))
		if err != nil {
			readErr = errors.Join(readErr, err)
			continue
		}
		var savedAt time.Time
		if info, err := entry.Info(); err == nil {
			savedAt = info.ModTime()
		}
		huddles = append(huddles, huddle{UID: draft.UID, Title: draft.Title, CWD: draft.CWD, UpdatedAt: savedAt})
	}
	slices.SortStableFunc(huddles, func(a, b huddle) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return huddles, readErr
}

func (m *model) saveDraft(c *chatScreen) {
	if m.draftStore == "" || c.huddle.UID == "" {
		return
	}
	c.draftErr = m.draftStore.save(c.huddle, c.draft)
	c.draftDirty = c.draftErr != nil
	if c.draftErr != nil {
		c.draftErr = fmt.Errorf("save local draft: %w", c.draftErr)
		return
	}
	name := draftFilename(c.huddle.UID)
	if c.draft == "" {
		delete(m.savedDraftFiles, name)
	} else {
		if m.savedDraftFiles == nil {
			m.savedDraftFiles = make(map[string]bool)
		}
		m.savedDraftFiles[name] = true
	}
}
