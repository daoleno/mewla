import { cleanup, computed, effect, platform, Scroll, signal, Text, untracked, View, type JSX } from "nsh";
import { Button, Menu, MenuItem } from "nsh/base";
import { displayIssue, inputIssue, type DisplayIssue } from "../../../core/screen/displayIssue";
import { displayRoute } from "../../../core/screen/displayRoute";
import { backDisplay, closeLeftPage, frontDisplay, haltDisplay, listDisplays, resumeDisplay, type AgentDisplay } from "../../../core/screen/screen";
import { hostLabel, pickStageAgent, stageAgents, type StageAgent } from "../../../core/screen/stage";
import type { StoredServer } from "../../../core/storedServerContract";
import { workers } from "../../session";
import { agentDisplays, heardDisplays } from "../../screenfloat/agentDisplays";
import { EmptyState, Notice, Spinner } from "../../kit/kit";
import { Icon } from "../../kit/Icon";
import { inFront } from "../../kit/inFront";
import { GuardedSheet as Sheet } from "../../shell/AppSheet";
import { wide } from "../../shell/layout";
import { HoldToSwitch } from "../../computer/Switcher";
import { canShowFullSize, modifiersFor, needsSoftKeyboard, RemoteSession, RemoteView } from "./RemoteView";

/** How often the stage reads the computer's displays again, so an agent that starts or ends shows up. */
const REFRESH_MS = 4_000;
/** A view lost before its picture showed, without a reason, tries again this many times, this long apart (and longer). */
const UNOPENED_RETRIES = 2;
const UNOPENED_RETRY_MS = 600;
const ITEM = "min-h-[48px] justify-center rounded-xl px-4 py-2.5 hover:bg-accent active:bg-accent focus:bg-accent disabled:opacity-40";

/**
 * Screen's stage for agents' displays (a Linux computer's, a Mac's agent windows): one agent at a time, full
 * bleed, one live view. The chip (tabs on a wide window) switches agents. The person and the agent share the
 * display: taps and keys reach it at once, the agent is told and carries on, and its display takes this view's
 * shape while the view lasts. Leaving the page or a switch of computer closes the view, which puts the display back.
 * The app going to the background pauses it: nothing streams, the last picture stays, and the computer keeps the
 * display's layout a while, so coming back shows the page at once and goes live without laying it out again.
 */
export interface Stage {
  /** The computer's displays, null until the first read. */
  displays: () => AgentDisplay[] | null;
  agents: () => StageAgent[];
  current: () => StageAgent | null;
  session: () => RemoteSession | null;
  reason: () => string;
  issue: () => DisplayIssue | null;
  typing: () => boolean;
  setTyping: (on: boolean) => void;
  switcher: () => boolean;
  setSwitcher: (on: boolean) => void;
  busy: () => boolean;
  checking: () => boolean;
  /** The page's host while its window is laid out for this view. */
  host: () => string;
  live: () => boolean;
  pick: (id: string) => void;
  stop: () => void;
  resume: () => void;
  /** Closes a page left for the person: they are done with it. */
  close: () => void;
  /** An agent's window can be brought onto the computer's own screen (a Mac). */
  canFront: () => boolean;
  /** Brings the agent's window onto the computer's own screen, in front, for the person at it. */
  front: () => void;
  /** Puts the window on the computer's screen back on the agent's display. */
  back: () => void;
  check: () => void;
}

/**
 * The stage's state, for the page that shows it: `active` while the page shows agents' displays. `focus` is the
 * Worker asked for (a Work card, the float's Open).
 */
export function createStage(opts: { server: () => StoredServer | null; active: () => boolean; focus?: string; standby?: () => boolean; /** Shows and leaves again and again (the full view over a chat): it begins with what is known, and the page keeps the view's shape a while after. */ over?: boolean }): Stage {
  const displays = signal<AgentDisplay[] | null>(opts.over ? untracked(agentDisplays) : null);
  const reason = signal("");
  const issue = signal<DisplayIssue | null>(null);
  const checking = signal(false);
  const picked = signal<string | null>(null);
  const session = signal<RemoteSession | null>(null);
  const typing = signal(false);
  const switcher = signal(false);
  const busy = signal(false);
  const canFront = signal(false);
  let shown: string | null = null;
  let serverId = "";
  /** The agent the person chose on each computer, for coming back to it. */
  const chosen = new Map<string, string | null>();
  let gone = false;

  const names = (id: string) => workers().find((w) => w.id === id)?.name;
  const agents = computed(() => stageAgents(displays() ?? [], names), {
    equals: (a, b) => a.length === b.length && a.every((row, i) => JSON.stringify(row) === JSON.stringify(b[i])),
  });
  const currentId = computed(() => {
    const asked = picked() ?? opts.focus;
    // Opened on one agent's screen (`over`), it is that one's to its end: never another's in its place.
    const id = opts.over && asked ? (agents().find((agent) => agent.id === asked)?.id ?? null) : pickStageAgent(agents(), asked, shown);
    shown = id;
    return id;
  });
  const current = computed(() => agents().find((agent) => agent.id === currentId()) ?? null, { equals: (a, b) => JSON.stringify(a) === JSON.stringify(b) });

  const fail = (failure: unknown) => {
    const server = untracked(opts.server);
    if (!gone && server) issue.set(displayIssue(failure, server.name || "this computer"));
  };
  const read = async () => {
    const server = untracked(opts.server);
    if (!server) return;
    try {
      const list = await listDisplays(server);
      if (gone || untracked(opts.server)?.id !== server.id) return;
      displays.set(list.displays);
      // The same list the floating screen and the Work cards read: one model of the computer's displays.
      heardDisplays(list);
      reason.set(list.reason ?? "");
      canFront.set(!!list.canFront);
      issue.set(null);
    } catch (failure) {
      if (gone || untracked(opts.server)?.id !== server.id) return;
      // A first read that fails still ends the wait: what is known is nothing.
      if (untracked(displays) === null) displays.set([]);
      fail(failure);
    }
  };

  // A new computer: nothing of the last one's stays.
  effect(() => {
    const id = opts.server()?.id ?? "";
    untracked(() => {
      if (id === serverId) return;
      chosen.set(serverId, picked());
      const first = !serverId;
      serverId = id;
      if (!first || !opts.over) displays.set(null);
      picked.set(chosen.get(id) ?? null);
      shown = null;
      issue.set(null);
    });
  });
  // Reads while the stage shows and the app is in front.
  effect(() => {
    if (!opts.active() || !inFront() || !opts.server()) return;
    void read();
    const timer = setInterval(() => void read(), REFRESH_MS);
    return () => clearInterval(timer);
  });

  // One view: the agent shown, while the stage shows. Another agent, another computer or leaving the stage closes
  // it; the computer puts the display back as the view's socket closes. The app going to the background pauses it
  // (its picture stays, nothing streams) and coming back connects the same view again: the owner's 12-13 "it dies
  // when Mewla is not in front, and reconnects when I come back" was a black page and a spinner for a whole new view.
  let bound = "";
  let wasFront = true;
  effect(() => {
    const id = currentId();
    const server = opts.server();
    const front = inFront();
    const idle = opts.standby?.() === true;
    const on = opts.active() || (idle && id === opts.focus);
    untracked(() => {
      const back = front && !wasFront;
      wasFront = front;
      const key = on && id && server ? `${server.id}|${id}` : "";
      if (key !== bound) {
        bound = key;
        session()?.disconnect("stage");
        typing.set(false);
        if (!key || !server || !id) {
          session.set(null);
          return;
        }
        // The view lays the agent's display out in its own shape, a phone's or a desktop's pane, as a Mac lays its own
        // screen out for a phone (12-07: a desktop showed a Mac agent's 800x500 window as a short strip between black bands).
        const next = new RemoteSession(server, { route: displayRoute(id), align: "center", reflow: true });
        session.set(next);
        if (front) {
          if (idle) next.prepare();
          else next.connect();
        }
        return;
      }
      const current = session();
      if (!current) return;
      if (idle) return current.park();
      if (front && current.idle) return current.reveal();
      if (!front) {
        typing.set(false);
        current.pause();
      } else if (back && !current.connected) current.connect(); // a view lost before it went away tries again too
    });
  });
  // A view whose socket drops before its picture shows, with no word from the computer, tries again by itself (twice):
  // a socket can drop as it opens, and the stage's one view had no way back but Reconnect in its menu (11-30, a Dev
  // app's view of an agent display, twice).
  let retriedFor: RemoteSession | null = null;
  let retries = 0;
  effect(() => {
    const s = session();
    const phase = s?.phase();
    untracked(() => {
      if (!s) return;
      if (s !== retriedFor) {
        retriedFor = s;
        retries = 0;
      }
      if (s.idle || phase !== "lost" || s.wentLive || s.reason() !== null || retries >= UNOPENED_RETRIES || !inFront()) return;
      retries += 1;
      setTimeout(() => {
        if (!gone && !s.idle && untracked(session) === s && untracked(s.phase) === "lost" && inFront()) s.connect();
      }, UNOPENED_RETRY_MS * retries);
    });
  });
  cleanup(() => {
    gone = true;
    if (opts.over) untracked(session)?.leave();
    else untracked(session)?.disconnect("left");
  });

  const run = async (action: () => Promise<unknown>) => {
    if (untracked(busy)) return;
    busy.set(true);
    try {
      await action();
      await read();
    } catch (failure) {
      fail(failure);
    } finally {
      busy.set(false);
    }
  };
  return {
    displays,
    agents,
    current,
    session,
    reason,
    issue,
    typing,
    setTyping: (on) => typing.set(on),
    switcher,
    setSwitcher: (on) => switcher.set(on),
    busy,
    checking,
    host: () => (session()?.reflow().on ? hostLabel(session()!.reflow().host) : ""),
    live: () => session()?.phase() === "live",
    pick: (id) => {
      picked.set(id);
      switcher.set(false);
    },
    stop: () => {
      const id = untracked(currentId);
      const server = untracked(opts.server);
      if (id && server) void run(() => haltDisplay(server, id));
    },
    resume: () => {
      const id = untracked(currentId);
      const server = untracked(opts.server);
      if (id && server) void run(() => resumeDisplay(server, id));
    },
    close: () => {
      const id = untracked(currentId);
      const server = untracked(opts.server);
      if (id && server) void run(() => closeLeftPage(server, id));
    },
    canFront,
    front: () => {
      const id = untracked(currentId);
      const server = untracked(opts.server);
      if (id && server) void run(() => frontDisplay(server, id));
    },
    back: () => {
      const id = untracked(currentId);
      const server = untracked(opts.server);
      if (id && server) void run(() => backDisplay(server, id));
    },
    check: () => {
      if (untracked(checking)) return;
      checking.set(true);
      void read().finally(() => checking.set(false));
    },
  };
}

/** The person asked for the view again: it comes back with the keyboard. */
function reconnect(session: RemoteSession | null): void {
  session?.connect();
  session?.takeKeys();
}

/** A round letter for an agent, as the switcher and the chip show it. */
function Avatar(props: { name: string }) {
  return (
    <View class="size-6 items-center justify-center rounded-full bg-white/85">
      <Text class="text-caption font-bold text-black">{Array.from(props.name.trim())[0]?.toUpperCase() ?? "A"}</Text>
    </View>
  );
}

/** The agent shown, in the bar: a chip that opens the switcher (a wide window has tabs instead, `StageTabs`). */
export function StageChip(props: { stage: Stage }) {
  const name = () => props.stage.current()?.name ?? "Screen";
  const several = () => props.stage.agents().length > 1;
  return (
    <HoldToSwitch hitSlop={{ top: 4, bottom: 4 }} testID="stage-chip" label={several() ? `${name()}, switch agent` : name()} onPress={() => props.stage.setSwitcher(true)}
      class="h-9 max-w-full min-w-0 flex-row items-center gap-2 rounded-full bg-white/15 pl-1.5 pr-3 active:opacity-70">
      <Avatar name={name()} />
      <Text class="min-w-[64px] shrink text-body font-semibold text-white line-clamp-1">{name()}</Text>
      <If when={props.stage.current()?.acting}><View class="size-1.5 rounded-full bg-white" /></If>
      <Icon name="chevron-down" size={14} tone="onBlack" />
    </HoldToSwitch>
  );
}

/** Every agent as a tab, on a wide window: one tap switches. */
export function StageTabs(props: { stage: Stage }) {
  return (
    <Scroll horizontal scrollbar={false} keyboardShouldPersistTaps="handled" class="min-w-0 flex-1" contentClass="flex-row items-center gap-2">
      {keyedRows(props.stage, (agent) => {
        const selected = () => props.stage.current()?.id === agent.id;
        return (
          <Button hitSlop={{ top: 4, bottom: 4 }} testID={`stage-tab-${agent.id}`} accessibilityLabel={agent.name} selected={selected()} onPress={() => props.stage.pick(agent.id)}
            class={`h-9 flex-row items-center gap-2 rounded-full pl-1.5 pr-3 hover:opacity-80 ${selected() ? "bg-white/20" : "bg-transparent"}`}>
            <Avatar name={agent.name} />
            <Text class={`text-body font-semibold line-clamp-1 ${selected() ? "text-white" : "text-white/60"}`}>{agent.name}</Text>
            <If when={agent.acting}><View class="size-1.5 rounded-full bg-white" /></If>
          </Button>
        );
      })}
    </Scroll>
  );
}

/** The rows, made again only when which agents there are changes. */
function keyedRows(stage: Stage, row: (agent: StageAgent) => JSX.Element): JSX.Element {
  const ids = computed(() => stage.agents().map((a) => `${a.id}\n${a.name}\n${a.acting}`).join("\n\n"));
  return ((_key: string) => untracked(() => stage.agents().map(row)))(ids());
}

/** The page's host while the agent's window is laid out for this view: the real one, whatever the page says. */
export function DomainChip(props: { host: string }) {
  return (
    <View testID="stage-domain" accessibilityLabel={`Page on ${props.host}`} class="h-8 min-w-0 max-w-[132px] shrink-[4] flex-row items-center gap-1.5 rounded-full bg-white/15 px-3">
      <Icon name="lock" size={12} tone="onBlack" />
      <Text class="min-w-0 shrink text-sub font-semibold text-white line-clamp-1">{props.host}</Text>
    </View>
  );
}

/** Stop (Resume once stopped), or Close for a page whose agent ended: the stage's one switch, in the bar. */
function StageSwitch(props: { stage: Stage }) {
  const stage = props.stage;
  const button = "size-11 items-center justify-center rounded-full active:bg-white/15 disabled:opacity-40";
  return (
    <If when={stage.current()}>{(agent) => (
      <If when={agent().handoff} else={<If when={agent().stopped} else={
          <Button testID="stage-stop" accessibilityLabel={`Stop ${agent().name}`} disabled={stage.busy()} onPress={stage.stop} class={button}><Icon name="stop" size={18} tone="seal" /></Button>}>
          <Button testID="stage-resume" accessibilityLabel={`Resume ${agent().name}`} disabled={stage.busy()} onPress={stage.resume} class={button}><Icon name="play" size={18} tone="onBlack" /></Button>
        </If>}>
        <Button testID="stage-close" accessibilityLabel={`Close ${agent().name}`} disabled={stage.busy()} onPress={stage.close} class={button}><Icon name="close" size={18} tone="onBlack" /></Button>
      </If>
    )}</If>
  );
}

/** The stage bar's end: the page's host (in ⋯ on a phone, where the bar has no room for it), the keyboard, Stop, and ⋯. */
export function StageBarEnd(props: { stage: Stage; platform?: string; serverName?: string; menuItems?: JSX.Element; hasMenuItems?: () => boolean; ownScreen?: { title: string; open: () => void }; menu?: boolean }) {
  const stage = props.stage;
  return (
    <View class="min-w-0 shrink flex-row items-center gap-1">
      <If when={wide() || platform.desktop ? stage.host() : null}>{(host) => <DomainChip host={host()} />}</If>
      <If when={stage.live() && needsSoftKeyboard()}><Button testID="stage-keyboard" accessibilityLabel={stage.typing() ? "Hide keyboard" : "Show keyboard"} selected={stage.typing()} onPress={() => stage.setTyping(!stage.typing())}
          class={`size-11 items-center justify-center rounded-full active:bg-white/15 ${stage.typing() ? "bg-white/20" : ""}`}>
          <Icon name="keyboard" size={20} tone={stage.typing() ? "onBlack" : "onBlackSoft"} />
        </Button></If>
      <StageSwitch stage={stage} />
      <If when={props.menu !== false}><StageMenu stage={stage} serverName={props.serverName} menuItems={props.menuItems} hasMenuItems={props.hasMenuItems} ownScreen={props.ownScreen}
        trigger={<View testID="screen-options" accessibilityLabel="Screen options" role="button" class="size-11 items-center justify-center rounded-full active:bg-white/15"><Icon name="more-horizontal" size={20} tone="onBlack" /></View>} /></If>
    </View>
  );
}

/**
 * The stage's menu (Show on, Full size, Reconnect, the computer's own screen, the page's rows), only while it has
 * something in it. Its trigger is ⋯ in the bar's end, or on Mewla for Mac the chevron after the bar's title (header-sheet H1b), opened by the bar's right-click too (`open`).
 */
export function StageMenu(props: { stage: Stage; serverName?: string; menuItems?: JSX.Element; hasMenuItems?: () => boolean; ownScreen?: { title: string; open: () => void }; trigger: JSX.Element; open?: () => boolean; onOpenChange?: (open: boolean) => void }) {
  const stage = props.stage;
  const canBringFront = () => stage.canFront() && !!stage.current() && !stage.current()!.front;
  // A phone's bar has no room for the page's real host: it is said here.
  const hostHere = () => (wide() || platform.desktop ? "" : stage.host());
  const filled = computed(() => !!hostHere() || canBringFront() || (stage.live() && canShowFullSize()) || stage.session()?.phase() === "lost" || !!props.ownScreen || !!props.hasMenuItems?.());
  return (
      <View style={{ display: filled() ? "flex" : "none", flexDirection: "row" }}>
      <Menu trigger={props.trigger} open={props.open ? props.open() && filled() : undefined} onOpenChange={({ open }) => {
          props.onOpenChange?.(open);
          // Closed: the keyboard is the picture's again, with no click on it first.
          if (!open) untracked(stage.session)?.takeKeys();
        }}
        popupClass={`rounded-(--radius-menu) bg-popover p-1.5 shadow-float ${wide() ? "w-[288px]" : ""}`} backdropClass="bg-scrim">
        <If when={stage.current()}>{(agent) => <View class="px-4 pb-1 pt-2"><Text class="text-caption font-semibold text-muted-foreground line-clamp-1">{agent().name}{hostHere() ? ` · ${hostHere()}` : ""}</Text></View>}</If>
        {/* At the computer itself: the agent's window comes off its hidden display onto the screen in front of the person. */}
        <If when={canBringFront()}><MenuItem testID="stage-front" disabled={stage.busy()} onSelect={stage.front} class={ITEM}><Text class="text-body">{`Show on ${props.serverName ?? "this computer"}`}</Text></MenuItem></If>
        <If when={stage.live() && canShowFullSize()}><MenuItem testID="display-full-size" onSelect={() => void stage.session()?.fullSize(`Display of ${untracked(stage.current)?.name ?? ""}`)} class={ITEM}><Text class="text-body">Full size</Text></MenuItem></If>
        <If when={stage.session()?.phase() === "lost"}><MenuItem onSelect={() => reconnect(stage.session())} class={ITEM}><Text class="text-body">Reconnect</Text></MenuItem></If>
        <If when={props.ownScreen}>{(own) => <MenuItem testID="displays-own-screen" onSelect={() => own().open()} class={ITEM}><Text class="text-body">{`Screen of ${own().title}`}</Text></MenuItem>}</If>
        {props.menuItems ?? null}
      </Menu>
      </View>
  );
}

/** Mewla for Mac's Screen bar: the chevron after its title that opens its menu (no ⋯; header-sheet H1b). */
export function ScreenMenuChevron(props: { testID: string }) {
  return (
    <View testID={props.testID} accessibilityLabel="Screen options" role="button" class="ml-1 size-7 items-center justify-center rounded-md hover:bg-white/15 active:bg-white/15">
      <Icon name="chevron-down" size={12} tone="onBlack" />
    </View>
  );
}

/**
 * The stage itself: the agent's live view, full bleed. Typing docks the key bar above the keyboard.
 */
export function StageBody(props: { stage: Stage; platform?: string; serverName: string; ownScreen?: { title: string; open: () => void } }) {
  const stage = props.stage;
  const notice = () => <If when={stage.issue()}>{(current) => <Notice testID="displays-issue" tone={current().tone === "danger" ? "failed" : "warning"} title={current().title} detail={current().detail} />}</If>;
  const kind = computed(() => (stage.displays() === null ? "loading" : stage.displays()!.length ? "stage" : stage.reason() ? "setup" : "empty"));
  return (
    <View class="flex-1">
      {((key) =>
        untracked(() => {
          if (key === "loading") return <View class="flex-1 px-4">{notice()}<EmptyState onBlack busy /></View>;
          if (key === "empty") return <View class="flex-1 px-4">{notice()}<EmptyState onBlack icon="desktop" title="Nothing on screen" /></View>;
          if (key === "setup") {
            return (
              <View class="flex-1 px-4">
                {notice()}
                <View class="items-center gap-2 px-6 py-16">
                  <Icon name="construct" size={28} tone="onBlack" />
                  <Text class="mt-1 text-center text-title font-semibold text-white">Browser needs setup on this server</Text>
                  <Text class="text-center text-sub text-white/60">{stage.reason()}</Text>
                  <Button testID="displays-check" disabled={stage.checking()} onPress={stage.check} class="mt-2 h-[52px] flex-row items-center gap-2 rounded-2xl bg-white px-5 active:opacity-70 disabled:opacity-40">
                    <If when={stage.checking()}><Spinner size={16} tone="onBlackSoft" /></If>
                    <Text class="text-body font-semibold text-black">Check again</Text>
                  </Button>
                </View>
              </View>
            );
          }
          return <StagePicture stage={stage} platform={props.platform} serverName={props.serverName} ownScreen={props.ownScreen} notice={notice} />;
        }))(kind())}
      <StageSwitcher stage={stage} serverName={props.serverName} ownScreen={props.ownScreen} />
    </View>
  );
}

function StagePicture(props: { stage: Stage; platform?: string; serverName: string; ownScreen?: { title: string; open: () => void }; notice: () => JSX.Element }) {
  const stage = props.stage;
  return (
    <View class="flex-1">
      {props.notice()}
      <View class="flex-1">
        <If when={!stage.session()}><View class="absolute inset-0 items-center justify-center"><Spinner size={20} tone="onBlackSoft" /></View></If>
        {/* One view per session: another agent is another view. */}
        <Each of={stage.session() ? [stage.session()!] : []} key={(s) => s}>{(item) => {
              const s = untracked(item);
              return (
              <View testID={`display-${untracked(stage.current)?.id ?? ""}`} class="flex-1">
                {/* A locked Mac paints none of the page, and input that does not reach it is said: never a dead picture. */}
                <If when={s.locked()} else={<If when={inputIssue(s.inputProblem(), props.serverName)}>{(current) => <View class="px-4"><Notice testID="stage-input-issue" tone="warning" title={current().title} detail={current().detail} /></View>}</If>}>
                  <View class="px-4"><Notice testID="stage-locked" tone="warning" icon="lock" title={`${props.serverName} is locked`} action={props.ownScreen ? "Unlock" : undefined} onAction={() => props.ownScreen?.open()} /></View>
                </If>
                <RemoteView session={s} label={`Display of ${untracked(stage.current)?.name ?? ""}`} modifiers={modifiersFor(props.platform ?? "linux")} typing={stage.typing()} onTypingChange={stage.setTyping} />
                {/* Coming back: the last picture at once; dimmed, with the spinner, only once the new stream takes a while. */}
                <If when={s.waits()}><View testID="stage-wait" class={`absolute inset-0 items-center justify-center${s.still() ? " bg-black/40" : ""}`} style={{ pointerEvents: "none" }}><Spinner size={20} tone="onBlackSoft" /></View></If>
                <If when={s.phase() === "lost"}><View testID="stage-lost" class="absolute inset-0 items-center justify-center gap-3 bg-black px-8">
                    <Icon name="cloud-offline" size={36} tone="onBlack" />
                    <Text class="text-center text-title font-semibold text-white">Disconnected</Text>
                    <If when={s.reason()}><Text class="text-center text-sub text-white/60 line-clamp-2">{s.reason()!}</Text></If>
                    <Button testID="stage-reconnect" onPress={() => reconnect(s)} class="h-11 items-center justify-center rounded-full bg-white px-5 active:opacity-70"><Text class="text-body font-semibold text-black">Reconnect</Text></Button>
                  </View></If>
              </View>
              );
            }}</Each>
        {/* On the computer's own screen: the page is there, in front of the person; Put back returns it. */}
        <If when={stage.current()?.front}><View testID="stage-front-overlay" class="absolute inset-0 items-center justify-center gap-3 bg-black px-8">
            <Icon name="desktop" size={36} tone="onBlack" />
            <Text class="text-center text-title font-semibold text-white">{`On ${props.serverName}'s screen`}</Text>
            <Button testID="stage-front-back" disabled={stage.busy()} onPress={stage.back} class="h-11 items-center justify-center rounded-full bg-white px-6 active:opacity-70 disabled:opacity-40"><Text class="text-body font-semibold text-black">Put back</Text></Button>
          </View></If>
      </View>
    </View>
  );
}

/** Which agent the stage shows: every agent on this computer, and the computer's own screen where it has one. */
function StageSwitcher(props: { stage: Stage; serverName: string; ownScreen?: { title: string; open: () => void } }) {
  const stage = props.stage;
  const state = (agent: StageAgent) =>
    agent.stopped ? "Stopped" : agent.acting ? "Working" : agent.handoff ? "Left for you" : "";
  return (
    <Sheet testID="stage-switcher" open={stage.switcher()} onOpenChange={({ open }) => !open && stage.setSwitcher(false)} closeOnSwipe popupClass="max-h-[80%] rounded-t-(--radius-sheet) bg-sheet pb-8 pt-3 shadow-float" sidePadding={16} backdropClass="bg-scrim">
      <View class="gap-1 px-1">
        <View class="px-3 pb-1"><Text class="text-caption font-semibold text-muted-foreground line-clamp-1">{props.serverName}</Text></View>
        {keyedRows(stage, (agent) => (
          <Button testID={`stage-agent-${agent.id}`} accessibilityLabel={agent.name} selected={stage.current()?.id === agent.id} onPress={() => stage.pick(agent.id)}
            class="min-h-[56px] flex-row items-center gap-3 rounded-2xl px-3 active:bg-accent">
            <View class="size-8 items-center justify-center rounded-full bg-track"><Text class="text-sub font-bold">{Array.from(agent.name.trim())[0]?.toUpperCase() ?? "A"}</Text></View>
            <View class="min-w-0 flex-1">
              <Text class="text-body font-semibold line-clamp-1">{agent.name}</Text>
              <If when={state(agent)}><Text class="text-caption text-muted-foreground line-clamp-1">{state(agent)}</Text></If>
            </View>
            <If when={stage.current()?.id === agent.id}><Icon name="check" size={18} tone="ink" /></If>
          </Button>
        ))}
        <If when={props.ownScreen}>{(own) => (
          <Button testID="stage-own-screen" accessibilityLabel={`Screen of ${own().title}`} onPress={() => { stage.setSwitcher(false); own().open(); }}
            class="min-h-[56px] flex-row items-center gap-3 rounded-2xl px-3 active:bg-accent">
            <View class="size-8 items-center justify-center rounded-full bg-track"><Icon name="desktop" size={16} tone="ink" /></View>
            <Text class="min-w-0 flex-1 text-body font-semibold line-clamp-1">{own().title}</Text>
          </Button>
        )}</If>
      </View>
    </Sheet>
  );
}
