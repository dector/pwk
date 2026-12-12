//go:build !feat.gitloom

package main

import tea "charm.land/bubbletea/v2"

const gitloomEnabled = false

func gitloomBootID() string { return "" }

func (m *model) openHistoryGitloom(huddle) tea.Cmd { return nil }
func (m *model) finishGitloomOpen(bool) tea.Cmd    { return nil }
