import { defineTool, LiveDoc } from "@earendil-works/pi-durable";
import { obj, str } from "@earendil-works/pi-schema";

export const askUser = defineTool({
  name: "ask_user",
  description: `Ask the user to choose one or more answers to each question. Use only for meaningful decisions. Group related questions (aim for at most five), provide choices that can be selected together, and omit Custom; the client adds it. For each question, recommend one option or a combination with recommended=#true and give one short reason. List up to three important assumptions that could change the recommendation; omit assumptions if none matter. A recommendation is a proposal, not a selection. Call ask_user once, alone in its tool round, to end your turn and wait for the user's next message. This does not grant approval to act.
KDL v2 example:
question "Which areas should change?" {
    option "TUI" recommended=#true
    option "API" recommended=#true
    option "Web"
    reason "The TUI needs structured questions from the API."
    assumption "Web support can wait."
}`,
  parameters: obj({ questions: str({ description: "KDL v2 question nodes with options, a reason, and optional assumptions" }) }),
  callers: ["model"],
  replay: "safe",
  async execute({ questions }, api, context) {
    const live = await api.snapshot(LiveDoc, api.conversationId, context);
    const error = live?.tools?.length !== 1 ? "Call ask_user alone in its tool round." : hostValidateQuestions(questions);
    if (error) return { output: [{ type: "text", text: error }], isError: true };
    return {
      output: [{ type: "text", text: "Questions posted. The user can answer in their next message." }],
      control: { terminate: true },
    };
  },
});
