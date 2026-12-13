package pwkapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestWorkingHuddlesQueueOption(t *testing.T) {
	for _, tc := range []struct {
		name   string
		call   func(*Client, context.Context) (WorkingHuddles, error)
		query  string
		body   string
		queues map[string]int
		legacy bool
	}{
		{"with queue", (*Client).WorkingHuddles, "attention=true&queue=true&children=true",
			`{"working":["a"],"needs_attention":["b"],"child_counts":{"a":2},"child_running_counts":{"a":1},"queue_counts":{"a":3}}`, map[string]int{"a": 3}, false},
		{"without queue", (*Client).WorkingHuddlesWithoutQueue, "attention=true&children=true",
			`{"working":["a"],"needs_attention":["b"],"child_counts":{"a":2},"child_running_counts":{"a":1}}`, nil, false},
		{"legacy with queue", (*Client).WorkingHuddles, "attention=true&queue=true&children=true", `["a"]`, nil, true},
		{"legacy without queue", (*Client).WorkingHuddlesWithoutQueue, "attention=true&children=true", `["a"]`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/huddles/working" || r.URL.RawQuery != tc.query {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				w.Header().Set(ProtocolVersionHeader, ProtocolVersion)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, err := NewClient(server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := WorkingHuddles{Working: []string{"a"}, Queues: tc.queues}
			if !tc.legacy {
				want.Attention = []string{"b"}
				want.Children = map[string]int{"a": 2}
				want.RunningChildren = map[string]int{"a": 1}
			}
			got, err := tc.call(client, context.Background())
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v, %v; want %#v", got, err, want)
			}
		})
	}
}
