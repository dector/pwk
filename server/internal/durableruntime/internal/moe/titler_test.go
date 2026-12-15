package moe

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSuggestTitle(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"success", http.StatusOK, `{"title":"A short title"}`},
		{"unavailable", http.StatusForbidden, `{"error":"private upstream details"}`},
		{"redirect", http.StatusTemporaryRedirect, ""},
		{"oversized", http.StatusOK, strings.Repeat(" ", 4096) + `{"title":"A short title"}`},
		{"control characters", http.StatusOK, `{"title":"\u001b[31mA short title"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/tools/titler" || r.Header.Get("Authorization") != "Bearer fixture-key" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var request struct {
					Messages  []map[string]string `json:"messages"`
					MaxLength int                 `json:"max_length"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 1 ||
					request.Messages[0]["role"] != "user" || request.Messages[0]["content"] != "First prompt" || request.MaxLength != 60 {
					t.Errorf("unexpected body: %+v (%v)", request, err)
				}
				w.Header().Set("Location", "/must-not-follow")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer provider.Close()
			base, err := ParseProviderBase(provider.URL + "/v1/")
			if err != nil {
				t.Fatal(err)
			}
			b := Backend{base: base, apiKey: "fixture-key"}
			title, err := b.SuggestTitle(t.Context(), "First prompt")
			switch tc.name {
			case "success":
				if err != nil || title != "A short title" {
					t.Fatalf("got %q, %v", title, err)
				}
			case "unavailable":
				if !errors.Is(err, ErrTitlerUnavailable) {
					t.Fatalf("got %v, want unavailable", err)
				}
			default:
				if err == nil || title != "" {
					t.Fatalf("got %q, %v, want failure", title, err)
				}
			}
		})
	}
}
