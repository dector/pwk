package pwkapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/coder/websocket"
)

func TestDialChatBootID(t *testing.T) {
	for _, tc := range []struct {
		name     string
		bootID   string
		reply    []string
		redirect bool
		want     bool
	}{
		{name: "match", bootID: "test-boot", reply: []string{"true"}, want: true},
		{name: "mismatch", bootID: "test-boot", reply: []string{"false"}},
		{name: "older server", bootID: "test-boot"},
		{name: "duplicate replies", bootID: "test-boot", reply: []string{"true", "true"}},
		{name: "opt out", reply: []string{"true"}},
		{name: "redirect", bootID: "test-boot", reply: []string{"true"}, redirect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upgrade := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				want := tc.bootID
				if tc.redirect {
					want = ""
				}
				if got := r.Header.Get(bootIDHeader); got != want {
					t.Errorf("boot ID = %q, want %q", got, want)
				}
				w.Header().Set(ProtocolVersionHeader, ProtocolVersion)
				for _, value := range tc.reply {
					w.Header().Add(sameBootHeader, value)
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.CloseNow()
			}))
			defer upgrade.Close()
			baseURL := upgrade.URL
			if tc.redirect {
				redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					http.Redirect(w, r, upgrade.URL+r.URL.Path, http.StatusTemporaryRedirect)
				}))
				defer redirect.Close()
				baseURL = redirect.URL
			}
			client, err := NewClient(baseURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			conn, err := client.DialChatWithBootID(context.Background(), "test", false, tc.bootID)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if got := conn.SameBoot(); got != tc.want {
				t.Errorf("SameBoot() = %v, want %v", got, tc.want)
			}
		})
	}
}
