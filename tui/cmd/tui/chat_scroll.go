package main

import (
	"strconv"
	"strings"
)

type followAnchor struct {
	id        string
	timestamp int64
}

type followReply struct {
	followAnchor
	row int
}

func (c *chatScreen) followTarget(message chatMessage, finishedPrefix string) bool {
	if c.scrollMode != follow {
		return false
	}
	anchor := c.followAnchor
	streaming := strings.HasPrefix(message.ID, "stream:")
	if anchor.id == "" {
		return streaming || finishedPrefix != "" && strings.HasPrefix(message.ID, finishedPrefix)
	}
	// The worker replaces the stream ID on commit but keeps its timestamp.
	return message.ID == anchor.id || strings.HasPrefix(anchor.id, "stream:") &&
		!streaming && anchor.timestamp != 0 && message.Timestamp == anchor.timestamp
}

func (c *chatScreen) followFinishedPrefix() string {
	if c.followFinishedID == 0 {
		return ""
	}
	return strconv.FormatUint(c.followFinishedID, 10) + ":"
}

func (c *chatScreen) jumpTranscriptEdge(top bool) {
	if c.composerSize == composerMax || c.showInfo || c.showHelp || c.showTools {
		return
	}
	if top {
		c.jumpToTop, c.jumpToLatest = true, false
	} else {
		c.scrollToBottom(autoScroll)
	}
}

func (c *chatScreen) scrollToBottom(mode scrollMode) {
	c.scroll, c.scrollMode = 0, mode
	c.followAnchor = followAnchor{}
	c.jumpToTop, c.jumpToLatest = false, false
}

func (c *chatScreen) observeFollowState(next chatState, finished bool) {
	if next.Status == "running" && c.state.Status != "running" {
		c.followFinishedID = 0
		if c.scrollMode != fixed {
			c.scrollToBottom(follow)
		}
	}
	if finished {
		c.followFinishedID = next.FinishedReplyID
	}
}

func (c *chatScreen) resolveTranscriptScroll(maxScroll, latestEntry int, reply followReply) {
	// Fixed scrolling measures from the top of the last rendered transcript.
	top := max(0, c.scrollMax-c.scroll)
	switch {
	case c.jumpToTop:
		c.setManualTranscriptScroll(maxScroll)
	case c.jumpToLatest && latestEntry >= 0:
		c.setManualTranscriptScroll(max(0, maxScroll-latestEntry))
	case c.scrollMode == fixed:
		c.setManualTranscriptScroll(max(0, maxScroll-top))
	case c.scrollMode == follow:
		switch {
		case reply.id != "" && (reply.row <= maxScroll || c.followAnchor.id != ""):
			c.followAnchor = reply.followAnchor
			c.scroll = max(0, maxScroll-reply.row)
		case c.followAnchor.id != "":
			// If the pinned reply is temporarily absent, don't jump to the bottom.
			c.scroll = max(0, maxScroll-top)
		default:
			c.scroll = 0
		}
	default:
		c.scroll = 0
	}
	c.jumpToTop, c.jumpToLatest = false, false
	c.scrollMax = maxScroll
}

// Resolve the fork point against the freshly rendered normal transcript.
func (c *chatScreen) revealForkPoint() {
	entryID := c.jumpToEntry
	if entryID == "" || !c.ready {
		return
	}
	c.jumpToEntry = ""
	c.scrollToBottom(autoScroll)
	for i, message := range c.state.Messages {
		// The durable ID is also the prefix of the committed message ID.
		// ForkEntryID can be omitted if the message is no longer forkable.
		id, _, committed := strings.Cut(message.ID, ":")
		if message.ForkEntryID != entryID && (!committed || id != entryID) {
			continue
		}
		body := c.transcript.messages[i].body
		if body.placement.frame == c.transcript.frame && len(body.rows) > 0 {
			row := body.placement.start
			if message.Role == "user" && c.transcript.styled {
				row++ // Skip the padding before the prompt.
			}
			c.setManualTranscriptScroll(max(0, c.scrollMax-row))
			return
		}
	}
}

func (c *chatScreen) setManualTranscriptScroll(offset int) {
	if offset > 0 {
		c.scroll, c.scrollMode = offset, fixed
		c.followAnchor = followAnchor{}
	} else if c.scroll != 0 || c.scrollMode == fixed {
		// Don't snap back to the same reply after the user catches up.
		c.scrollToBottom(autoScroll)
	}
}
