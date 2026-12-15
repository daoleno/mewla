import { codedRequest, type Daemon } from "../more/daemon";
import {
  normalizeSessionFileMetadata,
  normalizeSessionFileText,
  sessionFileOwnerFields,
  type SessionFileIdentity,
  type SessionFileMetadata,
  type SessionFileRequest,
  type SessionFileTextPreview,
} from "./sessionFilePreview";
import { normalizeBrainWorkspaceFile, normalizeBrainWorkspaceTree, type BrainWorkspaceFile, type BrainWorkspaceTree } from "./workspace";

/** What Files asks the current computer over its socket; a refusal keeps the computer's `code`. */

const DISCONNECTED = "Server disconnected. Reconnect and try again.";

function sessionFileFields(request: SessionFileRequest): Record<string, unknown> {
  return { ...sessionFileOwnerFields(request), path: request.path };
}

export async function getSessionFileMetadata(daemon: Daemon, request: SessionFileRequest): Promise<SessionFileMetadata> {
  const frame = await codedRequest<{ metadata?: unknown }>(daemon, "session_file_metadata", sessionFileFields(request), {
    reply: "session_file_metadata",
    timeoutMs: 10_000,
    timeout: "Timed out while inspecting the Session file.",
    failure: "Failed to inspect the Session file.",
    disconnected: DISCONNECTED,
  });
  return normalizeSessionFileMetadata(frame.metadata);
}

export async function getSessionFileText(daemon: Daemon, request: SessionFileRequest & { generation: string }): Promise<SessionFileTextPreview> {
  const frame = await codedRequest<{ text?: unknown }>(daemon, "session_file_text", { ...sessionFileFields(request), file_generation: request.generation }, {
    reply: "session_file_text",
    timeoutMs: 10_000,
    timeout: "Timed out while reading the Session file.",
    failure: "Failed to read the Session file.",
    disconnected: DISCONNECTED,
  });
  return normalizeSessionFileText(frame.text);
}

/** One page of a workspace folder: `limit` entries after the cursor `after` (the page before's `next`) whose names hold `query`. */
export async function getBrainWorkspaceTree(daemon: Daemon, path = "", page: { limit?: number; after?: string; query?: string } = {}): Promise<BrainWorkspaceTree> {
  const body: Record<string, unknown> = { path };
  if (page.limit) body.limit = page.limit;
  if (page.after) body.page_after = page.after;
  if (page.query) body.name_filter = page.query;
  const frame = await codedRequest<{ workspace_tree?: unknown }>(daemon, "brain_workspace_tree", body, {
    reply: "brain_workspace_tree",
    timeoutMs: 15_000,
    timeout: "Timed out while loading Brain workspace.",
    failure: "Failed to load Brain workspace.",
    disconnected: DISCONNECTED,
  });
  return normalizeBrainWorkspaceTree(frame.workspace_tree);
}

export async function getBrainWorkspaceFile(daemon: Daemon, path: string): Promise<BrainWorkspaceFile> {
  const frame = await codedRequest<{ file?: unknown }>(daemon, "brain_workspace_file", { path }, {
    reply: "brain_workspace_file",
    timeoutMs: 15_000,
    timeout: "Timed out while loading Brain workspace file.",
    failure: "Failed to load Brain workspace file.",
    disconnected: DISCONNECTED,
  });
  return normalizeBrainWorkspaceFile(frame.file);
}

/** Which of `paths` are files for this run of the Session (relative ones in its cwd), answered as given. */
export async function getExistingSessionFiles(daemon: Daemon, identity: SessionFileIdentity, paths: string[]): Promise<string[]> {
  const frame = await codedRequest<{ existing?: unknown }>(daemon, "session_file_exists", { worker_id: identity.workerId, process_id: identity.processId, started_at: identity.startedAt, paths }, {
    reply: "session_file_exists",
    timeoutMs: 10_000,
    timeout: "Timed out while looking for the Session's files.",
    failure: "Failed to look for the Session's files.",
    disconnected: DISCONNECTED,
  });
  const asked = new Set(paths);
  return Array.isArray(frame.existing) ? frame.existing.filter((path): path is string => typeof path === "string" && asked.has(path)) : [];
}
