import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { ROOT_CONVERSATION_ID, defineDoc } from "@earendil-works/pi-durable";
import { CommandError, workspaceKey } from "../protocol.ts";
import { planRecoveryStages, recoveryBindings } from "./pwk-recovery.js";
import { databaseExists, readExisting, workspaceStore } from "./sqlite.js";

// Same session document as Bun. The binding is committed with its conversation.
const Bindings = defineDoc({
  kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }),
  checkpointWhen: (_value, _ops, info) => info.deltasSinceBase >= 32,
});
const bindingKey = id => `huddle:${id}`;

export const bindHuddle = id => async (tx, conversationId) => {
  (await tx.doc(Bindings)).ids[bindingKey(id)] = conversationId;
};

async function readBindings(storage) {
  const record = await storage.findDocument({ kind: Bindings.definition.kind, scope: { kind: "session" } }, "current", context);
  if (!record) return {};
  const binding = await storage.document(record.id, "current", context);
  const ids = binding?.value.ids;
  if (!ids || typeof ids !== "object" || Array.isArray(ids)) {
    throw new CommandError("configuration", "Invalid workspace huddle bindings");
  }
  return ids;
}
export async function boundConversationId(storage, id, ids = undefined) {
  ids ??= await readBindings(storage);
  const key = bindingKey(id);
  if (!Object.hasOwn(ids, key)) return undefined;
  const conversationId = ids[key];
  if (!Number.isSafeInteger(conversationId) || !await storage.conversation(conversationId, context)) {
    throw new CommandError("configuration", "Workspace huddle binding is missing its conversation");
  }
  return conversationId;
}
export async function readWorkspace(workspaces, route, fn) {
  const active = workspaces.get(route);
  return active ? fn(active.storage, active.db) : readExisting(workspaceStore(route), fn);
}
export function rejectConflict(legacy, boundId) {
  if (legacy && boundId !== undefined) {
    throw new CommandError("configuration", "Huddle has both legacy and workspace histories; cannot choose between them");
  }
}

export async function planPwkActivation(workspaces, id, config, recoveryConfigs) {
  const route = workspaceKey(config);
  const legacy = databaseExists(id);
  const sharedRoute = legacy ? undefined : route;
  const existing = sharedRoute ? workspaces.get(sharedRoute) : undefined;
  let boundId;
  let affected = new Map();
  if (route) await readWorkspace(workspaces, route, async (storage, db) => {
    const ids = await readBindings(storage);
    boundId = await boundConversationId(storage, id, ids);
    rejectConflict(legacy, boundId);
    if (sharedRoute && !existing) {
      affected = await recoveryBindings(db, ids, async (other, conversationId) => {
        await boundConversationId(storage, other, ids);
        rejectConflict(databaseExists(other), conversationId);
      });
    }
  });
  const plan = planRecoveryStages(id, affected, recoveryConfigs, sharedRoute);
  if (plan.recoveryHuddles) return plan;

  const { stages } = plan;
  stages.set(id, { config, boundId });
  return { stages, sharedRoute, existing, store: sharedRoute ? workspaceStore(sharedRoute) : id,
    create: !legacy && boundId === undefined };
}

export async function readPwkHistory(workspaces, id, route, fn, fallback) {
  if (route) {
    const legacy = databaseExists(id);
    const result = await readWorkspace(workspaces, route, async storage => {
      const boundId = await boundConversationId(storage, id);
      rejectConflict(legacy, boundId);
      if (boundId !== undefined) return fn(storage, boundId);
    });
    if (result !== undefined) return result;
  }
  return (await readExisting(id, storage => fn(storage, ROOT_CONVERSATION_ID))) ?? fallback;
}
