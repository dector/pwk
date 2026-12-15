import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { defineDoc, type Conversation, type EntryRecord, type Harness } from "@earendil-works/pi-durable";

export type Tone = "raw" | "iterate" | "tell" | "askme" | "askme-mk2";
const ToneDoc = defineDoc<{ active: Tone }>({
  kind: "pwk.tone", version: 1, scope: "conversation", history: "rewindable", fork: "asOf",
  initial: () => ({ active: "raw" }), checkpointWhen: () => true,
});
const transitionKind = "pwk.tone-input";

export function isTone(value: unknown): value is Tone {
  return value === "raw" || value === "iterate" || value === "tell" || value === "askme" || value === "askme-mk2";
}

export function toneInput(entry: EntryRecord): { tone: Tone; text: string } | undefined {
  const data = entry.data;
  if (entry.kind === transitionKind && data && typeof data === "object" && !Array.isArray(data) &&
      isTone(data.tone) && typeof data.text === "string") {
    return { tone: data.tone, text: data.text };
  }
}

export async function readTone(harness: Pick<Harness, "snapshot">, id: Conversation["id"]): Promise<Tone> {
  return (await harness.snapshot(ToneDoc, id, context))?.active ?? "raw";
}

export async function submitDirectInput(
  conversation: Pick<Conversation, "id" | "commit" | "admit">, requestId: string, text: string, tone?: Tone, instruction?: string,
  beforeAdmit?: (tx: Parameters<Parameters<Conversation["commit"]>[0]>[0]) => Promise<void>,
): Promise<{ submissionId: string; tone?: Tone }> {
  const result = await conversation.commit(async (tx) => {
    // Replays must not apply an old transition after a newer one. Keep the
    // durable tone and admission in one commit so a rejected send changes neither.
    const existing = await tx.submissionByRequest(conversation.id, requestId);
    const state = tone === undefined ? undefined : await tx.doc(ToneDoc, conversation.id);
    if (existing?.type === "input") return { id: existing.id, tone: state?.active };
    await beforeAdmit?.(tx);
    const changed = state !== undefined && tone !== undefined && instruction !== undefined && tone !== state.active;
    const id = await conversation.admit(tx, {
      type: "input", requestId, whenBusy: "reject",
      content: changed ? [{ type: "text", text: instruction }, { type: "text", text }] : text,
      ...(changed ? { entry: { kind: transitionKind, data: { tone, text } } } : {}),
    });
    if (changed) state.active = tone;
    return { id, tone };
  }, context);
  return { submissionId: String(result.id), tone: result.tone };
}
