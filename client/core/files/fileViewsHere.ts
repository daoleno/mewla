import type { SessionFileBinarySource } from "./sessionFilePreview";

/**
 * What shows a PDF where the app runs.
 * - `pages`: the phones' hosts draw its pages (`mewla.pdf`: Android's PdfRenderer, iOS's PDFKit).
 * - `web`: Mewla for Mac registers no `mewla.pdf`, and NSH draws a component no host registers as an empty view, which
 *   left the PDF spinning for ever (owner 12-09). Its web view is WebKit's, which draws a PDF itself.
 * - `tab`: a browser, and the other desktops, open it in a tab of the system's browser.
 */
export type PdfViewer = "pages" | "web" | "tab";

export function pdfViewerFor(os: string): PdfViewer {
  if (os === "android" || os === "ios") return "pages";
  if (os === "macos") return "web";
  return "tab";
}

/**
 * Where Download puts a file.
 * - `host`: the phones' hosts stream it into the folder the person picks, and a browser's page saves it itself
 *   (`files.download`).
 * - `app`: Mewla for Mac saves it into ~/Downloads. The app reads the stream and its host writes the bytes
 *   (`files.save*`, client/macos/src/downloads.rs). It never hands the signed URL to a browser, which opened a
 *   127.0.0.1 tab with the capability in it (owner 12-09).
 * - `browser`: another desktop, whose host writes no files, hands the signed read to the system's browser.
 */
export type DownloadRoute = "host" | "app" | "browser";

export function downloadRouteFor(os: string): DownloadRoute {
  if (os === "android" || os === "ios" || os === "web") return "host";
  if (os === "macos") return "app";
  return "browser";
}

export const SESSION_FILE_DOWNLOAD_CANCELLED = "Session file download was cancelled.";

/** A refused stream as its cause: the daemon's own words (the file changed, is gone, the read lapsed), with its code. */
export async function sessionFileStreamError(response: { status: number; text(): Promise<string> }): Promise<Error & { code?: string }> {
  let said = "";
  try {
    said = (await response.text()).trim().split("\n")[0]!.slice(0, 240);
  } catch {
    // The status alone says enough.
  }
  const error = new Error(
    response.status === 401
      ? "The file's read authorization was refused or ran out. Refresh and try again."
      : response.status === 409
        ? `The file changed since it was opened${said ? ` (${said})` : ""}. Refresh and try again.`
        : response.status === 404
          ? `The file is gone${said ? ` (${said})` : ""}.`
          : `The computer did not send the file (HTTP ${response.status}${said ? `: ${said}` : ""}).`,
  ) as Error & { code?: string };
  if (response.status === 409) error.code = "session_file_changed";
  if (response.status === 404) error.code = "session_file_missing";
  return error;
}

type Fetch = (url: string, init: { method?: string; headers: Record<string, string>; signal?: AbortSignal }) => Promise<Response>;

/**
 * Asks the stream before a web view shows it: a web view shows a refusal as a page of its text, so a refused read is
 * thrown here as its cause instead.
 */
export async function checkSessionFileStream(source: SessionFileBinarySource, fetchImpl: Fetch = fetch): Promise<void> {
  const response = await fetchImpl(source.uri, { method: "HEAD", headers: source.headers });
  if (!response.ok) throw await sessionFileStreamError(response);
}

/** The host that writes a saved file (`files.save*`): it creates the first free name, appends, and deletes only its own file. */
export interface FileSaveHost {
  open(request: { names: string[]; maxBytes: number }): Promise<{ id: string; name: string; path: string }>;
  write(id: string, data: string): Promise<unknown>;
  finish(id: string, size: number): Promise<{ bytesWritten: number; name: string; path: string }>;
  abort(id: string): Promise<unknown>;
}

/** How much the app hands its host at once: a chunk is base64 in a host call. */
export const SAVE_CHUNK_BYTES = 1 << 20;

function base64(bytes: Uint8Array): string {
  let binary = "";
  for (let at = 0; at < bytes.length; at += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(at, at + 0x8000));
  }
  return btoa(binary);
}

function joined(parts: Uint8Array[], size: number): Uint8Array {
  if (parts.length === 1) return parts[0]!;
  const out = new Uint8Array(size);
  let at = 0;
  for (const part of parts) {
    out.set(part, at);
    at += part.length;
  }
  return out;
}

/**
 * Streams the signed read into a new file the host makes, a chunk at a time (no file is held whole). Nothing is
 * created for a refused read; a read that fails, is cancelled, or comes longer or shorter than the size the file was
 * inspected at leaves no file behind.
 */
export async function saveSessionFileStream(input: {
  url: string;
  headers: Record<string, string>;
  names: string[];
  expectedSize: number | null;
  maxBytes: number;
  save: FileSaveHost;
  signal?: AbortSignal;
  fetch?: Fetch;
  chunkBytes?: number;
}): Promise<{ bytesWritten: number; name: string; path: string }> {
  const chunk = input.chunkBytes ?? SAVE_CHUNK_BYTES;
  const cancelled = () => new Error(SESSION_FILE_DOWNLOAD_CANCELLED);
  let response: Response;
  try {
    response = await (input.fetch ?? fetch)(input.url, { headers: input.headers, signal: input.signal });
  } catch (error) {
    throw input.signal?.aborted ? cancelled() : error;
  }
  if (!response.ok) throw await sessionFileStreamError(response);
  const opened = await input.save.open({ names: input.names, maxBytes: input.maxBytes });
  try {
    let pending: Uint8Array[] = [];
    let pendingBytes = 0;
    let total = 0;
    const flush = async () => {
      if (!pendingBytes) return;
      const data = base64(joined(pending, pendingBytes));
      pending = [];
      pendingBytes = 0;
      await input.save.write(opened.id, data);
    };
    const take = async (bytes: Uint8Array) => {
      if (input.signal?.aborted) throw cancelled();
      total += bytes.length;
      if (total > input.maxBytes) throw new Error("The file grew past the size it was opened at. Refresh and download it again.");
      pending.push(bytes);
      pendingBytes += bytes.length;
      if (pendingBytes >= chunk) await flush();
    };
    const reader = response.body?.getReader();
    if (reader) {
      for (;;) {
        const read = await reader.read();
        if (read.done) break;
        if (read.value?.length) await take(read.value);
      }
    } else {
      await take(new Uint8Array(await response.arrayBuffer()));
    }
    await flush();
    if (input.signal?.aborted) throw cancelled();
    return await input.save.finish(opened.id, input.expectedSize ?? total);
  } catch (error) {
    await input.save.abort(opened.id).catch(() => undefined);
    throw input.signal?.aborted ? cancelled() : error;
  }
}
