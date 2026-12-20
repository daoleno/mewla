import { dense, density } from "../kit/density";
import { announce, cleanup, effect, Image, lifecycle, platform, signal, Text, untracked, View } from "nsh";
import { Button, Input } from "nsh/base";
import { fixButtonKind, type FixRow } from "../../core/computer/needsFixing";
import { failureText } from "../../core/more/daemon";
import { setServerAutoConnect, type StoredServer } from "../../core/servers";
import { getOrCreateLocalDeviceIdentity } from "../../core/auth";
import { phonesAndBrowsers, removedDevices, type DeviceRow, type EarlierPairing, type RemovedRow } from "../../core/mac/thisMac";
import { openAddBrowser } from "../enrollment/state";
import { forgetRemovedDevice, installDaemonUpdate, listPairedDevices, renameDevice, restoreDevice, revokeDevice, type PairedDevice } from "../../core/settings/computer";
import { platform as appPlatform } from "../../core/platform";
import { showAlert } from "../shell/alert";
import { computerProblemsMayChange } from "../../core/settings/computerModel";
import { connectionTone, fixRowLead, fixRowTone } from "../../core/computer/colour";
import { color } from "../kit/colors";
import { Icon, type IconName } from "../kit/Icon";
import { Notice, Page, PillButton, Row, RowButton, Section } from "../kit/kit";
import { stateTextColor, tile } from "../kit/RowTile";
import { followFriends, friendsEnabled, unread } from "../more/friends/state";
import { flowState } from "../more/extensions/plugins";
import type { MorePage, PageNav } from "../more/routes";
import type { Route } from "../shell/routes";
import { checks, currentPathMark, forgetConnectionIssue, probeComputers, removedNotice, statusWord, waitingWith } from "../more/settings/computers";
import { computersView, computerTwins, otherState, when } from "./computers";
import { peerOf, unpairedPeers } from "../../core/computer/computers";
import { serverKey } from "../../core/computer/reach";
import { computerWorkRows } from "../../core/computer/computerWork";
import { openComputer, workersOn } from "./ComputerDetail";
import { sessionWorkOf } from "./sessionWorks";
import { systemLead } from "./SystemMark";
import { pet } from "../pets/pets";
import { tray } from "../tray/state";
import { connection, current, resumeConnection, servers, shownConnection, switches, switchTo, transportPath, workers } from "../session";
import { settleOnComputer, type OnComputer } from "../../core/computer/onComputer";
import { goHome, nav } from "../shell/nav";
import { wide } from "../shell/layout";
import { isMacApp, isThisMac, joinLocalDaemon, localProblem, thisMacChosen, thisMacName } from "../mac/local";
import { thisMacComputerWords, thisMacSays, waitingComputers } from "../../core/mac/thisMac";
import { openPairPhone } from "../mac/PairPhone";
import { appUpdateWaiting } from "../update/update";
import { computerAgentUse, computerOptionalUpdate, computerUpdate, fixRows, readComputer } from "./state";
import { offCount } from "../../core/permissions/items";
import { openPermissions } from "../permissions/jump";

export { catNeedsYou } from "./state";

/** The header block's connection line (SPEC §1.3: the computer page says the connection in its header). */
const WORDS = { connected: "Connected", connecting: "Connecting…", waiting: "Offline", idle: "Not connected" } as const;

/**
 * The rare places, each with its value (SPEC §11 Computer page row) where the phone already knows it: Extensions'
 * connected accounts once listed, Friends' unread. Screen, Stats and Resources would each need a request of their own.
 */
const RARE: { title: string; icon: IconName; route: MorePage | Route; lab?: boolean; value?: () => string | undefined }[] = [
  { title: "Calendar", icon: "calendar", route: { name: "calendar" }, value: () => (tray().todayCount > 0 ? String(tray().todayCount) : undefined) },
  { title: "Screen", icon: "desktop", route: { name: "screen" } },
  { title: "Extensions", icon: "plugins", route: { name: "extensions" }, value: () => (flowState().loaded && flowState().accounts.length ? String(flowState().accounts.length) : undefined) },
  { title: "Stats", icon: "stats", route: { name: "stats" } },
  { title: "Resources", icon: "resources", route: { name: "resources" } },
  { title: "Friends", icon: "people", route: { name: "friends" }, lab: true, value: () => (unread() > 0 ? `${unread()} new` : undefined) },
];

/** Friends is asked about once, the first time the computer page shows (not at every start). */
let followingFriends = false;

/** What a long press on the connection line revealed (how the phone reaches the computer), for a few seconds. */
const pathDetail = signal("");
let pathTimer: ReturnType<typeof setTimeout> | null = null;

function showPathDetail(detail: string): void {
  pathDetail.set(detail);
  announce(detail);
  if (pathTimer) clearTimeout(pathTimer);
  pathTimer = setTimeout(() => pathDetail.set(""), 4_000);
}

/** "2 working · 1 needs you": the Work Brain runs on a computer, as its row says it; empty when none runs. */
function workWords(key: string, reach: "current" | "other"): string {
  const rows = computerWorkRows(workersOn(workers(), { key, reach: reach === "current" ? "current" : "via" }), sessionWorkOf);
  return [rows.needs.length ? `${rows.needs.length} need${rows.needs.length === 1 ? "s" : ""} you` : "", rows.working.length ? `${rows.working.length} working` : ""].filter(Boolean).join(" · ");
}

/** "Connected · 18 ms" while the phone has measured the way there, else "Connected · LAN" (how it reaches it), else the word. */
function connectionTail(): string {
  if (connection() !== "connected") return "";
  const rtt = transportPath()?.rttMs;
  if (rtt !== null && rtt !== undefined && Number.isFinite(rtt) && rtt > 0) return `${Math.round(rtt)} ms`;
  return currentPathMark()?.label ?? "";
}

/** "This Mac · Mewla 0.5.0" for this Mac's own daemon while connected (DESIGN-MAC.md §2.4); else empty. */
function thisMacWords(): string {
  if (!isThisMac(current()) || shownConnection() !== "connected") return "";
  const version = computerUpdate()?.version;
  return version ? `This Mac · Mewla ${version}` : "This Mac";
}

/** Where the pairings the person said are not one device are kept, per computer (`apart`, core/mac/thisMac). */
const APART_KEY = (server: StoredServer) => `mewla:v1:devices-apart:${server.daemonPublicKey || server.id}`;

/** A revoke the person just made, for a moment still undoable (its pairings, newest first; the daemon holds them two minutes). */
const UNDO_MS = 15_000;
const revoked = signal<{ ids: string[]; name: string } | null>(null);
let revokedTimer: ReturnType<typeof setTimeout> | null = null;

/**
 * The current computer's phones and apps, read when the page shows it and its connection is up: one row a device, its
 * old pairings folded in (owner 12-17). `apart` and `together` are the fold's undo, kept on this app; `remove` forgets
 * an old pairing. Rename and Revoke act on every pairing a row stands for; a Session's removal is cleared from the list.
 */
function useDevices() {
  const listed = signal<PairedDevice[]>([]);
  const ownId = signal("");
  const apart = signal<ReadonlySet<string>>(new Set());
  const removed = signal<RemovedRow[]>([]);
  const failed = signal("");
  const read = (server: StoredServer) =>
    Promise.all([listPairedDevices(server), getOrCreateLocalDeviceIdentity(), appPlatform().storage.getItem(APART_KEY(server)).catch(() => null)])
      .then(([list, identity, kept]) => {
        if (untracked(current)?.id !== server.id) return;
        listed.set(list.devices);
        ownId.set(identity.deviceId);
        try {
          apart.set(new Set(kept ? (JSON.parse(kept) as string[]) : []));
        } catch {
          apart.set(new Set());
        }
        removed.set(removedDevices(list.removed, new Date()));
      })
      .catch(() => {});
  let shownFor = "";
  effect(() => {
    const server = current();
    if (!server || connection() !== "connected") return (listed.set([]), removed.set([]));
    // Another computer's list is not this one's: a revoke's Undo and a half-typed name go with it.
    if (shownFor && shownFor !== server.id) (revoked.set(null), renaming.set(null), failed.set(""));
    shownFor = server.id;
    void read(server);
  });
  const keep = (next: Set<string>) => {
    apart.set(next);
    const server = untracked(current);
    if (server) void appPlatform().storage.setItem(APART_KEY(server), JSON.stringify([...next])).catch(() => {});
  };
  /** Runs `work` for the current computer, then reads the list again; a failure is said under the Section's rows. */
  const onServer = async (work: (server: StoredServer) => Promise<boolean>, because: string): Promise<boolean> => {
    const server = untracked(current);
    if (!server) return false;
    failed.set("");
    const ok = await work(server).catch(() => false);
    if (untracked(current)?.id !== server.id) return false;
    if (!ok) failed.set(because);
    await read(server);
    return ok;
  };
  const forgetUndo = () => {
    if (revokedTimer) clearTimeout(revokedTimer);
    revokedTimer = null;
    revoked.set(null);
  };
  return {
    rows: () => phonesAndBrowsers(listed(), ownId(), new Date(), apart()),
    removed,
    failed,
    /** "Show apart": its older pairings are rows of their own. */
    showApart: (row: DeviceRow) => keep(new Set([...untracked(apart), ...row.earlier.map((old) => old.id)])),
    /** "Show as one": the fold again, for this row and what it had been folded into. */
    showAsOne: (row: DeviceRow) => keep(new Set([...untracked(apart)].filter((id) => id !== row.id && !row.earlier.some((old) => old.id === id)))),
    /** Forgets an old pairing on this Mac, after the person's yes; the list is read again. */
    remove: async (row: DeviceRow, old: EarlierPairing): Promise<void> => {
      const server = untracked(current);
      if (!server) return;
      const { action } = await showAlert({
        title: `Remove the earlier pairing of ${row.name}?`,
        description: `${old.words}. ${row.name} itself stays paired.`,
        actions: [{ id: "cancel", label: "Cancel", role: "cancel" }, { id: "remove", label: "Remove", role: "destructive" }],
      });
      if (action !== "remove") return;
      await revokeDevice(server, old.id).catch(() => false);
      await read(server);
    },
    /** Names the device as typed (every pairing of its row, so the fold keeps holding); whether the computer took it. */
    rename: (row: DeviceRow, typed: string): Promise<boolean> =>
      onServer(async (server) => (await Promise.all(row.ids.map((id) => renameDevice(server, id, typed)))).every(Boolean), "Couldn't rename it"),
    /** After the person's yes the device loses access at once; for a moment its row says so, with Undo. */
    revoke: async (row: DeviceRow): Promise<void> => {
      const { action } = await showAlert({
        title: `Revoke ${row.name}?`,
        actions: [{ id: "cancel", label: "Cancel", role: "cancel" }, { id: "revoke", label: "Revoke", role: "destructive" }],
      });
      if (action !== "revoke") return;
      forgetUndo();
      const done = await onServer(async (server) => (await Promise.all(row.ids.map((id) => revokeDevice(server, id)))).every(Boolean), "Couldn't revoke it");
      if (!done) return;
      revoked.set({ ids: row.ids, name: row.name });
      revokedTimer = setTimeout(forgetUndo, UNDO_MS);
    },
    /** Undo of the revoke: the computer trusts those pairings again. */
    undo: async (): Promise<void> => {
      const last = untracked(revoked);
      if (!last) return;
      forgetUndo();
      await onServer(async (server) => (await Promise.all(last.ids.map((id) => restoreDevice(server, id)))).every(Boolean), "Couldn't undo it");
    },
    /** Takes the rows of devices Sessions removed off the list. Its audit trail on the computer stays whole. */
    clear: async (rows: readonly RemovedRow[]): Promise<void> => {
      const gone = new Set(rows.map((row) => row.id));
      removed.set(untracked(removed).filter((row) => !gone.has(row.id)));
      await onServer(async (server) => (await Promise.all([...gone].map((id) => forgetRemovedDevice(server, id)))).every(Boolean), "Couldn't clear them");
    },
  };
}

/** A phone or browser a Session removed: its name, who removed it, when. */
function RemovedLine(props: { row: RemovedRow }) {
  return (
    <Row testID={`removed-${props.row.id}`} lead={tile("link")} title={props.row.name} subtitle={props.row.detail} subtitleOneLine value={props.row.seen}
      accessibilityLabel={[props.row.name, props.row.detail, props.row.seen].filter(Boolean).join(", ")} />
  );
}

/** One Clear for the removed rows above it: only the list forgets them. */
function ClearRemoved(props: { rows: RemovedRow[]; devices: ReturnType<typeof useDevices> }) {
  return (
    <If when={props.rows.length}>
      <Row testID="devices-clear-removed" title={props.rows.length > 1 ? `Clear ${props.rows.length} removed` : "Clear removed"} accessibilityLabel={`Clear ${props.rows.length} removed ${props.rows.length > 1 ? "devices" : "device"} from this list`}
        trailing={<Icon name="close" size={18} tone="faint" />} onPress={() => void props.devices.clear(props.rows)} />
    </If>
  );
}

/** Whether the current computer's Earlier devices are open, kept while the app runs. */
const earlier = signal(false);

/** Which device rows are open, by id, kept while the app runs. */
const openDevices = signal<ReadonlySet<string>>(new Set());

/** The device row being renamed (its id) and the name as typed. */
const renaming = signal<string | null>(null);
const draft = signal("");

/**
 * One device paired with this computer (owner 12-17): its glyph, its name and when it was last active, quiet at the right;
 * a line under the name only to tell two of one name apart, or that a Session paired it. Pressed, it opens what it is,
 * where and when it was paired and last seen, the older pairings folded into it (each one's Remove), and its moves:
 * Rename in place, Revoke (after a yes, with Undo), and the fold's undo.
 */
function DeviceLine(props: { row: DeviceRow; devices: ReturnType<typeof useDevices> }) {
  const row = () => props.row;
  const open = () => openDevices().has(row().id);
  const toggle = () => {
    const next = new Set(openDevices());
    if (next.has(row().id)) next.delete(row().id);
    else next.add(row().id);
    openDevices.set(next);
  };
  const line = dense({ phone: "text-sub", window: "text-mac-sub" });
  const editing = () => renaming() === row().id;
  const save = () => {
    const typed = draft().trim();
    if (!typed || typed === row().name) return renaming.set(null);
    renaming.set(null);
    void props.devices.rename(row(), typed);
  };
  return (
    <Row testID={`device-${row().id}`} lead={row().icon === "desktop" ? systemLead("darwin", undefined, "desktop") : tile(row().icon)} title={row().name} subtitle={[row().twin, row().by].filter(Boolean).join(" · ") || undefined} subtitleOneLine
      value={row().seen} expanded={open()} onPress={toggle}
      accessibilityLabel={[row().name, row().twin, row().by, row().seen ? `last active ${row().seen}` : ""].filter(Boolean).join(", ")}
      below={<If when={open()}>
        <View testID={`device-${row().id}-detail`} class="mt-1.5 gap-1.5">
          <If when={row().kind}><Text class={`${line} text-muted-foreground`}>{row().kind}</Text></If>
          <If when={row().paired}><Text class={`${line} text-muted-foreground`}>{row().paired}</Text></If>
          <If when={row().lastSeen}><Text testID={`device-${row().id}-last-seen`} class={`${line} text-muted-foreground`}>{row().lastSeen}</Text></If>
          <Each of={row().earlier} key={(old) => old.id}>{(old) => (
            <View class="flex-row items-center gap-3">
              <Text class={`min-w-0 flex-1 ${line} text-muted-foreground line-clamp-1`}>{`Earlier pairing · ${old().words}`}</Text>
              <RowButton testID={`device-${old().id}-remove`} label="Remove" accessibilityLabel={`Remove the earlier pairing of ${row().name}`} onPress={() => void props.devices.remove(row(), old())} />
            </View>
          )}</Each>
          <If when={editing()} else={
            <View class="flex-row flex-wrap items-center gap-2">
              <RowButton testID={`device-${row().id}-rename`} label="Rename" accessibilityLabel={`Rename ${row().name}`} onPress={() => (draft.set(""), renaming.set(row().id))} />
              <RowButton testID={`device-${row().id}-revoke`} label="Revoke" accessibilityLabel={`Revoke ${row().name}`} onPress={() => void props.devices.revoke(row())} />
              <If when={row().earlier.length || row().apart}>
                <If when={row().apart} else={<RowButton testID={`device-${row().id}-apart`} label="Show apart" accessibilityLabel={`Show ${row().name}'s earlier pairings apart`} onPress={() => props.devices.showApart(row())} />}>
                  <RowButton testID={`device-${row().id}-together`} label="Show as one" accessibilityLabel={`Show ${row().name} as one device again`} onPress={() => props.devices.showAsOne(row())} />
                </If>
              </If>
            </View>
          }>
            <View class="gap-2">
              <Input testID={`device-${row().id}-name`} value={draft()} placeholder={row().name} accessibilityLabel={`Name of ${row().name}`} autoFocus maxLength={48} onChange={({ value }) => draft.set(value)} onSubmit={save}
                class="rounded-xl border border-border bg-background px-3.5 py-2 text-body" />
              <View class="flex-row gap-2">
                <RowButton testID={`device-${row().id}-name-save`} label="Save" accessibilityLabel={`Save the name of ${row().name}`} disabled={!draft().trim()} onPress={save} />
                <RowButton testID={`device-${row().id}-name-cancel`} label="Cancel" onPress={() => renaming.set(null)} />
              </View>
            </View>
          </If>
        </View>
      </If>} />
  );
}

/**
 * The header block (SPEC §11 Computer page): the 72 pt cat beside the name at display 32/700, the connection line under
 * it. In Mewla for Mac's window (owner 12-17) the name is a title, 20/700 beside 14 rows, not a display headline, and the
 * block starts where the rows' glyphs and the group labels do: one left edge for the page.
 */
function CatHeader(props: { nav: PageNav }) {
  const mark = () => currentPathMark();
  const type = dense({
    phone: { box: "gap-1 pt-2", name: "text-display font-bold tracking-display", line: "text-sub" },
    window: { box: "gap-1 px-[14px] pt-3 pb-1", name: "text-title font-bold", line: "text-mac-row" },
  });
  return (
    <View class={type.box}>
      <View class="flex-row items-center gap-3">
        {/* The cat does not move here: its portrait, sitting (SPEC §5), not the nap the idle header shows. This Mac on
            the wide layout has none: the left pane's cat is the screen's (DESIGN-MAC.md §2.3). */}
        <If when={!(isThisMac(current()) && wide())}><Image testID="computer-cat" src={pet().art.portrait} accessibilityElementsHidden style={{ width: 72, height: 72 }} /></If>
        <View class="min-w-0 flex-1 gap-0.5">
          <Button testID="computer-details" accessibilityLabel={`${current()?.name ?? "This computer"}, details`} onPress={() => current() && props.nav.push({ name: "settings-computer", id: current()!.id })}
            class="self-stretch active:opacity-70">
            <Text role="header" class={`${type.name} line-clamp-1`}>{current()?.name || current()?.url || "Computer"}</Text>
          </Button>
          <View testID="computer-connection" class="flex-row items-center gap-2" onLongPress={mark() ? () => showPathDetail(mark()!.detail) : undefined}
            accessible accessibilityLabel={[WORDS[shownConnection()], connectionTail()].filter(Boolean).join(", ")}>
            {/* Connected is green; this computer offline is red with its word, since work stops (SPEC §10.4); else a soft ring. */}
            <If when={connectionTone(shownConnection()) === "off"} else={<View testID="computer-connection-dot" class="size-2 rounded-full" style={{ backgroundColor: color(connectionTone(shownConnection()) === "ok" ? "ok" : "seal") }} />}><View testID="computer-connection-dot" class="size-2 rounded-full border-2 border-muted-foreground" /></If>
            {/* One space each side of the dot: "Connected · LAN", the row's gap is only the status dot's. */}
            <View class="min-w-0 shrink flex-row">
              <Text class={type.line} style={{ color: color(stateTextColor(connectionTone(shownConnection()))) }}>{thisMacWords() || WORDS[shownConnection()]}</Text>
              <If when={connectionTail() && !thisMacWords()}><Text testID="computer-path" class={`min-w-0 shrink ${type.line} text-muted-foreground line-clamp-1`}>{` · ${connectionTail()}`}</Text></If>
            </View>
          </View>
        </View>
      </View>
      <If when={pathDetail()}><Text testID="computer-path-detail" class="text-sub text-muted-foreground">{pathDetail()}</Text></If>
    </View>
  );
}

/**
 * The cat's page (soft-final SPEC §3.6): this computer (its name opens its details, its
 * connection), what needs fixing there and its one fix, the other computers (one tap switches,
 * ⓘ opens details), Pair a computer, the rare places, then Settings.
 */
export function ComputerPage(props: {
  nav: PageNav;
  /** "Claude is not installed" › Switch: the Brain host sheet, which belongs to Brain's menu. */
  onSwitchExecutor: () => void;
}) {
  const busy = signal("");
  const notes = signal<Record<string, string>>({});
  // Mewla for Mac's window: Needs fixing reads like the page's other groups (w-mac), its title in ink and its button
  // the quiet one; the phone keeps its coloured state words (SPEC §10.4).
  const macGroups = density() === "window";
  const note = (key: string, text: string) => notes.set({ ...notes(), [key]: text });
  // A row's button: on the Mac the row's own control (44 rows, as Privacy & access's Allow); the phone's pill elsewhere.
  // On a phone-width page a long word ("Open System Settings", "Restart Mewla") goes under the row's words, so the
  // permission's name and what it stops keep the row's width (integration: 390 px with a long computer name).
  // The row as it stands now (`row()`): a reading every 5 s gives the same row anew, kept in place by its key, so a
  // press that lands as one arrives acts on the row as it is then, never on a button already replaced (REVIEW-3fe96a989:
  // the press went to a button the reading had just rebuilt, and nothing was asked).
  // Its identity: the computer, the row, and for the permission row the permission it names. The same while only a
  // reading or a Brain snapshot came (the row and its button stay); another computer or permission is a row anew.
  const rowKey = (row: FixRow) => `${untracked(current)?.id ?? ""}|${row.key}`;
  const under = (row: FixRow) => !macGroups && !wide() && (row.button?.length ?? 0) > 6;
  const button = (row: () => FixRow) => (
    <If when={macGroups} else={<PillButton testID={`fix-${row().key}-button`} title={row().button!} small kind={row().key === "update-optional" ? "ghost" : fixButtonKind(fixRows())}
      busy={busy() === row().key} disabled={Boolean(busy())} onPress={() => fix(row())} />}>
      <RowButton testID={`fix-${row().key}-button`} label={row().button!} busy={busy() === row().key} disabled={Boolean(busy())} onPress={() => fix(row())} />
    </If>
  );

  if (!followingFriends) {
    followingFriends = true;
    followFriends();
  }

  // Each computer is asked again whenever this page is shown again: back from a page above it,
  // the app back in front, or a computer added or removed.
  const depth = untracked(() => {
    const routes = props.nav.routes?.() ?? [];
    const at = routes.findIndex((route) => route.name === "computer");
    return at >= 0 ? at + 1 : routes.length;
  });
  let shownAs = "";
  effect(() => {
    const top = (props.nav.routes?.().length ?? depth) === depth;
    const key = `${top && lifecycle() === "active"}|${servers().map((s) => `${s.id}@${s.url}`).join(",")}`;
    untracked(() => {
      if (key === shownAs) return;
      shownAs = key;
      if (!key.startsWith("true|")) return;
      void probeComputers();
      if (connection() === "connected") readComputer();
    });
  });

  // While what it shows can change (an update installing, a fix under way), read again.
  let timer: ReturnType<typeof setInterval> | null = null;
  effect(() => {
    if (timer) clearInterval(timer);
    timer = null;
    const changing = connection() === "connected" && (computerUpdate()?.updating || computerProblemsMayChange(computerAgentUse()));
    if (changing) timer = setInterval(readComputer, computerUpdate()?.updating ? 3_000 : 5_000);
  });
  cleanup(() => timer && clearInterval(timer));
  // The computer a press was for, as it stands now (a switch away and back counts: core/computer/onComputer).
  const here = (): OnComputer | null => {
    const server = untracked(current);
    return server ? { id: server.id, switches: untracked(switches) } : null;
  };
  /** A row's fix: `work` asks the computer; its answer is applied, or its failure said under the row, only if this is
   * still that computer with no switch since: never written to what another computer shows. */
  async function act<T>(key: string, work: () => Promise<T>, apply: (value: T) => void): Promise<void> {
    const at = here();
    if (busy() || !at) return;
    busy.set(key);
    note(key, "");
    try {
      await settleOnComputer(at, here, work, apply, (error) => note(key, failureText(error, "That didn't finish")));
    } finally {
      busy.set("");
    }
  }

  function fix(row: FixRow): void {
    const server = current();
    const action = row.action;
    if (!server || !action) return;
    switch (action.kind) {
      case "retry":
        void setServerAutoConnect(server.id, true);
        forgetConnectionIssue();
        return resumeConnection();
      case "pair":
        return nav.push({ name: "pair" });
      case "switch_executor":
        return props.onSwitchExecutor();
      case "update":
        return void act(row.key, () => installDaemonUpdate(server), (next) => computerUpdate.set({ ...next, updating: true }));
      case "permissions":
        // What agents may use is Settings › Permissions' (on the Mac, its Settings window), at the first that is off.
        return openPermissions({ item: action.item });
    }
  }

  const others = () => servers().filter((s) => s.id !== current()?.id);
  // On This Mac, computers waiting for the person's yes come first ("1 waiting"); else what is off.
  const permissionsValue = () => {
    const waiting = isThisMac(current()) ? waitingComputers(computersView()?.computers ?? []) : 0;
    return waiting ? `${waiting} waiting` : offCount(computerAgentUse());
  };
  const devices = useDevices();
  const earlierCount = () => devices.rows().filter((row) => !row.recent).length + devices.removed().filter((row) => !row.recent).length;
  const optional = computerOptionalUpdate;
  const updateRow = (): FixRow | null => (optional() ? { key: "update-optional", title: `Update available · ${optional()}`, button: "Update", action: { kind: "update" }, blocking: false } : null);

  return (
    // The header block is the page's own title: the name joins Back in the capsule once it has scrolled away.
    <Page title={current()?.name || current()?.url || "Computer"} display hero={<CatHeader nav={props.nav} />} testID="computer-page">
      <If when={removedNotice()}><Notice testID="removed-notice" tone="failed" title={removedNotice()!.title} detail={removedNotice()!.detail} action="OK" onAction={() => removedNotice.set(null)} /></If>

      <If when={fixRows().length || updateRow()}><Section title="Needs fixing" testID="needs-fixing">
          <Each of={[...fixRows(), ...(updateRow() ? [updateRow()!] : [])]} key={rowKey}>{(row: () => FixRow) => (
            <View>
              <Row
                testID={`fix-${row().key}`}
                lead={fixRowLead(row())}
                title={row().title}
                subtitle={row().detail}
                titleTone={macGroups ? undefined : fixRowTone(row())}
                trailing={<If when={row().button && row().action && !under(row())}>{button(row)}</If>}
                below={<If when={row().button && row().action && under(row())}><View class="mt-2 flex-row">{button(row)}</View></If>}
              />
              <If when={notes()[row().key]}><View class="px-4 pb-3"><Text testID={`fix-${row().key}-note`} class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{notes()[row().key]}</Text></View></If>
            </View>
          )}</Each>
        </Section></If>

      {/* The computer's phones and apps (DESIGN-MAC.md §2.4, owner 12-17; 12-20: on every platform, for the current
          computer, edited in place): one row each, Pair beside the title on the Mac; the computers are their own group
          below. Devices not active this week fold under Earlier, never hidden. What a Session removed is listed too, with
          one Clear. */}
      <If when={isThisMac(current()) || devices.rows().length || devices.removed().length || revoked()}><Section title="Phones and apps" detail={<If when={isThisMac(current())}><PairButton testID="pair-phone-row" label="Pair a phone or browser" onPress={openPairPhone} /></If>} testID="this-mac-devices">
          <If when={revoked()}>{(gone) => (
            <Row testID="device-revoked" lead={tile("link")} title={`Revoked ${gone().name}`}
              trailing={<RowButton testID="device-revoked-undo" label="Undo" accessibilityLabel={`Undo revoking ${gone().name}`} onPress={() => void devices.undo()} />} />
          )}</If>
          <Each of={devices.rows().filter((row) => row.recent)} key={(row) => row.id}>{(row) => <DeviceLine row={row()} devices={devices} />}</Each>
          <Each of={devices.removed().filter((row) => row.recent)} key={(row) => `${row.id}:${row.seen}`}>{(row) => <RemovedLine row={row()} />}</Each>
          <ClearRemoved rows={devices.removed().filter((row) => row.recent)} devices={devices} />
          <If when={earlierCount()}>
            <Row testID="devices-earlier" title="Earlier" value={String(earlierCount())} expanded={earlier()} accessibilityLabel={`Earlier, ${earlierCount()}`}
              trailing={<Icon name={earlier() ? "chevron-up" : "chevron-down"} size={18} tone="faint" />} onPress={() => earlier.set(!earlier())} />
            <If when={earlier()}>
              <Each of={devices.rows().filter((row) => !row.recent)} key={(row) => row.id}>{(row) => <DeviceLine row={row()} devices={devices} />}</Each>
              <Each of={devices.removed().filter((row) => !row.recent)} key={(row) => `${row.id}:${row.seen}`}>{(row) => <RemovedLine row={row()} />}</Each>
              <ClearRemoved rows={devices.removed().filter((row) => !row.recent)} devices={devices} />
            </If>
          </If>
          <If when={devices.failed()}><View class="px-4 pb-3"><Text testID="devices-failed" class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{devices.failed()}</Text></View></If>
        </Section></If>

      {/* Every computer is one row that opens its own page (ComputerDetail), however this app reaches it: one
          affordance (owner 12-17: Use beside a chevron was two for one thing); Use is on its page. Opening a page never
          switches. */}
      <Section title="Computers" detail={<PairButton testID="pair-another" label="Pair a computer" onPress={() => nav.push({ name: "pair" })} />} testID="computers">
        <If when={current() && !isThisMac(current())}><Row
            testID={`computer-${current()!.id}`}
            lead={systemLead(computersView()?.system?.os, computersView()?.system?.distro, "desktop")}
            title={current()!.name || current()!.url}
            subtitle={[computerTwins()[serverKey(current()!)], statusWord(current()!), workWords(serverKey(current()!), "current")].filter(Boolean).join(" · ")}
            subtitleOneLine
            accessibilityLabel={[current()!.name || current()!.url, "in use", statusWord(current()!)].filter(Boolean).join(", ")}
            accessibilityHint="Opens its page"
            chevron
            onPress={() => openComputer(serverKey(current()!))}
          /></If>
        {/* Mewla for Mac: This Mac is always a row, also before its entry exists, in its own words (owner 11-23). */}
        <If when={isMacApp() && !isThisMac(current()) && !servers().some(isThisMac)}><Row
            testID="computer-this-mac"
            lead={systemLead("darwin", undefined, "desktop")}
            title={thisMacName()}
            subtitle={thisMacSays({ problem: localProblem(), state: { entry: "none" }, words: "" })}
            onPress={() => {
              thisMacChosen.set(true);
              void joinLocalDaemon();
            }}
          /></If>
        {others().map((server) => {
          const own = () => {
            const base = otherState(server);
            // Paired with this phone, not yet working with the current computer: the person's yes is missing.
            const now = current();
            return now && waitingWith(now).some((other) => other.id === server.id) ? { ...base, word: "Paired · waiting for your yes" } : base;
          };
          // On This Mac: which way it works with this Mac, from this Mac's own entry for it.
          const together = () => (isThisMac(current()) ? thisMacComputerWords(peerOf(computersView(), server)) : { words: "", waiting: false });
          const state = () => (isThisMac(server) ? { ...own(), word: thisMacSays({ problem: localProblem(), state: { entry: "other", check: checks()[server.id]?.state }, words: own().word }) } : own());
          const words = () => [computerTwins()[serverKey(server)], together().waiting ? "" : state().word, together().words, workWords(serverKey(server), "other")].filter(Boolean).join(" · ");
          // Offline or not answering, it still opens its page: its words say so, the row is not dimmed like a disabled one.
          return (
            <View>
              <Row
                testID={`computer-${server.id}`}
                lead={isThisMac(server) ? systemLead("darwin", undefined, "desktop") : systemLead(peerOf(computersView(), server)?.os, peerOf(computersView(), server)?.distro, "desktop")}
                title={server.name || server.url}
                subtitle={words() || undefined}
                accessibilityLabel={[server.name || server.url, words()].filter(Boolean).join(", ")}
                accessibilityHint="Opens its page"
                onPress={() => openComputer(serverKey(server))}
                chevron
                trailing={
                  <View class="flex-row items-center gap-2">
                    <If when={state().needsYou}><View testID={`computer-${server.id}-dot`} class="size-2.5 rounded-full bg-seal" /></If>
                    <If when={together().waiting && server.daemonId}><RowButton testID={`computer-${server.id}-open`} label="Open" accessibilityLabel={`Open Permissions: let ${server.name || "it"} run Workers here`} onPress={() => openPermissions({ item: `computer:${server.daemonId!.toLowerCase()}` })} /></If>
                  </View>
                }
              />
            </View>
          );
        })}
        {/* The computers the current one uses that this app is not paired with: the same row, its page seen from here. */}
        <Each of={unpairedPeers(computersView(), servers())} key={(peer) => peer.daemonId!}>{(peer) => {
          // On This Mac its own entry says which way they work together; elsewhere it is reached through the current one.
          const together = () => (isThisMac(current()) ? thisMacComputerWords(peer()) : { words: "", waiting: false });
          const via = () => (isThisMac(current()) ? together().words : `Through ${current()?.name || "this computer"}`);
          const word = () => [peer().online ? "Online" : peer().lastSeen ? `Offline · last seen ${when(peer().lastSeen!)}` : "Offline", workWords(peer().daemonId!, "other")].filter(Boolean).join(" · ");
          const line = () => [computerTwins()[peer().daemonId!], via(), word()].filter(Boolean).join(" · ");
          return (
            <View>
              <Row testID={`peer-${peer().daemonId}`} lead={systemLead(peer().os, peer().distro, "desktop")} title={peer().name} subtitle={line()} chevron
                accessibilityLabel={[peer().name, line()].join(", ")} accessibilityHint="Opens its page" onPress={() => openComputer(peer().daemonId!)}
                trailing={<If when={together().waiting}><RowButton testID={`peer-${peer().daemonId}-open`} label="Open" accessibilityLabel={`Open Permissions: let ${peer().name} run Workers here`} onPress={() => openPermissions({ item: `computer:${peer().daemonId}` })} /></If>} />
            </View>
          );
        }}</Each>
      </Section>

      <Section>
        {/* Friends is a phone Lab: v0.3.1's web app had none. */}
        {RARE.filter((place) => !place.lab || (platform.os !== "web" && friendsEnabled())).map((place) => (
          <Row testID={`computer-${place.route.name}`} lead={tile(place.icon)} title={place.title} value={place.value?.()} chevron onPress={() => nav.push(place.route as Route)} />
        ))}
      </Section>

      <Section>
        {/* A browser can ask to pair only while this is open (security report 12-20); the sheet takes its code. */}
        <Row testID="computer-add-browser" lead={tile("add")} title="Add a browser" chevron onPress={openAddBrowser} />
        {/* Every permission of this computer, in one place (Settings › Permissions): how many are off. */}
        <Row testID="computer-permissions" lead={tile("shield-check")} title="Permissions" value={permissionsValue()} chevron onPress={() => openPermissions()} />
        {/* This app's update waits there: the same ink dot as the cat's, until it is installed. */}
        <Row testID="computer-settings" lead={tile("settings")} title="Settings" accessibilityLabel={appUpdateWaiting() ? "Settings, Update available" : "Settings"} chevron onPress={() => props.nav.push({ name: "settings" })}
          trailing={<If when={appUpdateWaiting()}><View testID="computer-settings-update" class="size-2.5 rounded-full bg-primary" /></If>} />
      </Section>
      <View class="h-6" />
    </Page>
  );
}

/**
 * A group's Pair, beside its title (owner 12-17: bold text did not read as a button): a small filled capsule, + and
 * "Pair", on the card colour so it stands off the canvas the title sits on, the row buttons' size and weight.
 */
function PairButton(props: { testID: string; label: string; onPress: () => void }) {
  const size = dense({ phone: { box: "h-8 px-3", text: "text-sub", icon: 16 }, window: { box: "h-[26px] px-2.5", text: "text-mac-row", icon: 14 } });
  return (
    <Button testID={props.testID} accessibilityLabel={props.label} onPress={props.onPress} hitSlop={8}
      class={`${size.box} flex-row items-center gap-1 rounded-full bg-card active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
      <Icon name="add" size={size.icon} tone="ink" />
      <Text class={`${size.text} font-semibold`}>Pair</Text>
    </Button>
  );
}
