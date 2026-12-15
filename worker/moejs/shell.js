import { err, ExecutionError, ok, toError } from "@earendil-works/pi-durable/env";

const idlePollMs = 10;
const cancelGraceMs = 1000;

function failure(code, message, spillPath, cause) {
  const error = new ExecutionError(code, message, cause);
  if (spillPath !== undefined) error.spillPath = spillPath;
  return err(error);
}

export function moeShellExec(cwd, { minimize = false } = {}) {
  return async (command, options, context) => {
    const signal = context.abortSignal;
    if (signal?.aborted) return failure("aborted", "aborted");
    if (typeof command !== "string") return failure("spawn_error", "Expected a shell command string");
    // Only pass host options. The local host streams every chunk; it does not
    // need the tool's callback or the remote-output window hint.
    const { cwd: override, env, inheritEnv, timeout, spill, onOutput } = options ?? {};
    if (timeout !== undefined && (!Number.isFinite(timeout) || timeout <= 0)) {
      return failure("timeout", "Invalid timeout: must be a finite number of seconds");
    }

    let id, cancelDeadline, callbackError;
    const cancel = () => {
      if (id === undefined || cancelDeadline !== undefined) return;
      cancelDeadline = Date.now() + cancelGraceMs;
      try { hostShellCancel(id); } catch { /* The host may already be closing. */ }
    };
    try {
      const start = JSON.parse(hostShellStart(cwd, command, JSON.stringify({ cwd: override, env, inheritEnv, timeout, spill, minimize })));
      if (start.code) return failure(start.code, start.message);
      if (typeof start.id !== "string") throw new Error("Missing shell job ID");
      id = start.id;
      signal?.addEventListener("abort", cancel, { once: true });
      if (signal?.aborted) cancel();
      const cancelledResult = spillPath => callbackError
        ? failure("callback_error", callbackError.message, spillPath, callbackError)
        : failure("aborted", "aborted", spillPath);

      for (;;) {
        const { chunks, result } = JSON.parse(hostShellPoll(id));
        if (result) id = undefined; // Poll consumed the host handle.
        for (const { stream, text } of chunks ?? []) {
          if (callbackError) break;
          try { onOutput?.(text, context, { stream }); }
          catch (error) {
            callbackError = toError(error);
            cancel();
          }
        }
        if (result) {
          const { exitCode, code, message, spillPath } = result;
          if (callbackError || signal?.aborted) return cancelledResult(spillPath);
          if (code) return failure(code, message, spillPath);
          return ok({ exitCode, ...(spillPath === undefined ? {} : { spillPath }) });
        }
        // Drain queued output and the terminal result after cancelling, but
        // don't let a failed host keep a Durable task or shutdown waiting.
        if (cancelDeadline !== undefined && Date.now() >= cancelDeadline) return cancelledResult();
        // Each host poll is bounded. Yield even under continuous output so
        // other commands and cancellation can run on the guest event loop.
        await new Promise(resolve => setTimeout(resolve, chunks?.length ? 0 : idlePollMs));
      }
    } catch (error) {
      const cause = toError(error);
      return signal?.aborted ? failure("aborted", "aborted") : failure("unknown", "Local shell operation failed", undefined, cause);
    } finally {
      signal?.removeEventListener("abort", cancel);
      cancel();
    }
  };
}
