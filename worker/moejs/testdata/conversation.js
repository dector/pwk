import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { createModels } from "@earendil-works/pi-ai/models";
import { Harness, MemoryStorage, createRegistry } from "@earendil-works/pi-durable";

let harness;
let storage;

async function run({ action, conversationId, entryId, text }) {
  switch (action) {
    case "open": {
      storage = new MemoryStorage();
      harness = await Harness.open(storage, { models: createModels(), registry: createRegistry() }, context);
      const conversation = await harness.createConversation({ ownership: { kind: "ownerless" } }, context);
      return { conversationId: conversation.id };
    }
    case "append": {
      const conversation = await harness.conversation(conversationId, context);
      const entry = await conversation.commit(tx => tx.appendEntry(conversationId, {
        kind: "pi.user",
        model: [{ role: "user", timestamp: 0, content: text }],
      }), context);
      hostEmit(JSON.stringify({ entryId: entry.id }));
      return { entryId: entry.id };
    }
    case "read": {
      const { entry } = await storage.entry(conversationId, entryId, context);
      return { text: entry.model[0].content };
    }
    case "close":
      await harness.close(context);
      return {};
    default:
      throw new Error(`Unknown action: ${action}`);
  }
}

export function call(request, complete) {
  void run(request).then(complete, error => complete({ error: String(error) }));
}
