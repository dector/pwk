package main

import (
	"cmp"
	"slices"
	"strings"
)

type workerEntry struct {
	RequestID string `json:"requestId"`
	Prompt    string `json:"prompt"`
	Timestamp int64  `json:"timestamp"`
	ChildUID  string `json:"childUid"`
	Status    string `json:"status"`
	Output    string `json:"output"`
}

func (c *chatScreen) activeWorker() string {
	for _, worker := range c.workers {
		if worker.Status == "running" {
			return worker.RequestID
		}
	}
	return ""
}

func (c *chatScreen) updateWorker(entry workerEntry) {
	for i, old := range c.workers {
		if old.RequestID == entry.RequestID {
			c.workers[i] = entry
			return
		}
	}
	const limit = 20
	c.workers = append(c.workers, entry)
	slices.SortStableFunc(c.workers, func(a, b workerEntry) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
	if len(c.workers) > limit {
		c.workers = c.workers[1:]
	}
}

func (c *chatScreen) acknowledgeWorker(entry workerEntry) {
	if c.pending == nil || c.pending.Type != "worker" || c.pending.RequestID != entry.RequestID {
		return
	}
	if c.pending.matchesDraft(c.draft) {
		c.draft, c.cursor = "", 0
	}
	c.pending = nil
	c.notice = ""
}

func (w workerEntry) label() string {
	var marker string
	switch w.Status {
	case "running":
		marker = "·"
	case "done":
		marker = "✓"
	default:
		marker = "✗"
	}
	return marker + " worker · " + w.Status + " · " + strings.Join(strings.Fields(plain(w.Prompt)), " ")
}
