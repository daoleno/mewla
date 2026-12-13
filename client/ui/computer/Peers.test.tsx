import { describe, expect, open, test } from "nsh/test";

const HARNESS = "./testing/Harness.tsx";
const desk = { id: "s1", name: "manjaro", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const MINI = "1".repeat(64);
const MINI2 = "2".repeat(64);
const GB = 1024 ** 3;
const load = { sampled_at: new Date().toISOString(), state: "ok", load1: 6.3, cores: 18, memory_total: 64 * GB, memory_used: 20.4 * GB, disk_total: 926 * GB, disk_free: 306 * GB };
// Two Minis with one name (owner 12-14: acelab1 and acelab2 both call themselves Lab-Mini): two computers.
const message = {
  type: "computers", open_requests: 0, remote_terminal: true,
  computers: [
    { daemon_id: MINI, name: "Lab-Mini", online: true, open_requests: 0, version: "0.4.67", load },
    { daemon_id: MINI2, name: "Lab-Mini", online: false, last_seen: new Date(Date.now() - 3_600_000).toISOString() },
  ],
};

function host() {
  const secure = new Map<string, string>();
  return {
    params: { servers: [] },
    handlers: {
      "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
      "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
      "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
      "app.daemon": ({ type }: { type: string }) => (type === "computers" ? message : type === "brain_session_works" ? { works: [] } : { error: "unexpected" }),
    },
  };
}

describe("Computers the current one uses that this app is not paired with", () => {
  test("are rows like any computer: through which one, and each opens its own page here, without a switch", async () => {
    const app = await open(HARNESS, { host: host(), storage: { "mewla:v3:servers": JSON.stringify([desk]) }, network: { "GET http://desk.test:9877/auth-check": { status: 200 } } });
    await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
    expect(app.texts().filter((t) => t === "Lab-Mini")).toHaveLength(2);
    expect(app.texts()).toContain("Through Desk · Online");
    expect(app.texts().some((t) => t.startsWith("Through Desk · Offline · last seen"))).toBe(true);
    await app.press(`id:peer-${MINI}`);
    await app.waitFor("id:computer-detail");
    expect(app.texts()).toContain("Online");
    expect(app.texts()).toContain("Brain on Desk uses it");
    // Not paired with this app: no switch here, the way to one is pairing.
    expect(app.shows("id:computer-detail-switch")).toBe(false);
    expect(app.shows("id:computer-detail-pair")).toBe(true);
    // Its load: one line, folded; the tiles share one meaning (in use) with their bars.
    expect(app.texts()).toContain("CPU 35% · Memory 32% · Disk 67% · Now");
    expect(app.shows("id:computer-detail-load")).toBe(false);
    await app.press("id:computer-detail-resources-toggle");
    await app.waitFor("id:computer-detail-load");
    expect(app.texts()).toContain("306 GB free of 926 GB");
    expect(app.texts()).toContain("20.4 GB of 64 GB");
    // The other Mini of the same name is its own page: offline, no figures from before.
    await app.back();
    await app.waitFor("id:computer-page");
    await app.press(`id:peer-${MINI2}`);
    await app.waitFor("id:computer-detail");
    expect(app.texts().some((t) => t.startsWith("Offline · last seen"))).toBe(true);
    expect(app.shows("id:computer-detail-resources")).toBe(false);
  }, 20_000);
});
