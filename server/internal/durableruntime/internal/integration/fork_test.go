package integration_test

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
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

// Seed committed history with Bun. No scheduler or provider is needed.
const moeForkFixture = `
import { mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { AgentDoc, Harness, createRegistry, defineDoc } from "@earendil-works/pi-durable";
import { createModels } from "@earendil-works/pi-ai/models";
import { openSqliteStorage } from "./sqlite.ts";
const { FORK_STORE: path, FORK_DATA: dir, FORK_PHASE: phase } = process.env;
const bindings = defineDoc({ kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }), checkpointWhen: (_v, _o, info) => info.deltasSinceBase >= 32 });
const open = async path => {
  await mkdir(dirname(path), { recursive: true });
  return Harness.open(await openSqliteStorage(path), { models: createModels(), registry: createRegistry() }, context);
};
const user = (tx, id, content) => tx.appendEntry(id, { kind: "pi.user", model: [{ role: "user", timestamp: 0, content }] });
const usage = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } };
const assistant = (tx, id, content, stopReason) => tx.appendEntry(id, { kind: "pi.assistant", model: [{ role: "assistant", timestamp: 0, content, stopReason, api: "openai-completions", provider: "offline", model: "source", usage }] });
if (phase === "seed") {
  const h = await open(path);
  try {
    const source = await h.createConversation({ ownership: { kind: "ownerless" }, agent: { model: { provider: "offline", modelId: "source" } }, async init(tx, id) {
      (await tx.doc(bindings)).ids["huddle:source"] = id;
      (await tx.doc(bindings)).ids["huddle:conflict"] = id;
    } }, context);
    const ids = await source.commit(async tx => {
      const id = source.id;
      const first = await user(tx, id, "first prompt");
      const reply = await assistant(tx, id, [{ type: "text", text: "first reply" }], "stop");
      const tone = await tx.appendEntry(id, { kind: "pwk.tone-input", data: { tone: "tell", text: "branch 🐝\ntext" }, model: [{ role: "user", timestamp: 0, content: [{ type: "text", text: "synthetic instructions" }, { type: "text", text: "branch 🐝\ntext" }] }] });
      const tool = await assistant(tx, id, [{ type: "toolCall", id: "call", name: "fixture", arguments: {} }], "toolUse");
      const unsafe = await user(tx, id, "mid-tool prompt");
      return Object.fromEntries(Object.entries({ first, reply, tone, tool, unsafe }).map(([key, entry]) => [key, String(entry.id)]));
    }, context);
    const root = await h.root(context);
    await root.commit(tx => user(tx, root.id, "unbound root"), context);
    console.log(JSON.stringify(ids));
  } finally { await h.close(context); }
  for (const id of ["legacy", "conflict", "fork-legacydest"]) {
    const legacy = await open(join(dir, id, "agent.sqlite"));
    try {
      const root = await legacy.root(context);
      await root.commit(tx => user(tx, root.id, "legacy prompt"), context);
    } finally { await legacy.close(context); }
  }
} else if (phase === "pending") {
  const h = await open(path);
  try {
    const { ids } = await h.snapshot(bindings, context);
    const dest = await h.conversation(ids["huddle:fork-aaaaaaaaaa"], context);
    await dest.commit(tx => user(tx, dest.id, "destination advanced"), context);
    const source = await h.conversation(ids["huddle:source"], context);
    await source.commit(tx => tx.createSubmission({ conversationId: source.id, type: "input", status: "queued", requestId: "pending" }), context);
    console.log(JSON.stringify(dest.id));
  } finally { await h.close(context); }
} else {
  const storage = await openSqliteStorage(path, false);
  try {
    const record = await storage.findDocument({ kind: "pwk.huddles", scope: { kind: "session" } }, "current", context);
    const { value: { ids } } = await storage.document(record.id, "current", context);
    if (phase === "verify-cold") {
      const agent = async id => {
        const record = await storage.findDocument({ kind: AgentDoc.definition.kind, scope: { kind: "conversation", conversationId: id } }, "current", context);
        return (await storage.document(record.id, "current", context)).value;
      };
      if ((await agent(ids["huddle:source"])).model.provider !== "offline") throw Error("cold fork configured source");
      if ((await agent(ids["huddle:fork-aaaaaaaaaa"])).model.provider !== "pwk:fork-aaaaaaaaaa") throw Error("wrong destination provider");
    } else {
      const { items } = await storage.scanSubmissions({}, 2, undefined, context);
      if (items.length !== 1 || items[0].status !== "queued" || items[0].requestId !== "pending") throw Error("pending work changed");
      const { items: conversations } = await storage.scanConversations({}, 10, undefined, context);
      if (conversations.length !== 6) throw Error("expected only source, root, and four forks");
      console.log(JSON.stringify(ids["huddle:fork-aaaaaaaaaa"]));
    }
  } finally { await storage.close(context); }
}
`

func TestMoeFork(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is required to generate the cross-engine fixture")
	}
	for _, kind := range []string{"projects", "directories"} {
		t.Run(kind, func(t *testing.T) { testMoeFork(t, bundle, bun, kind) })
	}
}

func testMoeFork(t *testing.T, bundle, bun, kind string) {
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
	providerConfig := durable.ProviderConfig{BaseURL: provider.URL + "/v1", Model: "fixture", APIKey: "fake-only"}
	newWorker := func() *durable.Worker {
		t.Helper()
		w, err := durable.OpenBundle(ctx, bundle, dir, providerConfig)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
	w := newWorker()
	config, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	legacy, wrongRoute := config, config
	if kind == "projects" {
		config.ProjectUUID = moeFixtureProject
		wrongRoute.DirectoryKey = moeFixtureDirectory
	} else {
		config.DirectoryKey = moeFixtureDirectory
		wrongRoute.ProjectUUID = moeFixtureProject
	}
	route := config.WorkspaceKey()
	fixture := func(phase string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, bun, "--no-env-file", "-")
		cmd.Dir = filepath.Join("..", "..", "..", "..", "..", "worker")
		cmd.Stdin = strings.NewReader(moeForkFixture)
		cmd.Env = append(os.Environ(), "FORK_PHASE="+phase, "FORK_DATA="+dir,
			"FORK_STORE="+filepath.Join(dir, kind, route, "agent.sqlite"))
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Bun fork fixture %s: %v\n%s", phase, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	var ids map[string]string
	if err := json.Unmarshal([]byte(fixture("seed")), &ids); err != nil {
		t.Fatal(err)
	}
	const userFork, assistantFork, emptyFork, rejected = "fork-aaaaaaaaaa", "fork-bbbbbbbbbb", "fork-cccccccccc", "fork-dddddddddd"
	fork := func(source, dest string, cfg durable.Config, entry, role, want string) {
		t.Helper()
		if draft, err := w.Fork(ctx, source, dest, cfg, entry, role); err != nil || draft != want {
			t.Fatalf("fork %s %s -> %s: draft %q, err %v; want %q", source, entry, dest, draft, err, want)
		}
	}
	reject := func(source, dest string, cfg durable.Config, entry, role, want string) {
		t.Helper()
		_, err := w.Fork(ctx, source, dest, cfg, entry, role)
		var code *durable.Error
		if !errors.As(err, &code) || code.Code != want {
			t.Fatalf("fork %s -> %s: expected %s, got %v", source, dest, want, err)
		}
	}
	checkHistory := func(id string, want ...string) {
		t.Helper()
		entries, err := w.PWKHistory().SharedTranscript(ctx, id, route)
		var got []string
		for _, entry := range entries {
			got = append(got, entry.Text)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("transcript %s: %q, %v; want %q", id, got, err, want)
		}
	}
	reject("missing", rejected, config, ids["first"], "user", "fork_ineligible")
	reject("source", rejected, wrongRoute, ids["first"], "user", "fork_ineligible")
	reject("source", rejected, legacy, ids["first"], "user", "fork_unsupported")
	reject("legacy", rejected, config, ids["first"], "user", "fork_ineligible")
	reject("conflict", rejected, config, ids["first"], "user", "configuration")
	reject("source", "fork-legacydest", config, ids["first"], "user", "configuration")
	reject("source", rejected, config, ids["unsafe"], "user", "fork_ineligible")
	reject("source", rejected, config, ids["tool"], "assistant", "fork_ineligible")
	reject("source", rejected, config, ids["reply"], "user", "fork_ineligible")
	checkHistory(rejected)
	otherKind := "projects"
	if wrongRoute.DirectoryKey != "" {
		otherKind = "directories"
	}
	if _, err := os.Stat(filepath.Join(dir, otherKind, wrongRoute.WorkspaceKey())); !os.IsNotExist(err) {
		t.Fatalf("fork lookup created a missing workspace: %v", err)
	}
	fork("source", userFork, config, ids["tone"], "user", "branch 🐝\ntext")
	fork("source", emptyFork, config, ids["first"], "user", "first prompt")
	checkHistory(userFork, "first prompt", "first reply")
	checkHistory(emptyFork)
	fixture("verify-cold")
	if requests.Load() != 0 {
		t.Fatal("dormant fork contacted provider")
	}

	sub, err := w.Subscribe(ctx, "source", config)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	messages := sub.Snapshot.State.Messages
	for i, key := range []string{"first", "reply", "tone", "tool", "unsafe"} {
		want := ids[key]
		if key == "tool" || key == "unsafe" {
			want = ""
		}
		if len(messages) != 5 || messages[i].ForkEntryID != want {
			t.Fatalf("fork flags at %s: %+v; want %q", key, messages, want)
		}
	}
	before := requests.Load()
	reject("source", rejected, wrongRoute, ids["first"], "user", "configuration")
	fork("source", assistantFork, config, ids["reply"], "assistant", "")
	checkHistory(assistantFork, "first prompt", "first reply")
	if requests.Load() != before {
		t.Fatal("active fork contacted provider")
	}
	legacySub, err := w.Subscribe(ctx, "legacy", config)
	if err != nil {
		t.Fatal(err)
	}
	defer legacySub.Cancel()
	if messages := legacySub.Snapshot.State.Messages; len(messages) != 1 || messages[0].ForkEntryID != "" {
		t.Fatalf("legacy fallback advertised forks: %+v", messages)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	// Model a retry after the engine commit and restart, with the same Go
	// reservation. Replay must neither allocate another conversation nor
	// enter shared recovery, even when there is now unfinished source work.
	destinationID := fixture("pending")
	w = newWorker()
	before = requests.Load()
	fork("source", userFork, config, ids["tone"], "user", "branch 🐝\ntext")
	fork("source", assistantFork, config, ids["reply"], "assistant", "")
	fork("source", rejected, config, ids["reply"], "assistant", "")
	checkHistory(userFork, "first prompt", "first reply", "destination advanced")
	checkHistory(rejected, "first prompt", "first reply")
	if requests.Load() != before {
		t.Fatal("restart replay contacted provider")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got := fixture("verify-pending"); got != destinationID || got == "" {
		t.Fatalf("destination binding changed on replay: %q -> %q", destinationID, got)
	}
}
