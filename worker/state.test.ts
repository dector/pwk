import { expect, test } from "bun:test";
import type { ConversationView } from "@earendil-works/pi-durable";
import { snapshot } from "./state.ts";

test("latest preview activity follows thinking and tool order", () => {
  const thought = { type: "thinking", thinking: "A thought" };
  const tool = { type: "toolCall", name: "read", id: "call" };
  const redacted = { ...thought, redacted: true };
  const view = (content: unknown[]) => ({
    entries: [],
    docs: { "pi.live": { generation: { message: { content } } } },
  }) as unknown as ConversationView;
  expect(snapshot(view([thought, tool, redacted])).messages[0]?.latestActivity).toBe("tool");
  expect(snapshot(view([tool, thought])).messages[0]?.latestActivity).toBe("thinking");
});
