import { describe, expect, test } from "nsh/test";
import {
  AX, closePanel, deskAgentUse, heldSays, DESK_URL, grant, holdNext, holdWatchRead, labAgentUse, LAB_URL, mac, openMacs, panelHelp, pressDuring, quitAndOpen, SR, switchOff, switchOn,
  sleep, whileHeld, type Mac, type Macs, type Perm,
} from "./macGuide";

// Settings › Permissions' Allow and Restart Mewla on Mewla for Mac (the one Settings, for the computer in use),
// against the host's guide with ids (a guide is read by its id, closed, given) and each Mac's daemon. Every case
// presses the app; what the person does in macOS is played in macGuide.ts. A late answer is the one its request got,
// delivered after the person moved on: it must not close or end the guide in progress, must not do what the earlier
// press would have done, and must not land on another computer.

const PAGE = "id:computer-page";
const PERMS = "id:permissions";
const allowOf = (p: Perm) => `id:permissions-${p}-allow`;
const restartOf = (p: Perm) => `id:permissions-${p}-restart`;
const allowedOf = (p: Perm) => `id:permissions-${p}-state`;
const RESTART_SR = restartOf(SR);
/** The computer page's Needs fixing line naming a grant off (a grant waiting for a restart included). */
const OFF_LINE = /\b(Screen recording|Accessibility)\b.*\boff$/i;
/** Any line of a grant waiting for a restart, in any of its wordings (given, after an update, an older computer). */
const RESTARTING = /once Mewla restarts|restart Mewla|restart it to use/i;
/** A guide's line: what is left for the person in macOS. */
const GUIDE_LINE = /Turn on Mewla|add Mewla|Drag Mewla|macOS's prompt|System Settings/i;
/** The way in when Mewla's row cannot be used: adding it (the panel's drag, or Copy and +). */
const ADD_WAY = /\b(add|drag)\b[^.]*Mewla|Mewla[^.]*\b(add|drag)\b|Copy[^.]*\+/i;
/** A line that sends the person to a switch (however it is worded). */
const SWITCH_WAY = /\b(turn on|switch on|toggle|enable)\b|\bswitch\b/i;
/** Says a grant is in effect ("allowed"), as opposed to "not allowed". */
const SAYS_ALLOWED = /(?<!not )\ballowed\b/i;

const hostCalls = (o: Macs, from = 0) => o.log.slice(from).filter((s) => s.kind === "host").map((s) => s.data);
const opened = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => typeof d.permission === "string");
const statusReads = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => typeof d.guide === "number" && d.given === undefined);
const givens = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => typeof d.given === "string");
const closes = (o: Macs, from = 0) => hostCalls(o, from).filter((d) => d.permission === undefined && d.given === undefined && d.guide === undefined);
const posts = (o: Macs, url: string, from = 0) => o.log.slice(from).filter((s) => s.kind === "post" && s.url === url).map((s) => s.data);
const reads = (o: Macs, url: string, from = 0) => o.log.slice(from).filter((s) => s.kind === "get" && s.url === url).length;
const words = (o: Macs) => o.app.texts().join(" | ");

const TITLE: Record<Perm, string> = { screen_recording: "Screen recording", accessibility: "Accessibility" };
/** Where one row of the Permissions page ends: the next row's title, or the next section's. */
const ROW_ENDS = new Set(["Screen recording", "Accessibility", "Screen", "Chrome", "iPhone", "Who runs Workers here", "This Mac", "Other computers"]);
/** A grant's row on the Permissions page, as read: its line (the row's subtitle) and its control's words. */
function rowWords(o: Macs, p: Perm): string[] {
  const t = o.app.texts();
  const section = t.indexOf("What agents use");
  const start = section < 0 ? -1 : t.indexOf(TITLE[p], section);
  if (start < 0) return [];
  const out: string[] = [];
  for (let i = start + 1; i < t.length && out.length < 3 && !ROW_ENDS.has(t[i]!); i++) out.push(t[i]!);
  return out;
}
/** What a grant's row offers now: Allowed, Allow, Restart Mewla (or a step after it), or nothing (not on screen). */
const rowState = (o: Macs, p: Perm) => (o.app.shows(allowedOf(p)) ? "allowed" : o.app.shows(allowOf(p)) ? "allow" : o.app.shows(restartOf(p)) ? "restart" : "none");

async function computerPage(o: Macs): Promise<void> {
  await o.app.waitFor("id:home-cat", { timeout: 15_000 });
  await o.app.press("id:home-cat");
  await o.app.waitFor(PAGE, { timeout: 10_000 });
}

/** Settings › Permissions of the computer in use, from the computer page's Permissions row (Mewla for Mac opens it in
 * the main window, as every Settings page). */
async function permissionsPage(o: Macs): Promise<void> {
  if (o.app.shows(PERMS)) return;
  if (!o.app.shows(PAGE)) await computerPage(o);
  await o.app.waitFor("id:computer-permissions", { timeout: 10_000 });
  await o.app.press("id:computer-permissions");
  await o.app.waitFor(PERMS, { timeout: 10_000 });
}

/** Another paired computer becomes the one in use: its row on the computer page opens its page, whose Use switches (owner 12-17: one affordance on the row). */
async function switchControl(o: Macs, serverId: string): Promise<string> {
  if (!o.app.shows(PAGE)) await computerPage(o);
  await o.app.waitFor(`id:computer-${serverId}`, { timeout: 10_000 });
  await o.app.press(`id:computer-${serverId}`);
  await o.app.waitFor("id:computer-detail-switch", { timeout: 10_000 });
  return "id:computer-detail-switch";
}
async function switchTo(o: Macs, serverId: string): Promise<void> {
  await o.app.press(await switchControl(o, serverId));
  await o.app.waitUntil(() => o.current() === serverId, { timeout: 8_000 });
  await computerPage(o);
}

/** While something is held: to the Permissions page of the computer now in use, once it has read its own status there. */
async function onPageOf(o: Macs, url: string): Promise<void> {
  const from = o.log.length;
  if (!o.app.shows(PAGE)) await pressDuring(o.app, "id:home-cat", () => o.app.shows(PAGE));
  if (!o.app.shows(PERMS)) await pressDuring(o.app, "id:computer-permissions", () => o.app.shows(PERMS));
  const t0 = Date.now();
  while (!o.log.slice(from).some((s) => s.kind === "get" && s.url === url) && Date.now() - t0 < 8_000) await sleep(20);
  await sleep(200);
}

/** Allow of `p` on this Mac's Permissions (Desk in use). */
async function fixOnDesk(o: Macs, p: Perm): Promise<number> {
  await computerPage(o);
  await permissionsPage(o);
  await o.app.waitFor(allowOf(p), { timeout: 10_000 });
  const from = o.log.length;
  await o.app.press(allowOf(p));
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
    const from = await fixOnDesk(o, AX);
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
    const from = await fixOnDesk(o, AX);
    const g1 = o.desk.live!;
    const seen = await watched(o, from, g1);
    // Given, a read taken (it will say given), then taken back before that read is back; the person presses Allow again.
    switchOn(o.desk, AX);
    holdWatchRead(o.desk);
    let g2 = -1;
    let line = "";
    const held = await whileHeld(o, o.desk, "get", async () => {
      console.log(`held read says ${heldSays(o.desk)}`);
      switchOff(o.desk, AX);
      await o.app.waitFor(allowOf(AX), { timeout: 8_000 }).catch(() => {});
      if (o.app.shows(allowOf(AX))) await o.app.press(allowOf(AX));
      g2 = o.desk.live ?? -1;
    });
    await o.app.wait(2_000);
    line = rowWords(o, AX).find((t) => GUIDE_LINE.test(t)) ?? "";
    const g2State = o.desk.guides.get(g2)?.state;
    console.log(`second g1=${g1} g2=${g2} seen=${JSON.stringify(seen)} held=${held} givens=${JSON.stringify(givens(o, from))} closes=${JSON.stringify(closes(o, from))} line=${line} words=${words(o)}`);
    expect({ watchRan: seen.status > 0, held, secondGuide: g2 > g1, given: givens(o, from), g2State, lineKept: line !== "" })
      .toEqual({ watchRan: true, held: true, secondGuide: true, given: [], g2State: "shown", lineKept: true });
  }, 60_000);

  test("another permission's guide while the first's read was out: the stale read ends neither, nothing is given", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { screen_recording: "off", accessibility: "off" }), mac("Lab", LAB_URL));
    const from = await fixOnDesk(o, SR);
    const g1 = o.desk.live!;
    const firstPerm = o.desk.guides.get(g1)?.perm;
    const seen = await watched(o, from, g1);
    switchOn(o.desk, SR);
    holdWatchRead(o.desk);
    const held = await whileHeld(o, o.desk, "get", async () => {
      console.log(`held read says ${heldSays(o.desk)}`);
      switchOff(o.desk, SR);
      // Accessibility's Allow, on the same page.
      await o.app.waitFor(allowOf(AX), { timeout: 8_000 }).catch(() => {});
      if (o.app.shows(allowOf(AX))) await o.app.press(allowOf(AX));
    });
    await o.app.wait(2_000);
    const live = o.desk.live === null ? null : o.desk.guides.get(o.desk.live);
    // The stale read said screen recording waits for a restart; it was taken back since. Its line (in any wording) must not show.
    const staleLine = o.app.texts().filter((t) => RESTARTING.test(t));
    console.log(`other perm first=${firstPerm} seen=${JSON.stringify(seen)} held=${held} live=${JSON.stringify(live)} givens=${JSON.stringify(givens(o, from))} staleLine=${JSON.stringify(staleLine)} sr=${rowState(o, SR)}`);
    expect({ firstPerm, held, given: givens(o, from), live: live && { perm: live.perm, state: live.state }, staleLine, srRow: rowState(o, SR) })
      .toEqual({ firstPerm: SR, held: true, given: [], live: { perm: AX, state: "shown" }, staleLine: [], srRow: "allow" });
  }, 60_000);

  test("A→B→A: a read of Desk out while the person went to Lab and back; it changes nothing, and Allow on Desk answers again", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { accessibility: "off" }), mac("Lab", LAB_URL));
    const from = await fixOnDesk(o, AX);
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
    await permissionsPage(o);
    await o.app.waitFor(allowOf(AX), { timeout: 8_000 }).catch(() => {});
    if (o.app.shows(allowOf(AX))) await o.app.press(allowOf(AX));
    await o.app.wait(1_200);
    console.log(`A-B-A seen=${JSON.stringify(seen)} held=${held} current=${o.current()} givens=${JSON.stringify(givens(o, from))} g1=${o.desk.guides.get(g1)?.state} new=${JSON.stringify(opened(o, fixAgain))}`);
    // Whether Desk's first panel stays up after a quick A→B→A is the host's (noted, not asserted): what matters is that
    // the read taken before the switch (it says given) gives nothing.
    console.log(`A-B-A first guide ended by the switch: ${g1Closed}`);
    expect({ held, back: o.current(), given: givens(o, from), answeredAgain: opened(o, fixAgain).length })
      .toEqual({ held: true, back: "s1", given: [], answeredAgain: 1 });
  }, 60_000);
});

describe("A guide from ⌘,'s Settings › Permissions, across a switch", () => {
  test("A→B→A while its read is out: the read (it says given) gives nothing", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { accessibility: "off" }), mac("Lab", LAB_URL));
    await computerPage(o);
    const from = o.log.length;
    // The other way in: ⌘,, then Settings' Permissions.
    await o.app.keyboard.press("mod+,");
    await o.app.waitFor("id:settings-permissions", { timeout: 10_000 });
    await o.app.press("id:settings-permissions");
    await o.app.waitFor(allowOf(AX), { timeout: 8_000 });
    await o.app.press(allowOf(AX));
    await o.app.wait(1_000);
    const g1 = o.desk.live ?? -1;
    const seen = await watched(o, from, g1);
    switchOn(o.desk, AX);
    holdWatchRead(o.desk);
    let says: string[] = [];
    // From the person's first step away: Settings › Permissions reads Desk too, and its read can take the watch's place in
    // the hold, so the watch's own read may say given while the person is still there (CI, 2 runs of 5). That is right;
    // what the held read says once the person went away and came back must give nothing.
    let away = o.log.length;
    const held = await whileHeld(o, o.desk, "get", async () => {
      says = heldSays(o.desk);
      switchOff(o.desk, AX);
      // A read answered before the switch-off has said given by now; any read after it says off.
      await o.app.wait(500);
      away = o.log.length;
      await pressDuring(o.app, await switchControl(o, "s2"), () => o.current() === "s2");
      await pressDuring(o.app, await switchControl(o, "s1"), () => o.current() === "s1");
    }, 8_000);
    await o.app.wait(2_000);
    console.log(`settings A-B-A g1=${g1} seen=${JSON.stringify(seen)} held=${held} says=${says} current=${o.current()} givens=${JSON.stringify(givens(o, from))} afterAway=${JSON.stringify(givens(o, away))} g1state=${o.desk.guides.get(g1)?.state}`);
    expect({ guide: g1 > 0, watchRan: seen.status > 0 && seen.reads > 0, held, back: o.current(), given: givens(o, away) })
      .toEqual({ guide: true, watchRan: true, held: true, back: "s1", given: [] });
  }, 60_000);
});

describe("Switching computers while an Allow is out", () => {
  for (const kind of ["host", "post"] as const) {
    test(`this Mac's late ${kind === "host" ? "guide answer" : "follow POST"} shows nothing on Lab's Permissions${kind === "host" ? ", and the daemon is not told to follow" : ""}`, async () => {
      const o = await openMacs(mac("Desk", DESK_URL, { screen_recording: "off" }), mac("Lab", LAB_URL));
      await computerPage(o);
      await permissionsPage(o);
      await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
      const from = o.log.length;
      holdNext(o.desk, kind);
      // Allow pressed (its request is held), then the switch.
      const fixing = o.app.press(allowOf(SR));
      const leaks = new Set<string>();
      // Lab has every grant: anything of a grant off or waiting, or a guide's line not Lab's, is Desk's.
      const desk = () => [
        ...o.app.texts().filter((t) => OFF_LINE.test(t) || RESTARTING.test(t) || (GUIDE_LINE.test(t) && !/On Lab/.test(t))),
        ...(o.app.shows(allowOf(SR)) ? ["Allow Screen recording"] : []),
      ];
      const held = await whileHeld(o, o.desk, kind, async () => {
        await pressDuring(o.app, await switchControl(o, "s2"), () => o.current() === "s2");
        await onPageOf(o, labAgentUse);
      }, 6_000, () => { if (o.current() === "s2") desk().forEach((t) => leaks.add(t)); });
      await fixing;
      await computerPage(o);
      await o.app.wait(1_500);
      // The computer page, then Lab's Permissions opened again (one Settings in the main window: a switch leaves it).
      const onPage = desk();
      await permissionsPage(o);
      await o.app.wait(1_000);
      const leaked = [...leaks, ...onPage, ...desk()];
      const follows = posts(o, deskAgentUse, from).filter((b) => typeof b.follow === "string");
      const labPage = o.app.shows(allowedOf(SR)) && o.app.shows("text:Agents can use Lab");
      console.log(`late ${kind} held=${held} current=${o.current()} labPage=${labPage} follows=${JSON.stringify(follows)} words=${words(o)}`);
      expect({ held, current: o.current(), labPage, leaked, ...(kind === "host" ? { followed: follows.length } : {}) })
        .toEqual({ held: true, current: "s2", labPage: true, leaked: [], ...(kind === "host" ? { followed: 0 } : {}) });
    }, 60_000);
  }
});

describe("Another Mac's Allow, from this Mac's window", () => {
  test("Allow on Lab reaches Lab's daemon (open_settings there), never this Mac's guide, and says where", async () => {
    const o = await openMacs(mac("Desk", DESK_URL), mac("Lab", LAB_URL, { screen_recording: "off" }));
    await switchTo(o, "s2");
    await permissionsPage(o);
    await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
    const from = o.log.length;
    await o.app.press(allowOf(SR));
    await o.app.wait(1_200);
    const lab = posts(o, labAgentUse, from);
    const line = rowWords(o, SR).find((t) => /On Lab/.test(t)) ?? "";
    console.log(`remote fix lab=${JSON.stringify(lab)} host=${JSON.stringify(hostCalls(o, from))} line=${line}`);
    expect({ toLab: lab.filter((b) => b.fix === "open_settings" && b.permission === SR).length, toDesk: posts(o, deskAgentUse, from).length, guides: opened(o, from).length, labSettings: o.lab.settings, says: line !== "" })
      .toEqual({ toLab: 1, toDesk: 0, guides: 0, labSettings: SR, says: true });
  }, 40_000);

  for (const outcome of ["answers", "fails"] as const) {
    test(`Lab's Allow ${outcome} only after the person went back to Desk: nothing of Lab shows on Desk's Permissions`, async () => {
      // Desk has a row of its own (Accessibility), so a note or answer of Lab's has somewhere to show on Desk's page.
      const o = await openMacs(mac("Desk", DESK_URL, { accessibility: "off" }), mac("Lab", LAB_URL, { screen_recording: "off" }));
      await switchTo(o, "s2");
      await permissionsPage(o);
      await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
      if (outcome === "fails") o.lab.postFails = "open System Settings: exit status 1";
      holdNext(o.lab, "post");
      const fixing = o.app.press(allowOf(SR));
      const leaks = new Set<string>();
      // Desk has Screen recording: its row off, or a line of Lab's, is Lab's.
      const lab = () => [
        ...o.app.texts().filter((t) => /\bScreen recording\b.*\boff$/i.test(t) || /On Lab|exit status/.test(t)),
        ...(o.app.shows(allowOf(SR)) ? ["Allow Screen recording"] : []),
      ];
      const held = await whileHeld(o, o.lab, "post", async () => {
        await pressDuring(o.app, await switchControl(o, "s1"), () => o.current() === "s1");
        await onPageOf(o, deskAgentUse);
      }, 6_000, () => { if (o.current() === "s1") lab().forEach((t) => leaks.add(t)); });
      await fixing;
      await computerPage(o);
      await o.app.wait(1_500);
      // The computer page, then Desk's Permissions opened again (one Settings in the main window: a switch leaves it).
      const onPage = lab();
      await permissionsPage(o);
      await o.app.wait(1_000);
      const leaked = [...leaks, ...onPage, ...lab()];
      const deskRow = o.app.shows(allowOf(AX));
      console.log(`remote late ${outcome} held=${held} current=${o.current()} deskRow=${deskRow} words=${words(o)}`);
      expect({ held, current: o.current(), deskRow, leaked }).toEqual({ held: true, current: "s1", deskRow: true, leaked: [] });
    }, 60_000);
  }
});

describe("Away and back to the same computer while its Allow is out", () => {
  test("Lab's Allow answers only after the person went to Desk and back to Lab, where it was allowed meanwhile: the old answer does not overwrite what Lab reads now", async () => {
    const o = await openMacs(mac("Desk", DESK_URL), mac("Lab", LAB_URL, { screen_recording: "off" }));
    await switchTo(o, "s2");
    await permissionsPage(o);
    await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
    holdNext(o.lab, "post");
    const fixing = o.app.press(allowOf(SR));
    const leaks = new Set<string>();
    let readAgain = false;
    const stale = () => [
      ...o.app.texts().filter((t) => OFF_LINE.test(t) || /On Lab/.test(t)),
      ...(o.app.shows(allowOf(SR)) ? ["Allow Screen recording"] : []),
    ];
    const held = await whileHeld(o, o.lab, "post", async () => {
      await pressDuring(o.app, await switchControl(o, "s1"), () => o.current() === "s1");
      await onPageOf(o, deskAgentUse);
      // Meanwhile, on Lab, the person allowed it (in effect there).
      o.lab.rows.screen_recording = "on";
      o.lab.srLive = true;
      await pressDuring(o.app, await switchControl(o, "s2"), () => o.current() === "s2");
      await onPageOf(o, labAgentUse);
      const t0 = Date.now();
      while (!o.app.shows(allowedOf(SR)) && Date.now() - t0 < 6_000) await sleep(50);
      readAgain = o.app.shows(allowedOf(SR));
    }, 6_000, () => { if (o.current() === "s2") stale().forEach((t) => leaks.add(t)); });
    await fixing;
    const leaked = [...leaks, ...stale()];
    console.log(`away and back held=${held} readAgain=${readAgain} current=${o.current()} leaked=${JSON.stringify(leaked)} words=${words(o)}`);
    expect({ held, readAgain, current: o.current(), leaked }).toEqual({ held: true, readAgain: true, current: "s2", leaked: [] });
  }, 60_000);
});

describe("What the page says and does", () => {
  test("two presses while the first is out: the first really asks the host, and only once", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { screen_recording: "off" }), mac("Lab", LAB_URL));
    await computerPage(o);
    await permissionsPage(o);
    await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
    const from = o.log.length;
    holdNext(o.desk, "host");
    const first = o.app.press(allowOf(SR));
    const held = await whileHeld(o, o.desk, "host", async () => {
      // The second press while the first's answer is out (the button is busy, or the press is a second guide).
      await o.app.press(allowOf(SR)).catch(() => {});
    });
    await first;
    await o.app.wait(1_200);
    expect({ held, asked: opened(o, from).length }).toEqual({ held: true, asked: 1 });
  }, 40_000);

  // Found porting this file: the page's poll followed each reading (a new object every time), so every answer read again
  // at once, about 1,500 reads a second of this Mac's daemon for as long as the page was open.
  test("the page reads its computer every few seconds while open, not again on every answer", async () => {
    const o = await openMacs(mac("Desk", DESK_URL, { screen_recording: "off" }), mac("Lab", LAB_URL));
    await computerPage(o);
    await permissionsPage(o);
    await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
    const from = o.log.length;
    await o.app.wait(6_000);
    const n = reads(o, deskAgentUse, from);
    console.log(`idle reads over 6 s: ${n}`);
    expect({ some: n >= 1, few: n <= 4 }).toEqual({ some: true, few: true });
  }, 40_000);
});

/** The lines on the page that tell the person what to do in macOS (not a row's title). */
const guideLines = (o: Macs) => o.app.texts().filter((t) => GUIDE_LINE.test(t) && !OFF_LINE.test(t) && !RESTARTING.test(t));

/** Samples the page's guide lines while app time runs, until `done` holds (or `ms`). */
async function linesUntil(o: Macs, done: (lines: string[]) => boolean, ms = 8_000): Promise<{ lines: string[]; seen: string[] }> {
  const seen = new Set<string>();
  let lines: string[] = [];
  for (let t = 0; t <= ms; t += 250) {
    lines = guideLines(o);
    lines.forEach((l) => seen.add(l));
    if (done(lines)) break;
    await o.app.wait(250);
  }
  return { lines, seen: [...seen] };
}
const addWay = (lines: string[]) => lines.some((l) => ADD_WAY.test(l)) && !lines.some((l) => SWITCH_WAY.test(l));
const switchWay = (lines: string[]) => lines.some((l) => SWITCH_WAY.test(l)) && !lines.some((l) => ADD_WAY.test(l));

// R1d: where Mewla's row cannot be used, the page must name a way in (adding it), never a switch in other words. What
// the host says (`listed`, `help`) is played at the host's boundary: this shows the page follows it, not that the
// native panel's Can't find Mewla? can be pressed (native).
describe("No row to switch on: the way in", () => {
  test("macOS has no row for Mewla (listed missing): the line is the way in, never a switch", async () => {
    const desk = mac("Desk", DESK_URL, { screen_recording: "none" });
    desk.asked.screen_recording = 0; // asked long ago: no prompt again, System Settings and the panel
    const o = await openMacs(desk, mac("Lab", LAB_URL));
    const from = await fixOnDesk(o, SR);
    const { lines, seen } = await linesUntil(o, addWay, 4_000);
    console.log(`missing: answer=${JSON.stringify(opened(o, from).length && o.log.filter((s) => s.kind === "host" && typeof s.data.permission === "string").map((s) => s.answer))} lines=${JSON.stringify(lines)} seen=${JSON.stringify(seen)}`);
    expect({ asked: opened(o, from).length, addWay: addWay(lines), switchEver: seen.some((l) => SWITCH_WAY.test(l)), switchedOn: switchOn(o.desk, SR) })
      .toEqual({ asked: 1, addWay: true, switchEver: false, switchedOn: false });
  }, 40_000);

  test("macOS lists Mewla but the person cannot see it: the panel's Can't find Mewla? turns the page's line to the way in, and closing it turns it back", async () => {
    const desk = mac("Desk", DESK_URL, { screen_recording: "off" });
    desk.unseen.screen_recording = true;
    const o = await openMacs(desk, mac("Lab", LAB_URL));
    const from = await fixOnDesk(o, SR);
    const g1 = o.desk.live!;
    const seenWatch = await watched(o, from, g1);
    const start = guideLines(o);
    // The person cannot find the row and opens the panel's help (the host then says help on the guide's status).
    panelHelp(o.desk, SR, true);
    const inHelp = await linesUntil(o, addWay);
    // And closes it again: the page follows the panel back.
    panelHelp(o.desk, SR, false);
    const back = await linesUntil(o, switchWay);
    console.log(`unseen: watch=${JSON.stringify(seenWatch)} start=${JSON.stringify(start)} help=${JSON.stringify(inHelp.lines)} back=${JSON.stringify(back.lines)}`);
    expect({ watchRan: seenWatch.status > 0, settingsOpen: o.desk.settings, switchedOn: switchOn(o.desk, SR), helpAddWay: addWay(inHelp.lines), backToSwitch: switchWay(back.lines) })
      .toEqual({ watchRan: true, settingsOpen: SR, switchedOn: false, helpAddWay: true, backToSwitch: true });
  }, 40_000);
});

// R4: a grant waiting for Mewla to start again. Nothing restarts before the person's press; the press asks that
// computer's daemon exactly once (`{restart: true}`); "in effect" only from a reading that says granted after it; a
// restart that fails or changes nothing leaves a step to take.
type RestartCase = { name: string; setup: (m: Mac) => void; end: "granted" | "not_allowed" | "still_waiting" | "failed"; noAllowedBefore?: boolean };
const RESTARTS: RestartCase[] = [
  { name: "given in System Settings by hand (restart_for grant)", setup: (m) => { m.rows.screen_recording = "on"; m.srLive = false; }, end: "granted" },
  { name: "after an update, given (restart_for update)", setup: (m) => { m.updated.screen_recording = true; }, end: "granted", noAllowedBefore: true },
  { name: "after an update, not given (restart_for update)", setup: (m) => { m.rows.screen_recording = "off"; m.srLive = false; m.updated.screen_recording = true; }, end: "not_allowed", noAllowedBefore: true },
  { name: "an older computer (no restart_for)", setup: (m) => { m.rows.screen_recording = "on"; m.srLive = false; m.oldDaemon = true; }, end: "granted", noAllowedBefore: true },
  { name: "the restart fails", setup: (m) => { m.rows.screen_recording = "on"; m.srLive = false; m.restart = "fails"; }, end: "failed" },
  { name: "the restart changes nothing", setup: (m) => { m.rows.screen_recording = "on"; m.srLive = false; m.restart = "no_effect"; }, end: "still_waiting" },
];

function servedGranted(o: Macs, url: string, from: number): boolean {
  return o.log.slice(from).some((s) => s.kind === "get" && s.url === url && Array.isArray(s.answer) && (s.answer as { id: string; state: string }[]).some((p) => p.id === SR && p.state === "granted"));
}
const restartPosts = (o: Macs, url: string, from = 0) => posts(o, url, from).filter((b) => b.restart === true);
const STILL_WAITS = /still waits after Restart Mewla|still can't use|still doesn't let|didn't restart/i;

describe("A grant waiting for Mewla to start again", () => {
  for (const c of RESTARTS) {
    for (const where of c.name.startsWith("given") ? (["Desk", "Lab"] as const) : (["Desk"] as const)) {
      test(`${where}: ${c.name}`, async () => {
        const desk = mac("Desk", DESK_URL);
        const lab = mac("Lab", LAB_URL);
        const m = where === "Desk" ? desk : lab;
        const url = where === "Desk" ? deskAgentUse : labAgentUse;
        const other = where === "Desk" ? labAgentUse : deskAgentUse;
        c.setup(m);
        const o = await openMacs(desk, lab);
        if (where === "Lab") await switchTo(o, "s2");
        else await computerPage(o);
        await permissionsPage(o);
        await o.app.waitFor(RESTART_SR, { timeout: 10_000 });
        // Before the press: what the row says, and nothing asked of either daemon however long it stands.
        await o.app.wait(6_000);
        const before = rowWords(o, SR);
        const stateBefore = rowState(o, SR);
        const postsBefore = posts(o, url).length + posts(o, other).length;
        const from = o.log.length;
        await o.app.press(RESTART_SR);
        // After it: the row as it changes, until it settles. "Recovered" is the first moment the row says Allowed.
        let recoveredAt = -1;
        let grantedBeforeRecovered: boolean | null = null;
        const sawAllowedWhileWaiting: string[] = [];
        // Given in macOS all along (only Mewla's process waits): a link down while it restarts is never "not allowed".
        const givenAllAlong = c.end !== "not_allowed";
        const sawNotAllowedWhileGiven = new Set<string>();
        for (let t = 0; t < 20_000; t += 250) {
          const state = rowState(o, SR);
          if (givenAllAlong && state === "allow") sawNotAllowedWhileGiven.add(`Allow: ${rowWords(o, SR).join(" / ")}`);
          const gone = state === "allowed";
          if (gone && recoveredAt < 0) {
            recoveredAt = t;
            grantedBeforeRecovered = servedGranted(o, url, from);
          }
          if (!gone) rowWords(o, SR).filter((x) => SAYS_ALLOWED.test(x) && !RESTARTING.test(x)).forEach((x) => sawAllowedWhileWaiting.push(x));
          await o.app.wait(250);
        }
        const after = rowWords(o, SR);
        const stateAfter = rowState(o, SR);
        const notes = after.filter((x) => /exit status|didn't finish|couldn't|could not|failed/i.test(x));
        const end = recoveredAt >= 0 && stateAfter === "allowed" ? "granted"
          : stateAfter === "allow" ? "not_allowed"
          : notes.length && stateAfter === "restart" ? "failed"
          : after.some((x) => RESTARTING.test(x) || STILL_WAITS.test(x)) && stateAfter === "restart" ? "still_waiting"
          : "none";
        const postsAfter = posts(o, url, from);
        const otherAfter = posts(o, other, from);
        // Accepted and still waiting: the row's control, pressed, is a next step (a fresh read of that Mac, a fix, the
        // guide here), never the same restart again. Pressed right after a read of the page, and judged by what the press
        // itself asked by the time it resolved (the page's own polls run on). The wording of the row is not judged.
        let nextStep: { pressed: boolean; again: number; caused: string[] } | null = null;
        if (c.end === "still_waiting" && o.app.shows(RESTART_SR)) {
          const g0 = reads(o, url);
          await o.app.waitUntil(() => reads(o, url) > g0, { timeout: 7_000 }).catch(() => {});
          const at = o.log.length;
          await o.app.press(RESTART_SR);
          const caused = o.log.slice(at).filter((x) => x.url === url || x.kind === "host");
          await o.app.wait(2_000);
          const again = o.log.slice(at).filter((x) => x.url === url && x.kind === "post" && x.data.restart === true).length;
          nextStep = {
            pressed: true,
            again,
            caused: caused.map((x) => (x.kind === "host" ? "host" : `${x.kind}${x.kind === "post" ? JSON.stringify(x.data) : ""}`)),
          };
        }
        console.log(`restart ${where} ${c.name}: next=${JSON.stringify(nextStep)} notAllowedWhileGiven=${JSON.stringify([...sawNotAllowedWhileGiven])} before=${stateBefore}:${JSON.stringify(before)} postsBefore=${postsBefore} posts=${JSON.stringify(posts(o, url, from))} other=${JSON.stringify(posts(o, other, from))} recoveredAt=${recoveredAt} grantedFirst=${grantedBeforeRecovered} after=${stateAfter}:${JSON.stringify(after)} notes=${JSON.stringify(notes)} end=${end}`);
        expect({
          notAllowedBefore: stateBefore === "allow",
          allowedClaimBefore: c.noAllowedBefore ? before.some((x) => SAYS_ALLOWED.test(x)) : false,
          postsBefore,
          // One restart, the person's: none again by itself over 20 s.
          posts: postsAfter,
          other: otherAfter,
          recoveredOnlyAfterGranted: recoveredAt < 0 || grantedBeforeRecovered === true,
          allowedWhileWaiting: c.end === "granted" ? [] : sawAllowedWhileWaiting,
          notAllowedWhileGiven: [...sawNotAllowedWhileGiven],
          end,
          nextStepNotRestartAgain: nextStep === null || (nextStep.again === 0 && nextStep.caused.length > 0),
        }).toEqual({
          notAllowedBefore: false, allowedClaimBefore: false, postsBefore: 0, posts: [{ restart: true }], other: [],
          recoveredOnlyAfterGranted: true, allowedWhileWaiting: [], notAllowedWhileGiven: [], end: c.end, nextStepNotRestartAgain: true,
        });
      }, 70_000);
    }
  }

  test("Desk: two presses of its restart while the first is out: one restart, and the row shows it is under way", async () => {
    const desk = mac("Desk", DESK_URL);
    desk.rows.screen_recording = "on";
    desk.srLive = false;
    const o = await openMacs(desk, mac("Lab", LAB_URL));
    await computerPage(o);
    await permissionsPage(o);
    await o.app.waitFor(RESTART_SR, { timeout: 10_000 });
    const from = o.log.length;
    holdNext(o.desk, "post");
    const first = o.app.press(RESTART_SR);
    let busy: unknown = null;
    const held = await whileHeld(o, o.desk, "post", async () => {
      // Under way: the control says so (busy or disabled) where assistive tech reads it.
      const flat = (n: { role?: string; name?: string; busy?: boolean; disabled?: boolean; children?: unknown[] }): { name?: string; busy?: boolean; disabled?: boolean }[] =>
        [n, ...((n.children ?? []) as never[]).flatMap(flat)];
      busy = flat(o.app.accessibility() as never).filter((n) => /restart/i.test(n.name ?? "")).map((n) => ({ name: n.name, busy: n.busy, disabled: n.disabled }));
      await o.app.press(RESTART_SR).catch(() => {});
    });
    await first;
    await o.app.wait(1_500);
    const restarts = restartPosts(o, deskAgentUse, from).length;
    console.log(`double restart held=${held} restarts=${restarts} busy=${JSON.stringify(busy)}`);
    expect({ held, restarts, underWay: Array.isArray(busy) && (busy as { busy?: boolean; disabled?: boolean }[]).some((n) => n.busy || n.disabled) })
      .toEqual({ held: true, restarts: 1, underWay: true });
  }, 60_000);
});

// R4b: still waiting after Restart Mewla, each press made once the page has settled (its poll's answer drawn: the
// 350 ms wait is a control for the timing only, not what is judged). Each press is judged by what it asks, of which
// computer: exactly the one request its step means, to the computer the row is on, nothing to the other, nothing of this
// Mac's guide, no switch; a restart only from a press of Restart Mewla. The same press made in the very turn the poll's
// answer redraws the row is R4c below.
/** The Screen recording row's control after Restart Mewla, by the step it names (its label says the row's title after). */
const controlOf = (o: Macs): string => {
  try {
    const name = o.app.shows(RESTART_SR) ? ((o.app.accessibility(RESTART_SR) as { name?: string } | null)?.name ?? "") : "";
    return name.match(/Restart Mewla|Open System Settings|Check again|Try again/)?.[0] ?? "";
  } catch {
    return "";
  }
};
type Step = { control: string; desk: Record<string, unknown>[]; lab: Record<string, unknown>[]; host: number; deskReads: number; readOnPress: number; inUse: string; after: string; line: string };
async function settledPress(o: Macs, url: string): Promise<Step> {
  const g0 = reads(o, url);
  await o.app.waitUntil(() => reads(o, url) > g0, { timeout: 7_000 }).catch(() => {});
  await o.app.wait(350);
  const control = controlOf(o);
  const inUse = o.current();
  const from = o.log.length;
  await o.app.press(RESTART_SR);
  // The press's own read is out by the time it resolves; the page's polls (every 3 s here, 5 s on the computer page)
  // land later, mostly.
  const readOnPress = reads(o, url, from);
  await o.app.wait(1_500);
  return {
    control,
    desk: posts(o, deskAgentUse, from),
    lab: posts(o, labAgentUse, from),
    host: hostCalls(o, from).length,
    deskReads: reads(o, deskAgentUse, from),
    readOnPress,
    inUse: o.current() === inUse ? "same" : `${inUse}->${o.current()}`,
    after: controlOf(o),
    line: o.app.texts().find((t) => STILL_WAITS.test(t) || /Quit Mewla|turn Mewla off and on|restart Mewla\.$/i.test(t)) ?? "",
  };
}
const stillAgain = (o: Macs, timeout = 25_000) => o.app.waitUntil(() => o.app.texts().some((t) => STILL_WAITS.test(t)) && controlOf(o) !== "", { timeout }).catch(() => {});

describe("Still waiting after Restart Mewla, each press settled (R4b)", () => {
  // R4c: the press R4 makes, alone. Pressed in the very turn the page's poll answer comes back: a poll's answer that
  // rebuilt the row (its button a new view) would leave the press reaching nothing (no request, resolved at once); the
  // Permissions page keeps a row while its state is unchanged. One press: one System Settings request.
  test("Desk: still waiting, its control pressed in the turn the poll's answer redraws the row: the press is not lost", async () => {
    const desk = mac("Desk", DESK_URL);
    desk.rows.screen_recording = "on";
    desk.srLive = false;
    desk.restart = "no_effect";
    const o = await openMacs(desk, mac("Lab", LAB_URL));
    await computerPage(o);
    await permissionsPage(o);
    await o.app.waitFor(RESTART_SR, { timeout: 10_000 });
    await o.app.press(RESTART_SR);
    await stillAgain(o);
    await o.app.wait(1_000);
    const g0 = reads(o, deskAgentUse);
    await o.app.waitUntil(() => reads(o, deskAgentUse) > g0, { timeout: 7_000 });
    const control = controlOf(o);
    const from = o.log.length;
    await o.app.press(RESTART_SR);
    await o.app.wait(2_000);
    console.log(`R4c same turn: control=${control} desk=${JSON.stringify(posts(o, deskAgentUse, from))} lab=${JSON.stringify(posts(o, labAgentUse, from))} host=${hostCalls(o, from).length} after=${controlOf(o)}`);
    expect({ control, desk: posts(o, deskAgentUse, from), lab: posts(o, labAgentUse, from), host: hostCalls(o, from).length })
      .toEqual({ control: "Open System Settings", desk: [{ fix: "open_settings", permission: SR }], lab: [], host: 0 });
  }, 90_000);

  for (const names of [true, false]) {
    test(`Desk, ${names ? "a daemon that names its process (started)" : "an older daemon (no started)"}: restart, System Settings, restart, Check again, quit and open, away and back`, async () => {
      const desk = mac("Desk", DESK_URL);
      desk.rows.screen_recording = "on";
      desk.srLive = false;
      desk.restart = "no_effect";
      desk.namesProcess = names;
      const o = await openMacs(desk, mac("Lab", LAB_URL));
      await computerPage(o);
      await permissionsPage(o);
      await o.app.waitFor(RESTART_SR, { timeout: 10_000 });
      await o.app.wait(6_000);
      const idle = posts(o, deskAgentUse).length + posts(o, labAgentUse).length;
      const steps: Record<string, Step> = {};
      steps.restart = await settledPress(o, deskAgentUse);
      await stillAgain(o);
      steps.settings = await settledPress(o, deskAgentUse);
      steps.restart2 = await settledPress(o, deskAgentUse);
      await stillAgain(o);
      await o.app.wait(1_500);
      steps.check = await settledPress(o, deskAgentUse);
      quitAndOpen(desk);
      steps.checkNewProcess = await settledPress(o, deskAgentUse);
      const beforeAway = controlOf(o);
      await switchTo(o, "s2");
      await permissionsPage(o);
      await o.app.wait(1_000);
      const onLab = { deskRow: o.app.texts().some((t) => RESTARTING.test(t) || STILL_WAITS.test(t)), control: controlOf(o) };
      await switchTo(o, "s1");
      await permissionsPage(o);
      await o.app.waitFor(RESTART_SR, { timeout: 10_000 }).catch(() => {});
      await o.app.wait(1_500);
      const back = controlOf(o);
      const restartsAll = posts(o, deskAgentUse).filter((b) => b.restart === true).length;
      await o.app.wait(8_000);
      const restartsLater = posts(o, deskAgentUse).filter((b) => b.restart === true).length;
      console.log(`R4b ${names ? "started" : "old"}: idle=${idle} ${Object.entries(steps).map(([k, v]) => `${k}=${JSON.stringify(v)}`).join(" ")} beforeAway=${beforeAway} onLab=${JSON.stringify(onLab)} back=${back} restarts=${restartsAll}/${restartsLater}`);
      const only = (v: Step) => ({ control: v.control, desk: v.desk, lab: v.lab, host: v.host, inUse: v.inUse, after: v.after });
      expect({
        idle,
        restart: only(steps.restart!),
        settings: only(steps.settings!),
        restart2: only(steps.restart2!),
        check: { ...only(steps.check!), read: steps.check!.readOnPress > 0 },
        checkNewProcess: { ...only(steps.checkNewProcess!), read: steps.checkNewProcess!.readOnPress > 0 },
        onLab,
        back,
        restarts: [restartsAll, restartsLater],
      }).toEqual({
        idle: 0,
        restart: { control: "Restart Mewla", desk: [{ restart: true }], lab: [], host: 0, inUse: "same", after: "Restart Mewla" },
        settings: { control: "Open System Settings", desk: [{ fix: "open_settings", permission: SR }], lab: [], host: 0, inUse: "same", after: "Restart Mewla" },
        restart2: { control: "Restart Mewla", desk: [{ restart: true }], lab: [], host: 0, inUse: "same", after: "Restart Mewla" },
        check: { control: "Check again", desk: [], lab: [], host: 0, inUse: "same", after: "Check again", read: true },
        // A new process since (quit and opened again) and it still waits after the last round: Check again stays, never
        // another round (2d6057b1a); its line has the step after (remove Mewla from the list and add it again).
        checkNewProcess: { control: "Check again", desk: [], lab: [], host: 0, inUse: "same", after: "Check again", read: true },
        onLab: { deskRow: false, control: "" },
        // Away and back: the same process keeps what the tries left; an older daemon starts over (no switch since is gone).
        back: names ? "Check again" : "Restart Mewla",
        restarts: [2, 2],
      });
    }, 150_000);
  }

  test("Desk: a restart accepted that the same process goes on answering (started unchanged): not said restarted, Check again, never another restart by itself", async () => {
    const desk = mac("Desk", DESK_URL);
    desk.rows.screen_recording = "on";
    desk.srLive = false;
    desk.restart = "same_process";
    desk.namesProcess = true;
    const o = await openMacs(desk, mac("Lab", LAB_URL));
    await computerPage(o);
    await permissionsPage(o);
    await o.app.waitFor(RESTART_SR, { timeout: 10_000 });
    const restart = await settledPress(o, deskAgentUse);
    await o.app.waitUntil(() => controlOf(o) === "Check again", { timeout: 60_000 }).catch(() => {});
    const line = o.app.texts().find((t) => /didn't restart|restarted/i.test(t)) ?? "";
    const check = await settledPress(o, deskAgentUse);
    quitAndOpen(desk);
    const checkNew = await settledPress(o, deskAgentUse);
    console.log(`R4b same process: restart=${JSON.stringify(restart)} line=${JSON.stringify(line)} check=${JSON.stringify(check)} checkNew=${JSON.stringify(checkNew)} restarts=${posts(o, deskAgentUse).filter((b) => b.restart === true).length}`);
    expect({
      restart: { desk: restart.desk, lab: restart.lab, host: restart.host },
      saysRestarted: /(?<!didn't )restarted/i.test(line),
      saysNot: /didn't restart/i.test(line),
      check: { control: check.control, desk: check.desk, read: check.readOnPress > 0, after: check.after },
      checkNew: { control: checkNew.control, desk: checkNew.desk, after: checkNew.after },
      restarts: posts(o, deskAgentUse).filter((b) => b.restart === true).length,
    }).toEqual({
      restart: { desk: [{ restart: true }], lab: [], host: 0 },
      saysRestarted: false,
      saysNot: true,
      check: { control: "Check again", desk: [], read: true, after: "Check again" },
      // Integration (auth 61ddd16ce, PROCESS §1): the row's own reading of the new process is judged as Check again
      // would (restartedSince), so the row already offers Open System Settings when the press comes; the press asks
      // exactly that list of Desk, once. Was: Check again, then Open System Settings (a1daaf220).
      checkNew: { control: "Open System Settings", desk: [{ fix: "open_settings", permission: "screen_recording" }], after: "Restart Mewla" },
      restarts: 1,
    });
  }, 150_000);

  test("Lab: still waiting there, its Open System Settings asks Lab's daemon, nothing of Desk or this Mac's guide, no switch", async () => {
    const lab = mac("Lab", LAB_URL);
    lab.rows.screen_recording = "on";
    lab.srLive = false;
    lab.restart = "no_effect";
    lab.namesProcess = true;
    const o = await openMacs(mac("Desk", DESK_URL), lab);
    await switchTo(o, "s2");
    await permissionsPage(o);
    await o.app.waitFor(RESTART_SR, { timeout: 10_000 });
    const restart = await settledPress(o, labAgentUse);
    await stillAgain(o);
    const settings = await settledPress(o, labAgentUse);
    console.log(`R4b Lab: restart=${JSON.stringify(restart)} settings=${JSON.stringify(settings)}`);
    const only = (v: Step) => ({ control: v.control, desk: v.desk, lab: v.lab, host: v.host, inUse: v.inUse, after: v.after });
    expect({ restart: only(restart), settings: only(settings) }).toEqual({
      restart: { control: "Restart Mewla", desk: [], lab: [{ restart: true }], host: 0, inUse: "same", after: "Restart Mewla" },
      settings: { control: "Open System Settings", desk: [], lab: [{ fix: "open_settings", permission: SR }], host: 0, inUse: "same", after: "Restart Mewla" },
    });
  }, 150_000);
});

// The owner's first screenshot, by its path, with invented data at Mewla for Mac's 1280 window: this Mac on 0.4.75
// with a failed update it is already past ("Mewla 0.4.74 did not start; still on 0.4.75") and Screen recording not
// allowed, Mewla not in the list. Needs fixing says it off with Open, which opens Settings › Permissions at its row;
// its Allow asks this Mac's guide once; what it says follows what macOS did: its prompt (it listed Mewla), or System
// Settings with the panel to add Mewla (it listed nothing).
describe("The owner's first screenshot's path (this Mac, 1280)", () => {
  for (const lists of [true, false]) {
    test(`Screen recording not allowed, an old failed update; Open, then the row's Allow: ${lists ? "macOS lists Mewla and prompts" : "macOS lists nothing (System Settings without Mewla)"}`, async () => {
      const desk = mac("Desk", DESK_URL, { screen_recording: "none" });
      desk.promptLists = lists;
      desk.update = { version: "0.4.75", supported: true, error: "Mewla 0.4.74 did not start; still on 0.4.75", failed_version: "0.4.74", failed_to_start: true };
      const o = await openMacs(desk, mac("Lab", LAB_URL));
      await computerPage(o);
      await o.app.waitFor("id:fix-permissions-button", { timeout: 10_000 });
      await o.app.wait(1_500);
      const width = Math.round(o.app.layout(PAGE)?.width ?? 0);
      const rows = o.app.texts().filter((t) => OFF_LINE.test(t) || /did not start|still on 0\.4/i.test(t));
      const from = o.log.length;
      await o.app.press("id:fix-permissions-button");
      await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
      const control = o.app.shows(allowOf(SR)) ? "Allow" : "";
      await o.app.press(allowOf(SR));
      await o.app.wait(3_000);
      const calls = hostCalls(o, from).filter((d) => typeof d.permission === "string");
      const answer = o.log.slice(from).find((x) => x.kind === "host" && typeof x.data.permission === "string")?.answer as { step?: string } | undefined;
      const line = rowWords(o, SR).find((t) => GUIDE_LINE.test(t)) ?? "";
      // A follow of the grant ({follow}) is the app's registration that a grant given now counts; no fix, no restart.
      const daemonPosts = [...posts(o, deskAgentUse, from), ...posts(o, labAgentUse, from)].filter((b) => b.fix !== undefined || b.restart !== undefined);
      const staleUpdateShown = o.app.texts().some((t) => /did not start/i.test(t));
      console.log(`screenshot 1 lists=${lists}: width=${width} rows=${JSON.stringify(rows)} control=${control} calls=${JSON.stringify(calls)} answer=${JSON.stringify(answer)} line=${JSON.stringify(line)} posts=${JSON.stringify(daemonPosts)} settings=${desk.settings} dialog=${JSON.stringify(desk.dialog)} inUse=${o.current()}`);
      expect({
        width: width > 900,
        rows,
        calls,
        daemonPosts,
        step: answer?.step,
        lineWay: lists ? /prompt/i.test(line) : ADD_WAY.test(line),
        switchLine: !lists && SWITCH_WAY.test(line),
        staleUpdateShown,
        inUse: o.current(),
      }).toEqual({
        width: true,
        rows: ["Screen recording off"],
        calls: [{ permission: SR }],
        daemonPosts: [],
        step: lists ? "asked" : "add",
        lineWay: true,
        switchLine: false,
        staleUpdateShown: false,
        inUse: "s1",
      });
    }, 60_000);
  }
});

// REVIEW-WIRE 2, the lean form: a Screen Recording row of another signature (macOS's request lists nothing: decide's
// 2 s, then add). Allow, then Allow again 600 ms after its answer, inside the 3 s REPEAT of permission_flow.rs: the
// host answers asked (listed missing, no dialog). Nothing on screen says to turn on a switch that is not there, at any
// moment (sampled every 250 ms for 4 s). Fails on b36ad30d4 for about 1.5 s (core/mac/permissionGuide.ts guideLine).
test("a stale Screen Recording row: Allow, then Allow again inside 3 s of macOS's request: never a switch to turn on", async () => {
  const desk = mac("Desk", DESK_URL, { screen_recording: "none" });
  desk.promptLists = false;
  const o = await openMacs(desk, mac("Lab", LAB_URL));
  await computerPage(o);
  await permissionsPage(o);
  await o.app.waitFor(allowOf(SR), { timeout: 10_000 });
  await o.app.press(allowOf(SR));
  await o.app.wait(600);
  const from = o.log.length;
  const sinceAsk = Date.now() - (desk.asked.screen_recording ?? 0);
  await o.app.press(allowOf(SR));
  const said: string[] = [];
  for (let t = 0; t < 4_000; t += 250) {
    o.app.texts().filter((x) => /turn on Mewla|switch on Mewla|macOS's prompt/i.test(x)).forEach((x) => said.includes(x) || said.push(x));
    await o.app.wait(250);
  }
  const answers = o.log.slice(from).filter((x) => x.kind === "host" && typeof x.data.permission === "string").map((x) => x.answer);
  console.log(`stale again: sinceAsk=${sinceAsk} answers=${JSON.stringify(answers)} said=${JSON.stringify(said)} now=${JSON.stringify(rowWords(o, SR).find((x) => GUIDE_LINE.test(x)) ?? "")}`);
  expect({ again: answers.length, said }).toEqual({ again: 1, said: [] });
}, 60_000);
