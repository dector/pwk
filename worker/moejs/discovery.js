import { defineTool } from "@earendil-works/pi-durable";
import { getOrThrow } from "@earendil-works/pi-durable/env";
import { bool, int, obj, opt, str } from "@earendil-works/pi-schema";

function discoveryTool(name, description, fields, defaultLimit) {
  return defineTool({
    name, description,
    parameters: obj({
      ...fields,
      path: opt(str({ description: "Relative or absolute path (default: current working directory)" })),
      limit: opt(int({ minimum: 1, maximum: 2000, description: `Maximum output lines (default: ${defaultLimit})` })),
    }),
    async execute({ path = ".", ...options }, api, context) {
      if (!api.env) throw new Error("This tool requires a working directory");
      const text = getOrThrow(await api.env.discover(name, path, options, context));
      return { output: [{ type: "text", text }] };
    },
  });
}

export const discoveryTools = [
  discoveryTool("grep", "Search file contents and return matching paths and line numbers. Requires ripgrep on the server.", {
    pattern: str({ minLength: 1, description: "Regular expression or literal text to search for" }),
    glob: opt(str({ description: 'Optional ripgrep glob to filter files, e.g. "*.go"' })),
    ignoreCase: opt(bool({ description: "Match case-insensitively" })),
    literal: opt(bool({ description: "Match the pattern as literal text" })),
    context: opt(int({ minimum: 0, maximum: 20, description: "Context lines before and after each match" })),
  }, 100),
  discoveryTool("find", "Find files by glob. Respects .gitignore and requires ripgrep on the server.", {
    pattern: str({ minLength: 1, description: 'File glob, e.g. "*.go" or "src/**/*.ts"' }),
  }, 1000),
  discoveryTool("ls", "List directory entries, including dotfiles. Directories have a trailing slash.", {}, 1000),
];
