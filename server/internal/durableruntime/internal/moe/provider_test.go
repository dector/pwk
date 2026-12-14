package moe

import (
	"net/http"
	"testing"
)

func TestMoeProviderBaseCanonicalization(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"HTTP://LOCALHOST:00080/api/./discard/../v1///", "http://localhost/api/v1"},
		{"https://EXAMPLE.test:443/v1//.", "https://example.test/v1/"},
		{"https://EXAMPLE.test:80/../v1", "https://example.test:80/v1"},
		{"http://[0:0:0:0:0:0:0:1]:80/v1", "http://[::1]/v1"},
		{"http://[2001:0DB8:0:0::1]:8000/v1", "http://[2001:db8::1]:8000/v1"},
		{"http://localhost:80/../../", "http://localhost"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			base, err := ParseProviderBase(tc.raw)
			if err != nil || base.String() != tc.want {
				t.Fatalf("got %v, %v; want %s", base, err, tc.want)
			}
		})
	}
	for _, raw := range []string{
		"file:///v1", "http://user@localhost/v1", "http://localhost/v1?", "http://localhost/v1#",
		"http://localhost/%2fv1", `http://localhost/v1\private`, "http://localhost:65536/v1", "http://[fe80::1%25lo]/v1",
	} {
		if _, err := ParseProviderBase(raw); err == nil {
			t.Errorf("unexpectedly accepted %q", raw)
		}
	}
}

func TestMoeProviderAllowlist(t *testing.T) {
	base, err := ParseProviderBase("http://127.0.0.1:12345/v1/")
	if err != nil {
		t.Fatal(err)
	}
	b := &Backend{base: base}
	for _, tc := range []struct {
		method, path string
		allowed      bool
	}{
		{"GET", "/v1/models", true}, {"POST", "/v1/chat/completions", true}, {"POST", "/v1/responses", true},
		{"GET", "/v1/tools", true}, {"POST", "/v1/tools/web-search", true}, {"POST", "/v1/tools/web-fetch", true},
		{"GET", "/v1/tools?format=openapi", false}, {"POST", "/v1/tools/other", false}, {"GET", "/v1/tools/web-fetch", false},
		{"GET", "http://example.test/v1/tools", false}, {"POST", "/v1/tools/%77eb-fetch", false},
		{"GET", "/v1/chat/completions", false}, {"POST", "/v1/../v1/responses", false}, {"POST", "/v1/responses?extra=1", false},
		{"POST", "/v1/%72esponses", false}, {"POST", "http://example.test/v1/responses", false},
	} {
		raw := tc.path
		if raw[0] == '/' {
			raw = "http://127.0.0.1:12345" + raw
		}
		req, err := http.NewRequest(tc.method, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		if allowed := b.allow(req) == nil; allowed != tc.allowed {
			t.Errorf("%s %s: allowed = %v", tc.method, raw, allowed)
		}
	}
}
