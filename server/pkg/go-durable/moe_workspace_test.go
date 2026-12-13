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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const moeFixtureProject = "a0b1c2d3-0123-4567-89ab-0123456789ab"

var moeFixtureDirectory = "dir-" + strings.Repeat("a", 64)

func TestMoeDatabaseRoutes(t *testing.T) {
	dir := t.TempDir()
	m := moeProcess{ctx: context.Background(), dataDir: dir, databases: make(map[string]moeDatabase)}
	call := func(key, op, query string) any {
		t.Helper()
		value, err := m.sql(key, op, query, "[]")
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	keys := []string{moeFixtureProject, "workspace:" + moeFixtureProject, "workspace:" + moeFixtureDirectory}
	wantDirectories := []string{moeFixtureProject, filepath.Join("projects", moeFixtureProject), filepath.Join("directories", moeFixtureDirectory)}
	for i, key := range keys {
		if call(key, "exists", "") != false || call(key, "openExisting", "") != false {
			t.Fatalf("missing store %s reported present", key)
		}
		path := filepath.Join(dir, wantDirectories[i], "agent.sqlite")
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Fatalf("lookup touched filesystem: %v", err)
		}
		call(key, "open", "")
		t.Cleanup(func() { _, _ = m.sql(key, "close", "", "[]") })
		call(key, "run", fmt.Sprintf("CREATE TABLE fixture (n INT); INSERT INTO fixture VALUES (%d)", i))
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	for i, key := range keys {
		got := call(key, "query", "SELECT n FROM fixture").([]map[string]any)
		if len(got) != 1 || got[0]["n"] != int64(i) {
			t.Fatalf("aliased store %s: %v", key, got)
		}
	}
	for _, key := range []string{"../outside", "workspace:../outside", "workspace:test", "workspace:" + strings.ToUpper(moeFixtureProject)} {
		if _, err := m.sql(key, "open", "", "[]"); err == nil {
			t.Errorf("accepted invalid key %q", key)
		}
	}
}

// Create a store using the Bun worker's SQLite facade and the Durable document
// contract. A root transcript, two independent bindings, and an unbound huddle
// make accidental routing to the root or another conversation observable.
const moeBunFixture = `
import { mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { createRegistry, defineDoc, Harness } from "@earendil-works/pi-durable";
import { createModels } from "@earendil-works/pi-ai/models";
import { openSqliteStorage } from "./sqlite.ts";
import { sharedTranscript } from "./history.ts";
const dir = process.env.PWK_FIXTURE_DIR;
const project = join(dir, "projects", process.env.PWK_FIXTURE_PROJECT, "agent.sqlite");
const directory = join(dir, "directories", process.env.PWK_FIXTURE_DIRECTORY, "agent.sqlite");
const binding = defineDoc({ kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }), checkpointWhen: (_value, _ops, info) => info.deltasSinceBase >= 32 });
if (process.env.PWK_FIXTURE_VERIFY === "yes") {
  const storage = await openSqliteStorage(project, false);
  try {
    const record = await storage.findDocument({ kind: "pwk.huddles", scope: { kind: "session" } }, "current", context);
    const { value: { ids } } = await storage.document(record.id, "current", context);
    if (!Number.isSafeInteger(ids["huddle:fresh"]) || ids["huddle:fresh"] === ids["huddle:alpha"] || ids["huddle:missing"] !== undefined) throw Error("wrong bindings");
    const entries = await sharedTranscript(storage, ids["huddle:fresh"]);
    if (entries.map(e => e.text).join("|") !== "fresh prompt|fixture reply") throw Error(JSON.stringify(entries));
  } finally { await storage.close(context); }
  const pending = await openSqliteStorage(directory, false);
  try {
    const { items } = await pending.scanSubmissions({}, 2, undefined, context);
    if (items.length !== 1 || items[0].status !== "queued" || items[0].requestId !== "unfinished") throw Error("unfinished work was changed");
  } finally { await pending.close(context); }
} else {
  const init = async (path, fn) => {
    await mkdir(dirname(path), { recursive: true });
    const storage = await openSqliteStorage(path);
    const harness = await Harness.open(storage, { models: createModels(), registry: createRegistry() }, context);
    try { await fn(harness); } finally { await harness.close(context); }
  };
  const append = (tx, id, text) => tx.appendEntry(id, { kind: "pi.user", model: [{ role: "user", timestamp: 0, content: text }] });
  const root = async (harness, text) => {
    const conversation = await harness.root(context);
    await conversation.commit(tx => append(tx, conversation.id, text), context);
  };
  const bound = (harness, name, pending = false) => harness.createConversation({ ownership: { kind: "ownerless" }, async init(tx, id) {
    (await tx.doc(binding)).ids["huddle:" + name] = id;
    await append(tx, id, name + " history");
    if (pending) await tx.createSubmission({ conversationId: id, type: "input", status: "queued", requestId: "unfinished" });
  } }, context);
  await init(project, async harness => {
    await root(harness, "unbound root");
    for (const id of ["alpha", "beta", "conflict"]) await bound(harness, id);
  });
  await init(directory, harness => bound(harness, "pending", true));
  for (const id of ["legacy", "conflict"]) await init(join(dir, id, "agent.sqlite"), harness => root(harness, "old " + id));
}
`

func TestMoeWorkspaceStorageParity(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is required to generate the cross-engine fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	dir := t.TempDir()
	fixture := func(verify string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, bun, "--no-env-file", "-")
		cmd.Dir = filepath.Join("..", "..", "..", "worker")
		cmd.Stdin = strings.NewReader(moeBunFixture)
		cmd.Env = append(os.Environ(), "PWK_FIXTURE_DIR="+dir, "PWK_FIXTURE_PROJECT="+moeFixtureProject,
			"PWK_FIXTURE_DIRECTORY="+moeFixtureDirectory, "PWK_FIXTURE_VERIFY="+verify)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Bun SQLite fixture: %v\n%s", err, output)
		}
	}
	fixture("no")
	var requests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fixture reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	providerConfig := ProviderConfig{BaseURL: provider.URL + "/v1", Model: "fixture", APIKey: "fake-only"}
	newWorker := func() *Worker {
		w, err := NewMoeWorker(ctx, bundle, dir, providerConfig)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
	w := newWorker()
	checkHistory := func(id, route, text string) {
		t.Helper()
		page, err := w.ScanEntries(ctx, id, route, EntryQuery{Order: "ascending"}, 16, EntryCursor{})
		if err != nil || (text == "") != (len(page.Items) == 0) {
			t.Fatalf("committed entries %s: %+v %v", id, page, err)
		}
		if text != "" {
			var messages []struct{ Content string }
			if err := json.Unmarshal(page.Items[0].Model, &messages); err != nil || len(messages) == 0 || messages[0].Content != text {
				t.Fatalf("committed content %s: %+v %v", id, messages, err)
			}
		}
		entries, err := w.SharedTranscript(ctx, id, route)
		if err != nil || (text == "" && len(entries) != 0) || (text != "" && (len(entries) == 0 || entries[0].Text != text)) {
			t.Fatalf("transcript %s: %+v %v", id, entries, err)
		}
	}
	checkError := func(err error, fragment string) {
		t.Helper()
		var code *Error
		if !errors.As(err, &code) || code.Code != "configuration" || !strings.Contains(err.Error(), fragment) {
			t.Fatalf("expected configuration error containing %q, got %v", fragment, err)
		}
	}
	checkHistory("alpha", moeFixtureProject, "alpha history")
	checkHistory("beta", moeFixtureProject, "beta history")
	checkHistory("legacy", moeFixtureProject, "old legacy")
	checkHistory("legacy", "", "old legacy")
	checkHistory("missing", moeFixtureProject, "")
	freshDirectory := "dir-" + strings.Repeat("b", 64)
	checkHistory("missing", freshDirectory, "")
	checkHistory("pending", moeFixtureDirectory, "pending history")
	_, err = w.SharedTranscript(ctx, "conflict", moeFixtureProject)
	checkError(err, "both legacy and workspace")
	if requests.Load() != 0 {
		t.Fatal("dormant reads called the provider")
	}
	if _, err := os.Stat(filepath.Join(dir, "directories", freshDirectory)); !os.IsNotExist(err) {
		t.Fatalf("history created a workspace: %v", err)
	}

	config, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pending := config
	pending.DirectoryKey = moeFixtureDirectory
	_, err = w.Subscribe(ctx, "directory-trigger", pending)
	checkError(err, "project recovery requires saved huddle configs")
	checkHistory("pending", moeFixtureDirectory, "pending history")
	directoryConfig := config
	directoryConfig.DirectoryKey = freshDirectory
	directorySub, err := w.Subscribe(ctx, "directory-fresh", directoryConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer directorySub.Cancel()
	if err := w.Release(ctx, "directory-fresh", directoryConfig); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "directories", freshDirectory, "agent.sqlite")); err != nil {
		t.Fatal(err)
	}
	config.ProjectUUID = moeFixtureProject
	_, err = w.Subscribe(ctx, "conflict", config)
	checkError(err, "both legacy and workspace")
	for id, text := range map[string]string{"legacy": "old legacy", "alpha": "alpha history"} {
		sub, err := w.Subscribe(ctx, id, config)
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Cancel()
		if messages := sub.Snapshot.State.Messages; len(messages) != 1 || messages[0].Content != text {
			t.Fatalf("activate %s: %+v", id, messages)
		}
	}
	checkHistory("alpha", moeFixtureProject, "alpha history")
	checkHistory("beta", moeFixtureProject, "beta history")
	_, err = w.SharedTranscript(ctx, "alpha", moeFixtureDirectory)
	checkError(err, "differs from active route")

	sub, err := w.Subscribe(ctx, "fresh", config)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	if len(sub.Snapshot.State.Messages) != 0 {
		t.Fatalf("fresh huddle inherited a transcript: %+v", sub.Snapshot.State.Messages)
	}
	if err := w.Release(ctx, "alpha", config); err != nil {
		t.Fatal(err)
	}
	receipt, err := w.SubmitInput(ctx, "fresh", config, InputDraft{RequestID: "fresh-request", Content: "fresh prompt", WhenBusy: RejectWhenBusy})
	if err != nil || receipt == "" {
		t.Fatalf("submit: %+v %v", receipt, err)
	}
wait:
	for {
		select {
		case frame := <-sub.Frames:
			state := frame.State
			if state.Status == "failed" {
				t.Fatalf("mock turn failed: %+v", state)
			}
			if state.Status == "idle" && state.FinishedReplyID > 0 {
				break wait
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fresh")); !os.IsNotExist(err) {
		t.Fatalf("routed activation created a legacy store: %v", err)
	}
	fixture("yes")
	w = newWorker()
	checkHistory("fresh", moeFixtureProject, "fresh prompt")
	before := requests.Load()
	replay, err := w.SubmitInput(ctx, "fresh", config, InputDraft{RequestID: "fresh-request", Content: "fresh prompt", WhenBusy: RejectWhenBusy})
	if err != nil || replay != receipt || requests.Load() != before+1 {
		t.Fatalf("replay did not reuse the stored submission: %+v %v", replay, err)
	}
}
