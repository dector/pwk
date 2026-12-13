package moe

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestListModels(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fake-key" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"pwk/sol-6.2+auto"},{"id":"other"},{"id":"other"},{"id":"bad id"},null,{"id":7}]}`))
	}))
	defer provider.Close()
	base, err := ParseProviderBase(provider.URL + "/v1/")
	if err != nil {
		t.Fatal(err)
	}
	backend := &Backend{base: base, apiKey: "fake-key"}
	models, err := backend.ListModels(t.Context())
	if err != nil || !slices.Equal(models, []string{"pwk/sol-6.2+auto", "other"}) {
		t.Fatalf("ListModels = %q, %v", models, err)
	}
}
