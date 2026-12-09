import { describe, expect, test } from "bun:test";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import {
  checkSessionFileStream,
  downloadRouteFor,
  pdfViewerFor,
  saveSessionFileStream,
  SESSION_FILE_DOWNLOAD_CANCELLED,
  type FileSaveHost,
} from "./fileViewsHere";
import { isSessionFileDownloadCancelError } from "./sessionFilePreviewDownload";
import { isMissingSessionFileError, isStaleSessionFileError } from "./sessionFilePreview";

const client = join(import.meta.dir, "../..");

function rustSources(dir: string): string {
  return readdirSync(dir)
    .map((name) => join(dir, name))
    .map((path) => (statSync(path).isDirectory() ? rustSources(path) : path.endsWith(".rs") ? readFileSync(path, "utf8") : ""))
    .join("\n");
}

const macHost = rustSources(join(client, "macos/src"));
const macRegisters = (component: string) => new RegExp(`register\\(\\s*"${component.replace(/\./g, "\\.")}"`).test(macHost);
const macHandles = (call: string) => macHost.includes(`"${call}"`);

describe("what the Mac shows a file with is what its host has (owner 12-09: a PDF that never loaded)", () => {
  test("a PDF shows in a native view only where the host registers one; the Mac's web view draws it", () => {
    expect(pdfViewerFor("android")).toBe("pages");
    expect(pdfViewerFor("ios")).toBe("pages");
    expect(pdfViewerFor("macos")).toBe("web");
    expect(pdfViewerFor("web")).toBe("tab");
    expect(pdfViewerFor("linux")).toBe("tab");
    // NSH draws a component no host registers as an empty view: the Mac would spin for ever on `mewla.pdf`.
    if (pdfViewerFor("macos") === "pages") expect(macRegisters("mewla.pdf")).toBe(true);
    // The check itself reads the host: the terminal is one it registers.
    expect(macRegisters("mewla.terminal")).toBe(true);
  });

  test("the Mac saves a download itself, through calls its host answers, never through a browser", () => {
    expect(downloadRouteFor("macos")).toBe("app");
    expect(downloadRouteFor("android")).toBe("host");
    expect(downloadRouteFor("ios")).toBe("host");
    expect(downloadRouteFor("web")).toBe("host");
    expect(downloadRouteFor("linux")).toBe("browser");
    for (const call of ["files.saveOpen", "files.saveWrite", "files.saveFinish", "files.saveAbort"]) {
      expect(macHandles(call)).toBe(true);
    }
    // Its download host is the app's own save, not the browser hand-off.
    const host = readFileSync(join(client, "ui/more/files/host.ts"), "utf8");
    expect(host).toMatch(/app: macDownloads/);
  });
});

function response(body: Uint8Array[] | string, status = 200): Response {
  if (typeof body === "string") return new Response(body, { status });
  return new Response(new ReadableStream<Uint8Array>({ start(c) { body.forEach((part) => c.enqueue(part)); c.close(); } }), { status });
}

function fakeSaves() {
  const files = new Map<string, { name: string; bytes: number[]; done: boolean }>();
  const calls: string[] = [];
  let next = 0;
  const save: FileSaveHost = {
    open: async ({ names }) => {
      calls.push(`open ${names[0]}`);
      const id = `s${++next}`;
      files.set(id, { name: names[0]!, bytes: [], done: false });
      return { id, name: names[0]!, path: `/Users/x/Downloads/${names[0]}` };
    },
    write: async (id, data) => {
      calls.push(`write ${id}`);
      files.get(id)!.bytes.push(...Array.from(atob(data), (c) => c.charCodeAt(0)));
    },
    finish: async (id, size) => {
      calls.push(`finish ${id} ${size}`);
      const file = files.get(id)!;
      if (file.bytes.length !== size) {
        files.delete(id);
        throw new Error("The file changed while it was being downloaded. Refresh and download it again.");
      }
      file.done = true;
      return { bytesWritten: file.bytes.length, name: file.name, path: `/Users/x/Downloads/${file.name}` };
    },
    abort: async (id) => {
      calls.push(`abort ${id}`);
      files.delete(id);
    },
  };
  return { save, files, calls };
}

const bytes = (...values: number[]) => new Uint8Array(values);

describe("a Mac download streams into a file its host writes", () => {
  test("the bytes arrive in chunks and the file is finished at the inspected size", async () => {
    const saves = fakeSaves();
    const seen: Array<{ url: string; headers: Record<string, string> }> = [];
    const saved = await saveSessionFileStream({
      url: "http://127.0.0.1:55671/session-file?file_cap_get=x",
      headers: { "Cache-Control": "no-store" },
      names: ["a.pdf", "a (1).pdf"],
      expectedSize: 5,
      maxBytes: 5,
      save: saves.save,
      chunkBytes: 2,
      fetch: async (url, init) => {
        seen.push({ url, headers: init.headers });
        return response([bytes(37, 80), bytes(68), bytes(70, 45)]);
      },
    });
    expect(saved).toEqual({ bytesWritten: 5, name: "a.pdf", path: "/Users/x/Downloads/a.pdf" });
    expect(seen).toEqual([{ url: "http://127.0.0.1:55671/session-file?file_cap_get=x", headers: { "Cache-Control": "no-store" } }]);
    expect(saves.files.get("s1")).toEqual({ name: "a.pdf", bytes: [37, 80, 68, 70, 45], done: true });
    expect(saves.calls).toEqual(["open a.pdf", "write s1", "write s1", "finish s1 5"]);
  });

  test("a refused read makes no file and says the computer's cause", async () => {
    const saves = fakeSaves();
    const changed = saveSessionFileStream({
      url: "u", headers: {}, names: ["a.pdf"], expectedSize: 5, maxBytes: 5, save: saves.save,
      fetch: async () => response("session file changed; refresh the preview\n", 409),
    });
    await expect(changed).rejects.toThrow("The file changed since it was opened (session file changed; refresh the preview). Refresh and try again.");
    expect(await changed.catch(isStaleSessionFileError)).toBe(true);
    const gone = saveSessionFileStream({
      url: "u", headers: {}, names: ["a.pdf"], expectedSize: 5, maxBytes: 5, save: saves.save,
      fetch: async () => response("session file missing", 404),
    });
    expect(await gone.catch(isMissingSessionFileError)).toBe(true);
    expect(saves.calls).toEqual([]);
  });

  test("a stream past the inspected size, short of it, or cancelled leaves no file", async () => {
    const long = fakeSaves();
    await expect(saveSessionFileStream({
      url: "u", headers: {}, names: ["a.pdf"], expectedSize: 2, maxBytes: 2, save: long.save,
      fetch: async () => response([bytes(1, 2, 3)]),
    })).rejects.toThrow("grew past");
    expect(long.calls).toEqual(["open a.pdf", "abort s1"]);
    expect(long.files.size).toBe(0);

    const short = fakeSaves();
    await expect(saveSessionFileStream({
      url: "u", headers: {}, names: ["a.pdf"], expectedSize: 4, maxBytes: 4, save: short.save,
      fetch: async () => response([bytes(1, 2)]),
    })).rejects.toThrow("changed");
    expect(short.files.size).toBe(0);

    const stopped = fakeSaves();
    const controller = new AbortController();
    let feed!: ReadableStreamDefaultController<Uint8Array>;
    const run = saveSessionFileStream({
      url: "u", headers: {}, names: ["a.pdf"], expectedSize: 4, maxBytes: 4, save: stopped.save, signal: controller.signal, chunkBytes: 1,
      fetch: async () => new Response(new ReadableStream<Uint8Array>({ start(c) { feed = c; } })),
    }).catch((e: unknown) => e);
    await new Promise((r) => setTimeout(r, 0));
    feed.enqueue(bytes(1));
    await new Promise((r) => setTimeout(r, 0));
    controller.abort();
    feed.enqueue(bytes(2));
    const error = await run;
    expect((error as Error).message).toBe(SESSION_FILE_DOWNLOAD_CANCELLED);
    expect(isSessionFileDownloadCancelError(error)).toBe(true);
    expect(stopped.calls).toEqual(["open a.pdf", "write s1", "abort s1"]);
    expect(stopped.files.size).toBe(0);
  });

  test("a cancel before the read answers is a cancel, which the preview shows as nothing", async () => {
    const saves = fakeSaves();
    const controller = new AbortController();
    controller.abort();
    const error = await saveSessionFileStream({
      url: "u", headers: {}, names: ["a.pdf"], expectedSize: 1, maxBytes: 1, save: saves.save, signal: controller.signal,
      fetch: async () => { throw new Error("The operation was aborted."); },
    }).catch((e: unknown) => e);
    expect((error as Error).message).toBe(SESSION_FILE_DOWNLOAD_CANCELLED);
    expect(isSessionFileDownloadCancelError(error)).toBe(true);
    expect(saves.calls).toEqual([]);
  });
});

describe("a PDF's read is asked before the Mac's web view shows it", () => {
  test("HEAD with the same signed URL; a refusal is thrown as its cause", async () => {
    const asked: string[] = [];
    await checkSessionFileStream({ uri: "u?file_cap_head=h", headers: {} }, async (url, init) => {
      asked.push(`${init.method} ${url}`);
      return response("", 200);
    });
    expect(asked).toEqual(["HEAD u?file_cap_head=h"]);
    await expect(checkSessionFileStream({ uri: "u", headers: {} }, async () => response("unauthorized", 401)))
      .rejects.toThrow("The file's read authorization was refused or ran out. Refresh and try again.");
  });
});
