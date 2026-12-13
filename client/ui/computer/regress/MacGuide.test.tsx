import { describe, expect, test } from "nsh/test";
import {
  AX, closePanel, deskAgentUse, heldSays, DESK_URL, givenElsewhere, grant, holdNext, holdWatchRead, labAgentUse, LAB_URL, mac, openMacs, pressDuring, SR, switchOff, switchOn,
  sleep, whileHeld, type Macs,
} from "./macGuide";

// The computer page's permission Fix on Mewla for Mac, against the host's guide with ids (a guide is read by its id,
// closed, given) and each Mac's daemon. Every case presses the app; what the person does in macOS is played in
// macGuide.ts. A late answer is the one its request got, delivered after the person moved on: it must not close or end
// the guide in progress, must not do what the earlier press would have done, and must not land on another computer.

const FIX = "id:fix-screen-button";
const PAGE = "id:computer-page";
const NOT_ALLOWED = /(Screen recording|Accessibility).*not allowed/i;
const RESTARTING = /counts once Mewla restarts/i;

const hostCalls = (o: Macs, from = 0) => o.log.slice(from).filter((s) => s.kind === "host").map((s) => s.data);
const opened = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => typeof d.permission === "string");
const statusReads = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => typeof d.guide === "number" && d.given === undefined);
const givens = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => typeof d.given === "string");
const closes = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => d.permission === undefined && d.given === undefined && d.guide === undefined);
const posts = (o: Macs, url: string, from = 0) => o.log.slice(from).filter((s) => s.kind === "post" && s.url === url).map((s) => s.data);
const reads = (o: Macs, url: string, from = 0) => o.log.slice(from).filter((s) => s.kind === "get" && s.url === url).length;
const words = (o: Macs) => o.app.texts().join(" | ");

async function computerPage(o: Macs): Promise<void> {
  await o.app.waitFor("id:home-cat", { timeout: 15_000 });
  await o.app.press("id:home-cat");
  await o.app.waitFor(PAGE, { timeout: 10_000 });
}

/** Another paired computer becomes the one in use, from the computer page: its row's Use where there is one, else its row. */
async function switchControl(o: Macs, serverId: string): Promise<string> {
  if (!o.app.shows(PAGE)) await computerPage(o);
  const use = `id:computer-${serverId}-use`;
  await o.app.waitFor(`id:computer-${serverId}`, { timeout: 10_000 });
  return o.app.shows(use) ? use : `id:computer-${serverId}`;
}
async function switchTo(o: Macs, serverId: string): Promise<void> {
  await o.app.press(await switchControl(o, serverId));
  await o.app.waitUntil(() => o.current() === serverId, { timeout: 8_000 });
  await computerPage(o);
}

/** While something is held: to the computer page of the computer now in use, once it has read its own status there. */
async function onPageOf(o: Macs, url: string): Promise<void> {
  const from = o.log.length;
  if (!o.app.shows(PAGE)) await pressDuring(o.app, "id:home-cat", () => o.app.shows(PAGE));
  const t0 = Date.now();
  while (!o.log.slice(from).some((s) => s.kind === "get" && s.url === url) && Date.now() - t0 < 8_000) await sleep(20);
  await sleep(200);
}

async function fixOnDesk(o: Macs): Promise<number> {
  await computerPage(o);
  await o.app.waitFor(FIX, { timeout: 10_000 });
  const from = o.log.length;
  await o.app.press(FIX);
  await o.app.wait(1_000);
  return from;
}

/** A guide's watch is really running: it read the guide by its id and the daemon's grant at least once. */
async function watched(o: Macs, from: number, id: number): Promise<{ status: number; reads: number }> {
  await o.app.waitUntil(() => statusReads(o, from).some((d) => d.guide === id) && reads(o, deskAgentUse, from) > 0, { timeout: 8_000 }).catch(() => {});
  return { status: statusReads(o, from).filter((d) => d.guide === id).length, reads: reads(o, deskAgentUse, from) };
}

describe("A guide's late answers change nothing once the person moved on", () => {
  test("cancel: the panel closed while a read was out; the read comes back and the watch stops, no given, no line", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { accessibility: "off" }), mac("Lab", LAB_URL));
    const from = await fixOnDesk(o);
    const g1 = o.desk.live!;
    const seen = await watched(o, from, g1);
    // Allowed, a read taken (it will say given), then taken back and the panel closed (cancel) before that read is back.
    switchOn(o.desk, AX);
    holdWatchRead(o.desk);
    let says: string[] = [];
    const held = await whileHeld(o, o.desk, "get", async () => {
      says = heldSays(o.desk);
      switchOff(o.desk, AX);
      closePanel(o.desk);
    });
    console.log(`cancel held read says ${says}`);
    const after = o.log.length;
    await o.app.wait(4_000);
    console.log(`cancel g1=${g1} seen=${JSON.stringify(seen)} held=${held} givens=${JSON.stringify(givens(o, from))} later status reads=${statusReads(o, after).length}`);
    expect({ watchRan: seen.status > 0 && seen.reads > 0, held, given: givens(o, from), laterStatusReads: statusReads(o, after).filter((d) => d.guide === g1).length })
      .toEqual({ watchRan: true, held: true, given: [], laterStatusReads: 0 });
  }, 60_000);

  test("a second guide for the same permission while the first's read was out: the stale 'given' closes nothing and clears nothing", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { accessibility: "off" }), mac("Lab", LAB_URL));
    const from = await fixOnDesk(o);
    const g1 = o.desk.live!;
    const seen = await watched(o, from, g1);
    // Given, a read taken (it will say given), then taken back before that read is back; the person presses Fix again.
    switchOn(o.desk, AX);
    holdWatchRead(o.desk);
    let g2 = -1;
    let line = "";
    const held = await whileHeld(o, o.desk, "get", async () => {
      console.log(`held read says ${heldSays(o.desk)}`);
      switchOff(o.desk, AX);
      await o.app.waitFor(FIX, { timeout: 8_000 }).catch(() => {});
      if (o.app.shows(FIX)) await o.app.press(FIX);
      g2 = o.desk.live ?? -1;
    });
    await o.app.wait(2_000);
    line = o.app.texts().find((t) => /Turn on Mewla|Drag Mewla|macOS's prompt/.test(t)) ?? "";
    const g2State = o.desk.guides.get(g2)?.state;
    console.log(`second g1=${g1} g2=${g2} seen=${JSON.stringify(seen)} held=${held} givens=${JSON.stringify(givens(o, from))} closes=${JSON.stringify(closes(o, from))} line=${line} words=${words(o)}`);
    expect({ watchRan: seen.status > 0, held, secondGuide: g2 > g1, given: givens(o, from), g2State, lineKept: line !== "" })
      .toEqual({ watchRan: true, held: true, secondGuide: true, given: [], g2State: "shown", lineKept: true });
  }, 60_000);

  test("another permission's guide while the first's read was out: the stale read ends neither, nothing is given", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { screen_recording: "off", accessibility: "off" }), mac("Lab", LAB_URL));
    const from = await fixOnDesk(o);
    const g1 = o.desk.live!;
    const firstPerm = o.desk.guides.get(g1)?.perm;
    const seen = await watched(o, from, g1);
    switchOn(o.desk, SR);
    holdWatchRead(o.desk);
    const held = await whileHeld(o, o.desk, "get", async () => {
      console.log(`held read says ${heldSays(o.desk)}`);
      switchOff(o.desk, SR);
      // Accessibility, from Settings › Privacy & access.
      await o.app.keyboard.press("mod+,");
      await o.app.waitUntil(() => o.app.window("mewla-settings").state()?.visible === true, { timeout: 10_000 }).catch(() => {});
      if (o.app.shows("id:mac-settings >> id:mac-settings-access")) await o.app.press("id:mac-settings >> id:mac-settings-access");
      await o.app.waitFor("id:mac-access-accessibility >> id:mac-access-accessibility-allow", { timeout: 8_000 }).catch(() => {});
      if (o.app.shows("id:mac-access-accessibility >> id:mac-access-accessibility-allow")) await o.app.press("id:mac-access-accessibility >> id:mac-access-accessibility-allow");
    });
    await o.app.wait(2_000);
    const live = o.desk.live === null ? null : o.desk.guides.get(o.desk.live);
    // The stale read said screen recording waits for a restart; it was taken back since. Its line must not show.
    const staleLine = o.app.texts().filter((t) => t === "Allowed in macOS. It counts once Mewla restarts.");
    console.log(`other perm first=${firstPerm} seen=${JSON.stringify(seen)} held=${held} live=${JSON.stringify(live)} givens=${JSON.stringify(givens(o, from))} staleLine=${JSON.stringify(staleLine)}`);
    expect({ firstPerm, held, given: givens(o, from), live: live && { perm: live.perm, state: live.state }, staleLine })
      .toEqual({ firstPerm: SR, held: true, given: [], live: { perm: AX, state: "shown" }, staleLine: [] });
  }, 60_000);

  test("A→B→A: a read of Desk out while the person went to Lab and back; it changes nothing, and Fix on Desk answers again", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { accessibility: "off" }), mac("Lab", LAB_URL));
    const from = await fixOnDesk(o);
    const g1 = o.desk.live!;
    const seen = await watched(o, from, g1);
    switchOn(o.desk, AX);
    holdWatchRead(o.desk);
    const held = await whileHeld(o, o.desk, "get", async () => {
      console.log(`held read says ${heldSays(o.desk)}`);
      switchOff(o.desk, AX);
      await pressDuring(o.app, await switchControl(o, "s2"), () => o.current() === "s2");
      await pressDuring(o.app, await switchControl(o, "s1"), () => o.current() === "s1");
    }, 8_000);
    await computerPage(o);
    await o.app.wait(1_500);
    const g1Closed = closes(o, from).length > 0 || o.desk.guides.get(g1)?.state !== "shown";
    const fixAgain = o.log.length;
    await o.app.waitFor(FIX, { timeout: 8_000 }).catch(() => {});
    if (o.app.shows(FIX)) await o.app.press(FIX);
    await o.app.wait(1_200);
    console.log(`A-B-A seen=${JSON.stringify(seen)} held=${held} current=${o.current()} givens=${JSON.stringify(givens(o, from))} g1=${o.desk.guides.get(g1)?.state} new=${JSON.stringify(opened(o, fixAgain))}`);
    // Whether Desk's first panel stays up after a quick A→B→A is the host's (noted, not asserted): what matters is that
    // the read taken before the switch (it says given) gives nothing.
    console.log(`A-B-A first guide ended by the switch: ${g1Closed}`);
    expect({ held, back: o.current(), given: givens(o, from), answeredAgain: opened(o, fixAgain).length })
      .toEqual({ held: true, back: "s1", given: [], answeredAgain: 1 });
  }, 60_000);
});

describe("Switching computers while a Fix is out", () => {
  for (const kind of ["host", "post"] as const) {
    test(`this Mac's late ${kind === "host" ? "guide answer" : "follow POST"} shows nothing on Lab's page${kind === "host" ? ", and the daemon is not told to follow" : ""}`, async () => {
      const o = await openMacs(mac("Desk", DESK_URL, { screen_recording: "off" }), mac("Lab", LAB_URL));
      await computerPage(o);
      await o.app.waitFor(FIX, { timeout: 10_000 });
      const from = o.log.length;
      holdNext(o.desk, kind);
      // The Fix pressed (its request is held), then the switch.
      const fixing = o.app.press(FIX);
      const leaks = new Set<string>();
      const desk = (t: string) => NOT_ALLOWED.test(t) || /Turn on Mewla|Drag Mewla|macOS's prompt/.test(t);
      const held = await whileHeld(o, o.desk, kind, async () => {
        await pressDuring(o.app, await switchControl(o, "s2"), () => o.current() === "s2");
        await onPageOf(o, labAgentUse);
      }, 6_000, () => { if (o.current() === "s2") o.app.texts().filter(desk).forEach((t) => leaks.add(t)); });
      await fixing;
      await computerPage(o);
      await o.app.wait(1_500);
      const leaked = [...leaks, ...o.app.texts().filter(desk)];
      const follows = posts(o, deskAgentUse, from).filter((b) => typeof b.follow === "string");
      console.log(`late ${kind} held=${held} current=${o.current()} follows=${JSON.stringify(follows)} words=${words(o)}`);
      expect({ held, current: o.current(), leaked, ...(kind === "host" ? { followed: follows.length } : {}) })
        .toEqual({ held: true, current: "s2", leaked: [], ...(kind === "host" ? { followed: 0 } : {}) });
    }, 60_000);
  }
});

describe("Another Mac's Fix, from this Mac's window", () => {
  test("Fix on Lab reaches Lab's daemon (open_settings there), never this Mac's guide, and says where", async () => {
    const o = await openMacs(mac("Desk", DESK_URL), mac("Lab", LAB_URL, { screen_recording: "off" }));
    await switchTo(o, "s2");
    await o.app.waitFor(FIX, { timeout: 10_000 });
    const from = o.log.length;
    await o.app.press(FIX);
    await o.app.wait(1_200);
    const lab = posts(o, labAgentUse, from);
    const line = o.app.texts().find((t) => /On Lab/.test(t)) ?? "";
    console.log(`remote fix lab=${JSON.stringify(lab)} host=${JSON.stringify(hostCalls(o, from))} line=${line}`);
    expect({ toLab: lab.filter((b) => b.fix === "open_settings").length, toDesk: posts(o, deskAgentUse, from).length, guides: opened(o, from).length, labSettings: o.lab.settings, says: line !== "" })
      .toEqual({ toLab: 1, toDesk: 0, guides: 0, labSettings: SR, says: true });
  }, 40_000);

  for (const outcome of ["answers", "fails"] as const) {
    test(`Lab's Fix ${outcome} only after the person went back to Desk: nothing of Lab shows on Desk's page`, async () => {
      const o = await openMacs(mac("Desk", DESK_URL), mac("Lab", LAB_URL, { screen_recording: "off" }));
      await switchTo(o, "s2");
      await o.app.waitFor(FIX, { timeout: 10_000 });
      if (outcome === "fails") o.lab.postFails = "open System Settings: exit status 1";
      holdNext(o.lab, "post");
      const fixing = o.app.press(FIX);
      const leaks = new Set<string>();
      const lab = (t: string) => NOT_ALLOWED.test(t) || /On Lab|exit status/.test(t);
      const held = await whileHeld(o, o.lab, "post", async () => {
        await pressDuring(o.app, await switchControl(o, "s1"), () => o.current() === "s1");
        await onPageOf(o, deskAgentUse);
      }, 6_000, () => { if (o.current() === "s1") o.app.texts().filter(lab).forEach((t) => leaks.add(t)); });
      await fixing;
      await computerPage(o);
      await o.app.wait(1_500);
      const leaked = [...leaks, ...o.app.texts().filter(lab)];
      console.log(`remote late ${outcome} held=${held} current=${o.current()} words=${words(o)}`);
      expect({ held, current: o.current(), leaked }).toEqual({ held: true, current: "s1", leaked: [] });
    }, 60_000);
  }
});

describe("What the page says and does", () => {
  test("two presses while the first is out: the first really asks the host, and only once", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { screen_recording: "off" }), mac("Lab", LAB_URL));
    await computerPage(o);
    await o.app.waitFor(FIX, { timeout: 10_000 });
    const from = o.log.length;
    holdNext(o.desk, "host");
    const first = o.app.press(FIX);
    const held = await whileHeld(o, o.desk, "host", async () => {
      // The second press while the first's answer is out (the button is busy, or the press is a second guide).
      await o.app.press(FIX).catch(() => {});
    });
    await first;
    await o.app.wait(1_200);
    expect({ held, asked: opened(o, from).length }).toEqual({ held: true, asked: 1 });
  }, 40_000);

  test("macOS lists Mewla but the person cannot see its row: the page offers a way other than its switch", async () => {
    const desk = mac("Desk", DESK_URL, { screen_recording: "off" });
    desk.unseen.screen_recording = true;
    const o = await openMacs(desk, mac("Lab", LAB_URL));
    await fixOnDesk(o);
    await o.app.wait(2_000);
    const shown = o.app.texts().filter((t) => /Turn on Mewla|Drag Mewla|can't find|cannot find|not in the list|Reset|\+ button|add it/i.test(t));
    const way = shown.some((t) => !/^Turn on Mewla in System Settings\.?$/.test(t));
    console.log(`unseen row: ${JSON.stringify(shown)} (the host panel's own help and Copy are native, not seen here)`);
    expect({ switchedOn: switchOn(o.desk, SR), way }).toEqual({ switchedOn: false, way: true });
  }, 40_000);

  test("given in System Settings by hand, not followed, waiting for Mewla's restart: before the press the page says what is left; the press leads to it in effect", async () => {
    const desk = mac("Desk", DESK_URL, { screen_recording: "off" });
    const o = await openMacs(desk, mac("Lab", LAB_URL));
    await computerPage(o);
    givenElsewhere(o.desk, SR);
    await o.app.wait(6_000);
    const before = o.app.texts().filter((t) => NOT_ALLOWED.test(t) || RESTARTING.test(t) || /restart/i.test(t));
    const saysNotAllowedBefore = before.some((t) => NOT_ALLOWED.test(t));
    let after: string[] = [];
    if (o.app.shows(FIX)) {
      await o.app.press(FIX);
      await o.app.waitUntil(() => !o.app.shows(FIX), { timeout: 12_000 }).catch(() => {});
      after = o.app.texts().filter((t) => NOT_ALLOWED.test(t) || RESTARTING.test(t) || /restart/i.test(t));
    }
    console.log(`restart before=${JSON.stringify(before)} after=${JSON.stringify(after)} state=${grant(o.desk, SR)} fixLeft=${o.app.shows(FIX)}`);
    expect({ saysNotAllowedBefore, inEffect: grant(o.desk, SR), fixLeft: o.app.shows(FIX) }).toEqual({ saysNotAllowedBefore: false, inEffect: "granted", fixLeft: false });
  }, 60_000);
});
