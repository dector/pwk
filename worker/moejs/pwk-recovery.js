import { ProviderConfigurationError } from "../provider.ts";
import { CommandError, parseConfig, workspaceKey } from "../protocol.ts";

const unfinishedWork = `SELECT conversation_id FROM tasks WHERE status != 'terminal'
  UNION SELECT conversation_id FROM submissions WHERE status IN ('queued', 'placed')`;

export async function recoveryBindings(db, ids, checkBinding) {
  // Harness.open reconciles running tasks and records restarts. Inspect the
  // committed rows first so the config lookup round trip cannot change work.
  const work = new Set((await db.all(unfinishedWork)).map(row => row.conversation_id));
  const bindings = new Map();
  for (const [key, conversationId] of Object.entries(ids)) {
    if (!work.has(conversationId)) continue;
    if (!/^huddle:[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(key) || bindings.has(conversationId)) {
      throw new CommandError("configuration", "Invalid workspace huddle bindings for unfinished work");
    }
    bindings.set(conversationId, key.slice("huddle:".length));
  }
  const affected = new Map();
  for (const conversationId of work) {
    const id = bindings.get(conversationId);
    if (!id) throw new CommandError("configuration", "Unbound workspace conversation has unfinished work");
    await checkBinding(id, conversationId);
    affected.set(id, conversationId);
  }
  return affected;
}

export function planRecoveryStages(id, affected, recoveryConfigs, sharedRoute) {
  affected.delete(id);
  const missing = [...affected.keys()].filter(other => !Object.hasOwn(recoveryConfigs ?? {}, other));
  if (missing.length) return { recoveryHuddles: missing };

  const stages = new Map();
  for (const [other, conversationId] of affected) {
    const saved = parseConfig(recoveryConfigs[other]);
    if (workspaceKey(saved) !== sharedRoute) throw new CommandError("configuration", "Invalid workspace recovery route");
    stages.set(other, { config: saved, boundId: conversationId });
  }
  return { stages };
}

export async function discoverActivationStages(stages, id, sharedRoute, discover) {
  for (const [uid, stage] of stages) {
    stage.providerId = sharedRoute ? `pwk:${uid}` : stage.config.provider;
    try {
      stage.discovery = await discover(uid, stage.config, () => stage.huddle, stage.providerId);
    } catch (error) {
      if (uid !== id && error instanceof ProviderConfigurationError) {
        throw new ProviderConfigurationError(`Cannot recover huddle ${uid}: ${error.message}`);
      }
      throw error;
    }
  }
}
