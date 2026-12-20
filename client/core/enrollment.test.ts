import { beforeEach, describe, expect, test } from "bun:test";
import { approveEnrollment, browserEnrollmentServer, EnrollmentClosedError, enrollmentOrigin, formatCode, readBrowserEnrollmentStatus, readEnrollmentWindow, requestBrowserEnrollment, setEnrollmentWindow } from "./enrollment";
import type { StoredServer } from "./storedServerContract";
import { installMemoryPlatform } from "./testing/memoryPlatform";

type Call = { url: string; init?: RequestInit };
let calls: Call[];
let answer: (call: Call) => Response;

beforeEach(() => {
  calls = [];
  installMemoryPlatform({
    fetch: async (url, init) => {
      const call = { url, init };
      calls.push(call);
      return answer(call);
    },
  });
});

const server = { id: "s1", name: "laptop", url: "https://laptop.example.ts.net", daemonId: "d".repeat(64) } as StoredServer;

describe("a browser asks to be let in", () => {
  test("requests with this browser's key, polls the status, and saves the computer named by its address", async () => {
    answer = ({ url }) => url.endsWith("/enrollment/request")
      ? Response.json({ request_id: "r", secret: "s", code: "482913", expires_at: "2099-01-01T00:00:00Z" })
      : Response.json({ status: "approved", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64), device_id: "device" });
    const prompt = await requestBrowserEnrollment("https://laptop.example.ts.net/settings#x");
    expect(prompt).toMatchObject({ requestId: "r", code: "482913" });
    const body = JSON.parse(String(calls[0]!.init!.body));
    expect(body).toMatchObject({ platform: "web", origin: "https://laptop.example.ts.net" });
    expect(body.device_public_key).toMatch(/^[0-9a-f]{64}$/);
    const status = await readBrowserEnrollmentStatus("https://laptop.example.ts.net", prompt);
    expect(calls[1]!.url).toBe("https://laptop.example.ts.net/enrollment/status?id=r&secret=s");
    expect(browserEnrollmentServer("https://laptop.example.ts.net/", status)).toMatchObject({ name: "laptop.example.ts.net", daemonId: "a".repeat(64), transportKind: "manual" });
    expect(browserEnrollmentServer("https://laptop.example.ts.net", { status: "denied" })).toBeNull();
  });

  test("saves the computer under the name it gives once approved (not 127.0.0.1)", async () => {
    answer = () => Response.json({ status: "approved", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64), device_id: "device", name: " Studio\u202edesktop " });
    const status = await readBrowserEnrollmentStatus("http://127.0.0.1:9876", { requestId: "r", secret: "s", code: "482913", expiresAt: "2099-01-01T00:00:00Z" });
    expect(browserEnrollmentServer("http://127.0.0.1:9876", status)).toMatchObject({ name: "Studiodesktop", url: "ws://127.0.0.1:9876/ws" });
    expect(browserEnrollmentServer("http://127.0.0.1:9876", { ...status, name: "" })).toMatchObject({ name: "127.0.0.1" });
  });

  test("a closed window is its own answer, so the page can say to open Add a browser", async () => {
    answer = () => new Response("pairing is closed", { status: 403 });
    await expect(requestBrowserEnrollment("https://laptop.example.ts.net")).rejects.toBeInstanceOf(EnrollmentClosedError);
  });

  test("only https, or http on this computer", () => {
    expect(enrollmentOrigin("http://127.0.0.1:9877/x")).toBe("http://127.0.0.1:9877");
    expect(() => enrollmentOrigin("http://192.0.2.4:9877")).toThrow("Mewla enrollment requires HTTPS.");
  });
});

describe("a paired device lets a browser in by its code", () => {
  test("shows the code in two halves", () => {
    expect(formatCode("482913")).toBe("482 913");
  });

  test("opens the window, lists who waits without a code, and approves with the typed digits only", async () => {
    answer = ({ url, init }) => {
      if (url.endsWith("/enrollment/window")) return Response.json({ open: JSON.parse(String(init?.body)).open, expires_at: "2099-01-01T00:00:00Z", requests: [] });
      if (url.endsWith("/enrollment/pending")) return Response.json({ open: true, expires_at: "2099-01-01T00:00:00Z", requests: [{ id: "r", device_name: "Firefox", platform: "web", origin: "https://laptop.example.ts.net", created_at: "2026-12-20T11:00:00Z", status: "pending" }, { id: "old", status: "approved" }] });
      return JSON.parse(String(init?.body)).code === "482913" ? Response.json({ status: "approved", device_name: "Firefox" }) : new Response("that code doesn't match", { status: 409 });
    };
    expect((await setEnrollmentWindow(server, true)).open).toBe(true);
    expect(JSON.parse(String(calls[0]!.init!.body))).toEqual({ open: true });
    const window = await readEnrollmentWindow(server);
    expect(window.requests.map((r) => r.id)).toEqual(["r"]);
    expect((calls[1]!.init!.headers as Record<string, string>).Authorization).toBeTruthy();
    expect(await approveEnrollment(server, "482 913")).toEqual({ deviceId: "", deviceName: "Firefox" });
    expect(JSON.parse(String(calls[2]!.init!.body))).toEqual({ code: "482913" });
    await expect(approveEnrollment(server, "111111")).rejects.toThrow("That code doesn't match.");
  });
});
