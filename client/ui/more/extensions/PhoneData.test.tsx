import { describe, expect, open, test } from "nsh/test";

const HARNESS = "../testing/Harness.tsx";
const catalog = [{ id: "phone", name: "Phone", available: true, setup_url: "", description: "Data on your phone" }, { id: "notion", name: "Notion", available: true, setup_url: "", description: "Pages" }];
const account = { id: "p1", integration: "phone", name: "Phone", identity: "Pixel 8 · Health", enabled: true, status: "connected", history: [], access: { read: "allowed", write: "none", allowed: 1, tools: 1 } };
const everything = ["steps", "distance", "active_calories", "sleep", "heart_rate", "oxygen", "workouts"];

type Kind = { kind: string; state: string; allowed: string[]; background: boolean; only_open?: boolean };
const off: Kind = { kind: "health", state: "off", allowed: [], background: false };
const on: Kind = { kind: "health", state: "connected", allowed: everything, background: true };

const photos: Kind = { kind: "photos", state: "connected", allowed: ["chosen", "places"], background: true };

/** A phone that can connect its data (or, with no `kind`, a build that cannot), and the computer's account of it. */
function phone(kind: Kind | null, opts: { others?: Kind[]; look?: unknown; accounts?: unknown[]; after?: Kind; platform?: "android" | "ios"; play?: boolean; assistant?: { held: boolean; holder?: string } } = {}) {
  const box = { kind, assistant: opts.assistant, calls: [] as [string, unknown][], asked: [] as Record<string, unknown>[] };
  const secure = new Map<string, string>();
  const status = () => ({ computer: "a", assistant: box.assistant ?? null, kinds: [box.kind, ...(opts.others ?? [])] });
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
        "phoneData.assistant": () => void box.calls.push(["assistant", null]),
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
          ...(opts.play ? { "update.info": () => ({ distribution: "play-store" }) } : {}),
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
  test("Health is connected through the system's sheet, and its row then says what Mewla may read", async () => {
    const p = phone(off, { look: { sources: [{ kind: "sleep", app: "Band", package: "com.example.band", newest: new Date().toISOString() }], apps: [] } });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:health-connect");
    await app.press("id:health-connect");
    await app.waitFor("id:phone-health-state");
    expect(p.box.calls.filter(([name]) => name === "connect")).toEqual([["connect", { kind: "health" }]]);
    expect(app.texts()).toContain("All");
    // The row that was connected here opens its sheet.
    await app.press("id:phone-health");
    await app.waitFor("id:health-disconnect");
  });

  test("where the data goes is one row for every kind, and one sheet behind it", async () => {
    const app = await open(HARNESS, phone(on, { others: [photos] }).options);
    await app.waitFor("id:phone-photos-state");
    // A connected kind is its name and what may be read; the page explains nothing.
    expect(app.texts().filter((text) => /may read|Disconnect|copies|Linked|model|Privacy/i.test(text))).toEqual([]);
    await app.press("id:phone-your-data");
    await app.waitFor("id:phone-data-privacy");
    for (const words of ["Up to 7 days", "Linked computers", "Can ask too", "Your agent's model", "Android asks you"]) expect(app.texts()).toContain(words);
  });

  test("a kind is changed in its own sheet, with no list of apps where none share it", async () => {
    const p = phone(on, { others: [photos] });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-photos-state");
    expect(app.texts()).toContain("Selected");
    await app.press("id:phone-photos");
    await app.waitFor("id:phone-photos-allowed");
    expect(app.texts()).not.toContain("Shared by");
    await app.press("id:phone-photos-allowed");
    expect(p.box.calls).toContainEqual(["open", { kind: "photos", page: "permissions" }]);
  });

  test("the kinds wanted less often are behind More, and a sheet says on its sheet what it lets agents do beside reading", async () => {
    const sms: Kind = { kind: "sms", state: "connected", allowed: ["messages"], background: true };
    const p = phone(on, { others: [photos, sms, { kind: "call_log", state: "off", allowed: [], background: true }] });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-sms-state");
    const rows = () => app.texts().filter((text) => ["SMS", "Call log", "Health", "Photos", "More", "Your data"].includes(text));
    expect(rows()).toEqual(["SMS", "Health", "Photos", "More", "Your data"]);
    await app.press("id:phone-more");
    await app.waitFor("id:phone-call_log");
    expect(rows()).toEqual(["SMS", "Health", "Photos", "Call log", "Your data"]);
    // Nothing of what is in the sheet is on the row.
    expect(app.texts().join(" ")).not.toContain("codes");
    await app.press("id:phone-sms");
    await app.waitFor("id:phone-sms-acts");
    for (const words of ["Sending", "Asks first", "Sign-in codes arrive here too. Your agent's model sees what is asked for."]) expect(app.texts()).toContain(words);
    let said = "";
    app.onDialog((dialog) => {
      said = dialog.message ?? "";
      return "Cancel";
    });
    await app.press("id:sms-disconnect");
    await app.wait(50);
    // The computer keeps nothing of it, so nothing is said of a copy.
    expect(said).toBe("Mewla stops reading it. Answers already in your chats stay.");
  });

  test("Disconnect says what only the person can switch off in Android's settings", async () => {
    const p = phone({ kind: "notifications", state: "connected", allowed: ["notifications"], background: true });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-notifications-state");
    await app.press("id:phone-notifications");
    await app.waitFor("id:notifications-disconnect");
    expect(app.texts()).toContain("This phone keeps them for a day, so agents can say what you missed.");
    let said = "";
    app.onDialog((dialog) => {
      said = dialog.message ?? "";
      return "Cancel";
    });
    await app.press("id:notifications-disconnect");
    await app.wait(50);
    expect(said).toBe("Mewla stops reading it. Android keeps the access until you turn it off in its settings. Answers already in your chats stay.");
  });

  test("a place that may be read only while Mewla is open leads to the system's page for more", async () => {
    const p = phone({ kind: "location", state: "connected", allowed: ["approximate"], background: false });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-location-state");
    expect(app.texts()).toContain("Approximate");
    await app.press("id:phone-location");
    await app.waitFor("id:phone-location-closed");
    await app.press("id:phone-location-closed");
    expect(p.box.calls).toContainEqual(["open", { kind: "location", page: "background" }]);
  });

  test("what Android keeps from an app of no store says how it is unlocked, and leads there", async () => {
    const p = phone({ kind: "sms", state: "off", allowed: [], background: true }, { after: { kind: "sms", state: "locked", allowed: [], background: true } });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:sms-connect");
    await app.press("id:sms-connect");
    await app.waitFor("text:Unlock");
    expect(app.texts()).toContain("In App info: ⋮, then Allow restricted settings");
    await app.press("text:Unlock");
    await app.wait(50);
    expect(p.box.calls).toContainEqual(["open", { kind: "sms", page: "permissions" }]);
  });

  test("a computer from before a kind is said to need an update, and the kind can be let go", async () => {
    const p = phone({ kind: "sms", state: "old_computer", allowed: ["messages"], background: true });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-sms");
    expect(app.texts().some((t) => /^Update Mewla on .+ first$/.test(t))).toBe(true);
    await app.press("id:phone-sms");
    await app.waitFor("id:sms-disconnect");
    expect(app.texts()).not.toContain("Mewla may read");
  });

  test("a refused sheet leaves it off", async () => {
    const p = phone(off, { after: off });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:health-connect");
    await app.press("id:health-connect");
    await app.waitFor("id:health-connect");
    expect(app.texts()).toContain("Connect");
    expect(app.texts()).not.toContain("All");
  });

  test("shows which apps share, how new their data is, and which could", async () => {
    const p = phone(on, {
      look: {
        sources: [{ kind: "sleep", app: "Band", package: "com.example.band", newest: new Date(Date.now() - 2 * 3_600_000).toISOString() }],
        apps: [{ app: "Band", package: "com.example.band", allowed: true }, { app: "Runner", package: "com.example.runner", allowed: false }],
      },
    });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-health-state");
    await app.press("id:phone-health");
    await app.waitFor("id:shared-com.example.band");
    expect(app.texts()).toContain("2h");
    expect(app.texts()).toContain("Not allowed yet");
    await app.press("text:Open");
    expect(p.box.calls).toContainEqual(["open", { kind: "health", page: "share", app: "com.example.runner" }]);
  });

  test("with no data from any app the row says so, and its sheet where to turn sharing on", async () => {
    const app = await open(HARNESS, phone(on).options);
    await app.waitFor("text:No data yet");
    await app.press("id:phone-health");
    await app.waitFor("id:shared-none");
    expect(app.texts()).toContain("If an app of yours offers Health Connect, turn it on there.");
  });

  test("a permission taken back in the system's settings is asked for again here", async () => {
    const p = phone({ ...on, state: "taken_back", allowed: [] }, { accounts: [account] });
    const app = await open(HARNESS, p.options);
    await app.waitFor("text:Permission taken back");
    expect(app.texts()).not.toContain("All");
    await app.press("id:phone-health");
    await app.waitFor("id:health-disconnect");
    await app.back();
    await app.waitFor("text:Allow");
    await app.press("text:Allow");
    await app.waitFor("id:phone-health-state");
  });

  test("Disconnect asks once, closes the sheet and leaves the other kinds", async () => {
    const p = phone(on, { others: [photos] });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-health-state");
    await app.press("id:phone-health");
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
    expect(p.box.calls.filter(([name]) => name === "disconnect")).toEqual([["disconnect", { kind: "health" }]]);
    await app.waitFor("id:phone-photos-state");
    await app.wait(400);
    expect(app.texts()).not.toContain("Mewla may read");
    // Connected again, the page stays the page.
    await app.press("id:health-connect");
    await app.waitFor("id:phone-health-state");
    await app.wait(400);
    expect(app.texts()).not.toContain("Mewla may read");
  });

  test("a failed Disconnect says so in the sheet it was asked in", async () => {
    const p = phone(on);
    (p.options.host.handlers as Record<string, unknown>)["phoneData.disconnect"] = () => { throw new Error("Not now"); };
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-health-state");
    await app.press("id:phone-health");
    await app.waitFor("id:health-disconnect");
    app.onDialog(() => "Disconnect");
    await app.press("id:health-disconnect");
    await app.waitFor("id:phone-data-error");
    expect(app.texts().filter((text) => text === "That did not work")).toHaveLength(1);
  });

  test("Disconnect says when the copy goes, also with the computer away", async () => {
    const app = await open(HARNESS, phone(on).options);
    await app.waitFor("id:phone-health-state");
    await app.press("id:phone-health");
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

  test("Disconnect of Photos says that pictures opened in chats stay", async () => {
    const app = await open(HARNESS, phone(photos).options);
    await app.waitFor("id:phone-photos-state");
    await app.press("id:phone-photos");
    await app.waitFor("id:photos-disconnect");
    let said = "";
    app.onDialog((dialog) => {
      said = dialog.message ?? "";
      return "Cancel";
    });
    await app.press("id:photos-disconnect");
    await app.wait(50);
    expect(said).toContain("deletes its copy. Answers and pictures already opened in your chats stay there.");
  });

  test("turned off on the computer, the phone's page says so and turns it on", async () => {
    const p = phone(on, { accounts: [{ ...account, enabled: false }] });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-data-off");
    await app.press("text:Turn on");
    await app.wait(50);
    expect(p.box.asked).toContainEqual({ action: "enable", id: "p1" });
  });

  // Owner 12-29: on the Play build Extensions led to a page that only said it had nothing.
  test("a build without phone data offers no Phone, in the list, in the search or by a kept place; another phone's account stays and can be disconnected", async () => {
    const list = (p: ReturnType<typeof phone>) => open(HARNESS, { ...p.options, host: { ...p.options.host, params: { page: { name: "extensions" }, ready: true } } });
    const github = await list(phone(off));
    await github.waitFor("id:service-notion");
    expect(github.shows("id:service-phone")).toBe(true);
    const play = await list(phone(null));
    await play.waitFor("id:service-notion");
    expect(play.shows("id:service-phone")).toBe(false);
    await play.type("id:extensions-search", "phone");
    await play.waitFor("text:No matching services");
    const kept = phone(null);
    const back = await open(HARNESS, { ...kept.options, host: { ...kept.options.host, params: { below: { name: "extensions" }, page: { name: "extensions-service", id: "phone" }, ready: true } } });
    await back.waitFor("id:extensions-page");
    await back.waitUntil(() => !back.shows("id:service-page"));
    const others = phone(null, { accounts: [account] });
    const shown = await list(others);
    await shown.waitFor("id:service-phone");
    await shown.press("id:service-phone");
    await shown.waitFor("text:Pixel 8 · Health");
    expect(shown.texts()).not.toContain("Not in this version of Mewla yet");
    shown.onDialog(() => "Disconnect");
    await shown.press("text:Disconnect");
    await shown.waitUntil(() => others.box.asked.some((asked) => asked.action === "disconnect" && asked.id === "p1"));
  });

  test("the Play build lists only the kinds it has, and says what is read and where it goes before Android asks", async () => {
    const calendar: Kind = { kind: "calendar", state: "off", allowed: [], background: true };
    const p = phone(calendar, { play: true, others: [{ kind: "contacts", state: "off", allowed: [], background: true }], after: { ...calendar, state: "connected", allowed: ["events"] } });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:calendar-connect");
    expect(app.shows("id:phone-contacts")).toBe(true);
    expect(app.shows("id:phone-sms")).toBe(false);
    await app.press("id:calendar-connect");
    await app.waitFor("id:phone-wanted-connect");
    expect(p.box.calls.some(([name]) => name === "connect")).toBe(false);
    for (const said of ["Your Calendar", "With Mewla closed", "Goes to", "Your agent's model"]) expect(app.texts()).toContain(said);
    await app.press("id:phone-wanted-connect");
    await app.waitFor("id:phone-calendar-state");
    expect(p.box.calls.filter(([name]) => name === "connect")).toEqual([["connect", { kind: "calendar" }]]);
  });

  test("the Play build reads the place only while Mewla is open: it says so and leads nowhere for more", async () => {
    const p = phone({ kind: "location", state: "connected", allowed: ["exact"], background: false, only_open: true }, { play: true });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-location-state");
    await app.press("id:phone-location");
    await app.waitFor("text:Not allowed");
    await app.press("text:Not allowed").catch(() => {});
    expect(p.box.calls.some(([name]) => name === "open")).toBe(false);
  });

  test("the Play build asks again for a permission taken back the same way", async () => {
    const p = phone({ kind: "contacts", state: "taken_back", allowed: [], background: true }, { play: true, after: { kind: "contacts", state: "connected", allowed: ["contacts"], background: true } });
    const app = await open(HARNESS, p.options);
    await app.waitFor("id:phone-contacts");
    await app.press("id:phone-contacts");
    await app.waitFor("id:phone-contacts-allow");
    await app.press("id:phone-contacts-allow");
    await app.waitFor("id:phone-wanted-connect");
    expect(p.box.calls.some(([name]) => name === "connect")).toBe(false);
    await app.press("id:phone-wanted-connect");
    await app.waitFor("id:phone-contacts-state");
  });

  test("the default assistant: whose place Mewla takes is said before Android's page, and that page also gives it back", async () => {
    const p = phone(off, { assistant: { held: false, holder: "Google" } });
    const app = await open(HARNESS, p.options);
    await app.waitFor("text:Takes the place of Google");
    expect(p.box.calls.some(([name]) => name === "assistant")).toBe(false);
    await app.press("id:assistant-choose");
    await app.waitUntil(() => p.box.calls.filter(([name]) => name === "assistant").length === 1);
    p.box.assistant = { held: true };
    await app.host.send("phoneData.changed", null);
    await app.waitFor("text:Mewla");
    expect(app.shows("id:assistant-choose")).toBe(false);
    expect(app.texts().some((text) => text.startsWith("Takes the place of"))).toBe(false);
    await app.press("id:phone-assistant");
    await app.waitUntil(() => p.box.calls.filter(([name]) => name === "assistant").length === 2);
  });

  test("a phone or a build that cannot have Mewla as its assistant shows no row for it", async () => {
    const app = await open(HARNESS, phone(off).options);
    await app.waitFor("id:health-connect");
    expect(app.shows("id:phone-assistant")).toBe(false);
  });

  test("SMS on Google Play needs the assistant first: its sheet says whose place that takes, then Connect", async () => {
    const sms: Kind = { kind: "sms", state: "assistant", allowed: [], background: true };
    const p = phone(sms, { play: true, assistant: { held: false, holder: "Google" }, after: { ...sms, state: "connected", allowed: ["messages"] } });
    const app = await open(HARNESS, p.options);
    await app.waitFor("text:Needs Mewla as the default assistant");
    await app.press("id:sms-connect");
    await app.waitFor("id:phone-wanted-connect");
    expect(app.texts()).toContain("Takes the place of");
    expect(p.box.calls.some(([name]) => name === "assistant")).toBe(false);
    await app.press("id:phone-wanted-connect");
    await app.waitUntil(() => p.box.calls.some(([name]) => name === "assistant"));
    expect(p.box.calls.some(([name]) => name === "connect")).toBe(false);
    // Chosen on Android's page, and back.
    p.box.assistant = { held: true };
    p.box.kind = { ...sms, state: "off" };
    await app.host.send("phoneData.changed", null);
    await app.waitUntil(() => !app.texts().includes("Takes the place of"));
    await app.press("id:phone-wanted-connect");
    await app.waitFor("id:phone-sms-state");
    // Given to another app: gone, and not on again by itself.
    p.box.assistant = { held: false, holder: "Google" };
    p.box.kind = sms;
    await app.host.send("phoneData.changed", null);
    await app.waitFor("text:Needs Mewla as the default assistant");
    expect(app.shows("id:phone-sms-state")).toBe(false);
  });

  test("an iPhone says that it has none; another phone's account can still be disconnected there", async () => {
    const iphone = await open(HARNESS, phone(null, { platform: "ios" }).options);
    await iphone.waitFor("text:Not on iPhone yet");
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
