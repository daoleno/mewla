import { describe, expect, open, test } from "nsh/test";
import { answering, expoTokenService, item, paired, phoneHost, pressUntil, stepUntil } from "../testing/fixtures";
import { testComputer } from "../testing/pairing";

const HARNESS = "./testing/Harness.tsx";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

/** A computer's settings: its row opens its page, whose last row opens them. */
async function settingsOf(app: Awaited<ReturnType<typeof open>>, id: string): Promise<void> {
  await app.waitFor(`id:computer-${id}`);
  await app.press(`id:computer-${id}`);
  await app.waitFor("id:computer-detail-settings", { timeout: 10_000 });
  await app.press("id:computer-detail-settings");
  await app.waitFor("id:computer-remove", { timeout: 10_000 });
}

function secureStore() {
  const secure = new Map<string, string>();
  return {
    "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
    "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
    "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
  };
}

const desk = { id: "s1", name: "Desk", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const studio = { id: "s2", name: "Studio", url: "ws://studio.test:9877/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64), transportKind: "manual" };
const lab = { id: "s3", name: "Lab", url: "ws://lab.test:9877/ws", daemonId: "e".repeat(64), daemonPublicKey: "f".repeat(64), transportKind: "manual" };

function setup(params: Record<string, unknown>, extra: Record<string, unknown> = {}) {
  return {
    ...extra,
    host: { params, handlers: { ...secureStore(), "app.daemon": () => ({ error: "unexpected" }) } },
  };
}

/** The page's computer answers `computers` with `message` (WIRE §5); every other request is unexpected. */
function withComputers(params: Record<string, unknown>, message: Record<string, unknown>, extra: Record<string, unknown> = {}) {
  const base = setup(params, extra);
  return { ...base, host: { ...base.host, handlers: { ...base.host.handlers, "app.daemon": ({ type }: { type: string }) => (type === "computers" ? message : { error: "unexpected" }) } } };
}

/** How often the page's computer was asked for `computers` (the host's `app.daemon` calls). */
const framesAsked = (app: { host: { calls(): { name: string; data: unknown }[] } }) =>
  app.host.calls().filter((call) => call.name === "app.daemon" && (call.data as { type?: string })?.type === "computers").length;

const hoursAgo = (h: number) => new Date(Date.now() - h * 3_600_000).toISOString();

describe("Other computers, as this computer sees them", () => {
  test("each row says Online, Online · N needs you, or Offline · last seen, from this computer's word; the phone's Pair again still wins", async () => {
    const app = await open(HARNESS, withComputers({ servers: [studio, lab] }, {
      computers: [
        { daemon_id: studio.daemonId, name: "studio", online: true, open_requests: 1, last_seen: hoursAgo(0) },
        { daemon_id: lab.daemonId, name: "lab", online: false, open_requests: 3, last_seen: hoursAgo(30) },
      ],
      open_requests: 0,
    }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio, lab]) },
      // The phone itself cannot reach either: this computer's word is what the rows say.
      network: { "GET http://desk.test:9877/auth-check": { status: 503 }, "GET http://studio.test:9877/auth-check": { status: 503 }, "GET http://lab.test:9877/auth-check": { status: 503 } },
    }));
    await app.waitFor("text:Online · 1 needs you");
    expect(app.shows("id:computer-s2-dot")).toBe(true);
    // Lab is offline: its count is unknown, so no dot, and it says when it was last seen.
    expect(app.texts().some((t) => t.startsWith("Offline · last seen "))).toBe(true);
    expect(app.shows("id:computer-s3-dot")).toBe(false);
    // The computer says unasked that Studio's request was answered.
    await app.host.send("app.daemonPush", { type: "computers", computers: [{ daemon_id: studio.daemonId, name: "studio", online: true, open_requests: 0 }], open_requests: 0 });
    await app.waitUntil(() => !app.shows("id:computer-s2-dot"));
    expect(app.texts()).toContain("Online");
  });

  test("a computer that forgot this phone reads Pair again even while this computer sees it online", async () => {
    const app = await open(HARNESS, withComputers({ servers: [studio] }, {
      computers: [{ daemon_id: studio.daemonId, name: "studio", online: true, open_requests: 0 }], open_requests: 0,
    }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio]) },
      network: { "GET http://desk.test:9877/auth-check": { status: 503 }, "GET http://studio.test:9877/auth-check": { status: 401 } },
    }));
    await app.waitFor("text:Pair again");
    expect(app.shows("id:computer-s2-dot")).toBe(true);
  });

  test("offline through the relay, Needs fixing dates this computer's own word on it", async () => {
    const app = await open(HARNESS, withComputers({ server: { transportKind: "link" } }, {
      computers: [], open_requests: 0,
      connection: { phase: "offline", cause: "relay unreachable", last_failure: "relay unreachable", last_failure_at: hoursAgo(1) },
    }, { network: { "GET http://desk.test:9877/auth-check": { status: 503 } } }));
    await app.waitUntil(() => framesAsked(app) > 0);
    await app.wait(200);
    await app.host.send("app.daemonState", "waiting");
    await app.host.send("app.sessionProblem", "socket closed");
    await app.waitUntil(() => app.texts().some((t) => t.startsWith("Relay unreachable · ")));
    expect(app.shows("id:fix-connection-button")).toBe(true);
  });
});

describe("The computer page", () => {
  test("shows this computer, the others with their state, Pair a computer, the rare places and Settings", async () => {
    const app = await open(HARNESS, setup({ servers: [studio, lab] }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio, lab]) },
      network: {
        "GET http://desk.test:9877/auth-check": { status: 503 },
        "GET http://studio.test:9877/auth-check": { status: 401 },
        "GET http://lab.test:9877/auth-check": { status: 503 },
      },
    }));
    await app.waitFor("id:computer-page");
    await app.waitFor("text:Pair again");
    for (const word of ["Desk", "Connected", "Studio", "Lab", "Offline", "Pair a computer", "Screen", "Extensions", "Stats", "Resources", "Settings"]) expect(app.texts()).toContain(word);
    // Studio forgot this phone: its row carries the red dot; Lab is only offline.
    expect(app.shows("id:computer-s2-dot")).toBe(true);
    expect(app.shows("id:computer-s3-dot")).toBe(false);
    // Nothing needs fixing on Desk.
    expect(app.shows("id:needs-fixing")).toBe(false);
    // Computers lists this computer first, in use, then the others, then Pair a computer.
    expect(app.count("id:computers >> id:computer-s1")).toBe(1);
    expect(app.texts()).toContain("In use");
    expect(app.count("id:computers >> id:pair-another")).toBe(1);
  });

  test("this computer's row opens its page, its settings one row in; nothing switches", async () => {
    const app = await open(HARNESS, setup({ servers: [studio] }, { storage: { "mewla:v3:servers": JSON.stringify([desk, studio]) } }));
    await app.waitFor("id:computer-s1");
    await app.press("id:computer-s1");
    await app.waitFor("id:computer-detail-in-use");
    expect(app.shows("id:computer-detail-switch")).toBe(false);
    await app.press("id:computer-detail-settings");
    await app.waitFor("id:computer-remove");
    expect(app.value("id:computer-name")).toBe("Desk");
  });

  test("Use on another computer's row switches to it in one tap, and the stack returns to home", async () => {
    const app = await open(HARNESS, setup({ servers: [studio] }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio]) },
      network: { "GET http://desk.test:9877/auth-check": { status: 503 }, "GET http://studio.test:9877/auth-check": { status: 503 } },
    }));
    await app.waitFor("id:computer-s2-use");
    await app.press("id:computer-s2-use");
    await app.waitFor("id:home-stub");
    expect(app.shows("id:computer-page")).toBe(false);
  });

  test("a tap on another computer's row opens its page and never switches; Use there switches", async () => {
    const app = await open(HARNESS, setup({ servers: [studio] }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio]) },
      network: { "GET http://desk.test:9877/auth-check": { status: 503 }, "GET http://studio.test:9877/auth-check": { status: 503 } },
    }));
    await app.waitFor("id:computer-s2");
    await app.press("id:computer-s2");
    await app.waitFor("id:computer-detail-paired");
    expect(app.texts()).toContain("Studio");
    expect(app.shows("id:home-stub")).toBe(false);
    await app.press("id:computer-detail-switch");
    await app.waitFor("id:home-stub");
  });

  test("another computer's settings are one row inside its page; this computer's name opens its own", async () => {
    const app = await open(HARNESS, setup({ servers: [studio] }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio]) },
      network: { "GET http://desk.test:9877/auth-check": { status: 503 }, "GET http://studio.test:9877/auth-check": { status: 503 } },
    }));
    await settingsOf(app, "s2");
    expect(app.value("id:computer-name")).toBe("Studio");
    await app.back();
    await app.waitFor("id:computer-detail");
    await app.back();
    await app.waitFor("id:computer-page");
    await app.press("id:computer-details");
    await app.waitFor("id:computer-remove");
    expect(app.value("id:computer-name")).toBe("Desk");
  });

  test("Pair a computer opens pairing", async () => {
    const app = await open(HARNESS, setup({}, { network: { "GET http://desk.test:9877/auth-check": { status: 503 } } }));
    await app.press("id:pair-another");
    await app.waitFor("id:pair-stub");
  });

  test("a computer that forgot this phone says Device not paired, and Pair pairs", async () => {
    const app = await open(HARNESS, setup({ state: "waiting" }, { network: { "GET http://desk.test:9877/auth-check": { status: 401 }, "GET http://desk.test:9877/health": { status: 401 } } }));
    await app.waitFor("id:fix-pair");
    expect(app.texts()).toContain("Device not paired");
    await app.press("id:fix-pair-button");
    await app.waitFor("id:pair-stub");
  });

  test("on the Mac Needs fixing is one of the mock's groups: plain words, the row's own button, and it still fixes", async () => {
    const app = await open(HARNESS, { ...setup({ state: "waiting" }, { network: { "GET http://desk.test:9877/auth-check": { status: 401 }, "GET http://desk.test:9877/health": { status: 401 } } }), platform: "macos", width: 1280, height: 800 });
    await app.waitFor("id:fix-pair");
    expect(app.texts()).toContain("Device not paired");
    await app.press("id:fix-pair-button");
    await app.waitFor("id:pair-stub");
  });

  test("Claude not installed says so, and Switch opens Brain's host sheet", async () => {
    const app = await open(HARNESS, setup({}, { network: { "GET http://desk.test:9877/auth-check": { status: 503 } } }));
    await app.waitFor("id:computer-page");
    await app.host.send("app.brain", { host_problem: { code: "not_installed", executor: "claude", detail: "claude is not installed on this computer.", installed_executors: ["codex"] } });
    await app.waitFor("text:Claude is not installed");
    // The cat settles from waking into its nap as the page connects: a press during that swap is the harness's to lose.
    await pressUntil(app, "id:fix-host-button", "id:opened-brain-host");
  });

  test("an update the app requires is red on the page and installs with Update", async () => {
    const app = await open(HARNESS, setup({}, {
      network: {
        "GET http://desk.test:9877/auth-check": { status: 503 },
        "GET http://desk.test:9877/daemon-update": json({ version: "0.2.10", supported: true, latest: "0.3.2" }),
        "POST http://desk.test:9877/daemon-update": json({ version: "0.2.10", supported: true, latest: "0.3.2", updating: true }),
      },
    }));
    await app.waitFor("text:Update required");
    await app.press("id:fix-update-button");
    await app.waitFor("text:Updating…");
    expect(app.requests().some((r) => r.method === "POST" && r.url === "http://desk.test:9877/daemon-update")).toBe(true);
  });

  test("an optional update is a quiet row, not a fix", async () => {
    const app = await open(HARNESS, setup({}, {
      network: {
        "GET http://desk.test:9877/auth-check": { status: 503 },
        "GET http://desk.test:9877/daemon-update": json({ version: "0.3.1", supported: true, latest: "0.3.2" }),
      },
    }));
    await app.waitFor("text:Update available · 0.3.2");
    expect(app.shows("id:fix-update")).toBe(false);
  });

  test("removing a computer from its details comes back here and names the computers that did not answer", async () => {
    const app = await open(HARNESS, setup({ servers: [studio] }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio]) },
      network: {
        "GET http://desk.test:9877/auth-check": { status: 503 },
        "GET http://studio.test:9877/auth-check": { status: 503 },
        "DELETE http://desk.test:9877/computers": { status: 503, body: "busy" },
        "DELETE http://studio.test:9877/devices": { status: 200, body: "{}" },
      },
    }));
    app.onDialog((dialog) => (dialog.title === "Remove Studio?" ? "Remove" : null));
    await settingsOf(app, "s2");
    await answering(app, () => app.press("id:computer-remove"));
    await app.waitFor("id:removed-notice");
    expect(app.texts()).toContain("Desk didn't answer");
    expect(app.shows("id:computer-s2")).toBe(false);
  });

  test("each return to the page asks the computers again", async () => {
    const app = await open(HARNESS, setup({}, { network: { "GET http://desk.test:9877/auth-check": { status: 503 } } }));
    const probes = () => app.requests().filter((r) => r.url === "http://desk.test:9877/auth-check").length;
    await app.waitUntil(() => probes() === 1);
    await app.press("id:computer-settings");
    await app.waitFor("id:settings");
    await app.back();
    await app.waitUntil(() => probes() === 2);
    await app.setLifecycle("background");
    await app.setLifecycle("active");
    await app.waitUntil(() => probes() === 3);
  });

  test("the computer in use shows how the phone reaches it; a long press says more", async () => {
    const app = await open(HARNESS, setup({ server: { url: "ws://192.168.1.20:9877/ws" } }, { network: { "GET http://192.168.1.20:9877/auth-check": { status: 503 } } }));
    await app.waitFor("id:computer-path");
    // In words after Connected, not a glyph, with one space each side of the dot: the path while no round trip is measured.
    expect(app.texts()).toContain(" · LAN");
    await app.longPress("id:computer-connection");
    await app.waitFor("text:LAN · 192.168.1.20");
    await app.host.send("app.daemonState", "waiting");
    await app.waitUntil(() => !app.shows("id:computer-path"));
  });

  test("when every other computer answers a removal, nothing is left to say", async () => {
    const app = await open(HARNESS, setup({ servers: [studio] }, {
      storage: { "mewla:v3:servers": JSON.stringify([desk, studio]) },
      network: {
        "GET http://desk.test:9877/auth-check": { status: 503 },
        "GET http://studio.test:9877/auth-check": { status: 503 },
        "DELETE http://desk.test:9877/computers": { status: 200, body: "{}" },
        "DELETE http://studio.test:9877/computers": { status: 200, body: "{}" },
        "DELETE http://studio.test:9877/devices": { status: 200, body: "{}" },
      },
    }));
    app.onDialog(() => "Remove");
    await settingsOf(app, "s2");
    await answering(app, () => app.press("id:computer-remove"));
    await app.waitUntil(() => !app.shows("id:computer-s2") && app.shows("id:pair-another"));
    // Studio forgets Desk too, both ways.
    expect(app.requests().some((r) => r.method === "DELETE" && r.url === "http://studio.test:9877/computers")).toBe(true);
    expect(app.shows("id:removed-notice")).toBe(false);
  });

  test("in a browser, the computer serving the page has no connection-path mark", async () => {
    const app = await open(HARNESS, setup({ server: { url: "ws://192.168.1.20:9877/ws" } }, { platform: "web", network: { "GET http://192.168.1.20:9877/auth-check": { status: 503 } } }));
    await app.waitFor("id:computer-page");
    await app.wait(100);
    expect(app.shows("id:computer-path")).toBe(false);
    // Friends is a phone Lab.
    expect(app.shows("id:computer-friends")).toBe(false);
  });
});

describe("Calendar on the computer page", () => {
  const APP = "../FakeDaemonApp.tsx";
  const row = async (daemon: Record<string, unknown>, clock?: { time: number }) => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost({ brain: {}, ...daemon }), ...(clock ? { clock } : {}) });
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page");
    return app;
  };

  test("is the first of the rare places with nothing on today's date, says no count, and opens Calendar", async () => {
    const app = await row({ calendar_items: [] });
    await app.waitFor("id:computer-calendar");
    expect(app.texts()).toContain("Calendar");
    await app.press("id:computer-calendar");
    await app.waitFor("id:calendar-page");
  }, 30_000);

  test("says how many items are today, and opens Calendar", async () => {
    // The app's clock is pinned to 14:00 in Shanghai (06:00 UTC) with both items an hour or two ahead: today on a phone
    // at +8 or at UTC, and never due. On the wall clock they fell either side of midnight (11-21, 12-04: the count
    // said 1), and in the day's last hour, put minutes back, a due reminder's alert covered the cat (12-09).
    const now = Date.UTC(2026, 11, 9, 6, 0);
    const at = (hours: number) => { const when = new Date(now + hours * 3_600_000).toISOString(); return { notify_at: when, next_at: when }; };
    const app = await row({ calendar_items: [item("Call the bank", 0, at(1)), item("Water the plants", 0, at(2))] }, { time: now });
    await app.waitFor("id:computer-calendar");
    await app.waitUntil(() => app.texts().includes("2"), { timeout: 10_000 });
    await app.press("id:computer-calendar");
    await app.waitFor("id:calendar-page");
  }, 30_000);
});

describe("one computer uses another only after the person's yes, one direction at a time", () => {
  // Both answer the phone's probe with their own key, so the phone looks at the pair.
  const deskKey = testComputer("http://desk.test:9877", 7, "a".repeat(64));
  const studioKey = testComputer("http://studio.test:9877", 9, "c".repeat(64));
  const deskSigned = { ...desk, daemonPublicKey: deskKey.publicKey };
  const studioSigned = { ...studio, daemonPublicKey: studioKey.publicKey };
  const joined = (allowedOnDesk: boolean) => ({
    storage: { "mewla:v3:servers": JSON.stringify([deskSigned, studioSigned]) },
    network: {
      [deskKey.probeURL]: deskKey.probe("Desk"),
      [studioKey.probeURL]: studioKey.probe("Studio"),
      // Joined before the question existed: Desk dials Studio; Studio holds no yes for Desk.
      "GET http://desk.test:9877/computers": json({ computers: [{ name: "Studio", daemon_id: studio.daemonId, direction: "outbound", online: true, allowed: allowedOnDesk }] }),
      "GET http://studio.test:9877/computers": json({ computers: [{ name: "Desk", device_id: `computer-${desk.daemonId.slice(0, 16)}`, direction: "inbound", online: true, allowed: false }] }),
      "POST http://desk.test:9877/computers/allow": json({}),
      "POST http://studio.test:9877/computers/allow": json({}),
    },
  });
  const posts = (app: Awaited<ReturnType<typeof open>>) =>
    app.requests().filter((r) => r.method === "POST" && r.url.includes("/computers")).map((r) => r.url);
  const allowBodies = (app: Awaited<ReturnType<typeof open>>) =>
    app.requests().filter((r) => r.url.endsWith("/computers/allow")).map((r) => `${r.url} ${String(r.body)}`);

  test("the phone asks once, naming one direction; Not now joins nothing, and the row says it waits", async () => {
    const app = await open(HARNESS, setup({ server: { daemonPublicKey: deskKey.publicKey }, servers: [studioSigned] }, joined(false)));
    const asked: string[] = [];
    app.onDialog((dialog) => {
      asked.push(`${dialog.title} | ${dialog.message}`);
      return "Not now";
    });
    await stepUntil(app, () => asked.length === 1);
    expect(asked[0]).toBe("Let Desk use Studio? | Desk can then start Workers, read files and run commands on Studio, as you. Not the other way round.");
    await app.waitFor("text:Paired · waiting for your yes");
    expect(posts(app)).toEqual([]);
    // Back on the page: the answer is kept, no second question.
    await app.press("id:computer-settings");
    await app.waitFor("id:settings");
    await app.back();
    await app.wait(500);
    expect(asked).toHaveLength(1);
    expect(posts(app)).toEqual([]);
  }, 20_000);

  test("a yes that does not reach the used computer says so on the pair's row, never silence", async () => {
    const options = joined(false);
    options.network["POST http://studio.test:9877/computers/allow"] = { status: 503, body: "busy" } as never;
    const app = await open(HARNESS, setup({ server: { daemonPublicKey: deskKey.publicKey }, servers: [studioSigned] }, options));
    app.onDialog((dialog) => (dialog.title === "Let Desk use Studio?" ? "Yes" : null));
    await stepUntil(app, () => posts(app).length === 1);
    await settingsOf(app, "s2");
    await app.waitFor("id:computer-waiting-s1", { timeout: 10_000 });
    await app.waitUntil(() => app.texts().some((text) => text.startsWith("Your yes didn't reach Studio")));
  }, 20_000);

  test("a one-way yes tells only the used computer; the other way round is its own question, asked only from the page", async () => {
    const app = await open(HARNESS, setup({ server: { daemonPublicKey: deskKey.publicKey }, servers: [studioSigned] }, joined(false)));
    const asked: string[] = [];
    app.onDialog((dialog) => {
      asked.push(dialog.title ?? "");
      return "Yes";
    });
    await stepUntil(app, () => posts(app).length === 1);
    expect(allowBodies(app)).toEqual([`http://studio.test:9877/computers/allow {"expected_daemon_id":"${desk.daemonId}"}`]);
    await app.wait(500);
    expect(asked).toEqual(["Let Desk use Studio?"]);
    // Desk's page offers the other way round; nothing asks it by itself.
    await settingsOf(app, "s1");
    await app.waitFor("id:computer-not-using-s2", { timeout: 10_000 });
    await app.waitFor("text:Studio can't use Desk");
    expect(posts(app)).toHaveLength(1);
    await app.press("text:Allow");
    await stepUntil(app, () => posts(app).length === 2);
    expect(asked).toEqual(["Let Desk use Studio?", "Let Studio use Desk?"]);
    expect(allowBodies(app)[1]).toBe(`http://desk.test:9877/computers/allow {"expected_daemon_id":"${studio.daemonId}"}`);
  }, 30_000);
});
