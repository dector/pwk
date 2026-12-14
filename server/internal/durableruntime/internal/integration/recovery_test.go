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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

// Seed the persisted state of a placed input and a cut-off request without
// racing a real process crash against a streaming response.
const moeRecoveryFixture = `
import { Database } from "bun:sqlite";
import { mkdir } from "node:fs/promises";
import { dirname } from "node:path";
import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { createRegistry, defineDoc, GenerationTask, Harness, InboxDoc, LiveDoc } from "@earendil-works/pi-durable";
import { createModels } from "@earendil-works/pi-ai/models";
import { openSqliteWorkspace } from "./sqlite.ts";
import { PromptQueue } from "./prompt-queue.ts";
const { PWK_FIXTURE_STORE: path, PWK_FIXTURE_PHASE: phase } = process.env;
if (phase === "seed") {
  const bindings = defineDoc({ kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }), checkpointWhen: (_v, _o, info) => info.deltasSinceBase >= 32 });
  await mkdir(dirname(path), { recursive: true });
  const { storage, database } = await openSqliteWorkspace(path);
  const harness = await Harness.open(storage, { models: createModels(), registry: createRegistry() }, context);
  const bound = (name, model, init) => harness.createConversation({ ownership: { kind: "ownerless" },
    agent: { model: { provider: "pwk:" + name, modelId: model } }, async init(tx, id) {
      (await tx.doc(bindings)).ids["huddle:" + name] = id;
      if (init) await init(tx, id);
    },
  }, context);
  const append = (tx, id, content) => tx.appendEntry(id, { kind: "pi.user", model: [{ role: "user", timestamp: 0, content }] });
  const placed = async (tx, id, requestId, prompt) => {
    const { id: entryId } = await append(tx, id, prompt);
    const { id: submissionId } = await tx.createSubmission({ conversationId: id, type: "input", status: "placed", requestId, entry: entryId });
    const taskId = await tx.createTask(GenerationTask, {}, { ownership: { kind: "conversation" }, conversationId: id, submissionIds: [submissionId] });
    (await tx.doc(LiveDoc, id)).run = { taskId, inputs: [submissionId], turns: 0, first: entryId };
    return { taskId, entryId };
  };
  let taskId, entryId;
  try {
    await bound("admitted", "stale-model", (tx, id) => placed(tx, id, "admitted-request", "admitted prompt"));
    await bound("cut-off", "saved-model", async (tx, id) => {
      ({ taskId, entryId } = await placed(tx, id, "cut-off-request", "cut-off prompt"));
      const { id: submissionId } = await tx.createSubmission({ conversationId: id, type: "input", status: "queued", requestId: "held-request" });
      (await tx.doc(InboxDoc, id)).items.push({ id: submissionId, mode: "followUp", content: "held prompt" });
    });
    const queue = new PromptQueue(database);
    await queue.initialize();
    await queue.append("cut-off", "saved-draft", "queued outside the trigger huddle");
  } finally { await harness.close(context); }
  const db = new Database(path, { strict: true });
  const state = { status: "running", checkpoint: { phase: "request", attempt: 1,
    model: { provider: "pwk:cut-off", modelId: "saved-model" }, thinkingLevel: "off", streamOptions: {}, cutoff: entryId } };
  if (db.query("UPDATE tasks SET status = 'running', record = json_set(record, '$.state', json(?)) WHERE id = ?").run(JSON.stringify(state), taskId).changes !== 1) throw Error("task missing");
  db.close();
  console.log(entryId);
} else if (phase === "verify") {
  const db = new Database(path, { readonly: true });
  for (const [requestId, expected] of [["admitted-request", "done"], ["cut-off-request", "unanswered"], ["held-request", "queued"]]) {
    const status = db.query("SELECT status FROM submissions WHERE request_id = ?").get(requestId)?.status;
    if (status !== expected) throw Error(requestId + " status: " + status + ", expected " + expected);
  }
  db.close();
} else {
  const db = new Database(path, { readonly: true });
  console.log(JSON.stringify(Object.fromEntries(["tasks", "submissions", "documents", "document_revisions", "conversations", "entries"].map(
    table => [table, db.query("SELECT * FROM " + table + " ORDER BY rowid").all()]
  ))));
  db.close();
}
`

func recoveryResolver(load func(context.Context, string, string) (durable.Config, error)) durable.RecoveryResolver {
	return func(ctx context.Context, request durable.RecoveryRequest) (map[string]durable.Config, error) {
		configs := make(map[string]durable.Config, len(request.RouteIDs))
		for _, id := range request.RouteIDs {
			config, err := load(ctx, request.WorkspaceKey, id)
			if err != nil {
				return nil, err
			}
			configs[id] = config
		}
		return configs, nil
	}
}

func TestMoeWorkspaceRecovery(t *testing.T) {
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
	fixture := func(phase string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, bun, "--no-env-file", "-")
		cmd.Dir = filepath.Join("..", "..", "..", "..", "..", "worker")
		cmd.Stdin = strings.NewReader(moeRecoveryFixture)
		cmd.Env = append(os.Environ(), "PWK_FIXTURE_PHASE="+phase,
			"PWK_FIXTURE_STORE="+filepath.Join(dir, "projects", moeFixtureProject, "agent.sqlite"))
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Bun recovery fixture: %v\n%s", err, output)
		}
		return string(output)
	}
	entryID := strings.TrimSpace(fixture("seed"))
	before := fixture("snapshot")

	var requests, posts atomic.Int32
	type completion struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	completed := make(chan completion, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"launch-model","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}},{"id":"saved-model","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /v1/chat/completions":
			var body completion
			if posts.Add(1) != 1 || json.NewDecoder(r.Body).Decode(&body) != nil {
				http.Error(w, "unexpected completion", http.StatusBadRequest)
				return
			}
			completed <- body
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"chunk\",\"model\":\"saved-model\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"recovered reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	providerConfig := durable.ProviderConfig{BaseURL: provider.URL + "/v1", Model: "launch-model", APIKey: "fake-only"}
	w, err := durable.OpenBundle(ctx, bundle, dir, providerConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	config, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config.ProjectUUID = moeFixtureProject
	saved := config
	saved.Model = "saved-model"
	saved.SystemPrompt = "saved instructions"
	checkError := func(err error, fragment string) {
		t.Helper()
		var got *durable.Error
		if !errors.As(err, &got) || got.Code != "configuration" || !strings.Contains(err.Error(), fragment) {
			t.Fatalf("expected configuration error containing %q, got %v", fragment, err)
		}
	}
	unchanged := func(wantRequests int32) {
		t.Helper()
		if requests.Load() != wantRequests || posts.Load() != 0 || fixture("snapshot") != before {
			t.Fatal("cold operation contacted the provider unexpectedly or changed durable work")
		}
	}

	entries, err := w.PWKHistory().SharedTranscript(ctx, "cut-off", config.ProjectUUID)
	if err != nil || len(entries) != 1 || entries[0].Text != "cut-off prompt" {
		t.Fatalf("cold transcript: %+v %v", entries, err)
	}
	if preview, err := w.PWKHistory().Preview(ctx, "cut-off", config.ProjectUUID); err != nil || preview.First == nil {
		t.Fatalf("cold preview: %+v %v", preview, err)
	}
	_, err = w.Subscribe(ctx, "trigger", config)
	checkError(err, "requires saved huddle configs")
	unchanged(0)

	wrong := saved
	wrong.ProjectUUID = ""
	wrong.DirectoryKey = moeFixtureDirectory
	w.SetRecoveryResolver(recoveryResolver(func(context.Context, string, string) (durable.Config, error) { return wrong, nil }))
	_, err = w.Subscribe(ctx, "trigger", config)
	checkError(err, "Invalid workspace recovery route")
	unchanged(0)

	missingModel := saved
	missingModel.Model = "missing-model"
	w.SetRecoveryResolver(recoveryResolver(func(context.Context, string, string) (durable.Config, error) { return missingModel, nil }))
	_, err = w.Subscribe(ctx, "trigger", config)
	checkError(err, "Cannot recover huddle")
	unchanged(1)

	if draft, err := w.Fork(ctx, "cut-off", "fork-aaaaaaaaaa", config, entryID, "user"); err != nil || draft != "cut-off prompt" {
		t.Fatalf("cold fork with unfinished workspace work: %q, %v", draft, err)
	}
	if requests.Load() != 1 || posts.Load() != 0 {
		t.Fatal("cold fork contacted the provider")
	}

	var loaded []string
	w.SetRecoveryResolver(recoveryResolver(func(_ context.Context, route, id string) (durable.Config, error) {
		if route != config.ProjectUUID || (id != "admitted" && id != "cut-off") {
			return durable.Config{}, fmt.Errorf("unexpected lookup: %s %s", route, id)
		}
		loaded = append(loaded, id)
		return saved, nil
	}))
	queueEvents := make(chan int, 1)
	defer w.PWKPolicy().QueueStatus.ObserveQueueCounts(func(uid string, count int) {
		if uid == "cut-off" {
			queueEvents <- count
		}
	})()
	trigger, err := w.Subscribe(ctx, "trigger", config)
	if err != nil {
		t.Fatal(err)
	}
	defer trigger.Cancel()
	if len(loaded) != 2 || loaded[0] == loaded[1] || len(trigger.Snapshot.State.Messages) != 0 {
		t.Fatalf("wrong recovery set or trigger transcript: %v %+v", loaded, trigger.Snapshot.State.Messages)
	}
	select {
	case count := <-queueEvents:
		if count != 1 {
			t.Fatalf("cut-off queue count = %d, want 1", count)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no queue count for cut-off")
	}
	// Go has not activated the recovered sibling yet. Its state route makes
	// Release reach the guest, which must reject an inconsistent saved config.
	checkError(w.Release(ctx, "cut-off", config), "differs from active config")

	// Recovery starts the sibling even without a separate activation.
	select {
	case got := <-completed:
		if got.Model != saved.Model || len(got.Messages) != 2 || got.Messages[0].Role != "system" || !strings.Contains(got.Messages[0].Content, saved.SystemPrompt) || got.Messages[1].Content != "admitted prompt" {
			t.Fatalf("recovered completion ignored saved config: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal("admitted input did not reach the provider after trigger activation")
	}

	await := func(id string, done func(durable.State) bool) durable.State {
		t.Helper()
		sub, err := w.Subscribe(ctx, id, saved)
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Cancel()
		state := sub.Snapshot.State
		for !done(state) {
			select {
			case frame := <-sub.Updates:
				state = frame.State
			case <-sub.Done:
				t.Fatal("subscription closed")
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v, last state: %+v", id, ctx.Err(), state)
			}
		}
		return state
	}
	failed := await("cut-off", func(s durable.State) bool { return s.Status == "failed" })
	if !strings.HasPrefix(failed.Error, "interrupted:") || failed.ContinueFailureID != "" {
		t.Fatalf("cut-off request was not settled as interrupted: %+v", failed)
	}
	settled := await("admitted", func(s durable.State) bool { return s.Status == "failed" || s.FinishedReplyID > 0 })
	if settled.Status == "failed" || len(settled.Messages) != 2 || settled.Messages[0].Content != "admitted prompt" || settled.Messages[1].Content != "recovered reply" {
		t.Fatalf("admitted input did not recover: %+v", settled)
	}

	fixture("verify")
	if requests.Load() != 5 || posts.Load() != 1 {
		t.Fatalf("expected four discoveries (one failed) and one completion (no retry), got %d requests and %d completions", requests.Load(), posts.Load())
	}
}
