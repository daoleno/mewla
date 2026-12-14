import { describe, expect, test } from "bun:test";
import {
  GuideTurns,
  PROMPT_GONE_LINE,
  SETTINGS_CLOSED_LINE,
  guideAnswer,
  guideDone,
  guideLine,
  listName,
  settingsLine,
  guidedHere,
  hostGuide,
  remoteGuideLine,
  watchGuide,
  type GuideAnswer,
  type GuideReaders,
  type HostGuide,
} from "./permissionGuide";
import type { GrantState } from "../settings/macGrants";

describe("the Mac permission guide's answer", () => {
  test("reads the host's step and where Mewla stood; anything else is no answer", () => {
    expect(guideAnswer({ step: "asked", listed: "off", guide: 3 })).toEqual({ step: "asked", listed: "off", guide: 3 });
    expect(guideAnswer({ step: "add", listed: "missing" })).toEqual({ step: "add", listed: "missing", guide: null });
    expect(guideAnswer({ step: "turn_on", guide: "3" })).toEqual({ step: "turn_on", listed: null, guide: null });
    // An older host answered null; a garbled answer is none.
    expect(guideAnswer(null)).toBeNull();
    expect(guideAnswer({ step: "opened" })).toBeNull();
    expect(guideAnswer("asked")).toBeNull();
  });

  test("the line under the row is the one thing left, never that it worked", () => {
    expect(guideLine({ step: "asked" }, "screen_recording")).toBe("Choose Open System Settings in macOS's prompt, then turn on Mewla.");
    expect(guideLine({ step: "asked", listed: "off" }, "screen_recording")).toBe("Choose Open System Settings in macOS's prompt, then turn on Mewla.");
    // Asked again, Mewla still not in the list (fuzz RESULT §2): the panel's way in at once.
    expect(guideLine({ step: "asked", listed: "missing" }, "screen_recording")).toBe("From the panel beside System Settings, add Mewla to the top list, Screen & System Audio Recording.");
    expect(guideLine({ step: "turn_on" }, "screen_recording")).toBe("Turn on Mewla in the top list, Screen & System Audio Recording.");
    expect(guideLine({ step: "turn_on" }, "accessibility")).toBe("Turn on Mewla in the Accessibility list.");
    expect(guideLine({ step: "add" }, "screen_recording")).toBe("From the panel beside System Settings, add Mewla to the top list, Screen & System Audio Recording.");
    expect(guideLine({ step: "add" }, "accessibility")).toBe("From the panel beside System Settings, add Mewla to the Accessibility list.");
    expect(guideLine({ step: "granted" }, "accessibility")).toBe("");
    expect(guideLine(null, "accessibility")).toBe("Turn on Mewla in the Accessibility list.");
    for (const line of [guideLine(null, "screen_recording"), remoteGuideLine("Desk")]) expect(line).not.toMatch(/opened|allowed|done/i);
    expect(remoteGuideLine("Desk")).toBe("On Desk, allow Mewla in macOS's prompt or turn it on in System Settings.");
  });

  // REVIEW-8b48a13f0 2: the main window says what the panel says, in the same list's words (client/macos
  // permission_flow.rs `list_name` pins the same literals); on the panel's Can't find Mewla? never a switch.
  test("with System Settings on screen, the line follows the panel: its list, its way in, never a switch that is not there", () => {
    expect(listName("screen_recording")).toBe("the top list, Screen & System Audio Recording");
    expect(listName("accessibility")).toBe("the Accessibility list");
    const turnOn = (p: "screen_recording" | "accessibility") => `Turn on Mewla in ${listName(p)}.`;
    const addIn = (p: "screen_recording" | "accessibility") => `From the panel beside System Settings, add Mewla to ${listName(p)}.`;
    for (const permission of ["screen_recording", "accessibility"] as const) {
      const turned = { step: "turn_on", listed: "off" } as const;
      // The panel's words, where the host says them.
      expect(settingsLine(turned, { listed: "off", help: false }, permission)).toBe(turnOn(permission));
      expect(settingsLine(turned, { listed: "off", help: true }, permission)).toBe(addIn(permission));
      expect(settingsLine(turned, { listed: "missing", help: true }, permission)).toBe(addIn(permission));
      expect(settingsLine(turned, { listed: "missing", help: false }, permission)).toBe(addIn(permission));
      expect(settingsLine(turned, { listed: "granted", help: false }, permission)).toBe("");
      // An older host, saying none: where Mewla stood when the guide began (after macOS's request: listed now).
      expect(settingsLine(turned, { listed: null, help: false }, permission)).toBe(turnOn(permission));
      expect(settingsLine({ step: "add", listed: "missing" }, { listed: null, help: false }, permission)).toBe(addIn(permission));
      // Asked and still not listed (a repeat within 3 s, a row of another signature): the way in, never a switch.
      expect(settingsLine({ step: "asked", listed: "missing" }, { listed: null, help: false }, permission)).toBe(addIn(permission));
      for (const help of [true, false]) {
        for (const listed of ["off", "missing"] as const) {
          const line = settingsLine(turned, { listed, help }, permission);
          if (help || listed === "missing") expect(line).not.toMatch(/turn on/i);
          expect(line).toContain(listName(permission));
        }
      }
    }
  });

  test("only Screen Recording and Accessibility are this Mac's host's; done is granted only, never the restart pending", () => {
    expect(guidedHere("screen_recording")).toBe(true);
    expect(guidedHere("accessibility")).toBe(true);
    expect(guidedHere("chrome")).toBe(false);
    expect(guidedHere(undefined)).toBe(false);
    expect(guideDone("granted")).toBe(true);
    expect(guideDone("restart")).toBe(false);
    expect(guideDone("off")).toBe(false);
    expect(guideDone("missing")).toBe(false);
    expect(guideDone(undefined)).toBe(false);
  });
});

describe("one guide at a time", () => {
  test("a later Allow or Fix supersedes an earlier one's late answers", () => {
    const turns = new GuideTurns();
    const first = turns.start("mac");
    const second = turns.start("mac");
    expect(turns.current(first, "mac")).toBe(false);
    expect(turns.current(second, "mac")).toBe(true);
  });

  test("a switch to another computer ends the guide; so does its own end", () => {
    const turns = new GuideTurns();
    const turn = turns.start("mac");
    expect(turns.current(turn, "other")).toBe(false);
    expect(turns.current(turn, null)).toBe(false);
    expect(turns.current(turn, "mac")).toBe(true);
    turns.end(turn);
    expect(turns.current(turn, "mac")).toBe(false);
    // Ending an old turn leaves the new one alone.
    const next = turns.start("mac");
    turns.end(turn);
    expect(turns.current(next, "mac")).toBe(true);
  });
});

describe("the host's guide state", () => {
  test("reads its state and what is on screen; anything else is none", () => {
    expect(hostGuide({ state: "shown", dialog: false, settings: true, listed: null, help: false })).toEqual({ state: "shown", dialog: false, settings: true, listed: null, help: false });
    expect(hostGuide({ state: "closed" })).toEqual({ state: "closed", dialog: false, settings: false, listed: null, help: false });
    expect(hostGuide({ state: "shown", dialog: false, settings: true, listed: "off", help: true })).toEqual({ state: "shown", dialog: false, settings: true, listed: "off", help: true });
    expect(hostGuide({ state: "shown", listed: "gone", help: "yes" })).toEqual({ state: "shown", dialog: false, settings: false, listed: null, help: false });
    expect(hostGuide({ state: "gone" })).toBeNull();
    expect(hostGuide(null)).toBeNull();
  });
});

type Read = { state: GrantState | undefined; restartFor?: "grant" | "update"; status: string };
const read = (state: GrantState | undefined, restartFor?: "grant" | "update"): Read => ({ state, status: state ?? "none", ...(restartFor ? { restartFor } : {}) });
const asked: GuideAnswer = { step: "asked", listed: "off", guide: 7 };

/** A watch over scripted reads: each read takes the next entry (a value, a failure, or a promise held by the test). */
function rig(options: { grants?: Array<Read | Error | Promise<Read>>; hosts?: Array<HostGuide | null>; current?: () => boolean } = {}) {
  const grants = [...(options.grants ?? [])];
  const hosts = [...(options.hosts ?? [])];
  let clock = 0;
  let inFlight = 0;
  const log = { lines: [] as string[], given: [] as string[], most: 0, grantReads: 0 };
  const readers: GuideReaders<string> = {
    async grant() {
      log.grantReads++;
      inFlight++;
      log.most = Math.max(log.most, inFlight);
      try {
        const next = grants.length ? grants.shift()! : read("off");
        if (next instanceof Error) throw next;
        return await next;
      } finally {
        inFlight--;
      }
    },
    // The host's word on the guide: the scripted ones, then the last again; none scripted, the guide goes on (shown).
    async host() {
      return hosts.length ? hosts.shift()! : options.hosts?.length ? options.hosts.at(-1)! : { state: "shown", dialog: false, settings: true, listed: null, help: false };
    },
    current: options.current ?? (() => true),
    sleep: async (ms) => {
      clock += ms;
    },
    now: () => clock,
  };
  const callbacks = { line: (text: string) => log.lines.push(text), given: (status: string) => log.given.push(status) };
  return { readers, callbacks, log };
}

const shown = (over: Partial<HostGuide> = {}): HostGuide => ({ state: "shown", dialog: false, settings: true, listed: null, help: false, ...over });

describe("watching a guide until the grant is in effect", () => {
  test("restart is pending: no given, the row says it restarts; the daemon away is read again; given once on granted", async () => {
    const r = rig({ grants: [read("off"), read("restart", "grant"), new Error("disconnected"), new Error("disconnected"), read("restart", "grant"), read("granted"), read("granted")], hosts: [shown()] });
    expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe("given");
    expect(r.log.given).toEqual(["granted"]);
    expect(r.log.lines).toEqual(["Turn on Mewla in the top list, Screen & System Audio Recording.", "Allowed in macOS. It counts once Mewla restarts."]);
    expect(r.log.grantReads).toBe(6);
  });

  // REVIEW-8b48a13f0 2: a restart an update caused is not the grant given; an older computer says neither.
  test("restart after an update, or from an older computer, never says allowed", async () => {
    for (const [reason, line] of [["update", "Mewla was updated. It reads this once Mewla restarts."], [undefined, "It counts once Mewla restarts."]] as const) {
      const r = rig({ grants: [read("restart", reason), read("granted")], hosts: [shown()] });
      expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe("given");
      expect(r.log.lines).toEqual([line]);
    }
  });

  test("the person opens the panel's Can't find Mewla?: the line leaves the switch for the panel's way in, and back", async () => {
    const r = rig({
      grants: [read("off"), read("off"), read("off"), read("off"), read("granted")],
      hosts: [shown({ listed: "off" }), shown({ listed: "off", help: true }), shown({ listed: "off", help: true, settings: false }), shown({ listed: "off" })],
    });
    expect(await watchGuide({ step: "turn_on", listed: "off", guide: 7 }, "accessibility", r.readers, r.callbacks)).toBe("given");
    // The first line (the switch) is the caller's; then the help's way in, kept while System Settings is behind; the switch.
    expect(r.log.lines).toEqual(["From the panel beside System Settings, add Mewla to the Accessibility list.", "Turn on Mewla in the Accessibility list."]);
  });

  test("a read that takes long holds the next: never two at once", async () => {
    let release!: (value: Read) => void;
    const slow = new Promise<Read>((resolve) => (release = resolve));
    const r = rig({ grants: [read("off"), slow, read("granted")] });
    const watching = watchGuide(asked, "screen_recording", r.readers, r.callbacks);
    await new Promise((resolve) => setTimeout(resolve, 5));
    expect(r.log.grantReads).toBe(2);
    release(read("off"));
    expect(await watching).toBe("given");
    expect(r.log.most).toBe(1);
  });

  test("an answer back after the guide stopped being current (another press, computer or entry) changes nothing", async () => {
    let current = true;
    let release!: (value: Read) => void;
    const late = new Promise<Read>((resolve) => (release = resolve));
    const r = rig({ grants: [late], current: () => current });
    const watching = watchGuide(asked, "screen_recording", r.readers, r.callbacks);
    await new Promise((resolve) => setTimeout(resolve, 5));
    current = false;
    release(read("granted"));
    expect(await watching).toBe("stale");
    expect(r.log.given).toEqual([]);
    expect(r.log.lines).toEqual([]);
  });

  test("A, then B, then A again: only the last press's watch resumes, once", async () => {
    const turns = new GuideTurns();
    const releases: Array<(value: Read) => void> = [];
    const watch = () => {
      const turn = turns.start("mac");
      const r = rig({ grants: [new Promise<Read>((resolve) => releases.push(resolve))], current: () => turns.current(turn, "mac") });
      return { r, done: watchGuide(asked, "screen_recording", r.readers, r.callbacks) };
    };
    const a1 = watch();
    await new Promise((resolve) => setTimeout(resolve, 1));
    const b = watch();
    await new Promise((resolve) => setTimeout(resolve, 1));
    const a2 = watch();
    await new Promise((resolve) => setTimeout(resolve, 1));
    // The answers come back out of order, every one granted.
    for (const release of [releases[2], releases[0], releases[1]]) release!(read("granted"));
    expect(await Promise.all([a1.done, b.done, a2.done])).toEqual(["stale", "stale", "given"]);
    expect([a1.r.log.given, b.r.log.given, a2.r.log.given]).toEqual([[], [], ["granted"]]);
  });

  test("REVIEW-b4bff5dee: the panel closed while a slow grant read is out; that read's granted resumes nothing", async () => {
    let release!: (value: Read) => void;
    const slow = new Promise<Read>((resolve) => (release = resolve));
    // The host says shown at the read's start; the person closes the panel while the daemon's answer is on its way.
    let host: HostGuide = { state: "shown", dialog: false, settings: true, listed: null, help: false };
    const r = rig({ grants: [slow] });
    r.readers.host = async () => host;
    const watching = watchGuide(asked, "screen_recording", r.readers, r.callbacks);
    await new Promise((resolve) => setTimeout(resolve, 5));
    host = { state: "closed", dialog: false, settings: true };
    release(read("granted"));
    expect(await watching).toBe("closed");
    expect(r.log.given).toEqual([]);
  });

  // REVIEW-8b48a13f0 3: a host that names its guides could not say, right after the grant read, whether the person had
  // closed the panel: that is no word that they had not. The watch asks again next time, and resumes once at most.
  describe("the host could not confirm the guide right after the grant read", () => {
    const shownNow: HostGuide = { state: "shown", dialog: false, settings: true, listed: null, help: false };
    const scripted = (answers: Array<HostGuide | Error>) => {
      const r = rig({ grants: [read("granted"), read("granted"), read("granted"), read("granted")] });
      const left = [...answers];
      r.readers.host = async () => {
        const next = left.length ? left.shift()! : shownNow;
        if (next instanceof Error) throw next;
        return next;
      };
      return r;
    };
    test("then closed: nothing resumes", async () => {
      const r = scripted([shownNow, new Error("host busy"), { state: "closed", dialog: false, settings: true }]);
      expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe("closed");
      expect(r.log.given).toEqual([]);
    });
    test("then replaced: nothing resumes", async () => {
      const r = scripted([shownNow, new Error("host busy"), { state: "replaced", dialog: false, settings: false }]);
      expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe("replaced");
      expect(r.log.given).toEqual([]);
    });
    test("then still the guide: resumes once", async () => {
      const r = scripted([shownNow, new Error("host busy"), shownNow, shownNow]);
      expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe("given");
      expect(r.log.given).toEqual(["granted"]);
    });
    test("never able to say: no resume, and the watch ends at its limit", async () => {
      const r = rig({ grants: Array.from({ length: 20 }, () => read("granted")) });
      r.readers.host = async () => {
        throw new Error("host gone");
      };
      expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks, { limit: 9_000 })).toBe("limit");
      expect(r.log.given).toEqual([]);
    });
    test("an older host, which names no guides, is not asked: the grant alone resumes, once", async () => {
      const r = rig({ grants: [read("granted")] });
      let asks = 0;
      r.readers.host = async () => {
        asks++;
        throw new Error("no such call");
      };
      expect(await watchGuide({ step: "turn_on", listed: "off", guide: null }, "screen_recording", r.readers, r.callbacks)).toBe("given");
      expect(r.log.given).toEqual(["granted"]);
      expect(asks).toBe(0);
    });
  });

  test("granted after System Settings closed by itself (the grant, then Settings quit) still resumes, once", async () => {
    const r = rig({ grants: [read("granted")] });
    r.readers.host = async () => ({ state: "ended", dialog: false, settings: false });
    expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe("given");
    expect(r.log.given).toEqual(["granted"]);
  });

  test("the person closing the panel, or another guide replacing it, ends the watch without a word", async () => {
    for (const state of ["closed", "replaced"] as const) {
      const r = rig({ grants: [read("granted")], hosts: [{ state, dialog: false, settings: false }] });
      expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe(state);
      expect(r.log.given).toEqual([]);
      expect(r.log.lines).toEqual([]);
      expect(r.log.grantReads).toBe(0);
    }
  });

  test("after Deny the prompt's instruction goes: the panel's Open System Settings is the way, then System Settings closed", async () => {
    const r = rig({
      grants: [read("off"), read("off"), read("off"), read("off"), read("granted")],
      hosts: [
        { state: "waiting", dialog: true, settings: false },
        { state: "waiting", dialog: false, settings: false },
        { state: "shown", dialog: false, settings: true, listed: null, help: false },
        { state: "ended", dialog: false, settings: false },
        { state: "ended", dialog: false, settings: false },
      ],
    });
    expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks)).toBe("given");
    expect(r.log.lines).toEqual([PROMPT_GONE_LINE, "Turn on Mewla in the top list, Screen & System Audio Recording.", SETTINGS_CLOSED_LINE]);
    // Granted after System Settings closed (turned on, then closed at once): still the person's grant, resumed once.
    expect(r.log.given).toEqual(["granted"]);
  });

  test("the prompt not up yet is not a prompt gone", async () => {
    const r = rig({ grants: [read("off"), read("off")], hosts: [{ state: "waiting", dialog: false, settings: false }, { state: "waiting", dialog: true, settings: false }] });
    expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks, { limit: 3_000 })).toBe("limit");
    expect(r.log.lines).toEqual([]);
  });

  test("a host that does not say how its guide stands is not asked; the grant alone ends it", async () => {
    let asks = 0;
    const r = rig({ grants: [read("off"), read("granted")] });
    r.readers.host = async () => {
      asks++;
      return null;
    };
    expect(await watchGuide({ step: "turn_on", listed: "off", guide: null }, "screen_recording", r.readers, r.callbacks)).toBe("given");
    expect(asks).toBe(0);
  });

  test("stops after its limit without a word", async () => {
    const r = rig();
    expect(await watchGuide(asked, "screen_recording", r.readers, r.callbacks, { limit: 6_000 })).toBe("limit");
    expect(r.log.given).toEqual([]);
    expect(r.log.grantReads).toBe(4);
  });
});
