package durable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Use Bun to write real Durable entries without running a model or a tool.
const moeToolResultFixture = `
import { mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { Harness, createRegistry, defineDoc } from "@earendil-works/pi-durable";
import { createModels } from "@earendil-works/pi-ai/models";
import { openSqliteStorage } from "./sqlite.ts";
const { TOOL_STORE: path, TOOL_DATA: dir, TOOL_PHASE: phase } = process.env;
const bindings = defineDoc({ kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }), checkpointWhen: (_v, _o, info) => info.deltasSinceBase >= 32 });
const open = async path => {
  await mkdir(dirname(path), { recursive: true });
  return Harness.open(await openSqliteStorage(path), { models: createModels(), registry: createRegistry() }, context);
};
const options = huddle => ({ ownership: { kind: "ownerless" }, async init(tx, id) {
  if (huddle) (await tx.doc(bindings)).ids["huddle:" + huddle] = id;
} });
const content = [{ type: "text", text: "Child said: héllo 🐝\n" }, { type: "image", data: "AQ==", mimeType: "image/png" }];
const result = (tx, id, fields = {}, kind = "pi.tool-result") => tx.appendEntry(id, {
  kind, model: [{ role: "toolResult", timestamp: 0, toolCallId: "call_worker", toolName: "worker", isError: true, content, ...fields }],
});
const stringifyIDs = entries => JSON.stringify(Object.fromEntries(Object.entries(entries).map(([key, entry]) => [key, String(entry.id)])));
if (phase === "seed") {
  const h = await open(path);
  let entries;
  try {
    const source = await h.createConversation(options("source"), context);
    const first = await source.commit(tx => result(tx, source.id), context);
    await source.fork(first.id, options("branch"), context);
    const sibling = await h.createConversation(options("sibling"), context);
    entries = {
      first,
      tail: await source.commit(tx => result(tx, source.id), context),
      wrongKind: await source.commit(tx => result(tx, source.id, {}, "fixture.not-a-tool-result"), context),
      malformed: await source.commit(tx => result(tx, source.id, { content: [{ text: "missing type" }] }), context),
      sibling: await sibling.commit(tx => result(tx, sibling.id), context),
    };
  } finally { await h.close(context); }
  const legacy = await open(join(dir, "legacy", "agent.sqlite"));
  try {
    const root = await legacy.root(context);
    const other = await legacy.createConversation(options(), context);
    entries.legacy = await root.commit(tx => result(tx, root.id), context);
    entries.legacyOther = await other.commit(tx => result(tx, other.id), context);
  } finally { await legacy.close(context); }
  console.log(stringifyIDs(entries));
} else if (phase === "pending") {
  const h = await open(path);
  try {
    const { ids } = await h.snapshot(bindings, context);
    const source = await h.conversation(ids["huddle:source"], context);
    const oversized = await source.commit(async tx => {
      // Below 8 MiB in JS code units, but above it once serialized to UTF-8.
      const entry = await result(tx, source.id, { content: [{ type: "text", text: "é".repeat(4 * 1024 * 1024) }] });
      await tx.createSubmission({ conversationId: source.id, type: "input", status: "queued", requestId: "pending" });
      return entry;
    }, context);
    console.log(stringifyIDs({ oversized }));
  } finally { await h.close(context); }
} else {
  const storage = await openSqliteStorage(path, false);
  try {
    const { items } = await storage.scanSubmissions({}, 2, undefined, context);
    if (items.length !== 1 || items[0].status !== "queued" || items[0].requestId !== "pending") throw Error("lookup changed pending work");
  } finally { await storage.close(context); }
}
`

func TestMoeToolResult(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is required to generate the cross-engine fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	var requests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/models" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
	}))
	defer provider.Close()
	t.Setenv("PWK_PROVIDER_BASE_URL", provider.URL+"/v1")
	t.Setenv("PWK_PROVIDER_API_KEY", "fake-only")
	t.Setenv("PWK_MODEL", "fixture")

	ids := map[string]string{}
	fixture := func(phase string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, bun, "--no-env-file", "-")
		cmd.Dir = filepath.Join("..", "..", "..", "worker")
		cmd.Stdin = strings.NewReader(moeToolResultFixture)
		cmd.Env = append(os.Environ(), "TOOL_PHASE="+phase, "TOOL_DATA="+dir,
			"TOOL_STORE="+filepath.Join(dir, "directories", moeFixtureDirectory, "agent.sqlite"))
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Bun tool result fixture %s: %v\n%s", phase, err, output)
		}
		if phase != "verify" {
			if err := json.Unmarshal(output, &ids); err != nil {
				t.Fatalf("decode fixture %s: %v\n%s", phase, err, output)
			}
		}
	}
	fixture("seed")
	newWorker := func() *Worker {
		t.Helper()
		w, err := NewMoeWorker(ctx, bundle, dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
	w := newWorker()
	legacy, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared, wrong := legacy, legacy
	shared.DirectoryKey = moeFixtureDirectory
	wrong.ProjectUUID = moeFixtureProject

	check := func(huddle string, cfg Config, entry string) {
		t.Helper()
		result, err := w.ToolResult(ctx, huddle, cfg, entry)
		if err != nil || result.EntryID != entry || result.CallID != "call_worker" || result.Name != "worker" || !result.IsError {
			t.Fatalf("tool result %s/%s: %+v, %v", huddle, entry, result, err)
		}
		want := []map[string]string{{"type": "text", "text": "Child said: héllo 🐝\n"}, {"type": "image", "data": "AQ==", "mimeType": "image/png"}}
		var content []map[string]string
		data, err := json.Marshal(result.Content)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &content); err != nil || !reflect.DeepEqual(content, want) {
			t.Fatalf("tool result content: %s, %v", data, err)
		}
	}
	reject := func(huddle string, cfg Config, entry, want string) {
		t.Helper()
		_, err := w.ToolResult(ctx, huddle, cfg, entry)
		var code *Error
		if !errors.As(err, &code) || code.Code != want {
			t.Fatalf("tool result %s/%s: want %s, got %v", huddle, entry, want, err)
		}
	}

	sub, err := w.Subscribe(ctx, "source", shared)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	before := requests.Load()
	lookup := shared
	lookup.Model = "not-the-active-model"
	check("source", lookup, ids["first"])
	check("branch", shared, ids["first"])
	reject("branch", shared, ids["tail"], "not_found")
	reject("source", shared, ids["sibling"], "not_found")
	reject("source", shared, ids["wrongKind"], "not_found")
	reject("source", shared, ids["malformed"], "not_found")
	reject("source", wrong, ids["first"], "configuration")
	if requests.Load() != before {
		t.Fatal("active lookup contacted the provider")
	}
	sub.Cancel()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	fixture("pending")
	w = newWorker()
	check("source", lookup, ids["first"])
	check("branch", shared, ids["first"])
	check("legacy", legacy, ids["legacy"])
	check("legacy", shared, ids["legacy"])
	reject("legacy", legacy, ids["legacyOther"], "not_found")
	reject("source", wrong, ids["first"], "not_found")
	reject("missing", shared, ids["first"], "not_found")
	reject("source", shared, "0"+ids["first"], "not_found")
	reject("source", shared, ids["oversized"], "result_too_large")
	check("source", shared, ids["tail"])
	if requests.Load() != before {
		t.Fatal("cold lookup contacted the provider")
	}
	w.mu.Lock()
	active, live := len(w.process.active), len(w.process.live)
	w.mu.Unlock()
	if active != 0 || live != 0 {
		t.Fatalf("cold lookup activated huddles: active=%d live=%d", active, live)
	}
	for _, path := range []string{filepath.Join(dir, "missing"), filepath.Join(dir, "projects", wrong.ProjectUUID)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("lookup created a missing store at %s: %v", path, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	fixture("verify")
}
