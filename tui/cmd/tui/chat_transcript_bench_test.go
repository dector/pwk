package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func BenchmarkTranscript(b *testing.B) {
	for _, n := range []int{20, 500} {
		for _, scenario := range []string{"warm", "stream", "cold"} {
			b.Run(strconv.Itoa(n)+"/"+scenario, func(b *testing.B) {
				messages := make([]chatMessage, 0, 2*n)
				for i := range n {
					messages = append(messages,
						chatMessage{Role: "user", Content: strings.Repeat("Please check the implementation and explain the result. ", 3)},
						chatMessage{Role: "assistant", Content: "I checked the **implementation**.\n\n- First result\n- Second result", Thinking: "**Plan**\nInspect the current code.",
							ID: strconv.Itoa(i), ToolCalls: []toolCall{{Name: "read", Status: "succeeded", Arguments: map[string]json.RawMessage{"path": json.RawMessage(`"main.go"`)}}}},
					)
				}
				last := &messages[len(messages)-1]
				last.ID = "stream:reply"
				content := last.Content
				c := &chatScreen{state: chatState{Messages: messages}, motto: "A transcript benchmark"}
				m := model{chat: c}
				s := &screen{width: 80, styled: true}
				if scenario != "cold" {
					m.transcriptLines(s, c, 80, 24, false)
				}
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					switch scenario {
					case "stream":
						last.Content = content + "\n\nStreaming update " + strconv.Itoa(i)
					case "cold":
						c = &chatScreen{state: chatState{Messages: messages}, motto: c.motto}
						m.chat = c
					}
					m.transcriptLines(s, c, 80, 24, false)
				}
			})
		}
	}
}
