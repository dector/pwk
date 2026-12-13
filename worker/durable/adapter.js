import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";

// Translate one session's Go calls to the matching Pi Durable operations.
// Storage, models, and extensions are chosen by the caller's guest bundle.
export function bindHarness(openHarness) {
  let harness;

  async function run({ method, options, conversationId, submissionId, draft, query, limit, cursor }) {
    if (method === "open") {
      harness = await openHarness(context);
      return {};
    }
    if (method === "close") {
      await harness.close(context);
      return {};
    }
    if (method === "createConversation") {
      const conversation = await harness.createConversation(options, context);
      return conversation.id;
    }
    if (method === "wait") {
      const submission = await harness.submission(submissionId, context);
      if (!submission) throw new Error("Submission not found");
      return submission.wait(context);
    }
    const conversation = await harness.conversation(conversationId, context);
    if (!conversation) throw new Error("Conversation not found");
    switch (method) {
      case "submit": {
        const submission = await conversation.submit(draft, context);
        return submission.id;
      }
      case "entries":
        return conversation.entries(query, limit, cursor, context);
      default:
        throw new Error(`Unknown method: ${method}`);
    }
  }

  return (request, complete) => {
    void run(request).then(value => complete({ value }), error => complete({ error: String(error) }));
  };
}
