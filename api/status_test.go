package pwkapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func serveStatusFrames(t *testing.T, w http.ResponseWriter, r *http.Request, frames []string) {
	t.Helper()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		t.Error(err)
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	for _, frame := range frames {
		if err := conn.Write(ctx, websocket.MessageText, []byte(frame)); err != nil {
			t.Error(err)
			return
		}
	}
}

func TestConnectStatus(t *testing.T) {
	for _, version := range []string{ProtocolVersion, "wrong"} {
		t.Run(version, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/proxy/huddles/status" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				if got := r.Header.Get(ProtocolVersionHeader); got != ProtocolVersion {
					t.Errorf("protocol version = %q, want %q", got, ProtocolVersion)
				}
				user, pass, ok := r.BasicAuth()
				if !ok || user != "test-user" || pass != "test-pass" {
					t.Error("missing basic auth")
				}
				w.Header().Set(ProtocolVersionHeader, version)
				var frames []string
				if version == ProtocolVersion {
					frames = []string{`{"queue_counts":{"a":2,"b":1}}`, `{"uid":"a","count":3}`, `{"uid":"b","count":0}`}
				}
				serveStatusFrames(t, w, r, frames)
			}))
			defer server.Close()
			client, err := NewClient("http://test-user:test-pass@"+strings.TrimPrefix(server.URL, "http://")+"/proxy", server.Client())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			dialCtx, cancelDial := context.WithCancel(ctx)
			conn, err := client.ConnectStatus(dialCtx)
			cancelDial()
			if version != ProtocolVersion {
				if conn != nil {
					conn.Close()
				}
				if conn != nil || err == nil || !strings.Contains(err.Error(), "incompatible protocol") {
					t.Fatalf("ConnectStatus() = %v, %v; want incompatible protocol error", conn, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			for _, want := range []StatusUpdate{
				{QueueCounts: map[string]int{"a": 2, "b": 1}},
				{UID: "a", Count: 3},
				{UID: "b", Count: 0},
			} {
				got, err := conn.Read(ctx)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("Read() = %#v, %v; want %#v", got, err, want)
				}
			}
		})
	}
}

func TestStatusReadFrameOrderAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames []string
	}{
		{"delta before snapshot", []string{`{"uid":"a","count":0}`}},
		{"null snapshot", []string{`{"queue_counts":null}`}},
		{"null snapshot count", []string{`{"queue_counts":{"a":null}}`}},
		{"repeated snapshot", []string{`{"queue_counts":{}}`, `{"queue_counts":{}}`}},
		{"missing delta count", []string{`{"queue_counts":{}}`, `{"uid":"a"}`}},
		{"negative delta count", []string{`{"queue_counts":{}}`, `{"uid":"a","count":-1}`}},
		{"invalid JSON", []string{`{`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set(ProtocolVersionHeader, ProtocolVersion)
				serveStatusFrames(t, w, r, tc.frames)
			}))
			defer server.Close()
			client, err := NewClient(server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, err := client.ConnectStatus(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if len(tc.frames) == 2 {
				got, err := conn.Read(ctx)
				if err != nil || got.QueueCounts == nil || len(got.QueueCounts) != 0 {
					t.Fatalf("Read() = %#v, %v; want non-nil empty snapshot", got, err)
				}
			}
			if _, err := conn.Read(ctx); err == nil {
				t.Fatal("Read() accepted invalid frame")
			}
		})
	}
}
