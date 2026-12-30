import { describe, expect, test } from "bun:test";
import { sessionPageDownload, sessionPageFileMetadata, sessionPageLinkToOpen, sessionPageOrigin, sessionPageShowsInApp, sessionPageStepsBack, sessionPageUrl } from "./sessionPage";

describe("Session page", () => {
  test("its URL is the grant's path on the computer as this client reaches it", () => {
    expect(sessionPageUrl("ws://127.0.0.1:41234/ws", "/session-page/abc.def/report.html")).toBe("http://127.0.0.1:41234/session-page/abc.def/report.html");
    expect(sessionPageUrl("https://desk.example.net", "/session-page/abc.def/q3%20report.html")).toBe("https://desk.example.net/session-page/abc.def/q3%20report.html");
  });

  test("a path that is not a page grant's, or that leaves it, gives no URL", () => {
    for (const path of ["/devices", "//evil.example/session-page/x/y.html", "https://evil.example/session-page/x/y.html", "/session-page/x/../../devices", "/session-page/x/y.html?z", "/session-page/x\\y.html"]) {
      expect(sessionPageUrl("http://127.0.0.1:1", path)).toBeNull();
    }
    expect(sessionPageUrl("file:///tmp/x", "/session-page/x/y.html")).toBeNull();
  });

  test("the page can ask the app to open a web address only", () => {
    expect(sessionPageLinkToOpen(JSON.stringify({ open: "https://plotly.com/docs" }))).toBe("https://plotly.com/docs");
    expect(sessionPageLinkToOpen(JSON.stringify({ open: "http://example.com/a?b=1" }))).toBe("http://example.com/a?b=1");
    for (const open of ["mewla://pair?token=x", "file:///etc/passwd", "javascript:alert(1)", "intent://x#Intent;end", "data:text/html,x", "https://user:pw@example.com/", 42, null]) {
      expect(sessionPageLinkToOpen(JSON.stringify({ open }))).toBeNull();
    }
    expect(sessionPageLinkToOpen("not json")).toBeNull();
    expect(sessionPageLinkToOpen(JSON.stringify({ open: "https://x.example/" + "a".repeat(5000) }))).toBeNull();
  });
});

describe("where a Session page shows", () => {
  test("in the app's web view, on 127.0.0.1 (Mewla Relay's tunnel, Mewla for Mac's own computer), at a computer's address, and always in a browser", () => {
    expect(sessionPageShowsInApp("http://127.0.0.1:41234/session-page/a.b/r.html", "android")).toBe(true);
    expect(sessionPageShowsInApp("http://127.0.0.1:9876/session-page/a.b/r.html", "ios")).toBe(true);
    expect(sessionPageShowsInApp("https://desk.example.net/session-page/a.b/r.html", "web")).toBe(true);
    for (const url of ["http://192.168.1.20:9876/session-page/a.b/r.html", "http://100.64.0.3:9876/session-page/a.b/r.html", "https://desk.example.net/session-page/a.b/r.html", "http://localhost:9876/session-page/a.b/r.html"]) {
      expect(sessionPageShowsInApp(url, "android")).toBe(true);
    }
    expect(sessionPageShowsInApp("not a url", "android")).toBe(false);
    expect(sessionPageShowsInApp("file:///etc/passwd", "ios")).toBe(false);
  });

  test("its web view is granted the page's own origin, exactly, and nothing else", () => {
    expect(sessionPageOrigin("http://192.168.1.20:9876/session-page/a.b/r.html")).toBe("http://192.168.1.20:9876");
    expect(sessionPageOrigin("https://desk.example.net/session-page/a.b/r.html")).toBe("https://desk.example.net");
    expect(sessionPageOrigin("file:///etc/passwd")).toBeNull();
    expect(sessionPageOrigin("javascript:alert(1)")).toBeNull();
    expect(sessionPageOrigin("not a url")).toBeNull();
  });
});

describe("a page's download link", () => {
  const page = "http://127.0.0.1:41234/session-page/abc.def/index.html";
  const ask = (download: string, name?: unknown) => sessionPageDownload(JSON.stringify({ download, name }), page);

  test("saves a file of the page as its own bytes", () => {
    expect(ask("http://127.0.0.1:41234/session-page/abc.def/media/film%20one.mp4?v=2#t", "My film.mp4")).toEqual({
      url: "http://127.0.0.1:41234/session-page/abc.def/media/film%20one.mp4?disposition=attachment",
      name: "My film.mp4",
    });
    expect(ask("http://127.0.0.1:41234/session-page/abc.def/a.zip")?.name).toBe("file");
  });

  test("ignores what is not under the page's grant", () => {
    for (const other of [
      "http://127.0.0.1:41234/devices",
      "http://127.0.0.1:41234/session-page/other.grant/film.mp4",
      "http://127.0.0.1:41234/session-page/abc.def/../../devices",
      "http://127.0.0.1:41235/session-page/abc.def/film.mp4",
      "https://evil.example/session-page/abc.def/film.mp4",
      "film.mp4",
    ]) {
      expect(ask(other, "x")).toBeNull();
    }
    expect(sessionPageDownload(JSON.stringify({ open: "https://x.example" }), page)).toBeNull();
    expect(sessionPageDownload("not json", page)).toBeNull();
  });

  test("asks the computer how large the file is", async () => {
    const file = { url: `${page}?disposition=attachment`, name: "film.mp4" };
    const answer = (status: number, headers: Record<string, string>) => (async () => new Response(null, { status, headers })) as unknown as typeof fetch;
    await expect(sessionPageFileMetadata(file, answer(200, { "content-length": "167772160", "content-type": "video/mp4" }))).resolves.toMatchObject({
      name: "film.mp4",
      size: 167772160,
      contentType: "video/mp4",
    });
    await expect(sessionPageFileMetadata(file, answer(401, {}))).rejects.toThrow("expired");
    await expect(sessionPageFileMetadata(file, answer(200, {}))).rejects.toThrow("how large");
  });
});

describe("Back inside a page", () => {
  /** Runs the script the web view runs, in a stand-in window `depth` steps into its history. */
  function page(depth: number, length = depth + 1) {
    const listeners = new Map<string, Set<() => void>>();
    const history = {
      length,
      back: () => void queueMicrotask(() => {
        if (depth === 0) return;
        depth -= 1;
        for (const listener of listeners.get("popstate") ?? []) listener();
      }),
    };
    const add = (name: string, listener: () => void) => void (listeners.get(name) ?? listeners.set(name, new Set()).get(name)!).add(listener);
    const remove = (name: string, listener: () => void) => void listeners.get(name)?.delete(listener);
    return {
      depth: () => depth,
      evaluate: async (script: string) => ({ value: await new Function("history", "addEventListener", "removeEventListener", `return ${script}`)(history, add, remove) }),
    };
  }

  test("takes a step while the page has one, then none", async () => {
    const web = page(2);
    expect(await sessionPageStepsBack(web)).toBe(true);
    expect(await sessionPageStepsBack(web)).toBe(true);
    expect(web.depth()).toBe(0);
    expect(await sessionPageStepsBack(web)).toBe(false);
  });

  test("a page with no history is not asked to go anywhere", async () => {
    expect(await sessionPageStepsBack(page(0))).toBe(false);
  });

  test("a page that went away as it answered had gone back; one that cannot answer lets Back close it", async () => {
    const fails = (code: string) => ({ evaluate: async () => Promise.reject(Object.assign(new Error(code), { code })) });
    expect(await sessionPageStepsBack(fails("ERR_NSH_WEBVIEW_ABORTED"))).toBe(true);
    expect(await sessionPageStepsBack(fails("ETIMEDOUT"))).toBe(false);
  });
});
