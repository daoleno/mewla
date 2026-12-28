import { describe, expect, open, test } from "nsh/test";
import dashboard from "../../core/resources/fixtures/dashboard-v2.json";

// An old agent met the person as a missing model (owner 12-24): the computer's page says each agent's version, and only
// one that could not be updated says more.
const HARNESS = "./testing/Harness.tsx";
const telemetry = { ...dashboard, sampled_at: new Date().toISOString() };
const desk = { id: "s1", name: "Desk", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const URL = "http://desk.test:9877/agent-updates";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const CLAUDE = { id: "claude", version: "2.1.351" };
const FAILED = { id: "codex", version: "0.177.4", latest: "0.180.0", reason: "failed", command: "npm install -g @openai/codex@latest" };

async function page(network: Record<string, unknown>) {
  const secure = new Map<string, string>();
  const app = await open(HARNESS, {
    host: {
      params: { servers: [] },
      handlers: {
        "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
        "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
        "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
        "app.daemon": ({ type }: { type: string }) => (type === "computers" ? { type: "computers", open_requests: 0, computers: [] } : type === "get_resource_telemetry" ? telemetry : { error: "unexpected" }),
      },
    },
    storage: { "mewla:v3:servers": JSON.stringify([desk]) },
    network: { "GET http://desk.test:9877/auth-check": { status: 200 }, ...network } as never,
  });
  await app.waitFor("id:computer-page", { timeout: 10_000 });
  await app.press("id:computer-s1");
  await app.waitFor("id:computer-detail");
  return app;
}

describe("The agents on a computer's page", () => {
  test("each says its version, and nothing more while none is behind", async () => {
    const app = await page({ [`GET ${URL}`]: json({ agents: [CLAUDE, { id: "agy", version: "1.9.4" }, { id: "codex", version: "0.177.4", waiting: true, updating: true }] }) });
    await app.waitFor("id:computer-agent-codex");
    for (const text of ["Claude Code", "2.1.351", "Antigravity", "1.9.4", "Codex", "0.177.4"]) expect(app.texts()).toContain(text);
    expect(app.shows("id:computer-agent-codex-note")).toBe(false);
    expect(app.shows("id:computer-agent-codex-retry")).toBe(false);
  });

  test("one that could not be updated says so with Try again, and is current once that took", async () => {
    let asked = 0;
    const app = await page({
      [`GET ${URL}`]: () => json({ agents: [CLAUDE, asked ? { id: "codex", version: "0.180.0" } : FAILED] }),
      [`POST ${URL}`]: () => { asked++; return json({ agents: [CLAUDE, { ...FAILED, updating: true }] }); },
    });
    await app.waitFor("text:Couldn't update to 0.180.0");
    // It waits for the person: first on the page, above the load; the one that is current stays under it.
    expect(app.shows("id:computer-detail-agents-stuck >> id:computer-agent-codex")).toBe(true);
    expect(app.shows("id:computer-detail-agents >> id:computer-agent-claude")).toBe(true);
    await app.waitFor("id:computer-detail-resources");
    expect(app.layout("id:computer-detail-agents-stuck")!.y).toBeLessThan(app.layout("id:computer-detail-resources")!.y);
    expect(app.layout("id:computer-detail-resources")!.y).toBeLessThan(app.layout("id:computer-detail-agents")!.y);
    await app.press("id:computer-agent-codex-retry");
    await app.waitFor("text:0.180.0", { timeout: 8_000 });
    expect(app.shows("id:computer-agent-codex-note")).toBe(false);
    expect(asked).toBe(1);
  }, 15_000);

  test("a press the computer does not answer says so, and the reason stays", async () => {
    const app = await page({ [`GET ${URL}`]: json({ agents: [{ ...FAILED, cause: "No network" }] }), [`POST ${URL}`]: { status: 502, body: "" } });
    await app.waitFor("text:Couldn't update to 0.180.0 · No network");
    await app.press("id:computer-agent-codex-retry");
    await app.waitFor("text:Desk didn't answer");
    expect(app.shows("id:computer-agent-codex-retry")).toBe(true);
    expect(app.texts()).toContain("Couldn't update to 0.180.0 · No network");
  });

  test("a Codex that does not start is there, without a version", async () => {
    const app = await page({ [`GET ${URL}`]: json({ agents: [CLAUDE, { id: "codex", latest: "0.180.0", reason: "broken" }] }) });
    await app.waitFor("text:It doesn't start");
    expect(app.shows("id:computer-agent-codex-retry")).toBe(true);
  });

  test("Try again while Codex works says when the update comes", async () => {
    const app = await page({ [`GET ${URL}`]: json({ agents: [FAILED] }), [`POST ${URL}`]: json({ agents: [{ id: "codex", version: "0.177.4", waiting: true }] }) });
    await app.waitFor("id:computer-agent-codex-retry");
    await app.press("id:computer-agent-codex-retry");
    await app.waitFor("text:Updates once its turn ends");
  });

  test("a pi that is open says that its update waits until it is closed", async () => {
    const pi = { id: "pi", version: "1.8.0", waiting: true, open: true };
    const app = await page({ [`GET ${URL}`]: json({ agents: [FAILED, pi] }), [`POST ${URL}`]: json({ agents: [FAILED, pi] }) });
    await app.waitFor("id:computer-agent-codex-retry");
    expect(app.shows("text:Updates once it is closed")).toBe(false);
    await app.press("id:computer-agent-codex-retry");
    await app.waitFor("text:Updates once it is closed");
  });

  test("one Mewla may not update gives its command to copy", async () => {
    const app = await page({ [`GET ${URL}`]: json({ agents: [{ ...FAILED, reason: "not_writable" }] }) });
    await app.waitFor("text:It needs an administrator to update to 0.180.0");
    await app.press("id:computer-agent-codex-copy");
    await app.waitFor("text:Copied");
  });

  test("Claude and Antigravity keep their own update choices on the computer", async () => {
    const agents = [
      { ...CLAUDE, reason: "settings_unknown" },
      { id: "agy", version: "1.6.3", reason: "managed", command: "brew upgrade --cask antigravity-cli" },
    ];
    const app = await page({ [`GET ${URL}`]: json({ agents }) });
    await app.waitFor("text:Couldn't read the update settings");
    expect(app.shows("id:computer-agent-claude-retry")).toBe(true);
    expect(app.shows("id:computer-agent-agy-retry")).toBe(false);
    await app.waitFor("text:Updates are managed separately");
    await app.press("id:computer-agent-agy-copy");
    await app.waitFor("text:Copied");
  });

  test("both recovery states offer a retry that can clear the warning", async () => {
    let asked = 0;
    const app = await page({
      [`GET ${URL}`]: json({ agents: [{ id: "codex", reason: "recovery", lastWorkingVersion: "0.177.4", command: "npm install -g @openai/codex@0.177.4" }, { id: "grok", version: "1.0.116", reason: "recovery" }] }),
      [`POST ${URL}`]: () => { asked++; return json({ agents: [{ id: "codex", version: "0.181.0" }] }); },
    });
    await app.waitFor("text:Reinstall 0.177.4, the last version that worked.");
    expect(app.shows("id:computer-detail-agents-stuck >> id:computer-agent-codex-copy")).toBe(true);
    await app.press("id:computer-agent-codex-copy");
    await app.waitFor("text:Copied");
    expect(asked).toBe(0);
    expect(app.shows("id:computer-agent-grok-copy")).toBe(false);
    await app.waitFor("text:Mewla’s check failed, so try again or update the agent manually.");
    expect(app.shows("id:computer-agent-grok-retry")).toBe(true);
    await app.press("id:computer-agent-codex-retry");
    await app.waitFor("text:0.181.0");
    expect(app.shows("id:computer-agent-codex-note")).toBe(false);
    expect(asked).toBe(1);
  });

  test("a computer whose Mewla does not say has no such group", async () => {
    const app = await page({ [`GET ${URL}`]: { status: 404 } });
    await app.waitUntil(() => app.requests().some((r) => r.url === URL));
    await app.wait(50);
    expect(app.shows("id:computer-detail-agents")).toBe(false);
  });
});
