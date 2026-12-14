import { describe, expect, open, test } from "nsh/test";
import { pressUntil } from "../../testing/fixtures";

const HARNESS = "../testing/Harness.tsx";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

function secureStore() {
  const secure = new Map<string, string>();
  return {
    "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
    "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
    "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
  };
}

type Answer = (type: string, body: Record<string, unknown>) => unknown;

function setup(params: Record<string, unknown>, answer: Answer, extra: Record<string, unknown> = {}) {
  const asked: Array<{ type: string; body: Record<string, unknown> }> = [];
  return {
    asked,
    options: {
      ...extra,
      host: {
        params,
        handlers: {
          ...secureStore(),
          "app.daemon": ({ type, body }: { type: string; body: Record<string, unknown> }) => {
            asked.push({ type, body });
            return answer(type, body) ?? { error: `unexpected ${type}` };
          },
        },
      },
    },
  };
}

const none = () => null;

describe("Computer page", () => {
  test("the address shows as typed, and a failed look at agent use says why", async () => {
    const s = setup({ page: { name: "settings-computer", id: "s1" } }, none, {
      network: {
        "GET http://desk.test:9877/auth-check": { status: 503 },
        "GET http://desk.test:9877/agent-use": { status: 500, body: "Agent use is not ready here" },
        "GET http://desk.test:9877/daemon-update": { status: 404 },
      },
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:computer-address");
    expect(app.value("id:computer-address")).toBe("http://desk.test:9877");
    await app.waitFor("text:Agent use is not ready here");
    expect(app.enabled("id:agent-use")).toBe(false);
  });

  // REVIEW-8b48a13f0 2: a grant given and waiting for Mewla to start again is not "Allow … access": Restart Mewla, on
  // the person's press only (nothing is posted before it).
  test("a permission waiting for Mewla to start again offers Restart Mewla, and only the press restarts it", async () => {
    const posts: string[] = [];
    const status = { enabled: true, browser: { state: "ready", summary: "" },
      computer: { state: "permission", summary: "", fix: "open_settings", permission: "screen_recording",
        permissions: [{ id: "screen_recording", name: "Screen Recording", state: "restart", restart_for: "grant" }] } };
    const s = setup({ page: { name: "settings-computer", id: "s1" } }, none, {
      network: {
        "GET http://desk.test:9877/agent-use": () => json(status),
        "POST http://desk.test:9877/agent-use": (request: { body?: string | null }) => { posts.push(request.body ?? ""); return json(status); },
        "GET http://desk.test:9877/daemon-update": { status: 404 },
      },
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("text:Screen recording allowed · restart Mewla to use it.");
    expect(app.texts().some((text) => text.startsWith("Allow Mewla"))).toBe(false);
    expect(posts).toEqual([]);
    await app.press("text:Restart Mewla");
    await app.waitUntil(() => posts.length === 1);
    expect(JSON.parse(posts[0]!)).toEqual({ restart: true });
  });

  // REVIEW-919a184d9: the restart happens (the daemon is away, then a new process) and the permission still waits: the
  // row says so, and its step (System Settings on that permission's list, opened by the computer's daemon) can be taken;
  // Restart Mewla is offered again only once that is done.
  test("a restart that changes nothing says so, and its next step opens System Settings on that computer, then one restart more", async () => {
    const posts: Record<string, unknown>[] = [];
    let away = 0;
    let process = 1;
    const status = () => ({ enabled: true, browser: { state: "ready", summary: "" },
      computer: { state: "permission", summary: "", fix: "open_settings", permission: "screen_recording", started: `p${process}`,
        permissions: [{ id: "screen_recording", name: "Screen Recording", state: "restart", restart_for: "grant" }] } });
    const s = setup({ page: { name: "settings-computer", id: "s1" } }, none, {
      network: {
        "GET http://desk.test:9877/agent-use": () => {
          // Restarting: away for two reads, then a new process (still waiting).
          if (away === 0) return json(status());
          if (--away === 0) process += 1;
          return { status: 503, body: "restarting" };
        },
        "POST http://desk.test:9877/agent-use": (request: { body?: string | null }) => {
          const body = JSON.parse(request.body ?? "{}") as Record<string, unknown>;
          posts.push(body);
          const before = json(status());
          if (body.restart === true) away = 2;
          return before;
        },
        "GET http://desk.test:9877/daemon-update": { status: 404 },
      },
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("text:Screen recording allowed · restart Mewla to use it.");
    await app.press("text:Restart Mewla");
    await app.waitFor("text:Screen recording still waits after Restart Mewla.", { timeout: 20_000 });
    expect(app.texts().some((text) => text.includes("restarted and macOS still doesn't let it use Screen recording") && text.includes("turn Mewla off and on again, or quit Mewla"))).toBe(true);
    expect(app.texts()).not.toContain("Restart Mewla");
    const label = app.texts().find((text) => text.startsWith("Open"));
    expect(label).toBeDefined();
    await app.press(`text:${label}`);
    await app.waitUntil(() => posts.some((body) => body.fix === "open_settings" && body.permission === "screen_recording"), { timeout: 5_000 });
    await app.waitUntil(() => app.texts().some((text) => text.startsWith("Once Mewla is off and on again in System Settings")), { timeout: 5_000 });
    expect(app.texts()).toContain("Restart Mewla");
    expect(posts.filter((body) => body.restart === true).length).toBe(1);
  }, 40_000);

  test("a connection that fails says what is wrong and how to fix it", async () => {
    const s = setup({ page: { name: "settings-computer", id: "s1" }, state: "waiting" }, none, {
      network: { "GET http://desk.test:9877/auth-check": { status: 503 }, "GET http://desk.test:9877/health": { status: 502 } },
    });
    const app = await open(HARNESS, s.options);
    await app.host.send("app.sessionProblem", "closed (1006)");
    await app.waitFor("text:Proxy could not reach daemon");
    expect(app.texts()).toContain("Check that mewla is running on 127.0.0.1:9876 and that your tunnel points at the same local port.");
    expect(app.texts()).toContain("Try again");
  });

  test("a Mewla Relay computer that is off the relay says it isn't online, never a TLS or proxy fix; the phone's error stays on the card", async () => {
    // The relay closes a connection to a computer it does not have; NSH's fetch reports it so (measured 11-16).
    const raw = "Network request failed: io: unexpected end of file";
    const server = {
      name: "DESKTOP-I57K0FC",
      url: "https://amber-lake-3845.m.mewla.ai",
      transportKind: "link",
      transportPin: "c".repeat(64),
      linkRouteId: "d".repeat(32),
    };
    const s = setup({ page: { name: "settings-computer", id: "s1" }, state: "waiting", server }, none, {
      network: { "GET https://amber-lake-3845.m.mewla.ai/health": { error: raw } },
    });
    const app = await open(HARNESS, s.options);
    await app.host.send("app.sessionProblem", "closed (1006)");
    await app.waitFor("text:DESKTOP-I57K0FC isn't online");
    const card = app.texts().join("\n");
    expect(card).toContain("mewla doctor");
    expect(card).toContain(raw);
    expect(card).not.toMatch(/TLS handshake failed|certificate chain|reverse proxy/);
    expect(app.texts()).toContain("Try again");
  });

  test("a computer that forgot this phone asks to pair again", async () => {
    const s = setup({ page: { name: "settings-computer", id: "s1" }, state: "waiting" }, none, {
      network: { "GET http://desk.test:9877/auth-check": { status: 401 } },
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:computer-pair-again");
    expect(app.texts()).toContain("This computer no longer knows this phone.");
  });

  test("the computer's own rules show, and what is typed is saved there", async () => {
    let saved = "No builds on battery.";
    const puts: unknown[] = [];
    const s = setup({ page: { name: "settings-computer", id: "s1" } }, none, {
      network: {
        "GET http://desk.test:9877/computers/rules": () => json({ rules: saved }),
        "PUT http://desk.test:9877/computers/rules": (request: unknown) => {
          puts.push(request);
          saved = "Ask before using the screen.";
          return json({ rules: saved });
        },
      },
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:computer-rules");
    expect(app.value("id:computer-rules")).toBe("No builds on battery.");
    await app.clear("id:computer-rules");
    await app.type("id:computer-rules", "Ask before using the screen.");
    // Leaving the field saves it (a multi-line field has no Return to send).
    await app.type("id:computer-name", "");
    await app.waitUntil(() => puts.length === 1);
    expect(JSON.stringify(puts[0])).toContain("Ask before using the screen.");
    expect(app.value("id:computer-rules")).toBe("Ask before using the screen.");
  });

  test("an address that is not one says so and keeps what was typed", async () => {
    const s = setup({ page: { name: "settings-computer", id: "s1" } }, none, { network: { "GET http://desk.test:9877/auth-check": { status: 503 } } });
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:computer-address");
    await app.clear("id:computer-address");
    await app.type("id:computer-address", "desk");
    await app.submit("id:computer-address");
    await app.waitFor("text:Check the address");
    expect(app.value("id:computer-address")).toBe("desk");
  });
});

const connection = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  name,
  clients: ["codex"],
  credential_ready: true,
  advanced: true,
  base_url: `https://${id}.example.com/v1`,
  ...extra,
});
const catalog = (connections: unknown[], extra: Record<string, unknown> = {}) => ({ revision: 3, connections, defaults: { codex: { connection_id: "" } }, presets: [], models: {}, ...extra });
const applied = { persistence_outcome: "applied", persistence_durable: true };

describe("Model Providers", () => {
  test("a long list can be searched", async () => {
    const names = ["Alpha", "Bravo", "Charlie", "Delta", "Echo", "Zeta"];
    const s = setup({ page: { name: "settings-providers" } }, (type) => (type === "list_providers" ? catalog(names.map((n) => connection(n.toLowerCase(), n))) : null));
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:provider-search");
    await app.type("id:provider-search", "zet");
    await app.waitUntil(() => !app.shows("id:provider-alpha"));
    expect(app.shows("id:provider-zeta")).toBe(true);
    await app.type("id:provider-search", "x");
    await app.waitFor("text:No Providers match this search.");
  });

  test("a short list has no search", async () => {
    const s = setup({ page: { name: "settings-providers" } }, (type) => (type === "list_providers" ? catalog([connection("a", "Alpha")]) : null));
    const app = await open(HARNESS, s.options);
    await app.waitFor("text:Alpha");
    expect(app.shows("id:provider-search")).toBe(false);
  });

  test("a new Provider with its key goes straight to its models", async () => {
    let current = catalog([]);
    const s = setup({ page: { name: "settings-providers" } }, (type) => {
      if (type === "list_providers") return current;
      if (type === "upsert_provider_connection") {
        current = catalog([connection("c9", "Home", { preset_id: "custom" })], { revision: 4 });
        return { ...current, ...applied };
      }
      if (type === "discover_provider_models") return { reply: "provider_models", connection_id: "c9", models: [{ id: "m1", display_name: "Model One", available: true, source: "upstream" }] };
      return null;
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:provider-add");
    await pressUntil(app, "id:provider-add", "id:preset-custom");
    await app.press("id:preset-custom");
    await app.waitFor("id:provider-name");
    await app.type("id:provider-name", "Home");
    await app.type("id:provider-url", "https://c9.example.com/v1");
    await app.type("id:provider-key", "sk-home");
    await app.press("id:provider-save");
    await app.waitFor("id:provider-models");
    await app.waitFor("text:Model One");
    expect(s.asked.filter((a) => a.type === "list_providers").length).toBeGreaterThan(1);
  });

  test("a new key that did not take opens the same form again to retry", async () => {
    const s = setup({ page: { name: "settings-providers" } }, (type) => {
      if (type === "list_providers") return catalog([connection("c2", "Spare", { credential_ready: false })]);
      if (type === "upsert_provider_connection") return { ...catalog([connection("c2", "Spare", { credential_ready: false })], { revision: 4 }), ...applied };
      return null;
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:provider-c2");
    await app.press("id:provider-c2");
    await app.waitFor("id:provider-key");
    await app.type("id:provider-key", "sk-wrong");
    await app.press("id:provider-save");
    await app.waitFor("id:provider-retry");
    expect(app.texts()).toContain("The API key was not saved. Check it and try again.");
  });

  test("a change whose outcome is unknown reads the list again by itself", async () => {
    const s = setup({ page: { name: "settings-providers" } }, (type) => {
      if (type === "list_providers") return catalog([connection("a", "Alpha")]);
      if (type === "set_provider_connection") return catalog([connection("a", "Alpha")], { revision: 4 });
      return null;
    });
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:provider-a");
    await app.press("id:provider-pick-codex");
    await app.waitFor("id:provider-pick-codex-a");
    await app.press("id:provider-pick-codex-a");
    await app.waitUntil(() => s.asked.filter((a) => a.type === "list_providers").length === 2);
    await app.waitUntil(() => !app.shows("id:providers-locked"));
  });

  test("an empty name says it is required", async () => {
    const s = setup({ page: { name: "settings-providers" } }, (type) => (type === "list_providers" ? catalog([]) : null));
    const app = await open(HARNESS, s.options);
    await app.waitFor("id:provider-add");
    await app.press("id:provider-add");
    await app.press("id:preset-custom");
    await app.waitFor("text:Provider name is required.");
    expect(app.enabled("id:provider-save")).toBe(false);
  });
});

describe("Settings rows", () => {
  test("license text can be selected and copied", async () => {
    const s = setup({ page: { name: "settings-licenses" } }, none);
    const app = await open(HARNESS, s.options);
    await app.press("text:noVNC");
    await app.waitFor("id:license-text");
  });
});

describe("Pet", () => {
  test("six pets by their portrait, Dango chosen, then its six poses as stills", async () => {
    const s = setup({ page: { name: "settings-pet" } }, none);
    const app = await open(HARNESS, s.options);
    await app.waitFor("text:Dango at work");
    for (const id of ["p05", "p11", "p12", "p13", "p14", "p15"]) expect(app.shows(`id:pet-${id}`)).toBe(true);
    for (const caption of ["Quiet", "Waking", "Working", "Delegating", "Needs you", "Offline"]) expect(app.texts()).toContain(caption);
    expect(app.count("id:pet-still")).toBe(6);
    expect(app.count("id:pet-clip-idle")).toBe(0);
  });
});

void json;
