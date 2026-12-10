import { defineTool, type ConversationId } from "@earendil-works/pi-durable";
import { obj, str } from "@earendil-works/pi-schema";

type DelegationResult = { childUid?: string; output: string; isError: boolean };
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
        const result = await this.request(huddleId, invocationId, delegationId, prompt, signal);
        signal?.throwIfAborted();
        return {
          output: [{ type: "text" as const, text: result.output }],
          ...(result.childUid ? { details: { childUid: result.childUid } } : {}),
          isError: result.isError,
        };
      },
    });
  }

  private async request(huddleId: string, invocationId: string, delegationId: string, prompt: string, signal?: AbortSignal): Promise<DelegationResult> {
    const reply = new Promise<DelegationResult>((resolve) => this.pending.set(invocationId, { huddleId, resolve }));
    const cancel = () => {
      void this.emit({ event: "cancel_delegation", invocationId }).catch(() => this.close());
    };
    signal?.addEventListener("abort", cancel, { once: true });
    try {
      // Do not reject on abort until the server has had a chance to stop the
      // child. The reply is dispatched independently of the parent's lane.
      await this.emit({ event: "delegate", invocationId, delegationId, huddleId, prompt });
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
