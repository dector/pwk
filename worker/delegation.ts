import { defineTool, LiveDoc, type ConversationId, type SubmissionId } from "@earendil-works/pi-durable";
import { obj, str } from "@earendil-works/pi-schema";

type DelegationResult = { childUid?: string; output: string; isError: boolean; retryable?: boolean };
export type HandoffGrant = { submissionId: SubmissionId; pending?: boolean; result?: DelegationResult };
type DelegationRequest = { event: "delegate"; delegationId: string; prompt: string } |
  { event: "create_handoff"; title: string; prompt: string };
type Invocation = { huddleId: string; resolve(result: DelegationResult): void };

export class DelegationBridge {
  private readonly pending = new Map<string, Invocation>();
  private closed = false;

  constructor(private readonly emit: (frame: unknown) => Promise<void>) {}

  tool(huddleFor: (conversationId: ConversationId) => string | undefined) {
    return defineTool({
      name: "worker",
      description: "Delegate a self-contained prompt to a sub-huddle and wait for its answer. The worker does not receive this conversation's history.",
      parameters: obj({ prompt: str() }),
      callers: ["model"],
      replay: "safe",
      execute: async ({ prompt }, api, context) => {
        prompt = prompt.trim();
        if (!prompt || prompt.includes("\0") || Buffer.byteLength(prompt) > 64 * 1024) {
          return { output: [{ type: "text" as const, text: "Worker requires a nonempty prompt of at most 64 KiB with no NUL bytes." }], isError: true };
        }
        const huddleId = huddleFor(api.conversationId);
        if (!huddleId) throw new Error("This conversation has no huddle binding.");
        const signal = context.abortSignal;
        signal?.throwIfAborted();
        const delegationId = await api.memo("pwk.worker.id", crypto.randomUUID(), context);
        signal?.throwIfAborted();
        const invocationId = crypto.randomUUID();
        if (this.closed) throw new Error("Worker connection is closing.");
        const result = await this.request(huddleId, invocationId, { event: "delegate", delegationId, prompt }, signal);
        signal?.throwIfAborted();
        return {
          output: [{ type: "text" as const, text: result.output }],
          ...(result.childUid ? { details: { childUid: result.childUid } } : {}),
          isError: result.isError,
        };
      },
    });
  }

  handoffTool(huddleFor: (conversationId: ConversationId) => string | undefined, grantFor: (huddleId: string) => HandoffGrant | undefined) {
    return defineTool({
      name: "handoff",
      description: "Create a regular top-level huddle with a title and a self-contained summary as its first message.",
      parameters: obj({ title: str(), summary: str() }),
      callers: ["model"],
      replay: "unsafe",
      execute: async ({ title, summary }, api, context) => {
        const huddleId = huddleFor(api.conversationId);
        const grant = huddleId && grantFor(huddleId);
        const reply = (result: DelegationResult) => ({
          output: [{ type: "text" as const, text: result.output }],
          ...(result.childUid ? { details: { childUid: result.childUid } } : {}),
          isError: result.isError,
        });
        const fail = (output: string) => reply({ output, isError: true });
        if (!huddleId || !grant || !((await api.snapshot(LiveDoc, api.conversationId, context))?.run?.inputs.includes(grant.submissionId)) ||
            grantFor(huddleId) !== grant) return fail("Only the active /handoff request can create a handoff.");
        if (grant.result) return reply(grant.result);
        if (grant.pending) return fail("A handoff is already being created for this request.");
        title = title.trim();
        summary = summary.trim();
        if (!title || Buffer.byteLength(title) > 256 || /[\0\r\n]/.test(title) ||
            !summary || Buffer.byteLength(summary) > 60 * 1024 || summary.includes("\0")) {
          return fail("Provide a nonempty single-line title (up to 256 bytes) and summary (up to 60 KiB), without NUL bytes.");
        }
        const signal = context.abortSignal;
        signal?.throwIfAborted();
        if (this.closed) return fail("The engine connection is closing.");
        grant.pending = true;
        try {
          const result = await this.request(huddleId, crypto.randomUUID(), { event: "create_handoff", title, prompt: summary }, signal);
          // Retry only when the server confirmed there is no destination yet.
          if (!result.retryable) grant.result = result;
          return reply(result);
        } catch {
          grant.result = { output: "Could not confirm whether the handoff was created. Check the huddle list before retrying.", isError: true };
          return reply(grant.result);
        } finally {
          grant.pending = false;
        }
      },
    });
  }

  private async request(huddleId: string, invocationId: string, request: DelegationRequest, signal?: AbortSignal): Promise<DelegationResult> {
    const reply = new Promise<DelegationResult>((resolve) => this.pending.set(invocationId, { huddleId, resolve }));
    const cancel = () => {
      void this.emit({ event: "cancel_delegation", invocationId }).catch(() => this.close());
    };
    signal?.addEventListener("abort", cancel, { once: true });
    try {
      // Do not reject on abort until the server has had a chance to stop the
      // child. The reply is dispatched independently of the parent's lane.
      await this.emit({ ...request, invocationId, huddleId });
      return await reply;
    } finally {
      signal?.removeEventListener("abort", cancel);
      this.pending.delete(invocationId);
    }
  }

  complete(huddleId: string, invocationId: string, result: DelegationResult): void {
    const invocation = this.pending.get(invocationId);
    if (invocation?.huddleId === huddleId) invocation.resolve(result);
  }

  close(): void {
    this.closed = true;
    for (const { resolve } of this.pending.values()) resolve({ output: "Worker connection closed.", isError: true });
    this.pending.clear();
  }
}
