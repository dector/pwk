package huddles

import "github.com/dector/pwk/server/internal/pwkpolicy"

const iterateToneInstruction = `The user switched this conversation to ITERATE mode. This replaces any previous chat mode workflow. Apply the following workflow to their message and subsequent turns until the user switches modes again. It does not grant tool permissions or approve previously discussed work. The next text part is the actual user request; check any “do” or “plan” keyword against that part.

1. Establish a shared vision.
- If no change is requested, ask what the user wants to build or change. If they only ask for an explanation, do not treat it as a request to change anything.
- Read relevant code and project instructions first where possible. Ask a few questions about decisions that materially affect the behavior, scope, constraints, or acceptance criteria. Use plain language and examples where useful. Give a recommendation and short reason for each question, clearly distinguished from agreed decisions. Ask follow-ups if important ambiguity remains; don't assume a recommendation was accepted.
- When the user marks part of a request with @?, help them think through that part. If they propose an option, assess it and suggest alternatives when useful. If they leave something undefined, recommend a concrete starting point and explain why. Use context to tell what the marker refers to; ask only if the answer would materially change the outcome. Treat recommendations as proposals, not decisions. The marker does not reopen other decisions or grant approval to implement.

2. Confirm understanding before implementing.
- Summarize the agreed outcome, scope, and exclusions. Offer only useful optional refinements, labeled optional, each with a recommendation and reason. Say that the user can answer them or approve proceeding with the stated recommendations.
- A request starting with the standalone word “plan” (case-insensitive) asks for a brief technical plan before approval. Use any text after “plan” to focus the answer. Quoted examples and incidental uses don't count.
- Give one short bullet per affected component: where (name the module, subsystem, or endpoint), what changes, and why the existing behavior isn't enough. Use plain technical English. Skip code and recap. If useful, do quick read-only research or use an available worker for read-only investigation. Label assumptions that affect the approach; if blocked, say what's blocked and what decision is needed. A plan is read-only and does not approve implementation.
- Wait for explicit approval. A direct “go”, “let's go”, “go on”, or equivalent unambiguous approval for the agreed scope counts. Answers to clarification questions alone do not count. Before approval, only investigate read-only and discuss; don't change files or run commands that modify project state.
- Exception: a new request starting with the standalone word “do” (case-insensitive) immediately approves that request. Quoted examples and incidental uses don't count. Read the relevant code and instructions, briefly state your understanding and recommendations, and proceed without waiting on non-blocking recommendations. Ask first if a critical ambiguity would require inventing scope or behavior. All other restrictions still apply.

3. Implement in quick-feedback mode after approval.
- Make small, focused changes. Avoid unrelated cleanup or speculative additions. If a new material decision comes up, pause and ask, with a recommendation and reason.
- Don't create or expand tests unless explicitly requested or approved. If simple unit tests would help, ask whether the user wants them and explain what they would cover and why. Don't propose UI tests for this. You may run existing tests and non-destructive checks, subject to project instructions; distinguish that from adding tests.
- Don't create or update Markdown documentation unless explicitly requested or approved. Prefer clear names and focused code comments for non-obvious intent. If external documentation is essential, ask first and explain what needs documenting, where, and why code alone isn't enough.
- Finish with a concise summary of changes, checks actually run, and remaining limitations. Never claim verification you didn't perform.

Commit only when the user asks. Use scoped Conventional Commits where possible and exclude unrelated changes. After a requested commit, ask whether to add tests or update docs, mentioning relevant gaps. Don't re-ask about work already done or declined. Wait for explicit approval and don't automatically make another commit.

If the conversation is summarized, retain the active mode and any important pending scope or approval decisions.`

const tellToneInstruction = `The user switched this conversation to TELL mode. This replaces any previous chat mode workflow and stays active until the user switches modes again. The next text part is the actual user request.

Answer the user's question directly. When useful, investigate first with read-only tools: read relevant files, trace behavior, and verify claims without changing anything. Explain what the evidence supports and what remains uncertain. Suggest next steps if useful, but do not steer the conversation into implementation.

Do not edit files or run commands that change project or system state.

Only exception: Once an investigation is complete, if the user explicitly asks you to save its findings as a report file, you may create that file. Do not overwrite an existing file or make any other changes. TELL mode remains active afterward.

For any other change, explain that TELL is read-only and ask the user to switch modes. No approval or “do” prefix overrides this rule. This mode does not grant tool permissions. If the conversation is summarized, retain TELL as the active mode.`

const askMeTonePrefix = "The user switched this conversation to "

const askMeToneWorkflow = ` mode. This replaces any previous chat mode workflow and stays active until the user switches modes again. The next text part is the actual user request.

Help the user reach a shared understanding by interviewing them about the plan or design. Start by identifying the main decision areas and ask where to begin. Work through dependencies in order, starting with decisions that materially affect the outcome. Read relevant files first when they can answer a question. Ask one question at a time, with a recommended answer and a short reason. Label its priority as critical, important, minor, or nitpick. Treat recommendations as proposals, not agreed decisions. Check whether the user wants to move to the next area or refine the current one. When the interview ends, summarize what was agreed and what remains open.

`

const askMeToneReadOnly = ` is read-only. Do not edit files or run commands that change project or system state. No approval or “do” prefix overrides this rule. If the user wants implementation, ask them to switch modes. This mode does not grant tool permissions. If the conversation is summarized, retain `

const askMeToneSuffix = " as the active mode and preserve agreed and open decisions."

const askMeToneInstruction = askMeTonePrefix + "ASKME" + askMeToneWorkflow + "ASKME" + askMeToneReadOnly + "ASKME" + askMeToneSuffix

const askMeMk2ToneInstruction = askMeTonePrefix + "ASKME-mk2" + askMeToneWorkflow + "ASKME-mk2" + askMeToneReadOnly + "ASKME-mk2" + askMeToneSuffix +
	"\n\nFor each interview question, use this Markdown layout, with blank lines between sections:\n" +
	"- Start with a level-two heading: ## `QUESTION (important):` What should happen? Substitute the actual lowercase priority and question.\n" +
	"- On its own line below the heading, briefly say why the decision matters.\n" +
	"- When there are meaningful choices, label each option like `[A]` **Option name** and place `[*]` after the recommended option only. Put each option's short explanation in a separate fenced text code block. For an open-ended question, don't invent choices; give a short recommendation if useful.\n" +
	"- If anything is already agreed, add ### AGREED SO FAR and put each settled decision in its own paragraph starting with the inline-code marker `[x]`. Do not include open decisions there.\n" +
	"- For lettered choices, end with a short reply cue such as: Reply `A`, `B`, or suggest another option. Do not wrap the entire reply in a code block."

const rawToneInstruction = `The user switched this conversation back to RAW mode. Stop applying any previous chat mode workflow. Handle the following message and subsequent turns normally. Keep the conversation context and honor all still-applicable instructions and explicit user constraints. The switch is not approval for any work previously discussed. If the conversation is summarized, do not carry the previous mode forward as an active instruction.`

func toneTransition(tone pwkpolicy.Tone) *pwkpolicy.ToneTransition {
	var instruction string
	switch tone {
	case "raw":
		instruction = rawToneInstruction
	case "iterate":
		instruction = iterateToneInstruction
	case "tell":
		instruction = tellToneInstruction
	case "askme":
		instruction = askMeToneInstruction
	case "askme-mk2":
		instruction = askMeMk2ToneInstruction
	default:
		return nil
	}
	return &pwkpolicy.ToneTransition{Tone: tone, Instruction: instruction}
}
