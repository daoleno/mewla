import { describe, expect, open, test } from "nsh/test";

const HARNESS = "../testing/Harness.tsx";
const catalog = [{ id: "phone", name: "Phone", available: true, setup_url: "", description: "Data on your phone" }];
const account = { id: "p1", integration: "phone", name: "Phone", identity: "Pixel 8 · Health", enabled: true, status: "connected", history: [], access: { read: "allowed", write: "none", allowed: 1, tools: 1 } };
const everything = ["steps", "distance", "active_calories", "sleep", "heart_rate", "oxygen", "workouts"];

type Kind = { kind: string; state: string; allowed: string[]; background: boolean };
const off: Kind = { kind: "health", state: "off", allowed: [], background: false };
const on: Kind = { kind: "health", state: "connected", allowed: everything, background: true };

/** A phone that can connect its data (or, with no `kind`, a build that cannot), and the computer's account of it. */
function phone(kind: Kind | null, opts: { look?: unknown; accounts?: unknown[]; after?: Kind; platform?: "android" | "ios" } = {}) {
  const box = { kind, calls: [] as [string, unknown][], asked: [] as Record<string, unknown>[] };
  const secure = new Map<string, string>();
  const status = () => ({ computer: "a", kinds: [box.kind] });
  const data = kind
    ? {
        "phoneData.status": status,
        "phoneData.follow": (body: unknown) => void box.calls.push(["follow", body]),
        "phoneData.connect": (body: unknown) => {
          box.calls.push(["connect", body]);
          box.kind = opts.after ?? on;
          return status();
        },
        "phoneData.disconnect": (body: unknown) => {
          box.calls.push(["disconnect", body]);
          box.kind = off;
          return status();
        },
        "phoneData.look": () => opts.look ?? { sources: [], missing: [], apps: [] },
        "phoneData.open": (body: unknown) => void box.calls.push(["open", body]),
      }
    : {};
  return {
    box,
    options: {
      platform: opts.platform ?? ("android" as const),
      host: {
        params: { page: { name: "extensions-service", id: "phone" }, ready: true },
        handlers: {
          "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
          "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
          "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
          ...data,
          "app.daemon": ({ type, body }: { type: string; body: Record<string, unknown> }) => {
            if (type !== "connections") return { error: `unexpected ${type}` };
            const request = body.connection_request as Record<string, unknown>;
            box.asked.push(request);
            return { reply: "connections_result", connections: { catalog, accounts: opts.accounts ?? [] } };
          },
        },
      },
    },
  };
}

describe("Extensions, Phone", () => {
  test("Health is connected through the system's sheet, and says what happens to the data first", async () => {
    const p = phone(off);
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:health-connect");
    for (const words of ["Read only", "Day totals, 7 days", "Can ask too", "Your agent's model"]) expect(app.texts()).toContain(words);
    await app.press("id:health-connect");
    await app.waitFor("id:phone-health-state");
    expect(p.box.calls.filter(([name]) => name === "connect")).toEqual([["connect", { kind: "health" }]]);
    expect(app.texts()).toContain("Everything");
  });

  test("Photos is a kind of its own: connected apart, with its own words and no list of apps", async () => {
    const photos: Kind = { kind: "photos", state: "connected", allowed: ["chosen", "places"], background: true };
    const p = phone(photos);
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-photos-state");
    for (const words of ["Only ones you chose", "Android asks you", "Viewed photos, 1 day"]) expect(app.texts()).toContain(words);
    expect(app.texts()).not.toContain("Shared by");
    await app.press("id:phone-photos-allowed");
    expect(p.box.calls).toContainEqual(["open", { kind: "photos", page: "permissions" }]);
  });

  test("a refused sheet leaves it off", async () => {
    const p = phone(off, { after: off });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:health-connect");
    await app.press("id:health-connect");
    await app.waitFor("id:health-connect");
    expect(app.texts()).toContain("Connect");
    expect(app.texts()).not.toContain("Connected");
  });

  test("shows which apps share, how new their data is, and which could", async () => {
    const p = phone(on, {
      look: {
        sources: [{ kind: "sleep", app: "Band", package: "com.example.band", newest: new Date(Date.now() - 2 * 3_600_000).toISOString() }],
        apps: [{ app: "Band", package: "com.example.band", allowed: true }, { app: "Runner", package: "com.example.runner", allowed: false }],
      },
    });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:shared-com.example.band");
    expect(app.texts()).toContain("2h");
    expect(app.texts()).toContain("Not allowed yet");
    await app.press("text:Open");
    expect(p.box.calls).toContainEqual(["open", { kind: "health", page: "share", app: "com.example.runner" }]);
  });

  test("with no data from any app it says where to turn sharing on", async () => {
    const app = await open(HARNESS, phone(on).options);
    await app.waitFor("id:shared-none");
    expect(app.texts()).toContain("In the app your watch or band uses, turn on Health Connect.");
  });

  test("a permission taken back in the system's settings is asked for again here", async () => {
    const p = phone({ ...on, state: "taken_back", allowed: [] }, { accounts: [account] });
    const app = await open(HARNESS, p.options);
    await app.waitFor("text:Permission taken back");
    expect(app.texts()).not.toContain("Connected");
    await app.press("text:Allow");
    await app.waitFor("id:phone-health-state");
  });

  test("Disconnect asks once, and nothing else is needed", async () => {
    const p = phone(on);
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:health-disconnect");
    let answer = "Cancel";
    app.onDialog((dialog) => {
      expect(dialog.title).toBe("Disconnect Health?");
      return answer;
    });
    await app.press("id:health-disconnect");
    await app.wait(50);
    expect(p.box.calls.some(([name]) => name === "disconnect")).toBe(false);
    answer = "Disconnect";
    await app.press("id:health-disconnect");
    await app.waitFor("id:health-connect");
    expect(p.box.calls.some(([name]) => name === "disconnect")).toBe(true);
  });

  test("Disconnect says when the copy goes, also with the computer away", async () => {
    const app = await open(HARNESS, phone(on).options);
    await app.waitFor("id:health-disconnect");
    const said: string[] = [];
    app.onDialog((dialog) => {
      said.push(dialog.message ?? "");
      return "Cancel";
    });
    await app.press("id:health-disconnect");
    await app.wait(50);
    await app.host.send("app.daemonState", "waiting");
    await app.wait(50);
    await app.press("id:health-disconnect");
    await app.wait(50);
    expect(said[0]).toContain("deletes its copy. Answers");
    expect(said[1]).toContain("cannot be reached: it deletes its copy when Mewla next connects to it, and after 7 days at the latest.");
  });

  test("turned off on the computer, the phone's page says so and turns it on", async () => {
    const p = phone(on, { accounts: [{ ...account, enabled: false }] });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-data-off");
    await app.press("text:Turn on");
    await app.wait(50);
    expect(p.box.asked).toContainEqual({ action: "enable", id: "p1" });
  });

  test("an iPhone, and the Play build, say that they have none; another phone's account can still be disconnected there", async () => {
    const iphone = await open(HARNESS, phone(null, { platform: "ios" }).options);
    await iphone.waitFor("text:Not on iPhone yet");
    const play = await open(HARNESS, phone(null).options);
    await play.waitFor("text:Not in this version of Mewla yet");
    const other = await open(HARNESS, phone(null, { platform: "ios", accounts: [account] }).options);
    await other.waitFor("text:Pixel 8 · Health");
    expect(other.texts()).not.toContain("Not on iPhone yet");
  });

  test("the host follows the current computer on the phone data's own address", async () => {
    const p = phone(off);
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:health-connect");
    const follow = p.box.calls.find(([name]) => name === "follow")?.[1] as { target: { url: string; daemonId: string } | null; paired: string[] };
    expect(follow.target?.url.endsWith("/phone/data")).toBe(true);
    // The current computer is among the paired ones, spelled the same: a phone forgets what a computer it is no longer paired with had.
    expect(follow.paired).toEqual([follow.target!.daemonId]);
  });
});
