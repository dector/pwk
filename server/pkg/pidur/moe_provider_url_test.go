package pidur

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
			base, err := parseMoeBase(tc.raw)
			if err != nil || base.String() != tc.want {
				t.Fatalf("got %v, %v; want %s", base, err, tc.want)
			}
		})
	}
	for _, raw := range []string{
		"file:///v1", "http://user@localhost/v1", "http://localhost/v1?", "http://localhost/v1#",
		"http://localhost/%2fv1", `http://localhost/v1\private`, "http://localhost:65536/v1", "http://[fe80::1%25lo]/v1",
	} {
		if _, err := parseMoeBase(raw); err == nil {
			t.Errorf("unexpectedly accepted %q", raw)
		}
	}
}

// Exercise the real Fetch bridge and Go activation/recovery exchange without
// needing a built worker bundle. All network destinations are loopback.
func TestMoeProviderURLsFromSavedCommands(t *testing.T) {
	var currentHits, savedHits, recoveryHits, otherHits, redirectHits atomic.Int32
	current := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /v1//models":
			currentHits.Add(1)
		case "GET /redirect/models":
			redirectHits.Add(1)
			http.Redirect(w, r, "/v1//models", http.StatusFound)
		default:
			t.Errorf("unexpected request to current provider: %s %s (Host %s)", r.Method, r.URL, r.Host)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer current.Close()
	saved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /old/models", "POST /old/chat/completions", "POST /old/responses":
			savedHits.Add(1)
		case "GET /recovery/models", "POST /recovery/chat/completions", "POST /recovery/responses":
			recoveryHits.Add(1)
		default:
			t.Errorf("unexpected request to saved provider: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer saved.Close()
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { otherHits.Add(1) }))
	defer other.Close()
	defaultBase := strings.Replace(current.URL, "127.0.0.1", "LOCALHOST", 1) + "/skip/../v1//."
	savedBase := saved.URL + "/skip/.%2E/old/"
	recoveryBase := saved.URL + "/recovery"
	redirectBase := current.URL + "/redirect"
	otherBase := other.URL + "/v1"
	t.Setenv("PWK_PROVIDER_BASE_URL", defaultBase)
	otherJSON, _ := json.Marshal(otherBase)
	source := fmt.Sprintf(`
const other = %s;
const env = process.env.PWK_PROVIDER_BASE_URL;
async function allowed(raw) {
  const base = raw.replace(/\/+$/, "");
  if (!hostAllowedBaseURL(raw)) throw Error("base not registered: " + raw);
  for (const [path, method] of [["/models", "GET"], ["/chat/completions", "POST"], ["/responses", "POST"]]) {
    if (!(await fetch(base + path, { method })).ok) throw Error("request rejected");
  }
}
async function denied(url, options) {
  try { await fetch(url, options); } catch { return; }
  throw Error("request was sent: " + url);
}
async function run(c) {
  if (hostAllowedBaseURL(other)) throw Error("guest URL was registered");
  await denied(other + "/models");
  if (c.method === "preview") {
    if (!hostAllowedBaseURL(env)) throw Error("default missing");
    if (!(await fetch(env + "/models")).ok) throw Error("default URL rejected");
    await denied(env + "/models", { headers: { Host: "unexpected.test" } });
    return { config: { base_url: other } };
  }
  if (c.huddleId === "redirect") {
    if (!hostAllowedBaseURL(c.config.base_url)) throw Error("redirect fixture not registered");
    await denied(c.config.base_url + "/models");
    return {};
  }
  if (!c.recoveryConfigs) {
    await allowed(c.config.base_url);
    const base = c.config.base_url.replace(/\/+$/, "");
    await denied(base + "/models", { method: "POST" });
    await denied(base + "/responses");
    await denied(base + "/responses?", { method: "POST" });
    await denied(base + "/%%72esponses", { method: "POST" });
    await denied(base + "/responses/", { method: "POST" });
    await denied(base + "/private");
    return { recoveryHuddles: ["recover"] };
  }
  await allowed(c.recoveryConfigs.recover.base_url);
  return {};
}
function call(c, complete) {
  run(c).then(result => complete({ ok: true, ...result }),
    error => complete({ ok: false, code: "engine_error", error: String(error) }));
}
export { call as preview, call as submit, call as interrupt };
export function dispatch(data) {
  const c = JSON.parse(data);
  call(c, result => hostEmit(JSON.stringify({ id: c.id, ...result })));
}
export function shutdown() { hostClosed(); }
`, otherJSON)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	w, err := NewEmbeddedMoeWorker(ctx, source, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	config, err := w.Preview(ctx, t.TempDir())
	if err != nil || config.BaseURL != defaultBase {
		t.Fatalf("preview didn't use host-owned base: %+v, %v", config, err)
	}
	config.BaseURL = savedBase
	w.LoadProjectRecoveryConfig(func(_ context.Context, _, id string) (Config, error) {
		if id != "recover" {
			return Config{}, fmt.Errorf("unexpected recovery ID: %q", id)
		}
		saved := config
		saved.BaseURL = recoveryBase
		return saved, nil
	})
	sub, err := w.Subscribe(ctx, "saved", config)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	redirect := config
	redirect.BaseURL = redirectBase
	if err := w.Prepare(ctx, "redirect", redirect); err != nil {
		t.Fatal(err)
	}
	if currentHits.Load() != 1 || savedHits.Load() != 3 || recoveryHits.Load() != 3 || otherHits.Load() != 0 || redirectHits.Load() != 1 {
		t.Fatalf("unexpected provider hits: default=%d saved=%d recovery=%d unregistered=%d redirect=%d",
			currentHits.Load(), savedHits.Load(), recoveryHits.Load(), otherHits.Load(), redirectHits.Load())
	}
}

func TestMoeSavedProviderURLWithGuest(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	var currentHits, oldDiscovery, oldCompletion atomic.Int32
	current := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		currentHits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer current.Close()
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /historical/models":
			oldDiscovery.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /historical/chat/completions":
			oldCompletion.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"old provider reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			t.Errorf("unexpected historical request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer old.Close()
	t.Setenv("PWK_PROVIDER_BASE_URL", current.URL+"/v1")
	t.Setenv("PWK_MODEL", "fixture")
	t.Setenv("PWK_PROVIDER_API_KEY", "fake-only")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	w, err := NewMoeWorker(ctx, bundle, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	config, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Use a saved Bun-style base URL from a different origin and path.
	config.BaseURL = strings.Replace(old.URL, "127.0.0.1", "LOCALHOST", 1) + "/v1/../historical"
	sub, err := w.Subscribe(ctx, "saved", config)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	if _, err := w.Submit(ctx, "saved", config, "saved-request", "hello", ""); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case frame := <-sub.Frames:
			if frame.State.Error != "" {
				t.Fatal(frame.State.Error)
			}
			for _, msg := range frame.State.Messages {
				if msg.Role == "assistant" && msg.Content == "old provider reply" {
					if currentHits.Load() != 0 || oldDiscovery.Load() == 0 || oldCompletion.Load() != 1 {
						t.Fatalf("unexpected provider hits: current=%d historical discovery=%d historical completions=%d",
							currentHits.Load(), oldDiscovery.Load(), oldCompletion.Load())
					}
					return
				}
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for the historical provider reply")
		}
	}
}
