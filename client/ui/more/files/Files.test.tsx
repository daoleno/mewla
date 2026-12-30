import { describe, expect, open, test, type StubResponse } from "nsh/test";

const HARNESS = "../testing/Harness.tsx";
const UPLOADS = "./testing/Uploads.tsx";
const BASE = "http://desk.test:9877";
const identity = { workerId: "w1", processId: 42, startedAt: 1_700_000_000 };

function secureStore() {
  const secure = new Map<string, string>();
  return {
    "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
    "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
    "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
  };
}

const meta = (overrides: Record<string, unknown> = {}) => ({
  name: "notes.txt",
  path: "/work/notes.txt",
  relative_path: "notes.txt",
  kind: "text",
  content_type: "text/plain",
  size: 600 * 1024,
  modified_at: "2026-11-11T08:00:00Z",
  generation: "g1",
  too_large: false,
  preview_limit_bytes: 50 * 1024 * 1024,
  ...overrides,
});

const capability = () => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify({ version: 1, device_id: "phone-1", expires_at_ms: Date.now() + 120_000, get_signature: "a".repeat(128), head_signature: "b".repeat(128) }) });

type Asked = { type: string; body: Record<string, unknown> };

/** A Session file preview against a computer whose answers come from `files`. */
function preview(metadata: Record<string, unknown>, extra: { handlers?: Record<string, unknown>; network?: Record<string, StubResponse | (() => StubResponse)>; identity?: Record<string, unknown> } = {}) {
  const asked: Asked[] = [];
  return {
    asked,
    options: {
      host: {
        params: { page: { name: "files-preview", reference: String(metadata.relative_path), identity: extra.identity ?? identity } },
        handlers: {
          ...secureStore(),
          "app.daemon": ({ type, body }: Asked) => {
            if (type.startsWith("session_file")) asked.push({ type, body });
            if (type === "session_file_metadata") return { reply: "session_file_metadata", metadata };
            if (type === "session_file_text") return { reply: "session_file_text", text: { content: "first line\nsecond line", bytes_read: 512 * 1024, truncated: true, generation: "g1" } };
            return { error: `unexpected ${type}` };
          },
          ...extra.handlers,
        },
      },
      network: extra.network ?? {},
    },
  };
}

describe("File preview", () => {
  const htmlMeta = () => meta({ name: "report.html", path: "/work/out/report.html", relative_path: "out/report.html", content_type: "text/html; charset=utf-8", size: 4_600_000 });
  const pageGrant = () => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify({ version: 1, path: "/session-page/abc.def/report.html", expires_at_ms: Date.now() + 1_800_000 }) });

  test("an HTML file opens as a page the computer serves, whole: never read in as text, full width, full screen", async () => {
    // Reached at 127.0.0.1, as a computer paired through Mewla Relay is: the app's web view shows it.
    const LOOP = "http://127.0.0.1:9877";
    const c = preview(htmlMeta(), {
      network: {
        [`POST ${LOOP}/session-page-grant`]: pageGrant(),
        [`POST ${LOOP}/session-file-capability`]: capability(),
        [`GET ${LOOP}/session-file?*`]: { status: 200, headers: { "content-type": "text/html" }, body: "<h1>Quarterly</h1>" },
      },
    });
    (c.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws" };
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-html");
    expect(app.openedUrls()).toEqual([]);
    // A 4.6 MB page is not cut at the text preview's 512 KB: it is not read as text at all.
    expect(c.asked.map((a) => a.type)).toEqual(["session_file_metadata"]);
    expect(app.shows("id:file-text")).toBe(false);
    expect(app.shows("id:file-truncated")).toBe(false);
    // Full bleed: no meta line, no card.
    expect(app.shows("id:file-meta")).toBe(false);
    const granted = app.requests().filter((r) => r.url === `${LOOP}/session-page-grant`);
    expect(granted).toHaveLength(1);
    expect(JSON.parse(String(granted[0]!.body))).toEqual({ worker_id: "w1", process_id: 42, started_at: 1_700_000_000, path: "/work/out/report.html", generation: "g1" });
    expect(granted[0]!.headers.authorization ?? granted[0]!.headers.Authorization).toMatch(/v1:/);
    expect(app.shows("id:file-open-browser")).toBe(true);

    await app.press("id:file-full-screen");
    await app.waitFor("id:file-html-full");
    expect(app.shows("id:file-html")).toBe(false);
    await app.press("id:file-full-screen-close");
    await app.waitFor("id:file-html");
    expect(app.shows("id:file-html-full")).toBe(false);

    // The source still copies, through the file stream.
    await app.press("id:file-copy");
    await app.waitUntil(() => app.clipboard() === "<h1>Quarterly</h1>");
  });

  test("a file named as <computer>:<path> is asked for by the computer's id, with no Session behind it, and an HTML one is read as text", async () => {
    const mac = "a".repeat(64);
    const c = preview(meta({ name: "RESULT.md", path: "/Users/daoleno/tmp/x/RESULT.md", relative_path: "/Users/daoleno/tmp/x/RESULT.md", kind: "text", content_type: "text/plain" }), {
      identity: { workerId: "", processId: 0, startedAt: 0, computer: mac },
    });
    (c.options.host.params.page as Record<string, unknown>).reference = "/Users/daoleno/tmp/x/RESULT.md";
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-text");
    expect(c.asked.map((a) => a.type)).toEqual(["session_file_metadata", "session_file_text"]);
    expect(c.asked[0]!.body).toEqual({ computer: mac, path: "/Users/daoleno/tmp/x/RESULT.md" });
    expect(c.asked[1]!.body).toEqual({ computer: mac, path: "/Users/daoleno/tmp/x/RESULT.md", file_generation: "g1" });

    const html = preview(htmlMeta(), { identity: { workerId: "", processId: 0, startedAt: 0, computer: mac } });
    const other = await open(HARNESS, html.options);
    await other.waitFor("id:file-text");
    expect(html.asked.map((a) => a.type)).toEqual(["session_file_metadata", "session_file_text"]);
    expect(other.requests().filter((r) => r.url.endsWith("/session-page-grant"))).toEqual([]);
  });

  test("on a phone paired by its address, the page shows in the app's own web view, granted its computer's origin", async () => {
    const c = preview(htmlMeta(), { network: { [`POST ${BASE}/session-page-grant`]: pageGrant() } });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-html");
    expect(app.shows("id:file-page-outside")).toBe(false);
    expect(app.openedUrls()).toEqual([]);
  });

  for (const platform of ["android", "ios"] as const) {
    test(`on ${platform} a page also opens in the phone's browser, from the preview and from full screen, under a grant signed at the press`, async () => {
      const c = preview(htmlMeta(), { network: { [`POST ${BASE}/session-page-grant`]: pageGrant() } });
      const app = await open(HARNESS, { ...c.options, platform });
      await app.waitFor("id:file-html");
      const box = app.layout("id:file-open-browser")!;
      expect(box.x + box.width).toBeLessThanOrEqual(app.layout("id:file-full-screen")!.x);
      await app.press("id:file-open-browser");
      await app.waitUntil(() => app.openedUrls().length === 1);
      expect(app.openedUrls()).toEqual([`${BASE}/session-page/abc.def/report.html`]);
      expect(app.requests().filter((r) => r.url === `${BASE}/session-page-grant`)).toHaveLength(2);

      await app.press("id:file-full-screen");
      await app.waitFor("id:file-html-full");
      const open_ = app.layout("id:file-full-open-browser")!;
      expect([open_.width, open_.height]).toEqual([44, 44]);
      await app.press("id:file-full-open-browser");
      await app.waitUntil(() => app.openedUrls().length === 2);
      // The page stays as it was: the browser's is another view of it.
      expect(app.shows("id:file-html-full")).toBe(true);
    });
  }

  test("on a phone, a computer on Mewla Relay that no browser reaches says so, and opens nothing", async () => {
    const LOOP = "http://127.0.0.1:9877";
    const c = preview(htmlMeta(), { network: { [`POST ${LOOP}/session-page-grant`]: pageGrant(), "GET https://desk.link.test/*": { error: "invalid peer certificate" } }, handlers: { "link.start": () => ({ port: 9877, rttMs: 5 }), "link.stop": () => null } });
    (c.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws", transportKind: "link", transportPin: "4".repeat(64), linkRouteId: "3".repeat(32), transportCandidates: [{ name: "main", kind: "link", url: "wss://desk.link.test/ws" }] };
    const app = await open(HARNESS, { ...c.options, platform: "android" });
    await app.waitFor("id:file-html");
    await app.press("id:file-open-browser");
    await app.waitFor("id:file-problem");
    expect(app.texts().join(" ")).toContain("Your phone's browser could not reach this computer.");
    expect(app.openedUrls()).toEqual([]);
  });

  /** A page open over Stats on `platform`, its history `steps` long. */
  async function pageWithHistory(platform: "android" | "ios", steps: number) {
    const c = preview(htmlMeta(), { network: { [`POST ${BASE}/session-page-grant`]: pageGrant() } });
    let left = steps;
    let asked = 0;
    Object.assign(c.options.host.handlers, { "app.pageStep": () => (asked++, left-- > 0) });
    (c.options.host.params as Record<string, unknown>).below = { name: "stats" };
    const app = await open("../testing/PageBack.tsx", { ...c.options, platform });
    await app.waitFor("id:file-html");
    return { app, asked: () => asked };
  }

  test("on Android, Back walks the page's history first and then closes the file", async () => {
    const { app, asked } = await pageWithHistory("android", 2);
    await app.back();
    await app.back();
    expect(app.shows("id:file-html")).toBe(true);
    expect(asked()).toBe(2);
    await app.back();
    await app.waitUntil(() => !app.shows("id:file-preview"));
    expect(asked()).toBe(3);
  });

  test("on Android, Back in full screen walks the page, then leaves full screen, then closes the file", async () => {
    const { app, asked } = await pageWithHistory("android", 1);
    await app.press("id:file-full-screen");
    await app.waitFor("id:file-html-full");
    await app.back();
    expect(app.shows("id:file-html-full")).toBe(true);
    await app.back();
    await app.waitFor("id:file-html");
    expect(app.shows("id:file-html-full")).toBe(false);
    await app.back();
    await app.waitUntil(() => !app.shows("id:file-preview"));
    expect(asked()).toBe(3);
  });

  test("the close button closes a page at once, however far into it the person is", async () => {
    const { app, asked } = await pageWithHistory("android", 5);
    await app.press("id:file-close");
    await app.waitUntil(() => !app.shows("id:file-preview"));
    expect(asked()).toBe(0);
  });

  test("on the iPhone the swipe inside a page is the web view's own, and the app's Back closes at once", async () => {
    const { app, asked } = await pageWithHistory("ios", 5);
    await app.back();
    await app.waitUntil(() => !app.shows("id:file-preview"));
    expect(asked()).toBe(0);
  });

  test("a file deleted or moved since the Session wrote it says it is gone", async () => {
    const c = preview(meta());
    c.options.host.handlers["app.daemon"] = () => ({ error: "Session file is missing", code: "session_file_missing" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-problem");
    expect(app.texts()).toContain("File is gone");
    expect(app.texts()).not.toContain("Session file is missing");
  });

  test("on a desktop a page also opens in the browser, under a grant signed at the press", async () => {
    // Mewla for Mac reaches its own computer at 127.0.0.1.
    const LOOP = "http://127.0.0.1:9877";
    const c = preview(htmlMeta(), { network: { [`POST ${LOOP}/session-page-grant`]: pageGrant() } });
    (c.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws" };
    const app = await open(HARNESS, { ...c.options, platform: "macos", width: 1280, height: 800 });
    await app.waitFor("id:file-html");
    // Mewla for Mac's bar keeps Download and ⋯ (client/DESIGN.md "Mewla for Mac: chat and inspector"): it is in ⋯.
    expect(app.shows("id:file-open-browser")).toBe(false);
    await app.press("id:file-menu");
    await app.waitFor("text:Open in Browser");
    // ⋯'s menu opens under it, right-aligned (owner 12-17: it opened at the window's top left, over the traffic lights).
    const more = app.layout("id:file-menu")!;
    const menu = app.layout("role:menu")!;
    expect(menu.y).toBeGreaterThanOrEqual(more.y + more.height);
    expect(Math.round(menu.x + menu.width)).toBe(Math.round(more.x + more.width));
    await app.press("text:Open in Browser");
    await app.waitUntil(() => app.openedUrls().length > 0);
    expect(app.openedUrls()).toEqual(["http://127.0.0.1:9877/session-page/abc.def/report.html"]);
    expect(app.requests().filter((r) => r.url === `${LOOP}/session-page-grant`)).toHaveLength(2);
  });

  test("a computer without page grants says to update it", async () => {
    const c = preview(htmlMeta(), { network: { [`POST ${BASE}/session-page-grant`]: { status: 404, body: "404 page not found" } } });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-problem");
    expect(app.texts()).toContain("This computer runs an older Mewla that cannot show HTML pages. Update it, then refresh.");
    expect(app.shows("id:file-full-screen")).toBe(false);
  });

  test("a text file shows as text, says its preview was cut, and asked the live Session for this generation", async () => {
    const c = preview(meta());
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-text");
    expect(app.texts()).toContain("first line\nsecond line");
    expect(app.texts()).toContain("Preview limited to the first 512 KB.");
    expect(app.texts()).toContain("notes.txt · Text · 600 KB");
    expect(c.asked[0]).toEqual({ type: "session_file_metadata", body: { worker_id: "w1", process_id: 42, started_at: 1_700_000_000, path: "notes.txt" } });
    expect(c.asked[1]).toEqual({ type: "session_file_text", body: { worker_id: "w1", process_id: 42, started_at: 1_700_000_000, path: "/work/notes.txt", file_generation: "g1" } });
    expect(app.shows("id:file-copy")).toBe(true);
  });

  test("a PDF signs a read capability for its generation, then shows its pages", async () => {
    const c = preview(meta({ name: "report.pdf", path: "/work/report.pdf", relative_path: "out/report.pdf", kind: "pdf", content_type: "application/pdf", size: 4096 }), {
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-pdf");
    const signed = app.requests().filter((r) => r.url === `${BASE}/session-file-capability`);
    expect(signed).toHaveLength(1);
    expect(JSON.parse(String(signed[0]!.body))).toEqual({ worker_id: "w1", process_id: 42, started_at: 1_700_000_000, path: "/work/report.pdf", generation: "g1" });
    expect(signed[0]!.headers.authorization ?? signed[0]!.headers.Authorization).toMatch(/v1:/);
    expect(c.asked.map((a) => a.type)).toEqual(["session_file_metadata"]);
    expect(app.texts()).toContain("out/report.pdf · PDF · 4.0 KB");
  });

  test("a file over the preview limit says so, reads nothing, and still downloads in full", async () => {
    const size = 3 * 1024 * 1024 * 1024;
    const c = preview(meta({ name: "dump.bin", relative_path: "dump.bin", kind: "unsupported", size, too_large: true }), {
      handlers: {
        "files.pickDirectory": () => ({ token: "folder-1", name: "Downloads" }),
        "files.download": (request: { names: string[]; expectedSize: number }) => ({ bytesWritten: request.expectedSize, name: request.names[0] }),
      },
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-problem");
    expect(app.texts()).toContain("Too large to preview");
    expect(app.texts()).toContain("This 3.0 GB file is over Mewla's 50 MB preview limit. Download it to open it in another app.");
    expect(c.asked.map((a) => a.type)).toEqual(["session_file_metadata"]);
    expect(app.enabled("id:file-download")).toBe(true);
    await app.press("id:file-download");
    await app.waitFor("text:Saved");
    const call = app.host.calls().find((m) => m.name === "files.download")!;
    expect(call.data).toMatchObject({ expectedSize: size, maxBytes: size, directory: "folder-1" });
  });

  test("in a browser Download hands the signed read, as an attachment, to the browser's own download", async () => {
    const c = preview(meta({ name: "dump.bin", relative_path: "dump.bin", kind: "unsupported", size: 3 * 1024 * 1024 * 1024, too_large: true }), {
      handlers: {
        "files.pickDirectory": () => ({ token: "browser-downloads", name: "Downloads" }),
        "files.download": (request: { names: string[]; expectedSize: number }) => ({ bytesWritten: request.expectedSize, name: request.names[0], handedOff: true }),
      },
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    const app = await open(HARNESS, { ...c.options, platform: "web" });
    await app.waitFor("id:file-problem");
    await app.press("id:file-download");
    await app.waitFor("text:Downloading in your browser");
    expect(app.texts()).not.toContain("Saved");
  });

  test("on a Mac Download saves into Downloads itself: the app reads the stream, the host writes it, no browser sees the URL (owner 12-09)", async () => {
    const LOOP = "http://127.0.0.1:9877";
    const written: string[] = [];
    const calls: string[] = [];
    const c = preview(meta({ name: "report.pdf", path: "/work/report.pdf", relative_path: "out/report.pdf", kind: "unsupported", size: 11 }), {
      network: {
        [`POST ${LOOP}/session-file-capability`]: capability(),
        [`GET ${LOOP}/session-file?*`]: { status: 200, headers: { "content-type": "application/pdf" }, body: "%PDF-1.7 ok" },
      },
      handlers: {
        "files.saveOpen": (request: { names: string[]; maxBytes: number }) => {
          calls.push(`open ${request.names[0]} ${request.maxBytes}`);
          return { id: "save-1", name: request.names[0], path: `/Users/me/Downloads/${request.names[0]}` };
        },
        "files.saveWrite": (request: { id: string; data: string }) => {
          calls.push(`write ${request.id}`);
          written.push(atob(request.data));
          return { bytesWritten: written.join("").length };
        },
        "files.saveFinish": (request: { id: string; size: number }) => {
          calls.push(`finish ${request.id} ${request.size}`);
          return { bytesWritten: request.size, name: "report.pdf", path: "/Users/me/Downloads/report.pdf" };
        },
        "files.saveAbort": () => calls.push("abort"),
      },
    });
    (c.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws" };
    const app = await open(HARNESS, { ...c.options, platform: "macos", width: 1280, height: 800 });
    await app.waitFor("id:file-unsupported");
    await app.press("id:file-download");
    await app.waitFor("text:Saved");
    expect(calls).toEqual(["open report.pdf 11", "write save-1", "finish save-1 11"]);
    expect(written.join("")).toBe("%PDF-1.7 ok");
    expect(app.openedUrls()).toEqual([]);
    const read = app.requests().filter((r) => r.url.startsWith(`${LOOP}/session-file?`));
    expect(read).toHaveLength(1);
    expect(read[0]!.url).not.toContain("disposition=attachment");
    expect(app.host.calls().some((m) => m.name === "files.download" || m.name === "files.pickDirectory")).toBe(false);
  });

  test("on a Mac a download the computer refuses says its cause and leaves no file", async () => {
    const LOOP = "http://127.0.0.1:9877";
    const calls: string[] = [];
    const c = preview(meta({ name: "report.pdf", path: "/work/report.pdf", relative_path: "out/report.pdf", kind: "unsupported", size: 11 }), {
      network: {
        [`POST ${LOOP}/session-file-capability`]: capability(),
        [`GET ${LOOP}/session-file?*`]: { status: 409, body: "session file changed; refresh the preview\n" },
      },
      handlers: { "files.saveOpen": () => calls.push("open"), "files.saveAbort": () => calls.push("abort") },
    });
    (c.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws" };
    const app = await open(HARNESS, { ...c.options, platform: "macos", width: 1280, height: 800 });
    await app.waitFor("id:file-unsupported");
    await app.press("id:file-download");
    await app.waitFor("text:Download failed: The file changed since it was opened (session file changed; refresh the preview). Refresh and try again.");
    expect(calls).toEqual([]);
    expect(app.openedUrls()).toEqual([]);
  });

  test("on another desktop Download opens the signed read as an attachment in the system browser", async () => {
    const LOOP = "http://127.0.0.1:9877";
    const c = preview(meta({ name: "dump.bin", relative_path: "dump.bin", kind: "unsupported", size: 3 * 1024 * 1024 * 1024, too_large: true }), {
      network: { [`POST ${LOOP}/session-file-capability`]: capability() },
    });
    (c.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws" };
    const app = await open(HARNESS, { ...c.options, platform: "linux", width: 1280, height: 800 });
    await app.waitFor("id:file-problem");
    await app.press("id:file-download");
    await app.waitFor("text:Downloading in your browser");
    const [opened] = app.openedUrls();
    expect(opened!.startsWith(`${LOOP}/session-file?`)).toBe(true);
    expect(opened).toContain("generation=g1");
    expect(opened!.endsWith("&disposition=attachment")).toBe(true);
    expect(app.host.calls().some((m) => m.name === "files.download")).toBe(false);
  });

  test("on a Mac a PDF shows in the web view from its signed stream, asked first; a refused read says its cause (owner 12-09: it spun for ever)", async () => {
    const LOOP = "http://127.0.0.1:9877";
    const pdf = meta({ name: "report.pdf", path: "/work/report.pdf", relative_path: "out/report.pdf", kind: "pdf", content_type: "application/pdf", size: 4096 });
    const c = preview(pdf, {
      network: {
        [`POST ${LOOP}/session-file-capability`]: capability(),
        [`HEAD ${LOOP}/session-file?*`]: { status: 200, headers: { "content-type": "application/pdf" } },
      },
    });
    (c.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws" };
    const app = await open(HARNESS, { ...c.options, platform: "macos", width: 1280, height: 800 });
    await app.waitFor("id:file-pdf-page");
    // Not the phones' `mewla.pdf`, which no Mac host registers.
    expect(app.shows("id:file-pdf")).toBe(false);
    expect(app.openedUrls()).toEqual([]);
    const asked = app.requests().filter((r) => r.url.startsWith(`${LOOP}/session-file?`));
    expect(asked.map((r) => r.method)).toEqual(["HEAD"]);

    const refused = preview(pdf, {
      network: {
        [`POST ${LOOP}/session-file-capability`]: capability(),
        [`HEAD ${LOOP}/session-file?*`]: { status: 404, body: "" },
      },
    });
    (refused.options.host.params as Record<string, unknown>).server = { url: "ws://127.0.0.1:9877/ws" };
    const gone = await open(HARNESS, { ...refused.options, platform: "macos", width: 1280, height: 800 });
    await gone.waitFor("id:file-problem");
    expect(gone.shows("id:file-pdf-page")).toBe(false);
    expect(gone.shows("id:file-opening")).toBe(false);
  });

  test("a file that changed under the preview says so and can be read again", async () => {
    let changed = true;
    const c = preview(meta());
    c.options.host.handlers["app.daemon"] = ({ type }: Asked) => {
      if (type === "session_file_metadata" && changed) return { error: "The file changed while it was being read.", code: "session_file_changed" };
      if (type === "session_file_metadata") return { reply: "session_file_metadata", metadata: meta() };
      return { reply: "session_file_text", text: { content: "fresh", bytes_read: 5, truncated: false, generation: "g1" } };
    };
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:File changed");
    expect(app.shows("id:file-refresh")).toBe(true);
    changed = false;
    await app.press("id:file-problem-action");
    await app.waitFor("text:fresh");
    expect(app.shows("id:file-truncated")).toBe(false);
  });

  test("Download asks for a folder first, then signs and hands the host the stream, limits and free names", async () => {
    let signedAtPick = -1;
    let app: Awaited<ReturnType<typeof open>> | null = null;
    const c = preview(meta(), {
      handlers: {
        "files.pickDirectory": () => {
          signedAtPick = app!.requests().filter((r) => r.url === `${BASE}/session-file-capability`).length;
          return { token: "folder-1", name: "Downloads" };
        },
        "files.download": (request: { names: string[]; expectedSize: number }) => ({ bytesWritten: request.expectedSize, name: request.names[0] }),
      },
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    app = await open(HARNESS, c.options);
    await app.waitFor("id:file-text");
    await app.press("id:file-download");
    await app.waitFor("text:Saved");
    expect(signedAtPick).toBe(0);
    const call = app.host.calls().find((m) => m.name === "files.download")!;
    const request = call.data as Record<string, unknown> & { url: string; names: string[] };
    expect(request.url.startsWith(`${BASE}/session-file?`)).toBe(true);
    expect(request.url).toContain("generation=g1");
    expect(request.url).toContain(`file_cap_get=${"a".repeat(128)}`);
    expect(request).toMatchObject({ directory: "folder-1", mimeType: "text/plain", expectedSize: 600 * 1024, maxBytes: 600 * 1024, headers: { "Cache-Control": "no-store" } });
    expect(request.names.slice(0, 2)).toEqual(["notes.txt", "notes (1).txt"]);
  });

  test("a closed folder picker leaves nothing behind, and a failed download says why", async () => {
    let pick: { token: string } | null = null;
    const c = preview(meta(), {
      handlers: {
        "files.pickDirectory": () => pick,
        "files.download": () => {
          throw new Error("Session file download was truncated (expected 614400 bytes, received 10).");
        },
      },
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-text");
    await app.press("id:file-download");
    await app.wait(50);
    expect(app.shows("id:file-download-status")).toBe(false);
    expect(app.host.calls().some((m) => m.name === "files.download")).toBe(false);
    pick = { token: "folder-1" };
    await app.press("id:file-download");
    await app.waitFor("id:file-download-status");
    expect(app.texts()).toContain("Download failed: Session file download was truncated (expected 614400 bytes, received 10).");
  });
});

describe("File preview: what each kind shows", () => {
  test("Markdown renders, and a relative link opens the file beside it in the preview", async () => {
    const c = preview(meta({ name: "guide.md", path: "/work/docs/guide.md", relative_path: "docs/guide.md", kind: "markdown", content_type: "text/markdown", size: 40 }));
    c.options.host.handlers["app.daemon"] = ({ type, body }: Asked) => {
      if (type.startsWith("session_file")) c.asked.push({ type, body });
      if (type === "session_file_metadata" && body.path === "docs/guide.md") return { reply: "session_file_metadata", metadata: meta({ name: "guide.md", path: "/work/docs/guide.md", relative_path: "docs/guide.md", kind: "markdown", content_type: "text/markdown", size: 40 }) };
      if (type === "session_file_metadata") return { reply: "session_file_metadata", metadata: meta({ name: "setup.md", path: "/work/docs/setup.md", relative_path: "docs/setup.md", kind: "markdown", content_type: "text/markdown", size: 9 }) };
      if (body.path === "/work/docs/guide.md") return { reply: "session_file_text", text: { content: "# Guide\n\nSee [Setup](./setup.md).", bytes_read: 40, truncated: false, generation: "g1" } };
      return { reply: "session_file_text", text: { content: "# Setup", bytes_read: 9, truncated: false, generation: "g1" } };
    };
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-markdown");
    expect(app.shows("id:file-text")).toBe(false);
    await app.press("text:Setup");
    await app.waitUntil(() => c.asked.some((a) => a.type === "session_file_metadata" && a.body.path === "/work/docs/setup.md"));
    expect(c.asked.find((a) => a.body.path === "/work/docs/setup.md")?.body).toEqual({ worker_id: "w1", process_id: 42, started_at: 1_700_000_000, path: "/work/docs/setup.md" });
  });

  test("a mermaid block in a Markdown file is drawn as its diagram (owner 11-16); a broken one keeps its code and mermaid's words", async () => {
    const md = "# Design\n\n```mermaid\nflowchart LR\n  subgraph DP[\"数据平台\"]\n    A[\"源<br/>Space\"]\n  end\n  A --> B\n```\n\n```mermaid\nflowchart LR\nA --> BROKEN[\n```\n\n```sh\necho hi\n```\n";
    const c = preview(meta({ name: "DESIGN.md", path: "/work/DESIGN.md", relative_path: "DESIGN.md", kind: "markdown", content_type: "text/markdown", size: md.length }));
    c.options.host.handlers["app.daemon"] = ({ type }: Asked) => type === "session_file_metadata"
      ? { reply: "session_file_metadata", metadata: meta({ name: "DESIGN.md", path: "/work/DESIGN.md", relative_path: "DESIGN.md", kind: "markdown", content_type: "text/markdown", size: md.length }) }
      : { reply: "session_file_text", text: { content: md, bytes_read: md.length, truncated: false, generation: "g1" } };
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-markdown >> id:mermaid-diagram");
    await app.waitFor("id:mermaid-error");
    expect(app.count("id:mermaid-diagram")).toBe(1);
    expect(app.texts()).toContain("echo hi");
  });

  test("pushed on a phone, the preview is a capsule page: its title is the capsule's, below the status bar, not a header under it", async () => {
    const c = preview(meta({ name: "DESIGN-v2.md", path: "/work/DESIGN-v2.md", relative_path: "DESIGN-v2.md", kind: "markdown", content_type: "text/markdown", size: 10 }));
    c.options.host.handlers["app.daemon"] = ({ type }: Asked) => type === "session_file_metadata"
      ? { reply: "session_file_metadata", metadata: meta({ name: "DESIGN-v2.md", path: "/work/DESIGN-v2.md", relative_path: "DESIGN-v2.md", kind: "markdown", content_type: "text/markdown", size: 10 }) }
      : { reply: "session_file_text", text: { content: "# Design", bytes_read: 10, truncated: false, generation: "g1" } };
    const app = await open(HARNESS, { ...c.options, platform: "android", width: 390, height: 844, safeArea: { top: 48, right: 0, bottom: 0, left: 0 },
      host: { ...c.options.host, params: { ...c.options.host.params, below: { name: "stats" }, pageStack: true } } });
    await app.waitFor("id:file-markdown");
    // NavPage's phone path (shell/BottomBar.test.tsx: content from capsulePageInset(top)), not a system header.
    expect(app.shows("id:capsule-page")).toBe(true);
    expect(app.shows("id:page-header")).toBe(false);
  });

  test("Copy is offered for a cut text only while the whole file can still be read", async () => {
    const c = preview(meta({ size: 60 * 1024 * 1024 }));
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-text");
    expect(app.shows("id:file-copy")).toBe(false);
  });

  test("an SVG is read whole, checked, and drawn; one that reaches outside the file is refused with its reason", async () => {
    let svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 1"><path d="M0 0h2v1H0z"/></svg>`;
    const c = preview(meta({ name: "logo.svg", path: "/work/logo.svg", relative_path: "logo.svg", kind: "image", content_type: "image/svg+xml", size: 90 }), {
      network: {
        [`POST ${BASE}/session-file-capability`]: capability(),
        [`GET ${BASE}/session-file?*`]: () => ({ status: 200, headers: { "content-type": "image/svg+xml" }, body: svg }),
      },
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:file-svg");
    svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 1"><image href="https://example.test/t.png"/></svg>`;
    await app.press("id:file-close");
    const again = await open(HARNESS, c.options);
    await again.waitFor("id:file-problem");
    expect(again.texts()).toContain("Unsupported SVG content.");
    expect(again.shows("id:file-problem-action")).toBe(true);
  });
});

describe("Brain workspace", () => {
  test("a note renders as Markdown with its place shown, a link opens the note it names, text copies, and rows say what they open", async () => {
    const asked: Asked[] = [];
    const notes: Record<string, string> = { "notes/plan.md": "# Plan\n\nSee [today](today.txt).", "notes/today.txt": "ship it" };
    const app = await open(HARNESS, {
      host: {
        params: { page: { name: "files-workspace", trail: ["notes"] } },
        handlers: {
          ...secureStore(),
          "app.daemon": ({ type, body }: Asked) => {
            asked.push({ type, body });
            if (type === "brain_workspace_tree") return { reply: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "notes", entries: [{ name: "plan.md", path: "notes/plan.md", kind: "file" }] } };
            if (type === "brain_workspace_file") {
              const path = String(body.path);
              return { reply: "brain_workspace_file", file: { name: path.split("/").at(-1), path, kind: "file", language: path.endsWith(".md") ? "markdown" : "text", content: notes[path] } };
            }
            return { error: `unexpected ${type}` };
          },
        },
      },
    });
    await app.waitFor("id:workspace-notes/plan.md");
    expect(app.texts()).toContain("~/brain/notes");
    expect(app.shows("label:Open file plan.md")).toBe(true);
    await app.press("id:workspace-notes/plan.md");
    await app.waitFor("id:workspace-markdown");
    expect(app.texts()).toContain("~/brain/notes/plan.md");
    await app.press("text:today");
    await app.waitFor("id:workspace-text");
    expect(asked.at(-1)).toEqual({ type: "brain_workspace_file", body: { path: "notes/today.txt" } });
    // Copy is offered for a text (the clipboard itself needs the app's `clipboard` capability).
    expect(app.shows("id:workspace-copy")).toBe(true);
  });

  // Owner 12-22: each file of a folder of long names took three lines, the tile over the name over the size.
  for (const size of [{ width: 390, fontScale: 1 }, { width: 363, fontScale: 1.3 }, { width: 320, fontScale: 1.15 }]) {
    test(`a file is one row, its tile beside its name and its name's end kept, at ${size.width} points, text ${size.fontScale}`, async () => {
      const names = ["preview-gift-friend-upgrade-after.png", "preview-gift-friend-upgrade-checkout.png", "季度复盘与下一步计划讨论记录-最终版.md"];
      const entries = names.map((name) => ({ name, path: `notes/${name}`, kind: "file", size: 65_540 }));
      const app = await open(HARNESS, {
        platform: "android", width: size.width, height: 844, fontScale: size.fontScale,
        host: {
          params: { page: { name: "files-workspace", trail: ["notes"] } },
          handlers: { ...secureStore(), "app.daemon": () => ({ reply: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "notes", entries } }) },
        },
      });
      await app.waitFor(`id:workspace-notes/${names[0]}`);
      for (const name of names) {
        const row = app.layout(`id:workspace-notes/${name}`)!;
        const tile = app.layout(`id:workspace-notes/${name}-lead`)!;
        const whole = app.layout(`label:${name}`)!;
        // The name starts beside the tile and ends inside the row (16 of padding), and the tile is level with it and the size.
        expect(whole.x >= tile.x + tile.width).toBe(true);
        expect(whole.x + whole.width <= row.x + row.width - 16 + 0.5).toBe(true);
        expect(tile.y < whole.y + whole.height + 24 && tile.y + tile.height > whole.y).toBe(true);
        expect(row.height < 96).toBe(true);
      }
      // The end that tells the two screenshots apart is a piece of its own, after the start and within the row.
      const end = app.layout("text:ade-checkout.png")!;
      const row = app.layout(`id:workspace-notes/${names[1]}`)!;
      expect(end.x + end.width <= row.x + row.width - 16 + 0.5).toBe(true);
      expect(app.texts()).toContain("64 KB");
    });
  }

  test("on wide with an 880 pt right pane a file opens beside its folder; narrower, on its own page", async () => {
    const app = await open(HARNESS, {
      width: 1280,
      height: 800,
      host: {
        params: { page: { name: "files-workspace", trail: ["notes"] } },
        handlers: {
          ...secureStore(),
          "app.daemon": ({ type, body }: Asked) => {
            if (type === "brain_workspace_tree") return { reply: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "notes", entries: [{ name: "today.txt", path: "notes/today.txt", kind: "file" }] } };
            if (type === "brain_workspace_file") return { reply: "brain_workspace_file", file: { name: "today.txt", path: String(body.path), kind: "file", language: "text", content: "ship it" } };
            return { error: `unexpected ${type}` };
          },
        },
      },
    });
    await app.waitFor("id:workspace-no-file");
    await app.press("id:workspace-notes/today.txt");
    await app.waitFor("id:workspace-text");
    expect(app.shows("id:workspace-notes/today.txt")).toBe(true);
    await app.setViewport(1024, 800);
    await app.waitFor("id:workspace-reader", { state: "gone" });
    await app.press("id:workspace-notes/today.txt");
    await app.waitUntil(() => !app.shows("id:workspace-notes/today.txt"));
    await app.waitFor("id:workspace-text");
  });

  test("a video too large to stream says so before any stream is signed", async () => {
    const app = await open(HARNESS, {
      host: {
        params: { page: { name: "files-workspace", file: "clips/demo.mp4", hostSession: identity } },
        handlers: {
          ...secureStore(),
          "app.daemon": ({ type }: Asked) => {
            if (type === "session_file_metadata") return { reply: "session_file_metadata", metadata: meta({ name: "demo.mp4", path: "/home/me/brain/clips/demo.mp4", relative_path: "clips/demo.mp4", kind: "video", content_type: "video/mp4", size: 3 * 1024 * 1024 * 1024, too_large: true, preview_limit_bytes: 2 * 1024 * 1024 * 1024 }) };
            return { error: `unexpected ${type}` };
          },
        },
      },
    });
    await app.waitFor("id:workspace-file-error");
    expect(app.texts()).toContain("This 3.0 GB file is over Mewla's 2.0 GB preview limit. Download it to open it in another app.");
    expect(app.requests().some((r) => r.url.includes("session-file-capability"))).toBe(false);
  });

  test("a video with no Brain Session to play it says Brain isn't running", async () => {
    const app = await open(HARNESS, {
      host: { params: { page: { name: "files-workspace", file: "clips/demo.mp4" } }, handlers: { ...secureStore(), "app.daemon": () => ({ error: "unexpected" }) } },
    });
    await app.waitFor("id:workspace-file-error");
    expect(app.texts()).toContain("Brain isn't running, so this file can't be played yet.");
  });

  // As daemon/brain/workspace.go pages a folder: folders first, then files, a cursor after each page. Pages of 20 here
  // (a page is what the computer sends; the app follows `next`), so a few short drags reach the next one.
  const worklog = (asked: Asked[], fail: () => boolean) => {
    const all = [
      ...Array.from({ length: 2112 }, (_, i) => ({ name: `run-${String(i).padStart(4, "0")}`, path: `worklog/run-${String(i).padStart(4, "0")}`, kind: "directory" })),
      ...Array.from({ length: 1925 }, (_, i) => ({ name: `note-${String(i).padStart(4, "0")}.md`, path: `worklog/note-${String(i).padStart(4, "0")}.md`, kind: "file", size: 120 })),
    ];
    const cursor = (entry: { kind: string; name: string }) => `${entry.kind === "directory" ? "d" : "f"}:${entry.name}`;
    return {
      ...secureStore(),
      "app.daemon": ({ type, body }: Asked) => {
        if (type !== "brain_workspace_tree") return { error: `unexpected ${type}` };
        asked.push({ type, body });
        if (fail()) return { error: "list brain workspace path: open /home/me/brain/worklog: too many open files" };
        const query = String(body.name_filter ?? "").toLowerCase();
        const matching = all.filter((entry) => entry.name.includes(query));
        const start = body.page_after ? matching.findIndex((entry) => cursor(entry) === body.page_after) + 1 : 0;
        const entries = matching.slice(start, start + Math.min(20, Number(body.limit)));
        const more = start + entries.length < matching.length;
        return { reply: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "worklog", entries, total: matching.length, folders: matching.filter((entry) => entry.kind === "directory").length, next: more ? cursor(entries.at(-1)!) : undefined } };
      },
    };
  };

  test("a folder of 4,037 (the owner's worklog, which would not open) shows its first page and reads the rest as it scrolls; a failed page keeps what is shown", async () => {
    const asked: Asked[] = [];
    let failing = false;
    const app = await open(HARNESS, { host: { params: { page: { name: "files-workspace", trail: ["worklog"] } }, handlers: worklog(asked, () => failing) } });
    await app.waitFor("id:workspace-worklog/run-0000");
    expect(asked[0]!.body).toEqual({ path: "worklog", limit: 200 });
    expect(app.texts()).toContain("2,112");
    // Only rows near the screen are made: the folder's end is not.
    expect(app.shows("id:workspace-worklog/note-1924.md")).toBe(false);
    // Scrolling down reads the next page, after the last one shown.
    for (let i = 0; i < 6 && asked.length < 3; i++) await app.scroll("id:workspace-rows", 1200);
    expect(asked[1]!.body).toEqual({ path: "worklog", limit: 200, page_after: "d:run-0019" });
    expect(asked[2]!.body).toEqual({ path: "worklog", limit: 200, page_after: "d:run-0039" });
    // A page that fails keeps what is shown and offers Try again at the end.
    failing = true;
    for (let i = 0; i < 6 && !app.shows("id:workspace-more-error"); i++) await app.scroll("id:workspace-rows", 1200);
    await app.waitFor("id:workspace-more-error");
    expect(app.texts()).toContain("list brain workspace path: open /home/me/brain/worklog: too many open files");
    expect(app.count("id:workspace-worklog/run-0000") + app.count("id:workspace-worklog/run-0050")).toBeGreaterThan(0);
    failing = false;
    const failed = asked.at(-1)!.body;
    await app.press("id:workspace-more-error-action");
    await app.waitUntil(() => !app.shows("id:workspace-more-error") && asked.length > 0 && asked.at(-1)!.body !== failed);
    expect(asked.at(-1)!.body).toEqual(failed);
  });

  test("a big folder filters by name on the computer, from its first page", async () => {
    const asked: Asked[] = [];
    const app = await open(HARNESS, { host: { params: { page: { name: "files-workspace", trail: ["worklog"] } }, handlers: worklog(asked, () => false) } });
    await app.waitFor("id:workspace-worklog/run-0000");
    await app.type("id:workspace-filter", "note-19");
    await app.waitFor("id:workspace-worklog/note-1900.md");
    expect(asked.find((a) => a.body.name_filter)!.body).toEqual({ path: "worklog", limit: 200, name_filter: "note-19" });
    expect(app.shows("id:workspace-worklog/run-0000")).toBe(false);
    expect(app.texts()).not.toContain("Folders");
    await app.type("id:workspace-filter", "nothing like it");
    await app.waitFor("id:workspace-no-match");
  });

  test("a folder that cannot be read says why and reads it again on Try again", async () => {
    let fail = true;
    const app = await open(HARNESS, {
      host: {
        params: { page: { name: "files-workspace", trail: ["worklog"] } },
        handlers: {
          ...secureStore(),
          "app.daemon": ({ type }: Asked) => {
            if (type !== "brain_workspace_tree") return { error: `unexpected ${type}` };
            if (fail) return { error: "list brain workspace path: open /home/me/brain/worklog: permission denied" };
            return { reply: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "worklog", total: 1, folders: 0, entries: [{ name: "a.md", path: "worklog/a.md", kind: "file" }] } };
          },
        },
      },
    });
    await app.waitFor("id:workspace-error");
    expect(app.texts()).toContain("Couldn't open this folder");
    expect(app.texts()).toContain("list brain workspace path: open /home/me/brain/worklog: permission denied");
    fail = false;
    await app.press("id:workspace-error-action");
    await app.waitFor("id:workspace-worklog/a.md");
  });

  test("folders come first, each folder is read by its own path (the daemon lists one level), and a folder read once is not read again", async () => {
    const asked: Asked[] = [];
    // As daemon/brain/workspace.go answers: one level per path, `children` never filled.
    const folders: Record<string, unknown[]> = {
      "": [
        { name: "notes", path: "notes", kind: "directory" },
        { name: "plan.md", path: "plan.md", kind: "file" },
      ],
      notes: [
        { name: "old", path: "notes/old", kind: "directory" },
        { name: "today.txt", path: "notes/today.txt", kind: "file" },
      ],
      "notes/old": [],
    };
    const app = await open(HARNESS, {
      host: {
        params: { page: { name: "files-workspace" } },
        handlers: {
          ...secureStore(),
          "app.daemon": ({ type, body }: Asked) => {
            if (type.startsWith("brain_workspace")) asked.push({ type, body });
            if (type === "brain_workspace_tree") {
              const entries = folders[String(body.path)];
              if (!entries) return { error: "no such folder" };
              return { reply: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: body.path, entries } };
            }
            if (type === "brain_workspace_file") return { reply: "brain_workspace_file", file: { name: "today.txt", path: "notes/today.txt", kind: "file", language: "text", content: "ship it" } };
            return { error: `unexpected ${type}` };
          },
        },
      },
    });
    await app.waitFor("id:workspace-notes");
    expect(app.texts().indexOf("notes")).toBeLessThan(app.texts().indexOf("plan.md"));
    await app.press("id:workspace-notes");
    await app.waitFor("id:workspace-notes/today.txt");
    expect(app.shows("id:workspace-empty")).toBe(false);
    expect(asked.filter((a) => a.type === "brain_workspace_tree").map((a) => a.body)).toEqual([{ path: "", limit: 200 }, { path: "notes", limit: 200 }]);
    // A folder with nothing in it says so.
    await app.press("id:workspace-notes/old");
    await app.waitFor("id:workspace-empty");
    await app.back();
    await app.press("id:workspace-notes/today.txt");
    await app.waitFor("id:workspace-text");
    expect(app.texts()).toContain("ship it");
    expect(asked.at(-1)).toEqual({ type: "brain_workspace_file", body: { path: "notes/today.txt" } });
    // Back in a folder already read: no new request.
    await app.back();
    await app.back();
    await app.waitFor("id:workspace-notes");
    await app.press("id:workspace-notes");
    await app.waitFor("id:workspace-notes/today.txt");
    expect(asked.filter((a) => a.type === "brain_workspace_tree")).toHaveLength(3);
  });
});

type Upload = { uploadId: string; url: string; fileUri: string; expectedSize: number; headers: Record<string, string> };
type Answer = { status: number; body: string };

/**
 * A composer's uploads: the host plays the phone's picker and its streaming upload. A host
 * call left unanswered keeps the app from being quiet, which every wait of the test needs,
 * and a handler that touches the app while the test waits stalls; so each upload is answered
 * a moment later by itself, and `most` counts how many were ever in flight at once. Progress
 * events are core's to prove (core/files/uploads.test.ts, attachmentUploadPresentation.test.ts).
 */
function uploads(assets: unknown[], answer: (request: Upload, index: number) => Answer) {
  const started: Upload[] = [];
  const flight = { now: 0, most: 0 };
  return {
    started,
    flight,
    options: {
      host: {
        handlers: {
          ...secureStore(),
          "files.pick": () => assets,
          "files.upload": (request: Upload): Promise<Answer> => {
            const index = started.push(request) - 1;
            flight.now += 1;
            flight.most = Math.max(flight.most, flight.now);
            return Promise.resolve().then(() => {
              flight.now -= 1;
              return answer(request, index);
            });
          },
          "files.cancel": () => null,
        },
      },
    },
  };
}

const done = (path: string, name: string): Answer => ({ status: 200, body: JSON.stringify({ path, name }) });

const asset = (name: string, size = 1024) => ({ uri: `content://picker/${name}`, name, mimeType: "application/pdf", size });

/** A picture to paste: `paste`'s paths are the app folder's (client/ui). */
const PASTED = "assets/pets/p13/working.webp";

describe("Files on the web", () => {
  // Cancel mid-upload goes to the page's host as a call (it drops posts): a step can't run while
  // a host call waits, so that is host.ts's `tell`, unproved here.
  test("the browser's picker gives chips that upload through the page's host by the picked file's uri", async () => {
    const u = uploads([{ uri: "browser-file:1", name: "big.zip", mimeType: "application/zip", size: 4096 }], () => done("/state/uploads/big.zip", "big.zip"));
    const app = await open(UPLOADS, { ...u.options, platform: "web" });
    await app.press("id:attach");
    await app.waitFor("id:attachment-state-ready");
    expect(u.started[0]).toMatchObject({ url: `${BASE}/upload`, fileUri: "browser-file:1", expectedSize: 4096 });
    expect(app.texts()).toContain("/state/uploads/big.zip");
  });

  test("a PDF opens in a tab of the browser's own viewer from a stream signed at the press, and still downloads", async () => {
    const c = preview(meta({ name: "report.pdf", path: "/work/report.pdf", relative_path: "out/report.pdf", kind: "pdf", content_type: "application/pdf", size: 4096 }), {
      handlers: {
        "files.pickDirectory": { token: "browser", name: "Downloads" },
        "files.download": (request: { names: string[]; expectedSize: number }) => ({ bytesWritten: request.expectedSize, name: request.names[0] }),
      },
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    const app = await open(HARNESS, { ...c.options, platform: "web" });
    await app.waitFor("id:file-pdf-tab");
    expect(app.texts()).toContain("out/report.pdf · PDF · 4.0 KB");
    expect(app.shows("id:file-pdf")).toBe(false);
    const signed = () => app.requests().filter((r) => r.url === `${BASE}/session-file-capability`);
    expect(signed()).toHaveLength(0);
    await app.press("id:file-pdf-tab-action");
    await app.waitUntil(() => app.openedUrls().length > 0);
    expect(signed()).toHaveLength(1);
    const tab = new URL(app.openedUrls()[0]!);
    expect(`${tab.origin}${tab.pathname}`).toBe(`${BASE}/session-file`);
    expect(tab.searchParams.get("path")).toBe("/work/report.pdf");
    expect(tab.searchParams.get("generation")).toBe("g1");
    expect(tab.searchParams.get("file_cap_get")).toBe("a".repeat(128));
    await app.press("id:file-download");
    await app.waitFor("text:Saved");
    const download = app.host.calls().find((m) => m.name === "files.download")!.data as { directory: string; names: string[] };
    expect(download.directory).toBe("browser");
    expect(download.names[0]).toBe("report.pdf");
  });

  test("a video plays in the browser from its signed stream", async () => {
    const c = preview(meta({ name: "clip.mp4", path: "/work/clip.mp4", relative_path: "clip.mp4", kind: "video", content_type: "video/mp4", size: 4096 }), {
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    const app = await open(HARNESS, { ...c.options, platform: "web" });
    await app.waitFor("id:file-media");
    expect(app.shows("label:Video preview")).toBe(true);
  });

  test("a video's box is not a 16:9 frame: before its size is known it fills the viewer, and the controls are the box's own", async () => {
    const c = preview(meta({ name: "clip.mp4", path: "/work/clip.mp4", relative_path: "clip.mp4", kind: "video", content_type: "video/mp4", size: 4096 }), {
      network: { [`POST ${BASE}/session-file-capability`]: capability() },
    });
    const app = await open(HARNESS, { ...c.options, platform: "web", width: 390, height: 800 });
    await app.waitFor("id:file-media");
    const box = app.layout("id:file-media")!;
    // 16:9 at the viewer's width would be ~200 high: a portrait recording sat in that, a quarter of the width.
    expect(box.height).toBeGreaterThan(box.width * (9 / 16) * 1.5);
  });
});

describe("Attachments", () => {
  test("a picked file streams from its own URI to /upload, signed for upload, and is ready with the computer's path", async () => {
    const u = uploads([asset("報告 1.pdf")], () => done("/state/uploads/abc.pdf", "報告 1.pdf"));
    const app = await open(UPLOADS, u.options);
    await app.press("id:attach");
    await app.waitFor("id:attachment-state-ready");
    expect(app.host.calls().find((m) => m.name === "files.pick")!.data).toEqual({ maxCount: 8 });
    const call = u.started[0]!;
    expect(call).toMatchObject({ url: `${BASE}/upload`, fileUri: "content://picker/報告 1.pdf", expectedSize: 1024 });
    expect(call.headers["Content-Type"]).toBe("application/pdf");
    expect(call.headers["X-Mewla-Upload-Name"]).toBe(encodeURIComponent("報告 1.pdf"));
    expect(call.headers.Authorization).toMatch(/v1:/);
    expect(app.texts()).toContain("/state/uploads/abc.pdf");
  });

  test("only one upload runs at a time; the next starts when it ends, and a refusal says the computer's words", async () => {
    const u = uploads([asset("a.pdf"), asset("b.pdf")], (request) => (request.fileUri.endsWith("b.pdf") ? done("/state/uploads/b.pdf", "b.pdf") : { status: 507, body: "upload storage capacity reached\n" }));
    const app = await open(UPLOADS, u.options);
    await app.press("id:attach");
    await app.waitFor("id:attachment-state-ready");
    // b.pdf waited for a.pdf's answer: never two in flight.
    expect(u.flight.most).toBe(1);
    expect(u.started.map((request) => request.fileUri)).toEqual(["content://picker/a.pdf", "content://picker/b.pdf"]);
    expect(app.texts()).toContain("/state/uploads/b.pdf");
    // The failed tile says nothing until it is tapped: then it is tried again, and the computer's words are under the row.
    expect(app.texts()).not.toContain("upload storage capacity reached");
    await app.press("label:Retry upload of a.pdf");
    await app.waitFor("text:upload storage capacity reached");
    expect(u.started).toHaveLength(3);
  });

  test("a picture shows itself on its chip, read by the host from the picked file, and a tap opens it whole", async () => {
    const pixel = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=";
    const u = uploads([{ uri: "content://picker/cat.png", name: "cat.png", mimeType: "image/png", size: 68 }], () => done("/state/uploads/cat.png", "cat.png"));
    (u.options.host.handlers as Record<string, unknown>)["files.thumbnail"] = () => ({ dataUrl: pixel });
    const app = await open(UPLOADS, u.options);
    await app.press("id:attach");
    await app.waitFor("id:attachment-state-ready");
    await app.waitFor("id:attachment-upload-1-thumbnail");
    // A ready picture is only itself: no name, no state word (the screen reader hears both).
    expect(app.texts()).not.toContain("cat.png");
    expect(app.texts()).not.toContain("Ready");
    const asked = app.host.calls().filter((m) => m.name === "files.thumbnail").map((m) => m.data);
    expect(asked[0]).toEqual({ uri: "content://picker/cat.png", maxPixels: 192 });
    await app.press("label:Open cat.png");
    await app.waitFor("id:attachment-viewer-image");
    expect(app.host.calls().some((m) => m.name === "files.thumbnail" && (m.data as { maxPixels: number }).maxPixels === 2048)).toBe(true);
    await app.press("id:attachment-viewer-close");
    await app.waitFor("id:attachment-viewer-image", { state: "gone" });
  });

  // In a browser the File is the body (its bytes are read here); on a phone it streams, which the stand-in network
  // does not read (its `body` is null), and the lane phone proves the bytes arrive (chat/ComposerAttach.test.tsx).
  test("a pasted picture uploads from the app itself, signed and named, and shows itself on its chip", async () => {
    const u = uploads([], () => done("unused", "unused"));
    let sent: { headers: Record<string, string>; size: number } | null = null;
    const app = await open(UPLOADS, {
      ...u.options,
      platform: "web",
      network: {
        [`POST ${BASE}/upload`]: (request) => {
          sent = { headers: request.headers, size: request.body?.length ?? -1 };
          return done("/state/uploads/working.webp", "working.webp");
        },
      },
    });
    await app.paste("id:composer", { files: [PASTED] });
    await app.waitFor("id:attachment-state-ready");
    expect(app.texts()).toContain("/state/uploads/working.webp");
    expect(u.started).toHaveLength(0);
    expect(sent!.headers["X-Mewla-Upload-Name"] ?? sent!.headers["x-mewla-upload-name"]).toBe("working.webp");
    expect(sent!.size).toBeGreaterThan(0);
    await app.waitFor("id:attachment-upload-1-thumbnail");
    expect(app.host.calls().some((m) => m.name === "files.thumbnail")).toBe(false);
  });

  test("attaching needs a connected computer", async () => {
    const u = uploads([asset("a.pdf")], () => done("/state/uploads/a.pdf", "a.pdf"));
    const app = await open(UPLOADS, { host: { ...u.options.host, params: { state: "waiting" } } });
    expect(app.enabled("id:attach")).toBe(false);
    expect(app.host.calls().some((m) => m.name === "files.pick")).toBe(false);
  });
});
