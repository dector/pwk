import { err, ExecutionError, FileError, LineScanner, ok, rangeDecoder } from "@earendil-works/pi-durable/env";
import { createEditTool, createReadTool, createWriteTool } from "@earendil-works/pi-durable/tools";
import { discoveryTools } from "./discovery.js";

// Bridge chunk size, not a file/tool limit. Keep in sync with moeToolChunk.
const chunkSize = 64 * 1024;
const encoder = new TextEncoder();
const aborted = () => err(new FileError("aborted", "aborted"));
const invalid = message => err(new FileError("invalid", message));
const notSupported = async () => err(new FileError("not_supported", "Not available in the moejs file tools"));
const isAborted = context => context?.abortSignal?.aborted;

export const moeFileTools = {
  name: "worker-tools",
  tools: [createReadTool(), createEditTool(), createWriteTool(), ...discoveryTools],
};

function fromBase64(encoded) {
  const binary = atob(encoded);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < bytes.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

function toBase64(bytes) {
  const parts = [];
  for (let i = 0; i < bytes.length; i += 8192) {
    parts.push(String.fromCharCode.apply(null, bytes.subarray(i, i + 8192)));
  }
  return btoa(parts.join(""));
}

// call(cwd, op, target, arg) is the Promise-based hostToolFS callback. cwd
// resolves relative paths; it is not a sandbox. The injected exec (if any)
// implements Durable's shell API independently of these file operations.
export function createMoeToolEnv({ cwd, call, exec }) {
  async function request(op, target, context, arg = "") {
    if (isAborted(context)) return aborted();
    try {
      const response = JSON.parse(await call(cwd, op, target, arg));
      return Object.hasOwn(response, "value") ? ok(response.value) : err(new FileError(response.code, response.message));
    } catch {
      return err(new FileError("unknown", "Local file operation failed"));
    }
  }

  async function checkedRequest(op, target, context, arg) {
    const result = await request(op, target, context, arg);
    return isAborted(context) ? aborted() : result;
  }

  async function open(op, path, context, mode) {
    const result = await request(op, path, context, mode);
    if (isAborted(context)) {
      if (result.ok) await request("close", result.value);
      return aborted();
    }
    return result;
  }

  async function readChunk(handle, offset, length, context) {
    const result = await checkedRequest("read", handle, context, `${offset}:${length}`);
    return result.ok ? ok(fromBase64(result.value)) : result;
  }

  return {
    // As with NodeExecutionEnv, instances for different cwd share the local
    // filesystem. Durable serializes mutations by this id and canonical path.
    id: "node:local",
    cwd,
    absolutePath: (path, context) => request("absolute", path, context),
    joinPath: (parts, context) => request("join", JSON.stringify(parts), context),
    canonicalPath: (path, context) => checkedRequest("canonical", path, context),
    exists: (path, context) => checkedRequest("exists", path, context),
    fileInfo: (path, context) => checkedRequest("info", path, context),
    discover: (op, path, options, context) => checkedRequest(op, path, context, JSON.stringify(options)),
    async readTextFile(path, context) {
      const opened = await open("open_read", path, context, "text");
      if (!opened.ok) return opened;
      try {
        // Unlike read's text output, edit's input preserves the BOM. Decode
        // across chunk boundaries, including malformed UTF-8 like Node does.
        const decoder = rangeDecoder();
        const parts = [];
        for (;;) {
          const bytes = await readChunk(opened.value, "next", chunkSize, context);
          if (!bytes.ok) return bytes;
          if (!bytes.value.length) break;
          parts.push(decoder.decode(bytes.value, { stream: true }));
        }
        parts.push(decoder.decode());
        return ok(parts.join(""));
      } finally {
        await request("close", opened.value);
      }
    },
    async openBinaryReader(path, options, context) {
      if (options?.noFollow) return notSupported(); // Durable read uses default (follow).
      const opened = await open("open_read", path, context, "binary");
      if (!opened.ok) return opened;
      const handle = opened.value;
      return ok({
        info: context => checkedRequest("reader_info", handle, context),
        async read(offset, length, context) {
          if (!Number.isSafeInteger(offset) || offset < 0 || !Number.isSafeInteger(length) || length < 0) {
            return invalid("Offset and length must be non-negative safe integers");
          }
          if (isAborted(context)) return aborted();
          const chunks = [];
          let total = 0;
          while (total < length) {
            const bytes = await readChunk(handle, offset + total, Math.min(chunkSize, length - total), context);
            if (!bytes.ok) return bytes;
            if (!bytes.value.length) break;
            chunks.push(bytes.value);
            total += bytes.value.length;
          }
          if (chunks.length === 1) return ok(chunks[0]);
          const bytes = new Uint8Array(total);
          let cursor = 0;
          for (const chunk of chunks) {
            bytes.set(chunk, cursor);
            cursor += chunk.length;
          }
          return ok(bytes);
        },
        async scanLines({ startLine, endLine }, context) {
          let scanner;
          try { scanner = new LineScanner(startLine, endLine); }
          catch { return invalid("Invalid line range"); }
          for (let offset = 0;;) {
            const bytes = await readChunk(handle, offset, chunkSize, context);
            if (!bytes.ok) return bytes;
            if (!bytes.value.length) return ok(scanner.finish());
            scanner.push(bytes.value);
            offset += bytes.value.length;
          }
        },
        async close() { await request("close", handle); },
      });
    },
    async writeFile(path, content, context) {
      if (typeof content !== "string" && !(content instanceof Uint8Array)) return invalid("Expected text or bytes");
      const opened = await open("open_write", path, context);
      if (!opened.ok) return opened;
      let closed;
      try {
        for (let offset = 0; offset < content.length;) {
          let bytes, end;
          if (typeof content === "string") {
            // UTF-8 uses at most three bytes per UTF-16 code unit. Do not
            // split a surrogate pair between independently encoded chunks.
            end = Math.min(content.length, offset + Math.floor(chunkSize / 3));
            const last = content.charCodeAt(end - 1);
            if (end < content.length && last >= 0xd800 && last <= 0xdbff) end--;
            bytes = encoder.encode(content.slice(offset, end));
          } else {
            end = Math.min(content.length, offset + chunkSize);
            bytes = content.subarray(offset, end);
          }
          const result = await checkedRequest("write", opened.value, context, toBase64(bytes));
          if (!result.ok) return result;
          offset = end;
        }
      } finally {
        closed = await request("close", opened.value);
      }
      return isAborted(context) ? aborted() : closed.ok ? ok(undefined) : closed;
    },
    openTextLineReader: notSupported, readTextLines: notSupported, readBinaryFile: notSupported,
    appendFile: notSupported, truncateFile: notSupported, flushFile: notSupported, flushDir: notSupported,
    renameFile: notSupported, listDir: notSupported, openDirReader: notSupported, watch: notSupported,
    createDir: notSupported, remove: notSupported, createTempDir: notSupported, createTempFile: notSupported,
    exec: exec ?? (async () => err(new ExecutionError("shell_unavailable", "Shell is not available in moejs file tools"))),
    async cleanup() {},
  };
}
