import { announce, cleanup, computed, effect, lifecycle, platform, signal, Text, untracked, View } from "nsh";
import { changeAgentUse, getAgentUse, type AgentUseStatus } from "../../core/settings/computer";
import { chromeBusy } from "../../core/settings/computerModel";
import { formatFullDateTime } from "../../core/more/dates";
import { sessionLabel } from "../../core/settings/sessionActor";
import { allowComputer, listComputers, type ComputerPeer } from "../../core/settings/computerTeam";
import { listOutsideAgents, type OutsideAgents } from "../../core/settings/outsideAgents";
import { getIPhoneStatus, iphoneOffered, iphoneStateWord, type IPhoneDaemonStatus } from "../../core/settings/iphoneStatus";
import { screenRequest, type ScreenStatus } from "../../core/screen/screen";
import { restartWords } from "../../core/settings/macGrants";
import { restartTryWords } from "../../core/computer/restartFollow";
import { guideLine, remoteGuideLine } from "../../core/mac/permissionGuide";
import { failureText } from "../../core/more/daemon";
import { bounded, NoAnswer } from "../../core/motion/wait";
import type { StoredServer } from "../../core/servers";
import { unpairedPeers } from "../../core/computer/computers";
import { chromeView, grantViews, itemDone, screenState, workerSwitches, type GrantView, type PermissionItem, type WorkerSwitch } from "../../core/permissions/items";
import { Row, RowButton, Section, SwitchRow } from "../kit/kit";
import { StateLine, tile } from "../kit/RowTile";
import { connection, current, servers, switches } from "../session";
import { computerAgentUse } from "../computer/state";
import { computersView, switchName } from "../computer/computers";
import { checkAgain, openSettingsAfterRestart, restartAndFollow, restarting, triedFor } from "../computer/restartTries";
import { guidePermission, guidesHere, useGuideScope } from "../mac/permissionGuide";
import { isMacApp, isThisMac } from "../mac/local";
import { phoneAvailable, phoneStateWord } from "../phone";
import { sayYes } from "../more/settings/computers";
import { showAlert } from "../shell/alert";
import type { PageNav } from "../more/routes";
import { nav as shellNav } from "../shell/nav";

/** A line under a row: what the press left to do, or why it failed (in ink). */
type Note = { text: string; failed?: boolean };

/**
 * One computer's Permissions (DESIGN mewla-permissions-settings-1214 §2.2): the one switch, what agents use there
 * (macOS's grants, Chrome, the iPhone), who runs Workers there (each other computer's yes, outside agents), what this
 * device may do there (see its screen, Phone use), then the other computers. Every Allow, Restart Mewla and switch of
 * a permission lives here only; elsewhere a line and Open lands on its row (`item`), and once that row is done the
 * page calls `onDone`.
 *
 * It reads this computer alone, while it is shown (never the others': no totals across computers). The computer in
 * use answers through the reading the rest of the app shares (`computerAgentUse`), kept in step.
 */
export function ComputerPermissions(props: { server: StoredServer; item?: PermissionItem; nav: PageNav; onDone?: (item: PermissionItem) => void }) {
  const server = props.server;
  const isCurrent = () => current()?.id === server.id;
  const thisMac = isThisMac(server);
  const where = server.name ? switchName(server) : "the computer";
  const status = signal<AgentUseStatus | null>(untracked(() => (isCurrent() ? computerAgentUse() : null)));
  const peers = signal<ComputerPeer[] | null>(null);
  const outside = signal<OutsideAgents | null>(null);
  const iphone = signal<IPhoneDaemonStatus | null>(null);
  const screen = signal<ScreenStatus | null>(null);
  const notes = signal<Record<string, Note>>({});
  const busy = signal("");
  const scope = useGuideScope();
  // This page, for this computer, while it is still paired: nothing a press answers late is written after.
  const alive = () => scope.alive && untracked(servers).some((s) => s.id === server.id);

  const note = (key: string, text: string, failed = false) => {
    if (alive()) notes.set({ ...untracked(notes), [key]: { text, failed } });
  };
  const apply = (next: AgentUseStatus) => {
    if (!alive()) return;
    status.set(next);
    if (untracked(isCurrent)) computerAgentUse.set(next);
  };

  const read = () => void getAgentUse(server).then(apply).catch(() => {});
  const readPeers = () => listComputers(server).then((list) => alive() && peers.set(list)).catch(() => {});
  const readRest = () => {
    void readPeers();
    void getIPhoneStatus(server).then((next) => alive() && iphone.set(next)).catch(() => alive() && iphone.set(null));
    void screenRequest(server).then((next) => alive() && screen.set(next)).catch(() => alive() && screen.set(null));
    if (untracked(isCurrent)) void listOutsideAgents(server).then((next) => alive() && outside.set(next)).catch(() => {});
  };

  // macOS gives no event for a grant: read again every 3 s while the page is in front (every second while Mewla adds
  // its extension to Chrome), and once each time the app comes back (from System Settings).
  // While Mewla adds its extension it drives Chrome in front of this window: read every second whatever is in front, so
  // the row shows the moment it is done, or why it did not finish (the owner's Mac, 11-26).
  // A boolean the effect follows, not the reading: each reading is a new object, and an effect reading `status` read
  // again at once on every answer (a read loop with no pause).
  const following = computed(() => chromeBusy(status()));
  effect(() => {
    if (isCurrent() && connection() !== "connected") return;
    if (lifecycle() !== "active" && !following()) return;
    untracked(() => {
      read();
      readRest();
    });
    const timer = setInterval(read, following() ? 1_000 : 3_000);
    cleanup(() => clearInterval(timer));
  });

  async function act(key: string, work: () => Promise<void>): Promise<void> {
    if (untracked(busy)) return;
    busy.set(key);
    note(key, "");
    try {
      await bounded(work());
    } catch (error) {
      note(key, error instanceof NoAnswer ? `${server.name || "The computer"} didn't answer` : failureText(error, "That didn't finish"), true);
    } finally {
      busy.set("");
    }
  }

  // ── the jump's row: done here, the page goes back ──
  const workers = (): WorkerSwitch[] => workerSwitches(peers() ?? [], servers(), server.daemonId);
  let seenOff = false;
  let doneOnce = false;
  effect(() => {
    const item = props.item;
    if (!item || doneOnce) return;
    const s = status();
    if (!s && !item.startsWith("computer:") && item !== "see_screen") return;
    const done = itemDone(item, { status: s, workers: peers() ? workers() : undefined, seeScreen: screen()?.approved });
    untracked(() => {
      if (!done) seenOff = true;
      else if (seenOff) {
        doneOnce = true;
        props.onDone?.(item);
      }
    });
  });

  // ── macOS's grants ──
  const grantNote = (view: GrantView): Note | null => {
    if (view.row === "allowed") return null;
    const own = notes()[view.id];
    if (own?.text) return own;
    const tried = view.row === "restart" ? triedFor(server, view.id, status()) : null;
    if (tried) return { text: restartTryWords(tried, { thisMac, name: where, permission: view.title }).line, failed: tried.end === "failed" };
    return view.row === "restart" ? { text: restartWords(view.grant) } : null;
  };

  function allow(view: GrantView): void {
    const id = view.id;
    void act(id, async () => {
      // This Mac in use: its host guides (macOS's own prompt first, else System Settings with the panel to drag Mewla in).
      if (untracked(isCurrent) && guidesHere(server, id)) {
        const guided = await guidePermission(server, id, {
          scope,
          onLine: (line) => note(id, line),
          onGiven: (given) => {
            apply(given);
            note(id, "");
            announce(`${view.title} allowed`);
          },
        });
        if (!guided.current) return;
        apply(guided.status);
        const waits = guided.status.computer?.permissions?.some((grant) => grant.id === id && grant.state === "restart");
        note(id, guideLine(guided.answer, id) || (waits ? "macOS counts it already. Quit Mewla and open it again." : ""));
        return;
      }
      // Another computer (or this Mac's own daemon while another is in use): its daemon opens the list of the one pressed.
      apply(await changeAgentUse(server, { fix: "open_settings", permission: id }));
      note(id, remoteGuideLine(where));
    });
  }

  function restart(view: GrantView): void {
    const id = view.id;
    if (untracked(busy) || untracked(restarting).includes(server.id)) return;
    busy.set(id);
    note(id, "Restarting Mewla…");
    // Followed while this computer is paired and nothing switched since, whether or not this page is still open: a
    // Permissions page opened again for it then finds its button waiting and joins, never a second restart.
    const at = untracked(switches);
    const followed = () => untracked(switches) === at && untracked(servers).some((s) => s.id === server.id);
    void restartAndFollow(server, id, followed, () => note(id, `Mewla is back. Reading ${view.title}…`)).then((result) => {
      if (!alive()) return;
      if (result.end === "stale") {
        note(id, "");
        return read();
      }
      if (result.status) apply(result.status);
      else read();
      note(id, result.end === "changed" && result.back ? `Mewla restarted, and macOS doesn't count ${view.title} for it.` : "");
      if (result.end === "in_effect") announce(`${view.title} in effect`);
    }).finally(() => busy.set(""));
  }

  /** After a Restart Mewla that did not put it in effect: the step its words name, never the same press again. */
  function next(view: GrantView): void {
    const tried = triedFor(server, view.id, untracked(status));
    const step = tried ? restartTryWords(tried, { thisMac, name: where, permission: view.title }).next : "restart";
    if (step === "settings") return void act(view.id, async () => apply(await openSettingsAfterRestart(server, view.id, alive)));
    if (step === "check") return void act(view.id, async () => apply(await checkAgain(server, view.id, alive)));
    restart(view);
  }

  const GrantRow = (p: { view: GrantView }) => {
    const v = p.view;
    const tried = () => (v.row === "restart" ? triedFor(server, v.id, status()) : null);
    const label = () => {
      const t = tried();
      return t ? restartTryWords(t, { thisMac, name: where, permission: v.title }).button : "Restart Mewla";
    };
    return (
      <View testID={`permissions-${v.id}`} class={props.item === v.id ? "bg-accent" : ""}>
        <Row lead={tile(v.id === "accessibility" ? "keyboard" : "desktop")} title={v.title}
          subtitle={grantNote(v)?.text || undefined} subtitleTone={grantNote(v)?.failed ? "error" : undefined}
          trailing={<>
            <If when={v.row === "allowed"}><StateLine testID={`permissions-${v.id}-state`} tone="ok" label="Allowed" /></If>
            <If when={v.row === "allow"}><RowButton testID={`permissions-${v.id}-allow`} label="Allow" accessibilityLabel={`Allow ${v.title}`} busy={busy() === v.id} disabled={Boolean(busy())} onPress={() => allow(v)} /></If>
            <If when={v.row === "restart"}><RowButton testID={`permissions-${v.id}-restart`} label={label()} accessibilityLabel={`${label()}: ${v.title}`}
              busy={busy() === v.id || restarting().includes(server.id)} disabled={Boolean(busy())} onPress={() => next(v)} /></If>
          </>} />
      </View>
    );
  };

  // ── Chrome ──
  const chrome = () => chromeView(status());
  const fixChrome = () => {
    const access = untracked(chrome);
    if (access?.kind !== "action") return;
    void act("chrome", async () => {
      const after = await changeAgentUse(server, { fix: access.fix });
      apply(after);
      // A Mac with Accessibility adds it by itself; elsewhere the person loads the folder.
      if (access.fix === "install_extension" && after.browser.state === "no_extension") note("chrome", `Load the Mewla folder in Chrome on ${where}: Developer mode, then Load unpacked.`);
    });
  };

  // ── other computers running Workers here ──
  async function turnWorker(row: WorkerSwitch, on: boolean): Promise<void> {
    if (on) {
      const answer = await showAlert({
        title: `Let ${row.name} use ${server.name || "this computer"}?`,
        description: `${row.name} can then start Workers, read files and run commands on ${server.name || "this computer"}, as you. Not the other way round.`,
        actions: [{ id: "cancel", label: "Not now", role: "cancel" }, { id: "yes", label: "Yes" }],
      });
      if (answer.action !== "yes") return;
    }
    await act(`computer:${row.daemonId}`, async () => {
      const other = row.serverId ? untracked(servers).find((s) => s.id === row.serverId) : undefined;
      // Paired with this app too: the yes introduces the two when neither dials the other yet.
      if (on && other) await sayYes(other, server);
      else await allowComputer(server, row.daemonId, !on);
      await readPeers();
    });
  }

  // ── this device ──
  const device = isMacApp() ? "This Mac" : platform.os === "web" ? "This browser" : "This phone";
  const seeScreen = () => {
    const s = screen();
    return s && s.supported && !s.local && !s.disabled ? s : null;
  };
  const askScreen = () => void act("see_screen", async () => {
    note("see_screen", `Choose Allow on ${where}.`);
    const next = await screenRequest(server, { action: "enable" });
    if (alive()) screen.set(next);
    note("see_screen", "");
  });
  const phoneRow = () => platform.os === "android" && isCurrent() && phoneAvailable();

  const outsideWord = () => {
    const o = outside();
    if (!o) return undefined;
    if (o.pending.length) return `${o.pending.length} waiting`;
    return o.agents.length ? String(o.agents.length) : "None";
  };

  const others = () => servers().filter((s) => s.id !== server.id);
  const via = () => (isCurrent() ? unpairedPeers(computersView(), servers()) : []);
  const rowNote = (key: string) => <If when={notes()[key]?.text}><View class="px-4 pb-3"><Text testID={`permissions-${key.replace(/:.*/, "")}-note`} class={`text-sub ${notes()[key]?.failed ? "text-destructive" : "text-muted-foreground"}`} android={{ accessibilityLiveRegion: "polite" }}>{notes()[key]!.text}</Text></View></If>;

  return (
    <View testID="permissions">
      <Section>
        <View class={props.item === "agents" ? "bg-accent" : ""}>
          <SwitchRow testID="permissions-agents" title={`Agents can use ${thisMac ? "this Mac" : server.name || "this computer"}`} checked={status()?.enabled ?? true}
            disabled={!status() || Boolean(busy())} busy={busy() === "agents"}
            onChange={(enabled) => void act("agents", async () => apply(await changeAgentUse(server, { enabled })))} />
        </View>
        {rowNote("agents")}
      </Section>

      <If when={grantViews(status()).length || chrome() || screenState(status(), where) || iphoneOffered(iphone())}>
        <Section title="What agents use">
          <Each of={grantViews(status())} key={(view: GrantView) => `${view.id}|${view.row}`}>{(view: () => GrantView) => <GrantRow view={view()} />}</Each>
          <If when={screenState(status(), where)}>{(words) => <Row testID="permissions-screen-state" lead={tile("desktop")} title="Screen" value={words()} />}</If>
          <If when={chrome()}>{(access) => (
            <View testID="permissions-chrome" class={props.item === "chrome" ? "bg-accent" : ""}>
              <Row lead={{ kind: "mark", mark: "chrome" }} title="Chrome" subtitle={access().kind === "action" ? (access() as { reason?: string }).reason : undefined} subtitleTone="error"
                trailing={<If when={access().kind === "action"} else={<StateLine testID="permissions-chrome-state" tone={access().kind === "on" ? "ok" : "off"} label={access().label} />}>
                  <RowButton testID="permissions-chrome-fix" label={access().label} accessibilityLabel={`${access().label} for Chrome`} busy={busy() === "chrome"} disabled={Boolean(busy())} onPress={fixChrome} />
                </If>} />
              {rowNote("chrome")}
            </View>
          )}</If>
          <If when={isCurrent() && iphoneOffered(iphone())}><Row testID="permissions-iphone" lead={tile("phone")} title="iPhone" value={iphoneStateWord(iphone())} chevron onPress={() => props.nav.push({ name: "settings-iphone" })} /></If>
        </Section>
      </If>

      <If when={workers().length || (isCurrent() && outside())}>
        <Section title="Who runs Workers here">
          <Each of={workers()} key={(row: WorkerSwitch) => row.daemonId}>{(row: () => WorkerSwitch) => (
            <View class={props.item === `computer:${row().daemonId}` ? "bg-accent" : ""}>
              <SwitchRow testID={`permissions-computer-${row().daemonId.slice(0, 12)}`} lead={tile("desktop")} title={row().name} checked={row().allowed}
                subtitle={row().allowed && sessionLabel(row().allowedBy) ? `Allowed by ${sessionLabel(row().allowedBy)}${row().allowedAt ? ` ${formatFullDateTime(row().allowedAt!)}` : ""}` : undefined}
                accessibilityLabel={`${row().name} runs Workers on ${server.name || "this computer"}`}
                disabled={Boolean(busy())} busy={busy() === `computer:${row().daemonId}`} onChange={(on) => void turnWorker(row(), on)} />
              {rowNote(`computer:${row().daemonId}`)}
            </View>
          )}</Each>
          <If when={isCurrent() && outside()}><Row testID="permissions-outside-agents" lead={tile("brain")} title="Outside agents" value={outsideWord()} chevron onPress={() => props.nav.push({ name: "settings-agents" })} /></If>
        </Section>
      </If>

      <If when={seeScreen() || phoneRow()}>
        <Section title={device}>
          <If when={seeScreen()}>{(s) => (
            <View testID="permissions-see-screen" class={props.item === "see_screen" ? "bg-accent" : ""}>
              <Row lead={tile("eye")} title="See the screen"
                trailing={<If when={s().approved} else={<RowButton testID="permissions-see-screen-ask" label={`Ask on ${server.name || "it"}`} busy={busy() === "see_screen"} disabled={Boolean(busy())} onPress={askScreen} />}>
                  <StateLine testID="permissions-see-screen-state" tone="ok" label="Allowed" />
                </If>} />
              {rowNote("see_screen")}
            </View>
          )}</If>
          <If when={phoneRow()}><Row testID="permissions-phone-use" lead={tile("phone")} title="Phone use" value={phoneStateWord()} chevron onPress={() => props.nav.push({ name: "settings-phone" })} /></If>
        </Section>
      </If>

      <If when={others().length || via().length}>
        <Section title="Other computers">
          <Each of={others()} key={(s: StoredServer) => s.id}>{(s: () => StoredServer) => (
            <Row testID={`permissions-other-${s().id}`} lead={tile("desktop")} title={s().name || s().url} chevron onPress={() => props.nav.push({ name: "settings-permissions", id: s().id })} />
          )}</Each>
          <Each of={via()} key={(peer) => peer.daemonId!}>{(peer) => (
            <Row testID={`permissions-via-${peer().daemonId!.slice(0, 12)}`} lead={tile("desktop")} title={peer().name} subtitle={`Through ${server.name || "this computer"}`}
              trailing={<RowButton label="Pair" accessibilityLabel={`Pair ${peer().name} with this app`} onPress={() => shellNav.push({ name: "pair" })} />} />
          )}</Each>
        </Section>
      </If>
    </View>
  );
}
