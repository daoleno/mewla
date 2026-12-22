import { isImageAttachment } from "./imageSource";
import { sessionFileMediaKindForPath } from "./sessionFileMedia";

/** Brain's workspace on the current computer: the folder its notes and files live in. */

export interface BrainWorkspaceEntry {
  name: string;
  path: string;
  kind: "directory" | "file" | string;
  size?: number;
  modified_at?: string;
  children: BrainWorkspaceEntry[];
}

/** One page of a folder, as `brain_workspace_tree {path, limit, after, query}` answers it. */
export interface BrainWorkspaceTree {
  workspace?: string;
  path?: string;
  generated_at?: string;
  entries: BrainWorkspaceEntry[];
  /** How many entries the folder holds (that match the query); a daemon from before paging sends none. */
  total?: number;
  /** How many of them are folders: they come first. */
  folders?: number;
  /** The cursor of the page after this one; none when this page ends the folder. */
  next?: string;
}

export interface BrainWorkspaceFile {
  /** Pictures come back whole as a data URL. */
  data_url?: string;
  name: string;
  path: string;
  kind: "file" | string;
  language: "markdown" | "text" | string;
  content: string;
  size?: number;
  modified_at?: string;
}

type Raw = Record<string, unknown> | null | undefined;
const text = (value: unknown): string | undefined => (typeof value === "string" ? value : undefined);

export function normalizeBrainWorkspaceTree(raw: unknown): BrainWorkspaceTree {
  const source = (raw && typeof raw === "object" ? raw : {}) as Record<string, unknown>;
  return {
    workspace: text(source.workspace),
    path: text(source.path),
    generated_at: text(source.generated_at),
    entries: Array.isArray(source.entries) ? source.entries.map(normalizeBrainWorkspaceEntry).filter((entry) => entry.name) : [],
    total: typeof source.total === "number" ? source.total : undefined,
    folders: typeof source.folders === "number" ? source.folders : undefined,
    next: text(source.next) || undefined,
  };
}

export function normalizeBrainWorkspaceEntry(raw: unknown): BrainWorkspaceEntry {
  const source = (raw && typeof raw === "object" ? raw : {}) as Record<string, unknown>;
  return {
    name: text(source.name) ?? "",
    path: text(source.path) ?? "",
    kind: text(source.kind) ?? "file",
    size: typeof source.size === "number" ? source.size : undefined,
    modified_at: text(source.modified_at),
    children: Array.isArray(source.children) ? source.children.map(normalizeBrainWorkspaceEntry).filter((entry) => entry.name) : [],
  };
}

export function normalizeBrainWorkspaceFile(raw: unknown): BrainWorkspaceFile {
  const source = ((raw && typeof raw === "object" ? raw : {}) as Raw)!;
  return {
    data_url: text(source.data_url),
    name: text(source.name) ?? "",
    path: text(source.path) ?? "",
    kind: text(source.kind) ?? "file",
    language: text(source.language) ?? "text",
    content: text(source.content) ?? "",
    size: typeof source.size === "number" ? source.size : undefined,
    modified_at: text(source.modified_at),
  };
}

/** How many entries a page of a folder asks for: a screen or two, read in milliseconds whatever the folder holds. */
export const WORKSPACE_PAGE = 200;

/**
 * What a folder page has read so far: its entries in the daemon's order (folders first, then files, each by name;
 * every page shares it, so pages append), how many it holds, and the cursor of the next page ("" once all are read).
 */
export interface WorkspaceListing {
  entries: BrainWorkspaceEntry[];
  total: number;
  folders: number;
  next: string;
}

/** A folder's first page. A daemon from before paging sends the whole folder and no counts: that is all of it. */
export function workspaceListing(tree: BrainWorkspaceTree): WorkspaceListing {
  if (tree.total === undefined) {
    const entries = sortWorkspaceEntries(tree.entries);
    return { entries, total: entries.length, folders: entries.filter((entry) => entry.kind === "directory").length, next: "" };
  }
  return { entries: tree.entries, total: tree.total, folders: tree.folders ?? 0, next: tree.next ?? "" };
}

/** The next page appended; an entry already shown (the folder changed between pages) is not shown twice. */
export function appendWorkspacePage(listing: WorkspaceListing, tree: BrainWorkspaceTree): WorkspaceListing {
  const shown = new Set(listing.entries.map((entry) => entry.path));
  const added = tree.entries.filter((entry) => !shown.has(entry.path));
  return {
    entries: added.length ? [...listing.entries, ...added] : listing.entries,
    total: tree.total ?? listing.total,
    folders: tree.folders ?? listing.folders,
    next: tree.next ?? "",
  };
}

/** A row of a folder's list: a group's heading (Folders, Files, with how many), or an entry, rounded where its group starts and ends. */
export type WorkspaceRow =
  | { kind: "heading"; key: string; title: "Folders" | "Files"; count: number }
  | { kind: "entry"; key: string; entry: BrainWorkspaceEntry; first: boolean; last: boolean };

/** The rows of what has been read: Folders, then Files, as their first entries arrive. */
export function workspaceRows(listing: WorkspaceListing): WorkspaceRow[] {
  const rows: WorkspaceRow[] = [];
  const { entries } = listing;
  for (let index = 0; index < entries.length; index++) {
    const entry = entries[index]!;
    const folder = entry.kind === "directory";
    const previous = entries[index - 1];
    const following = entries[index + 1];
    const first = !previous || (previous.kind === "directory") !== folder;
    if (first) rows.push({ kind: "heading", key: folder ? "#folders" : "#files", title: folder ? "Folders" : "Files", count: folder ? listing.folders : Math.max(0, listing.total - listing.folders) });
    // A group ends where the other starts, or where the folder ends; a page still to come may carry on this one.
    const last = following ? (following.kind === "directory") !== folder : !listing.next;
    rows.push({ kind: "entry", key: entry.path, entry, first, last });
  }
  return rows;
}

/** Folders first, then by name: how the daemon orders a folder. Only a reply from before paging is sorted here. */
export function sortWorkspaceEntries(entries: readonly BrainWorkspaceEntry[]): BrainWorkspaceEntry[] {
  return [...entries].sort((a, b) => (a.kind === "directory") === (b.kind === "directory") ? a.name.localeCompare(b.name) : a.kind === "directory" ? -1 : 1);
}

/** Where a folder of one computer's workspace is cached: the root is `""`. */
export function workspaceFolderKey(serverId: string, path: string): string {
  return `${serverId}\u0000${path}`;
}

export function brainWorkspaceMarkdownPath(path: string): boolean {
  return /\.(md|markdown)$/i.test(path);
}

export function brainWorkspaceEntryAccessibilityLabel(kind: string, name: string): string {
  return `${kind === "directory" ? "Open folder" : "Open file"} ${name}`;
}

export function brainWorkspaceEntryIconName(kind: string, path: string): "folder" | "document-text" | "document" | "image" | "play" {
  if (kind === "directory") return "folder";
  if (sessionFileMediaKindForPath(path)) return "play";
  if (isImageAttachment({ path })) return "image";
  return brainWorkspaceMarkdownPath(path) ? "document-text" : "document";
}

/**
 * A link inside a workspace Markdown file, as a workspace path relative to the
 * file's folder; null for links that leave the workspace (absolute, `~/`, a URL).
 */
export function workspaceLinkPath(fromFile: string, href: string): string | null {
  const target = href.trim().split("#", 1)[0]!.split("?", 1)[0]!;
  if (!target || /^[a-z][a-z0-9+.-]*:/i.test(target) || target.startsWith("/") || target.startsWith("~")) return null;
  const parts = fromFile.split("/").slice(0, -1);
  for (const segment of decodeURIComponent(target).split("/")) {
    if (!segment || segment === ".") continue;
    if (segment === "..") {
      if (!parts.length) return null;
      parts.pop();
    } else parts.push(segment);
  }
  return parts.join("/") || null;
}
