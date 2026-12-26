import { openUrl, untracked } from "nsh";
import { resolveComputerPath } from "../../core/files/computerPath";
import { computerFileIdentity, recognizeSessionFileReference, sessionFileStartedAt, type SessionFileIdentity } from "../../core/files/sessionFilePreview";
import { computersView } from "../computer/computers";
import { filePreviewRoute } from "../more/files/routes";
import { openSettingsLink } from "../more/settings/openLink";
import { push } from "../shell/nav";
import { brain } from "../session";

/**
 * Where a chat's links and file paths open (SPEC §1.7 Links): a file the agent wrote previews
 * against the Session that wrote it (its live run, `identity`); a web page opens in the browser.
 * Brain's thread, a Calendar result in it and a Work file are Brain's: their files are on Brain's
 * host Session (`brainFiles`). A Session passes its own.
 */
export type ChatFiles = {
  /** The run of the Session the files belong to; null while it has none (not started, offline). */
  identity: () => SessionFileIdentity | null;
  /** Says why a link did not open. */
  notice: (text: string) => void;
};

export const NO_FILE_IDENTITY_NOTICE = "This Session has no live generation identity. Refresh the Session list and try again.";
const BRAIN_NOT_RUNNING = "Brain's files open once Brain is running.";
const LINK_FAILED = "Could not open the link.";

/** Brain's own Session's run, which its workspace files are read through. */
export function brainHostIdentity(): SessionFileIdentity | null {
  const host = untracked(brain)?.host_worker;
  // Brain reports its host's start as a time; the file routes take it in milliseconds (a string got HTTP 400).
  const startedAt = sessionFileStartedAt(host?.started_at);
  return host?.id && host.process_id && startedAt ? { workerId: host.id, processId: host.process_id, startedAt } : null;
}

/** Brain's files: read through its host Session. */
export function brainFiles(notice: (text: string) => void): ChatFiles {
  return { identity: brainHostIdentity, notice: (text) => notice(text === NO_FILE_IDENTITY_NOTICE ? BRAIN_NOT_RUNNING : text) };
}

/** A path the agent named: previewed, pushed on whatever is shown, so Back returns to the chat. */
export function openChatPath(path: string, files: ChatFiles): void {
  const reference = recognizeSessionFileReference(path);
  if (!reference) return;
  const identity = files.identity();
  if (!identity) return files.notice(NO_FILE_IDENTITY_NOTICE);
  push(filePreviewRoute(reference, identity));
}

/** A `<computer>:<path>` link: the file on that paired computer, read through this one (no Session behind it). */
export function openComputerPath(value: string): boolean {
  const computers = untracked(computersView)?.computers ?? [];
  const link = value.trim().replace(/^<(.*)>$/, "$1");
  let decoded = link;
  try {
    decoded = decodeURIComponent(link);
  } catch {
    // Not percent-encoded: the link as it is.
  }
  const target = resolveComputerPath(link, computers) ?? resolveComputerPath(decoded, computers);
  if (!target) return false;
  openOnComputer(target.daemonId, target.path);
  return true;
}

/** A file on a paired computer by its daemon id and its own path there: previewed, read from that computer through this one. */
export function openOnComputer(daemonId: string, path: string): void {
  push(filePreviewRoute(path, computerFileIdentity(daemonId)));
}

/** A link pressed in a reply: a file path previews; a web page opens in the browser; a page of Settings opens; anything else does nothing (a pairing link too). */
export function openChatLink(url: string, files: ChatFiles): void {
  if (openSettingsLink(url)) return;
  // Before the file form: `Mac:/Users/me/x.md` would pass for a URL with a scheme, and is read on Mac.
  if (openComputerPath(url)) return;
  if (recognizeSessionFileReference(url)) return openChatPath(url, files);
  if (/^https?:\/\//i.test(url)) void openUrl(url).catch(() => files.notice(LINK_FAILED));
}
