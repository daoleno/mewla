import { describe, expect, open, test } from "nsh/test";

const HARNESS = "./testing/Harness.tsx";
const desk = { id: "s1", name: "manjaro", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const MINI = "1".repeat(64);
const MINI2 = "2".repeat(64);
const GB = 1024 ** 3;
const load = { sampled_at: new Date().toISOString(), state: "ok", load1: 6.3, cores: 18, memory_total: 64 * GB, memory_used: 20.4 * GB, disk_total: 926 * GB, disk_free: 306 * GB };
// Two Minis with one name (both call themselves Lab-Mini): two computers.
const message = {
  type: "computers", open_requests: 0, remote_terminal: true,
  computers: [
    { daemon_id: MINI, name: "Lab-Mini", online: true, open_requests: 0, version: "0.4.67", load },
    { daemon_id: MINI2, name: "Lab-Mini", online: false, last_seen: new Date(Date.now() - 3_600_000).toISOString() },
  ],
};

function host(computers: typeof message = message) {
  const secure = new Map<string, string>();
  return {
    params: { servers: [] },
    handlers: {
      "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
      "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
      "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
      "app.daemon": ({ type }: { type: string }) => (type === "computers" ? computers : type === "brain_session_works" ? { works: [] } : { error: "unexpected" }),
    },
  };
}

describe("Computers the current one uses that this app is not paired with", () => {
  test("are rows like any computer: through which one, and each opens its own page here, without a switch", async () => {
    const app = await open(HARNESS, { host: host(), storage: { "mewla:v3:servers": JSON.stringify([desk]) }, network: { "GET http://desk.test:9877/auth-check": { status: 200 } } });
    await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
    expect(app.texts().filter((t) => t === "Lab-Mini")).toHaveLength(2);
    // One name, two computers: each says the start of its id (as `mewla computers` takes it), nothing more.
    expect(app.texts()).toContain("ID 111111 · Through Desk · Online");
    expect(app.texts().some((t) => t.startsWith("ID 222222 · Through Desk · Offline · last seen"))).toBe(true);
    await app.press(`id:peer-${MINI}`);
    await app.waitFor("id:computer-detail");
    expect(app.texts()).toContain("ID 111111 · Online");
    // What the computer in use does with it, and what pairing this app gives.
    expect(app.texts()).toContain("Brain on Desk can run Workers here");
    expect(app.texts()).toContain("To use it directly: its terminals and screen");
    // Not paired with this app: no switch here, the way to one is pairing.
    expect(app.shows("id:computer-detail-switch")).toBe(false);
    expect(app.shows("id:computer-detail-pair")).toBe(true);
    // Its load: one line, folded; the tiles share one meaning (in use) with their bars.
    expect(app.texts()).toContain("CPU 35% · Memory 32% · Disk 67% · Now");
    expect(app.shows("id:computer-detail-load")).toBe(false);
    await app.press("id:computer-detail-resources-toggle");
    await app.waitFor("id:computer-detail-load");
    // Open, the tiles say the figures; the line above them is not said twice.
    expect(app.texts()).not.toContain("CPU 35% · Memory 32% · Disk 67% · Now");
    expect(app.texts()).toContain("306 GB free of 926 GB");
    expect(app.texts()).toContain("20.4 GB of 64 GB");
    // The other Mini of the same name is its own page: offline, no figures from before.
    await app.back();
    await app.waitFor("id:computer-page");
    await app.press(`id:peer-${MINI2}`);
    await app.waitFor("id:computer-detail");
    expect(app.texts().some((t) => t.startsWith("ID 222222 · Offline · last seen"))).toBe(true);
    expect(app.shows("id:computer-detail-resources")).toBe(false);
  }, 20_000);

  test("one that no longer lets the computer in use run Workers there says so, and how to allow it again", async () => {
    const refused = { ...message, computers: [{ ...message.computers[0]!, allowed_there: false }, message.computers[1]!] } as typeof message;
    const app = await open(HARNESS, { host: host(refused), storage: { "mewla:v3:servers": JSON.stringify([desk]) }, network: { "GET http://desk.test:9877/auth-check": { status: 200 } } });
    await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
    await app.press(`id:peer-${MINI}`);
    await app.waitFor("id:computer-detail-refused");
    expect(app.texts()).toContain("It no longer lets Desk run Workers here");
    // What this app can do first (pair it here, where its settings hold the Allow); the command after, for its terminal.
    const texts = app.texts();
    expect(texts.indexOf("Pair Lab-Mini with this app to allow it from here, or allow it in Mewla on Lab-Mini.")).toBeLessThan(texts.indexOf("mewla computers allow Desk"));
    expect(app.shows("id:computer-detail-refused-pair")).toBe(true);
    expect(app.shows("id:computer-detail-via")).toBe(false);
    // It leads the page: above the Work and the routine connection rows.
    expect(texts.indexOf("It no longer lets Desk run Workers here")).toBeLessThan(texts.indexOf("Connection"));
    await app.press("id:computer-detail-refused-pair");
    // Pair opens (the harness draws no pairing screen): the refused page is left.
    await app.waitUntil(() => !app.shows("id:computer-detail-refused"));
  }, 20_000);

  test("in a browser, which pairs no other computer: Mewla on that computer is the way, no Pair offered", async () => {
    const refused = { ...message, computers: [{ ...message.computers[0]!, allowed_there: false }, message.computers[1]!] } as typeof message;
    const app = await open(HARNESS, { platform: "web", host: host(refused), storage: { "mewla:v3:servers": JSON.stringify([desk]) }, network: { "GET http://desk.test:9877/auth-check": { status: 200 } } });
    await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
    await app.press(`id:peer-${MINI}`);
    await app.waitFor("id:computer-detail-refused");
    const texts = app.texts();
    expect(texts.indexOf("Allow Desk again in Mewla on Lab-Mini, in Settings › Permissions.")).toBeGreaterThan(-1);
    expect(texts.indexOf("Allow Desk again in Mewla on Lab-Mini, in Settings › Permissions.")).toBeLessThan(texts.indexOf("mewla computers allow Desk"));
    expect(app.shows("id:computer-detail-refused-pair")).toBe(false);
    expect(texts.some((t) => t.startsWith("Pair Lab-Mini"))).toBe(false);
    // Nowhere on the page (REVIEW-3d5bd004a: its Connection still offered "Pair with this app"): Mewla on it is the way.
    expect(texts.some((t) => t.includes("Pair with this app") || t.includes("Pair it with this app"))).toBe(false);
    expect(app.shows("id:computer-detail-pair")).toBe(false);
    expect(app.shows("id:computer-detail-direct")).toBe(true);
    expect(texts).toContain("Its terminals and screen: in Mewla on Lab-Mini");
  }, 20_000);

  test("refused by one this app is paired with too: Open, its Permissions where the switch is, comes before the command", async () => {
    const refused = { ...message, computers: [{ ...message.computers[0]!, allowed_there: false }, message.computers[1]!] } as typeof message;
    const mini = { id: "s2", name: "Lab-Mini", url: "ws://mini.test:9877/ws", daemonId: MINI, daemonPublicKey: "c".repeat(64), transportKind: "manual" };
    const withMini = host(refused);
    withMini.params.servers = [mini] as never[];
    const app = await open(HARNESS, { host: withMini, storage: { "mewla:v3:servers": JSON.stringify([desk]) }, network: { "GET http://desk.test:9877/auth-check": { status: 200 } } });
    // Paired here too: it is the app's own row, and its page the same page.
    await app.waitFor("id:computer-s2", { timeout: 10_000 });
    await app.press("id:computer-s2");
    await app.waitFor("id:computer-detail-refused");
    // Its Open comes before the command, and is Lab-Mini's Permissions, at Desk's switch.
    const texts = app.texts();
    expect(texts.indexOf("Open")).toBeGreaterThan(-1);
    expect(texts.indexOf("Open")).toBeLessThan(texts.indexOf("mewla computers allow Desk"));
    expect(app.shows("id:computer-detail-refused-pair")).toBe(false);
    await app.press("id:computer-detail-refused-allow");
    await app.waitUntil(() => !app.shows("id:computer-detail-refused"));
    await app.waitFor("id:permissions-page", { timeout: 10_000 });
  }, 20_000);
});
