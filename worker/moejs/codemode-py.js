import { defineTool } from "@earendil-works/pi-durable";
import { obj, str } from "@earendil-works/pi-schema";

let nextRun = 0;

// Intentionally no filesystem sandbox. Model-only, so the separate JS
// sandbox cannot gain host filesystem access through this tool.
export const codemodePyTool = defineTool({
  name: "codemode_py",
  description: "Run embedded Python 3 in the huddle's working directory. Intentionally NOT filesystem-sandboxed: Python has host file access as the PWK server user. Network, subprocesses, and inherited environment are not provided. Prefer codemode_js for sandboxed computation or calling tools. Print results to stdout; returned output is bounded.",
  parameters: obj({ code: str({ minLength: 1, description: "Raw Python 3 source, without Markdown fences (up to 64 KiB)." }) }),
  callers: ["model"],
  replay: "unsafe", // An interrupted script might already have written host files.
  async execute({ code }, api, context) {
    const response = (text, isError) => ({ output: [{ type: "text", text }], isError });
    const cwd = api.env?.cwd;
    if (!cwd) return response("Python requires a huddle working directory.", true);
    const signal = context.abortSignal;
    if (signal?.aborted) return response("Python canceled", true);
    const id = String(++nextRun);
    const cancel = () => hostCodemodePython("cancel", id, "", "");
    try {
      const run = hostCodemodePython("run", id, cwd, code);
      signal?.addEventListener("abort", cancel, { once: true });
      if (signal?.aborted) cancel();
      const result = JSON.parse(await run);
      return response(result.text, result.failed);
    } catch (error) {
      return response(error instanceof Error ? error.message : "Embedded Python runtime failed", true);
    } finally {
      signal?.removeEventListener("abort", cancel);
    }
  },
});
