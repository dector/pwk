import { isAbsolute } from "node:path";
import type { ModelThinkingLevel } from "@earendil-works/pi-ai";
import type { Cursor, EntryId, EntryQuery } from "@earendil-works/pi-durable";
import { isTone, type Tone } from "./tone.ts";
import { providerId, standaloneProviderId, thinkingLevels } from "./provider.ts";

export class CommandError extends Error {
  constructor(readonly code: string, message: string) { super(message); }
}

export type Config = {
  provider: string;
  model: string;
  base_url: string;
  cwd: string;
  project_name?: string;
  project_uuid?: string;
  directory_key?: string;
  tools: string[];
  skills: string[];
  mode: "mini" | "normal";
  system_prompt: string;
  thinking_level: ModelThinkingLevel;
};
type StandaloneConfig = Pick<Config, "provider" | "model" | "base_url" | "system_prompt" | "thinking_level"> & { cwd?: string };

export type Command = {
  standalone?: boolean;
  method: "preview" | "prepare" | "activate" | "release" | "configure" | "submit" | "submit_input" | "steer" | "continue" | "interrupt" | "tool_result" | "history_preview" | "scan_entries" | "shared_transcript" | "shell" | "fork" | "prompt_queue" | "queue_counts" | "delegation_result" | "tool_submit_receipt";
  private?: boolean;
  huddleId: string;
  conversationId?: number;
  activationGeneration?: number;
  cwd?: string;
  config?: Config | StandaloneConfig;
  content?: string;
  inputDraft?: { content: string; requestId?: string; whenBusy?: "reject"; handoff?: boolean };
  nextTools?: string[];
  nextSkills?: Pick<Config, "skills" | "system_prompt">;
  tone?: Tone;
  toneInstruction?: string;
  requestId?: string;
  entryId?: string;
  failureId?: string;
  role?: "user" | "assistant";
  destinationId?: string;
  workspaceKey?: string;
  entryScan?: { query: Omit<EntryQuery, "conversationId">; limit: number; cursor?: Cursor };
  queueProjects?: Record<string, string[]>;
  queueOffset?: number;
  queueItemId?: string;
  queueVersion?: number;
  queueSend?: boolean;
  queueAutoSend?: boolean;
  queueRecall?: boolean;
  recoveryConfigs?: Record<string, unknown>;
  delegation?: { output: string; isError: boolean; childUid?: string; retryable?: boolean };
};

export function parseConfig(input: unknown): Config;
export function parseConfig(input: unknown, standalone: true): StandaloneConfig;
export function parseConfig(input: unknown, standalone = false): Config | StandaloneConfig {
  if (!input || typeof input !== "object" || Array.isArray(input)) throw new CommandError("configuration", "config is required");
  const raw = input as Record<string, unknown>;
  const keys = ["provider", "model", "base_url", "cwd", "project_name", "project_uuid", "directory_key", "tools", "skills", "mode", "system_prompt", "thinking_level"];
  // Skill selection is saved by the server, not part of the active worker config.
  if (Object.keys(raw).some((key) => !keys.includes(key) && (key !== "skill_selection" || standalone))) throw new CommandError("configuration", "Unknown config field");
  const value: Record<string, unknown> = standalone ? { ...raw,
    cwd: raw.cwd === "" ? undefined : raw.cwd,
    system_prompt: raw.system_prompt === undefined ? "" : raw.system_prompt,
    thinking_level: raw.thinking_level === undefined || raw.thinking_level === "" ? "off" : raw.thinking_level,
  } : raw;
  for (const key of ["provider", "model", "base_url", "cwd", "system_prompt", "thinking_level"]) {
    if (standalone && key === "cwd" && value.cwd === undefined) continue;
    if (typeof value[key] !== "string" || (value[key] as string).includes("\0")) throw new CommandError("configuration", `Invalid ${key}`);
  }
  if (value.provider !== (standalone ? standaloneProviderId : providerId) || !thinkingLevels.includes(value.thinking_level as ModelThinkingLevel)) throw new CommandError("configuration", "Unsupported provider or thinking level");
  if (standalone) {
    if (!(value.model as string).trim()) throw new CommandError("configuration", "Model is required");
    if (value.cwd !== undefined && !isAbsolute(value.cwd as string)) throw new CommandError("configuration", "cwd must be an absolute path");
  } else {
    if (!(value.model as string).trim() || !isAbsolute(value.cwd as string)) throw new CommandError("configuration", "Model and absolute cwd are required");
    validateProjectUUID(value.project_uuid);
    if (value.directory_key !== undefined && (!isDirectoryKey(value.directory_key) || value.project_uuid !== undefined)) {
      throw new CommandError("configuration", "Invalid or conflicting directory key");
    }
    const project = value.project_name;
    if (project !== undefined && (typeof project !== "string" || !project.length || project.length > 64 || /[^A-Za-z0-9._-]/.test(project))) {
      throw new CommandError("configuration", "Invalid project_name");
    }
  }
  let url: URL;
  try { url = new URL(value.base_url as string); } catch { throw new CommandError("configuration", "Invalid base_url"); }
  if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || url.search || url.hash) throw new CommandError("configuration", "base_url must be an HTTP(S) URL without credentials, query, or fragment");
  if (standalone) {
    if ([value.project_name, value.project_uuid, value.directory_key].some(field => field !== undefined) ||
        [value.tools, value.skills].some(items => items != null && (!Array.isArray(items) || items.length !== 0))) {
      throw new CommandError("configuration", "Standalone config does not support projects, tools, or skills");
    }
    return {
      provider: value.provider as string, model: value.model as string, base_url: value.base_url as string,
      cwd: value.cwd as string | undefined, system_prompt: value.system_prompt as string,
      thinking_level: value.thinking_level as ModelThinkingLevel,
    };
  }
  const supportedTools = ["read", "bash", "edit", "write", "grep", "find", "ls", "worker", "codemode_js", "codemode_py", "web_search", "web_fetch"];
  if (!Array.isArray(value.tools) || value.tools.some((tool) => !supportedTools.includes(tool))) {
    throw new CommandError("configuration", `tools must be an array containing only ${supportedTools.join(", ")}`);
  }
  if (new Set(value.tools).size !== value.tools.length) throw new CommandError("configuration", "Duplicate tools are not supported");
  const mode = value.mode === undefined ? "mini" : value.mode;
  if (mode !== "mini" && mode !== "normal") throw new CommandError("configuration", "Invalid mode");
  // The server supplies the active catalog in system_prompt. Skills grant no tool permissions.
  if (!Array.isArray(value.skills) || value.skills.some((name) => typeof name !== "string" || name.length > 64 || !/^[a-z0-9]+(-[a-z0-9]+)*$/.test(name))) {
    throw new CommandError("configuration", "skills must be an array of valid skill names");
  }
  if (new Set(value.skills).size !== value.skills.length) throw new CommandError("configuration", "Duplicate skills are not supported");
  if (value.skills.length && mode !== "normal") {
    throw new CommandError("configuration", "Skills require normal mode");
  }
  return Object.fromEntries(keys.map((key) => [key, key === "mode" ? mode : value[key]])) as Config;
}

function validateProjectUUID(value: unknown): void {
  if (value !== undefined && (typeof value !== "string" || value.length !== 36 || !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(value))) {
    throw new CommandError("configuration", "Invalid project UUID; expected a canonical lowercase UUIDv4");
  }
}

export function workspaceKey(config: Config): string | undefined {
  return config.project_uuid ?? config.directory_key;
}

export function isDirectoryKey(value: unknown): value is string {
  return typeof value === "string" && value.length === 68 && /^dir-[0-9a-f]{64}$/.test(value);
}

function validateWorkspaceKey(value: unknown): void {
  if (!isDirectoryKey(value)) validateProjectUUID(value);
}

function validHuddleId(value: unknown): value is string {
  return typeof value === "string" && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(value);
}

export function parse(input: unknown, allowStandalone = false): Command {
  if (!input || typeof input !== "object") throw new CommandError("invalid_request", "Expected a command object");
  const value = input as Record<string, unknown>;
  if (value.standalone !== undefined && (!allowStandalone || typeof value.standalone !== "boolean")) {
    throw new CommandError("invalid_request", "standalone must be a boolean");
  }
  const standalone = value.standalone === true;
  if (standalone) {
    if (typeof value.huddleId !== "string" || value.huddleId.length !== 64 || !/^[0-9a-f]{64}$/.test(value.huddleId)) {
      throw new CommandError("invalid_request", "Invalid standalone huddleId");
    }
    if (typeof value.method !== "string" || !["activate", "release", "submit_input", "steer", "scan_entries"].includes(value.method)) {
      throw new CommandError("method_not_found", "Unsupported standalone worker method");
    }
    if (value.workspaceKey !== undefined || value.recoveryConfigs !== undefined) {
      throw new CommandError("invalid_request", "Standalone commands do not support workspace routing or recovery configs");
    }
  }
  if (value.method === "queue_counts") {
    const projects = value.queueProjects;
    if (!projects || typeof projects !== "object" || Array.isArray(projects)) throw new CommandError("invalid_request", "Expected queue projects");
    for (const [key, ids] of Object.entries(projects)) {
      validateWorkspaceKey(key);
      if (!Array.isArray(ids) || ids.some((id) => !validHuddleId(id))) throw new CommandError("invalid_request", "Invalid queue project huddles");
    }
    return value as Command;
  }
  if (value.method !== "preview" && !validHuddleId(value.huddleId)) {
    throw new CommandError("invalid_request", "Invalid huddleId");
  }
  if (value.method === "delegation_result") {
    const result = value.delegation as Command["delegation"];
    if (typeof value.requestId !== "string" || !result || typeof result.output !== "string" || typeof result.isError !== "boolean" ||
        (result.retryable !== undefined && typeof result.retryable !== "boolean") ||
        (result.childUid !== undefined && !validHuddleId(result.childUid))) throw new CommandError("invalid_request", "Invalid delegation result");
    return value as Command;
  }
  if (value.method !== "preview" && value.method !== "prepare" && value.method !== "activate" && value.method !== "release" && value.method !== "configure" && value.method !== "submit" && value.method !== "submit_input" && value.method !== "steer" && value.method !== "continue" && value.method !== "interrupt" && value.method !== "tool_result" && value.method !== "history_preview" && value.method !== "scan_entries" && value.method !== "shared_transcript" && value.method !== "shell" && value.method !== "fork" && value.method !== "prompt_queue" && value.method !== "tool_submit_receipt") throw new CommandError("method_not_found", "Unknown worker method");
  for (const key of ["cwd", "content", "requestId", "entryId"]) {
    if (value[key] !== undefined && typeof value[key] !== "string") throw new CommandError("invalid_request", `${key} must be a string`);
  }
  if (value.conversationId !== undefined && (typeof value.conversationId !== "number" || !Number.isSafeInteger(value.conversationId) || value.conversationId < 1)) {
    throw new CommandError("invalid_request", "Invalid conversationId");
  }
  const generation = value.activationGeneration;
  if ((generation === undefined) !== (value.conversationId === undefined) ||
      (generation !== undefined && (typeof generation !== "number" || !Number.isSafeInteger(generation) || generation < 1))) {
    throw new CommandError("invalid_request", "Invalid conversation activation identity");
  }
  if (typeof value.cwd === "string" && (!isAbsolute(value.cwd) || value.cwd.includes("\0"))) throw new CommandError("invalid_request", "cwd must be an absolute path");
  if (value.method === "preview") {
    if (typeof value.cwd !== "string") throw new CommandError("invalid_request", "cwd is required");
  } else if (value.method === "history_preview" || value.method === "scan_entries" || value.method === "shared_transcript" || value.method === "prompt_queue" || value.method === "tool_submit_receipt") {
    validateWorkspaceKey(value.workspaceKey);
  } else {
    value.config = standalone ? parseConfig(value.config, true) : parseConfig(value.config);
  }
  if (value.method === "tool_submit_receipt" && (typeof value.requestId !== "string" || !value.requestId.startsWith("pwk:send-tools:"))) {
    throw new CommandError("invalid_request", "Tool submit receipt requires a tool submit request ID");
  }
  if (value.nextTools !== undefined || value.nextSkills !== undefined) {
    if (value.nextTools === undefined || value.method !== "submit" || standalone || typeof value.requestId !== "string" || !value.requestId.startsWith("pwk:send-tools:") ||
        typeof value.content !== "string" || !value.content.trim() || /^[!/]/.test(value.content.trim())) {
      throw new CommandError("invalid_request", "Tool and skill changes require a direct message");
    }
    const skills = value.nextSkills as Command["nextSkills"];
    if (skills !== undefined && (!skills || typeof skills !== "object" || Array.isArray(skills) ||
        Object.keys(skills).length !== 2 || !Object.hasOwn(skills, "skills") || !Object.hasOwn(skills, "system_prompt"))) {
      throw new CommandError("invalid_request", "Invalid skill catalog change");
    }
    parseConfig({ ...(value.config as Config), tools: value.nextTools, ...skills });
  }
  if (value.method === "scan_entries") {
    const scan = value.entryScan as Command["entryScan"];
    if (!scan || !Number.isSafeInteger(scan.limit) || scan.limit < 1 || scan.limit >= Number.MAX_SAFE_INTEGER ||
        !scan.query || typeof scan.query !== "object" || Array.isArray(scan.query) ||
        Object.keys(scan.query).some(key => key !== "order" && key !== "minEntryId" && key !== "maxEntryId") ||
        (scan.query.order !== undefined && scan.query.order !== "ascending" && scan.query.order !== "descending") ||
        [scan.query.minEntryId, scan.query.maxEntryId].some(id => id !== undefined && (!Number.isSafeInteger(id) || id < 1)) ||
        (scan.cursor !== undefined && (!scan.cursor || typeof scan.cursor !== "object" || Array.isArray(scan.cursor)))) {
      throw new CommandError("invalid_request", "Invalid committed entry scan");
    }
  }
  if (value.method === "submit_input") {
    const draft = value.inputDraft as Command["inputDraft"];
    if (!draft || typeof draft !== "object" || Array.isArray(draft) ||
        Object.keys(draft).some(key => key !== "content" && key !== "requestId" && key !== "whenBusy" && key !== "handoff") ||
        (draft.handoff !== undefined && typeof draft.handoff !== "boolean") || (standalone && draft.handoff === true) ||
        (draft.whenBusy !== undefined && draft.whenBusy !== "reject")) {
      throw new CommandError("invalid_request", "Invalid input submission draft");
    }
    if (typeof draft.content !== "string" || !draft.content.trim()) throw new CommandError("invalid_request", "Nonempty content is required");
    if (draft.requestId !== undefined && (typeof draft.requestId !== "string" || !draft.requestId || draft.requestId.length > 1024)) {
      throw new CommandError("invalid_request", "Invalid requestId");
    }
  }
  if (value.method === "continue" && (typeof value.failureId !== "string" || !value.failureId || value.failureId.length > 256 ||
      typeof value.requestId !== "string" || value.content !== undefined)) {
    throw new CommandError("invalid_request", "Continue requires a failed run and a requestId, not content");
  }
  if (value.method === "tool_result" && typeof value.entryId !== "string") throw new CommandError("invalid_request", "entryId is required");
  if (value.method === "fork" && (typeof value.entryId !== "string" || parseEntryId(value.entryId) === undefined ||
      (value.role !== "user" && value.role !== "assistant") || typeof value.destinationId !== "string" ||
      !/^fork-[a-z2-9]{10}$/.test(value.destinationId) || value.destinationId === value.huddleId)) {
    throw new CommandError("invalid_request", "Invalid fork selection or destination");
  }
  if ((value.method === "submit" || value.method === "steer" || value.method === "shell") && (typeof value.content !== "string" || !value.content.trim())) throw new CommandError("invalid_request", "Nonempty content is required");
  if ((value.tone !== undefined || value.toneInstruction !== undefined) &&
      (value.method !== "submit" || !isTone(value.tone) ||
      typeof value.toneInstruction !== "string" || !value.toneInstruction.trim() ||
      typeof value.requestId !== "string" || /^[!/]/.test((value.content as string).trim()))) {
    throw new CommandError("invalid_request", "Tone requires a direct submit with a requestId, a valid tone, and a mode instruction");
  }
  if (value.method === "shell" && value.private !== undefined && typeof value.private !== "boolean") throw new CommandError("invalid_request", "private must be a boolean");
  if (typeof value.requestId === "string" && (!value.requestId || value.requestId.length > 1024)) throw new CommandError("invalid_request", "Invalid requestId");
  if (value.method === "prompt_queue") {
    const invalidPrompt = value.content !== undefined && (typeof value.content !== "string" || !value.content.trim() || /^[!/]/.test(value.content.trim()));
    const invalidItem = value.queueItemId !== undefined && (typeof value.queueItemId !== "string" || !value.queueItemId.trim() || value.queueItemId.length > 256);
    const change = value.queueItemId !== undefined && (value.queueSend === true || value.queueRecall === true || value.content !== undefined);
    const invalidVersion = change && (typeof value.queueVersion !== "number" || !Number.isSafeInteger(value.queueVersion) || value.queueVersion < 1);
    if (!value.workspaceKey || invalidPrompt || invalidItem || invalidVersion ||
        (value.queueAutoSend !== undefined && (value.queueAutoSend !== true || value.queueItemId !== undefined ||
          typeof value.requestId !== "string" || value.content === undefined)) ||
        (value.queueItemId === undefined && ((value.requestId === undefined) !== (value.content === undefined))) ||
        (value.queueSend === true && (value.queueItemId === undefined || value.content !== undefined)) ||
        (value.queueRecall !== undefined && (value.queueRecall !== true || value.queueItemId === undefined ||
          value.queueSend === true || value.content !== undefined || typeof value.requestId !== "string"))) {
      throw new CommandError("invalid_request", "Invalid prompt queue request");
    }
    if (value.queueOffset !== undefined && (typeof value.queueOffset !== "number" || !Number.isSafeInteger(value.queueOffset) ||
        value.queueOffset < 0 || value.requestId !== undefined || value.queueItemId !== undefined)) {
      throw new CommandError("invalid_request", "Invalid queue offset");
    }
  }
  return value as Command;
}

export function parseEntryId(value: string): EntryId | undefined {
  const id = Number(value);
  if (/^[1-9][0-9]*$/.test(value) && Number.isSafeInteger(id)) return id as EntryId;
}
