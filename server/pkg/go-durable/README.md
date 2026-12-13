# Go wrapper for Pi Durable

This is the intended home of PWK's reusable Go wrapper for Pi Durable. The goal is for it to feel like Pi Durable written in Go. PWK is the first consumer, not part of the API contract.

## API rules

- **Follow upstream.** Use Pi Durable's concepts and names where they fit Go: `Harness`, `Conversation`, `Submission`, and entries. Adapt the calling style to Go with `context.Context`, typed values, and errors. Keep the underlying behavior the same.
- **Preserve semantics.** For example, `Submit` admits work; `Submission.Wait` waits for it to settle. Don't collapse them into one operation. Keep upstream atomicity, ordering, and lifecycle guarantees for the operations we expose.
- **A subset is fine.** Implement only what callers need. Leave unsupported operations out or reject unsupported options explicitly. Don't silently ignore options or give an upstream name to something with different behavior.
- **Hide the implementation.** Application code should not need to know about JavaScript, moejs, guest bundles, or wire messages. The JS adapter should translate calls to Pi Durable, not define application policy.
- **Keep PWK features outside.** Huddles, chat modes, prompt queues, and UI projections belong in PWK. Don't add them to the shared API or make other callers use PWK's storage or provider setup.

## Current status

This directory is a design target, not an importable package yet. The initial typed prototype remains in `server/internal/durable`; PWK's existing live path remains in `server/pkg/pidur`.
