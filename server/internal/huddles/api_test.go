package huddles

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestHuddleAPI(t *testing.T) {
	store, err := Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	mux := http.NewServeMux()
	e := &presetTestEngine{}
	Register(mux, store, e, RegisterOptions{})
	chat := RegisterChat(mux, store, e)
	chat.bootID = "test-boot"
	defer chat.Close()

	body, err := json.Marshal(map[string]string{"cwd": t.TempDir(), "title": "Test huddle"})
	if err != nil {
		t.Fatal(err)
	}
	created := httptest.NewRecorder()
	mux.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/huddles", bytes.NewReader(body)))
	var huddle Huddle
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &huddle) != nil || huddle.UID == "" {
		t.Fatalf("expected a created huddle, got %d %q", created.Code, created.Body.String())
	}
	if got := created.Header().Get("Location"); got != "/huddles/"+huddle.UID {
		t.Fatalf("unexpected Location: %q", got)
	}
	for _, path := range []string{"/sessions", "/sessions/" + huddle.UID + "/connect"} {
		legacy := httptest.NewRecorder()
		mux.ServeHTTP(legacy, httptest.NewRequest(http.MethodGet, path, nil))
		if legacy.Code != http.StatusNotFound {
			t.Fatalf("legacy route %s returned %d, want 404", path, legacy.Code)
		}
	}

	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	chatURL := server.URL + "/huddles/" + huddle.UID + "/connect"
	for _, tc := range []struct {
		name string
		ids  []string
		want string
	}{
		{name: "same boot", ids: []string{"test-boot"}, want: "true"},
		{name: "different boot", ids: []string{"other-boot"}},
		{name: "duplicate IDs", ids: []string{"test-boot", "test-boot"}},
		{name: "no ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := make(http.Header)
			for _, id := range tc.ids {
				headers.Add("PWK-Boot-ID", id)
			}
			conn, res, err := websocket.Dial(ctx, chatURL, &websocket.DialOptions{HTTPHeader: headers})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if got := res.Header.Get("PWK-Same-Boot"); got != tc.want {
				t.Errorf("PWK-Same-Boot = %q, want %q", got, tc.want)
			}
			if res.Header.Get("PWK-Boot-ID") != "" {
				t.Error("server sent its boot ID")
			}
		})
	}
	conn, _, err := websocket.Dial(ctx, chatURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	var activity activityFrame
	if err := wsjson.Read(ctx, conn, &activity); err != nil || activity.Type != "activity" {
		t.Fatalf("expected initial activity frame, got %+v: %v", activity, err)
	}
	var frame struct {
		Type   string          `json:"type"`
		Huddle Huddle          `json:"huddle"`
		Legacy json.RawMessage `json:"session"`
	}
	if err := wsjson.Read(ctx, conn, &frame); err != nil || frame.Type != "huddle" || frame.Huddle.UID != huddle.UID || len(frame.Legacy) != 0 {
		t.Fatalf("expected huddle metadata frame, got %+v: %v", frame, err)
	}
}
