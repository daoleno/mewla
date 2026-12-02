import { host, platform } from "nsh";
import { readFile, stat } from "fs/promises";
import type { UploadDocumentAsset } from "../../../core/files/uploads";
import { fileTypeOf, localFileContents, localFileName, localFilePath } from "../../../core/files/pastedFiles";
import { keepAppFiles } from "./appFiles";
import { pickedAssets, type PickedFileEntry } from "./host";
import type { AttachmentUploads } from "./upload";

/**
 * Files put into a composer without its Attach button, which become chips as picked ones do:
 * - `files`: files pasted into the field (NSH's `onPaste` `files`: a screenshot, Copy Image; with an NSH that hands
 *   them over, the contents of files copied in Finder), uploaded as the app's own (`appFiles.ts`);
 * - `dropped`: files dropped on the conversation with their contents (an NSH whose `onFileDrop` has `files`, the
 *   shape of a pick), uploaded the same way, one past what a drop reads a failed chip that says so;
 * - `uris`: the local files a drop or a Finder copy named (`file:` URLs, the desktops), matched with the contents
 *   that came (`localFileContents`). NSH (0.7, 0.8) hands over a local file's URL only, so those that came without contents
 *   are read here (`readLocalFiles`); one that cannot be read is a failed chip that says why;
 * - `assets`: files dropped in a browser, which the page host keeps as it keeps picked ones (web/host.js
 *   `files.dropped`), uploaded by it with progress, as the browser's Attach does.
 */
export type IncomingFiles = { files?: readonly File[]; dropped?: readonly PickedFileEntry[]; uris?: readonly string[]; assets?: readonly UploadDocumentAsset[] };

/** Turns `incoming` into chips of `uploads`; rejects with what the person should read (not connected, too many, nothing). */
export async function attachIncoming(uploads: AttachmentUploads, incoming: IncomingFiles): Promise<void> {
  // A browser cannot read a file manager's paths: there they are only names.
  const uris = platform.os === "web" ? [] : incoming.uris ?? [];
  const files = incoming.files ?? [];
  const dropped = incoming.dropped ?? [];
  const sorted = localFileContents([...files.map((file) => file.name), ...dropped.map((entry) => entry.name)], uris);
  const pasted = files.filter((_, index) => sorted.keep[index]);
  // A Finder file keeps its own name ("image.png" too); a clipboard picture's generic one gets its time.
  const kept = keepAppFiles(pasted).map((asset, index) => (uris.length ? { ...asset, name: pasted[index]!.name } : asset));
  const assets = [
    ...(incoming.assets ?? []),
    ...kept,
    ...pickedAssets(dropped.filter((_, index) => sorted.keep[files.length + index])),
  ];
  if (!assets.length && !sorted.unread.length) throw new Error(sorted.folders ? "Folders can't be attached." : "The dropped file didn't arrive.");
  // Not connected or no room: said before anything is read.
  uploads.checkRoom(assets.length + sorted.unread.length);
  const read = await readLocalFiles(sorted.unread.map(({ uri }) => uri));
  if (!assets.length && !read.length) throw new Error("Folders can't be attached.");
  uploads.addAssets([...assets, ...read]);
}

/** `fs/promises` reads at most this much of a file (NSH 0.7, 0.8); a larger one is a failed chip that says so. */
const READ_MAX = 64 * 1024 * 1024;

/** What reading a local file gave: its bytes, a folder (left out), or why it can't be read. */
type LocalRead = { bytes: Uint8Array } | { folder: true } | { failed: string; size?: number };

const CANT_READ = "Mewla can't read this file.";
const TOO_LARGE = "This file is larger than 64 MB.";

/** Why a local file could not be read, by its error's code: gone (a Finder copy of a deleted file too), or refused. */
const FAILED: Record<string, string> = {
  ENOENT: "Mewla can't find this file.",
  ENOTDIR: "Mewla can't find this file.",
  EACCES: "macOS didn't let Mewla read this file.",
  EPERM: "macOS didn't let Mewla read this file.",
};

/** The local files `uris` name, read for upload; folders are left out, an unreadable file is a failed chip. */
export async function readLocalFiles(uris: readonly string[]): Promise<UploadDocumentAsset[]> {
  const assets: UploadDocumentAsset[] = [];
  for (const uri of uris) {
    const path = localFilePath(uri);
    if (!path) continue;
    // A file reference the Mac could not resolve (`file:///.file/id=…`) has no name of its own: "File".
    const name = localFileName(uri) ?? "file";
    const type = fileTypeOf(name);
    let read: LocalRead;
    try {
      // A Finder copy's file reference whose file is gone stays unresolved (`/.file/id=…`, no path to grant).
      read = path.startsWith("/.file/id=") ? { failed: FAILED.ENOENT! } : await readHere(path);
    } catch (error) {
      read = { failed: FAILED[(error as { code?: string } | null)?.code ?? ""] ?? CANT_READ };
    }
    if ("folder" in read) continue;
    if ("failed" in read) {
      assets.push({ uri: `app-file:unread:${path}`, name, mimeType: type || null, size: read.size ?? null, selectionError: read.failed, selectionRetryable: false });
      continue;
    }
    const [kept] = keepAppFiles([new File([read.bytes], name, { type })]);
    assets.push({ ...kept!, name });
  }
  return assets;
}

/**
 * A local file read with `fs/promises` (nsh.json `fs.read`; a dropped or pasted file is granted by its exact path). Since
 * NSH 0.8 (longbridge/nsh#3488) that opens its folder for search only, so a file in a folder macOS lets no app list is
 * read too: the screenshot thumbnail dragged out after ⌘⇧4 lives in screencaptureui's own (owner 11-27). Mewla for
 * Mac's host read and copied such files itself before.
 */
async function readHere(path: string): Promise<LocalRead> {
  const info = await stat(path);
  if (info.isDirectory()) return { folder: true };
  if (info.size > READ_MAX) return { failed: TOO_LARGE, size: info.size };
  return { bytes: await readFile(path) };
}
