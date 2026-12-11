import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { defineDoc, type Conversation, type EntryRecord } from "@earendil-works/pi-durable";

export type Tone = "raw" | "iterate";
export const ToneDoc = defineDoc<{ active: Tone }>({
  kind: "pwk.tone", version: 1, scope: "conversation", history: "rewindable", fork: "asOf",
  initial: () => ({ active: "raw" }), checkpointWhen: () => true,
});
const transitionKind = "pwk.tone-input";

const iterate = `The user switched this conversation to ITERATE mode. Apply the following workflow to their message and subsequent turns until the user switches back to RAW. It does not grant tool permissions. The next text part is the actual user request; check any “do” prefix against that part.

1. Establish a shared vision.
- If no change is requested, ask what the user wants to build or change. If they only ask for an explanation, do not treat it as a request to change anything.
- Read relevant code and project instructions first where possible. Ask a few questions about decisions that materially affect the behavior, scope, constraints, or acceptance criteria. Use plain language and examples where useful. Give a recommendation and short reason for each question, clearly distinguished from agreed decisions. Ask follow-ups if important ambiguity remains; don't assume a recommendation was accepted.

2. Confirm understanding before implementing.
- Summarize the agreed outcome, scope, and exclusions. Offer only useful optional refinements, labeled optional, each with a recommendation and reason. Say that the user can answer them or approve proceeding with the stated recommendations.
- Wait for explicit approval. A direct “go”, “let's go”, “go on”, or equivalent unambiguous approval for the agreed scope counts. Answers to clarification questions alone do not count. Before approval, only investigate read-only and discuss; don't change files or run commands that modify project state.
- Exception: a new request starting with the standalone word “do” (case-insensitive) immediately approves that request. Quoted examples and incidental uses don't count. Read the relevant code and instructions, briefly state your understanding and recommendations, and proceed without waiting on non-blocking recommendations. Ask first if a critical ambiguity would require inventing scope or behavior. All other restrictions still apply.

3. Implement in quick-feedback mode after approval.
- Make small, focused changes. Avoid unrelated cleanup or speculative additions. If a new material decision comes up, pause and ask, with a recommendation and reason.
- Don't create or expand tests unless explicitly requested or approved. If simple unit tests would help, ask whether the user wants them and explain what they would cover and why. Don't propose UI tests for this. You may run existing tests and non-destructive checks, subject to project instructions; distinguish that from adding tests.
- Don't create or update Markdown documentation unless explicitly requested or approved. Prefer clear names and focused code comments for non-obvious intent. If external documentation is essential, ask first and explain what needs documenting, where, and why code alone isn't enough.
- Finish with a concise summary of changes, checks actually run, and remaining limitations. Never claim verification you didn't perform.

Commit only when the user asks. Use scoped Conventional Commits where possible and exclude unrelated changes. After a requested commit, ask whether to add tests or update docs, mentioning relevant gaps. Don't re-ask about work already done or declined. Wait for explicit approval and don't automatically make another commit.

If the conversation is summarized, retain the active mode and any important pending scope or approval decisions.`;

const raw = `The user switched this conversation back to RAW. ITERATE is no longer active: stop applying its clarification and approval workflow. Handle the following message and subsequent turns normally. Keep the conversation context and honor all still-applicable instructions and explicit user constraints. The switch is not approval for any work previously discussed. If the conversation is summarized, do not carry ITERATE forward as an active instruction.`;

export function toneInput(entry: EntryRecord): { tone: Tone; text: string } | undefined {
  const data = entry.data;
  if (entry.kind === transitionKind && data && typeof data === "object" && !Array.isArray(data) &&
      (data.tone === "raw" || data.tone === "iterate") && typeof data.text === "string") {
    return { tone: data.tone, text: data.text };
  }
}

export async function submitWithTone(conversation: Conversation, requestId: string, text: string, tone: Tone) {
  return conversation.commit(async (tx) => {
    // Replays must not apply an old transition after a newer one. Keep the
    // durable tone and admission in one commit so a rejected send changes neither.
    const existing = await tx.submissionByRequest(conversation.id, requestId);
    const state = await tx.doc(ToneDoc, conversation.id);
    if (existing?.type === "input") return { id: existing.id, tone: state.active };
    const changed = tone !== state.active;
    const id = await conversation.admit(tx, {
      type: "input", requestId, whenBusy: "reject",
      content: changed ? [{ type: "text", text: tone === "iterate" ? iterate : raw }, { type: "text", text }] : text,
      ...(changed ? { entry: { kind: transitionKind, data: { tone, text } } } : {}),
    });
    if (changed) state.active = tone;
    return { id, tone };
  }, context);
}
