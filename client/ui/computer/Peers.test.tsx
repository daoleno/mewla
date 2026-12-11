import { describe, expect, open, test } from "nsh/test";

const HARNESS = "./testing/Harness.tsx";
const desk = { id: "s1", name: "manjaro", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const MINI = "1".repeat(64);
const MINI2 = "2".repeat(64);
const GB = 1024 ** 3;
const load = { sampled_at: new Date().toISOString(), state: "ok", load1: 6.3, cores: 18, memory_total: 64 * GB, memory_used: 20.4 * GB, disk_total: 926 * GB, disk_free: 306 * GB };
const message = {
  type: "computers", open_requests: 0, remote_terminal: true,
  computers: [
    { daemon_id: MINI, name: "Acelabs-Mac-Mini", online: true, open_requests: 0, version: "0.4.67", load },
    { daemon_id: MINI2, name: "Acelabs-Mac-Mini-2", online: false, last_seen: new Date(Date.now() - 3_600_000).toISOString() },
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
      "app.daemon": ({ type }: { type: string }) => (type === "computers" ? message : { error: "unexpected" }),
    },
  };
}

describe("Computers the current one uses that this phone is not paired with", () => {
  test("are listed with how busy they are, and each opens its own page here, without a switch", async () => {
    const app = await open(HARNESS, { host: host(), storage: { "mewla:v3:servers": JSON.stringify([desk]) }, network: { "GET http://desk.test:9877/auth-check": { status: 200 } } });
    await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
    expect(app.texts()).toContain("Acelabs-Mac-Mini");
    expect(app.texts()).toContain("CPU 35% · RAM 20.4/64 GB");
    expect(app.texts().some((t) => t.startsWith("Offline · last seen"))).toBe(true);
    await app.press(`id:peer-${MINI}`);
    await app.waitFor("id:peer-page");
    expect(app.texts()).toContain("Online");
    expect(app.shows("id:peer-cpu")).toBe(true);
    expect(app.texts()).toContain("35%");
    expect(app.texts()).toContain("306 GB free");
  }, 20_000);
});
