import { batch, computed, signal, Storage, untracked } from "nsh";
import { brainThreadScopeKey, requestBrainSnapshot, type BrainSnapshot } from "../core/brain";
import { Chat } from "../core/conversation/chat";
import { chatCacheKey, Draft } from "../core/conversation/draft";
import { brainThreadReadingScope } from "../core/timeline/readingPlace";
import { createOutbox } from "../core/conversation/outboxRuntime";
import { forgetInterfaceConversationsOutsideServer, initialInterfaceChatThreadState, keptConversation, seedInterfaceConversation, type InterfaceChatThreadState } from "../core/conversation/thread";
import type { CodexConversation } from "../core/conversation/conversation";
import { getCurrentServerId, getServers, markOnboarded, saveServer, SERVER_SCOPED_KEYS, setCurrentServerId, updateServer, type StoredServer } from "../core/servers";
import { onAddressAsked, provenAddressPin } from "../core/link/addressPin";
import { learnDirectAddresses, withDirectAddresses } from "../core/link/directAddresses";
import { noteRouteAddresses } from "../core/link/browserAddress";
import { provenLinkRouteChange } from "../core/link/routeUpgrade";
import { WorkerSessions } from "../core/sessions/store";
import type { Worker, WorkerSessionsState } from "../core/sessions/workers";
import { setFrameBatcher, Transport, type ConnectionState } from "../core/transport";
import { subscribeTransportPath, transportPathInfo, type TransportPathInfo } from "../core/link/pinnedTransport";
import { LinkWatch } from "../core/motion/wait";
import { forcedLink, linkHooks, linkState } from "./kit/wait";

/**
 * Everything that belongs to the current computer. There is exactly one; switching
 * computers closes this one's transport and Brain chat and starts fresh, so nothing of
 * the previous computer's state survives into the next. What a computer last showed is kept
 * under its own id (`rested`) and shown when it is the current one again.
 */
export const servers = signal<StoredServer[]>([]);
// The frames that came in together reach the screens together: what reads them reruns once a turn,
// not once a frame (a burst of 36 Session updates reran the tray 36 times in one call).
setFrameBatcher(batch);
export const current = signal<StoredServer | null>(null);
export const connection = signal<ConnectionState>("idle");
export const problem = signal("");
/** The connection as the person is told it (SPEC §16.1 `link.away`): Offline after 10 s, kept between retries. */
const linkWatch = new LinkWatch((link) => linkState.set(link));
/**
 * The connection as the person is told it: Connecting… through the first 10 s of any drop or start, then
 * Offline, kept between retries until a socket is up (SPEC §16.1 `link.away`; no flicker back to Connecting).
 */
export const shownConnection = computed<ConnectionState>(() => {
  // Dev builds: a forced "offline" (Brain's ⋯ → Wait states) plays here too, so the header and the cat show it.
  const forced = forcedLink();
  if (forced && current()) return forced === "away" ? "waiting" : "connecting";
  const real = connection();
  if (real === "connected" || !current()) return real;
  return linkState() === "away" ? "waiting" : "connecting";
});
linkHooks.computer = () => current()?.name ?? "";

/**
 * When this phone last heard from the current computer, while it is not connected (null while it is): the
 * Offline words say since when it is unreachable. Kept per computer, so an app opened while the computer is
 * away still says since when.
 */
export const lastHeardAt = signal<number | null>(null);
const LAST_HEARD_KEY = "mewla:last-heard:";

function noteLink(server: StoredServer, next: Transport, state: ConnectionState): void {
  if (state === "connected") {
    if (untracked(lastHeardAt) !== null) {
      lastHeardAt.set(null);
      void Storage.removeItem(LAST_HEARD_KEY + server.id).catch(() => {});
    }
    return;
  }
  // The drop: the last frame is when it was last heard from. A start that never connected keeps what was stored.
  if (next.lastHeardAt > 0 && untracked(lastHeardAt) === null) {
    lastHeardAt.set(next.lastHeardAt);
    void Storage.setItem(LAST_HEARD_KEY + server.id, String(next.lastHeardAt)).catch(() => {});
  }
}
linkHooks.reconnect = () => resumeConnection();
export const ready = signal(false);
/** `brain_snapshot.brain` of the current computer; null until the first one. */
export const brain = signal<BrainSnapshot | null>(null);
/** Brain's open chat (its current thread on its current host), and what it shows. */
export const brainChat = signal<Chat | null>(null);
export const brainThread = signal<InterfaceChatThreadState>(initialInterfaceChatThreadState(""));
/** The draft of Brain's current thread: there as soon as the thread is known, whether or not Brain's host runs. */
export const brainDraft = signal<Draft | null>(null);
/**
 * A past Brain thread a link opened (a Brain notification names its thread):
 * Brain's chat shows it read-only until it is set back to null. Null shows
 * Brain's current thread; a link to the current thread leaves it null.
 */
export const routedBrainThread = signal<string | null>(null);

/** How the current computer is reached on Mewla Relay (relay, LAN, Tailscale); null otherwise and until chosen. */
export const transportPath = signal<TransportPathInfo | null>(null);
subscribeTransportPath(() => transportPath.set(current() ? transportPathInfo(current()!.id) : null));

let transport: Transport | null = null;
let stops: Array<() => void> = [];
let wakeTimer: ReturnType<typeof setInterval> | null = null;

/** The app's one send queue; a server's messages go only over that server's live connection. */
export const outbox = createOutbox(Storage, (serverId) => (transport && current()?.id === serverId ? transport : null));
void outbox.hydrate();

/** While Brain's host is starting, ask again now and then: a missed broadcast must never leave Brain "starting". */
const WAKE_POLL_MS = 3_000;

export function currentTransport(): Transport | null {
  return transport;
}

/**
 * What each computer last showed, while the app runs: its Brain and its Sessions. Back on it they are there at once,
 * as after a drop, until its own news replaces them; the connection itself is made anew (kept open, a busy computer
 * sends about 1 MB a minute that nobody looks at: core/transport.ts AWAY_HOLD_BYTES).
 */
interface Rested {
  brain: BrainSnapshot | null;
  chat: { key: string; conversation: CodexConversation } | null;
  sessions?: WorkerSessionsState;
}
const rested = new Map<string, Rested>();

function restComputer(id: string): void {
  const open = brainChat();
  const conversation = brainThread().conversation;
  rested.set(id, {
    brain: brain(),
    // The live thread's: a past one a link opened is not what the computer shows next time.
    chat: open && conversation && !routedBrainThread() ? { key: open.cacheKey, conversation } : null,
    sessions: workerSessions?.rested,
  });
}

/** A computer removed (or paired anew as another) leaves nothing behind. */
export function forgetRested(id: string): void {
  rested.delete(id);
}

type TransportUser = (transport: Transport, server: StoredServer) => (() => void) | void;
const transportUsers = new Set<TransportUser>();
let transportCleanups: Array<() => void> = [];

/** Counts the plain addresses that said whether they have a key (core/link/addressPin.ts): the phone's own link waits for it. */
export const addressesAsked = signal(0);
onAddressAsked((serverId, url, pin) =>
  batch(() => {
    if (pin) keepAddressPin(serverId, url, pin);
    addressesAsked.set(untracked(addressesAsked) + 1);
  }),
);

/** The computer at a plain address proved its transport key: its pairing keeps it, and the open connection goes on encrypted. */
function keepAddressPin(serverId: string, url: string, transportPin: string): void {
  const live = transport?.server;
  if (transport && live?.id === serverId && live.url === url && !live.transportPin) transport.adopt({ ...live, transportPin });
  const shown = untracked(current);
  if (shown?.id === serverId && shown.url === url) current.set({ ...shown, transportPin });
  void updateServer(serverId, { transportPin })
    .then(async () => servers.set(await getServers()))
    .catch(() => undefined);
}

/**
 * How a feature follows the current computer: `use` runs with each computer's
 * Transport (now, if there is one, and after every switch); what it returns runs
 * when that computer stops being current, so the feature drops its state then.
 * Listen with `transport.on(...)` inside; the Transport reconnects by itself.
 */
export function onTransport(use: TransportUser): () => void {
  transportUsers.add(use);
  const server = current();
  if (transport && server) {
    const cleanup = use(transport, server);
    if (cleanup) transportCleanups.push(cleanup);
  }
  return () => transportUsers.delete(use);
}

/**
 * The current computer's Sessions, for every screen that lists or opens one
 * (Sessions, Work, Calendar, Brain's Work cards). Empty, and not `hydrated`,
 * until this connection's list arrives; cleared on a computer switch.
 */
export const workers = signal<Worker[]>([]);
export const workersHydrated = signal(false);
/** False after a create whose outcome is unknown, until a fresh list shows what happened. */
export const canCreateSession = signal(true);
let workerSessions: WorkerSessions | null = null;

export function currentWorkerSessions(): WorkerSessions | null {
  return workerSessions;
}

onTransport((owner, server) => {
  const store = new WorkerSessions(owner, server, (next) => {
    if (workerSessions !== next) return;
    workers.set(next.workers);
    workersHydrated.set(next.hydrated);
    canCreateSession.set(next.canCreate);
  }, rested.get(server.id)?.sessions);
  workerSessions = store;
  workers.set(store.workers);
  workersHydrated.set(store.hydrated);
  return () => {
    store.stop();
    if (workerSessions === store) workerSessions = null;
    workers.set([]);
    workersHydrated.set(false);
    canCreateSession.set(true);
  };
});

export async function loadSession(): Promise<void> {
  const list = await getServers();
  servers.set(list);
  const id = await getCurrentServerId();
  switchTo(list.find((s) => s.id === id) ?? list[0] ?? null);
  ready.set(true);
}

/**
 * Counts switches of computer. A sheet belongs to the computer it was opened on, so a switch closes every open one
 * (AppSheet and GuardedSheet follow this) as the pages under it go. NSH 0.5.1 survives a page torn down under an open
 * sheet (longbridge/nsh#1643, 0.5.0 crashed); the switch no longer waits for sheets to slide away first.
 */
export const switches = signal(0);

/** Makes `server` the current computer (null: none), at once. */
export function switchTo(server: StoredServer | null): void {
  switches.set(untracked(switches) + 1);
  const previous = current();
  if (previous) {
    outbox.onDisconnected(previous.id);
    restComputer(previous.id);
  }
  stops.splice(0).forEach((stop) => stop());
  transportCleanups.splice(0).forEach((cleanup) => cleanup());
  stopWakePoll();
  closeBrainChat();
  brainDraft()?.flush();
  brainDraft.set(null);
  transport?.close();
  transport = null;
  brain.set(null);
  routedBrainThread.set(null);
  current.set(server);
  transportPath.set(server ? transportPathInfo(server.id) : null);
  connection.set("idle");
  linkWatch.reset();
  problem.set("");
  lastHeardAt.set(null);
  if (server) {
    const id = server.id;
    void Storage.getItem(LAST_HEARD_KEY + id).then((raw) => {
      const at = Number(raw);
      if (raw && Number.isFinite(at) && at > 0 && untracked(current)?.id === id && untracked(connection) !== "connected" && untracked(lastHeardAt) === null) lastHeardAt.set(at);
    }).catch(() => {});
  }
  forgetInterfaceConversationsOutsideServer(server?.id ?? "");
  if (!server) return;
  void setCurrentServerId(server.id);
  const next = new Transport(server);
  next.setAway(away);
  let heardAddresses: unknown;
  const learnAddresses = () => {
    const server = next.server;
    if (server.transportKind !== "link" || heardAddresses === undefined) return;
    const { addresses, changed } = learnDirectAddresses(server, heardAddresses);
    if (!changed) return;
    next.server = { ...server, transportCandidates: withDirectAddresses(server, addresses) };
    void updateServer(server.id, { transportCandidates: next.server.transportCandidates }).catch(() => undefined);
  };
  const learnTransportKey = async (frame: Record<string, unknown>) => {
    const { id, url } = next.server;
    const pin = await provenAddressPin(next.server, frame);
    if (pin && transport === next) keepAddressPin(id, url, pin);
  };
  transport = next;
  for (const use of transportUsers) {
    const cleanup = use(next, server);
    if (cleanup) transportCleanups.push(cleanup);
  }
  const last = rested.get(server.id);
  if (last?.brain) {
    if (last.chat) seedInterfaceConversation(last.chat.key, last.chat.conversation);
    applyBrainSnapshot(server, next, last.brain);
  } else void reopenLastBrainChat(server, next);
  stops = [
    next.onState((state) => {
      connection.set(state);
      linkWatch.update(state);
      problem.set(next.problem);
      noteLink(server, next, state);
    }),
    // Each connection starts with the computer's brain_snapshot; asking again only sent it twice.
    // A message written before the app went out of sight still goes out then (`whileAway`).
    next.on("connected", () => outbox.onConnected(server.id), { whileAway: true }),
    next.on("disconnected", () => {
      outbox.onDisconnected(server.id);
      stopWakePoll();
    }, { whileAway: true }),
    next.on("brain_snapshot", (frame) => {
      const snapshot = frame.brain as BrainSnapshot | undefined;
      if (snapshot && typeof snapshot === "object") applyBrainSnapshot(server, next, snapshot);
    }),
    // A computer paired by its hosted address tells its Mewla Relay route, signed with its key, before its addresses:
    // the pairing becomes that route in place, with no step for the person (core/link/routeUpgrade.ts). The check
    // through a pinned tunnel takes a moment; the addresses heard meanwhile are applied once it is a route.
    next.on("link_route", async (frame) => {
      const before = next.server;
      const change = await provenLinkRouteChange(before, frame);
      // Taken against the route it was checked for (an earlier route taken meanwhile stays); LAN and Tailscale
      // addresses heard meanwhile are kept.
      const now = next.server;
      if (!change || transport !== next || now.transportKind !== before.transportKind || now.linkRouteId !== before.linkRouteId || now.transportPin !== before.transportPin) return;
      change.transportCandidates = [
        ...change.transportCandidates.filter((candidate) => candidate.kind !== "direct"),
        ...(now.transportCandidates ?? []).filter((candidate) => candidate.kind === "direct"),
      ];
      const upgraded: StoredServer = { ...now, ...change };
      next.adopt(upgraded);
      if (current()?.id === upgraded.id) current.set(upgraded);
      const saved = updateServer(upgraded.id, change);
      learnAddresses();
      void saved
        .then(async () => {
          if (transport === next) servers.set(await getServers());
        })
        .catch(() => undefined);
    }),
    // A computer paired at a plain address tells its transport key, signed with its key: from then on that address is
    // reached encrypted, the open connection too (core/link/addressPin.ts). An older mewla on Mewla Relay names the
    // same key in its route.
    next.on("transport_key", (frame) => learnTransportKey(frame)),
    next.on("link_route", (frame) => {
      noteRouteAddresses(next.server, frame);
      return learnTransportKey(frame);
    }),
    // A computer on Mewla Relay names the LAN and Tailscale addresses it listens on: kept for this
    // run at once, and on the saved computer so a cold start can try them.
    next.on("direct_addresses", (frame) => {
      heardAddresses = frame.addresses;
      learnAddresses();
    }),
  ];
  next.connect();
}

/** Opens Brain's chat for the thread and host the computer reports, and keeps it in step as they change. */
function applyBrainSnapshot(server: StoredServer, owner: Transport, snapshot: BrainSnapshot): void {
  if (transport !== owner) return;
  brain.set(snapshot);
  if (snapshot.chat_thread_id) {
    const key = chatCacheKey(server.id, "", brainThreadScopeKey(snapshot.chat_thread_id));
    if (brainDraft()?.cacheKey !== key) {
      brainDraft()?.flush();
      brainDraft.set(new Draft(Storage, key));
    }
  }
  const host = snapshot.host_problem ? null : snapshot.host_worker;
  const threadId = snapshot.chat_thread_id;
  if (routedBrainThread() && routedBrainThread() === threadId) routedBrainThread.set(null);
  if (!host?.id || !threadId) {
    if (!snapshot.host_problem) startWakePoll(owner);
    return;
  }
  stopWakePoll();
  void Storage.setItem(LAST_BRAIN_CHAT + server.id, JSON.stringify({ host_worker: host, chat_thread_id: threadId, takes_emoji: snapshot.takes_emoji })).catch(() => {});
  const scope = brainThreadScopeKey(routedBrainThread() ?? threadId);
  const open = brainChat();
  const sameThread = Boolean(open?.cacheKey.endsWith(`:scope:${scope}`));
  if (open && sameThread && openHost === host.id) return;
  // A restarted host answers the same thread: its rows stay on screen (where the person reads) until the
  // new host's copy is in, which the list then takes row by row (owner 11-13: the thread emptied and refilled).
  closeBrainChat({ keepThread: sameThread });
  // A restarted host answers the same thread under a new id: what waited for the old one goes to it.
  outbox.retarget(server.id, scope, host.id);
  const chat = new Chat({
    serverId: server.id,
    transport: owner,
    outbox,
    target: {
      targetId: host.id,
      workerId: host.id,
      cwd: host.cwd,
      command: host.command,
      name: host.name,
      startedAt: host.started_at,
      processId: host.process_id,
      conversationScopeKey: scope,
    },
    readingScope: brainThreadReadingScope(server.id, routedBrainThread() ?? threadId),
  });
  openHost = host.id;
  let waiting = sameThread;
  const live = !routedBrainThread();
  const show = (state: InterfaceChatThreadState) => {
    if (waiting && !state.conversation && !state.error) return;
    waiting = false;
    brainThread.set(state);
    if (live && state.conversation?.events.length) keepLastConversation(server.id, chat.cacheKey, state.conversation);
  };
  show(chat.current);
  stopChat = chat.onChange(show);
  brainChat.set(chat);
}

/**
 * Brain's last thread and host on each computer: a start without a connection opens
 * that chat at once (its draft and queued messages, the transcript once connected)
 * instead of a dead "offline" screen.
 */
const LAST_BRAIN_CHAT = SERVER_SCOPED_KEYS.lastBrainChat;

/**
 * Brain's thread as it last showed (its last messages, `keptConversation`), so a cold start opens on them rather than an
 * empty chat until the computer answers (SPEC §16.2: the last content first). Written a moment after the thread settles.
 */
const LAST_BRAIN_CONVERSATION = SERVER_SCOPED_KEYS.lastBrainConversation;
const KEEP_AFTER_MS = 1500;
let keepTimer: ReturnType<typeof setTimeout> | null = null;

function keepLastConversation(serverId: string, cacheKey: string, conversation: CodexConversation): void {
  if (keepTimer) clearTimeout(keepTimer);
  keepTimer = setTimeout(() => {
    keepTimer = null;
    void Storage.setItem(LAST_BRAIN_CONVERSATION + serverId, JSON.stringify({ key: cacheKey, conversation: keptConversation(conversation) })).catch(() => {});
  }, KEEP_AFTER_MS);
}

async function reopenLastBrainChat(server: StoredServer, owner: Transport): Promise<void> {
  try {
    const raw = await Storage.getItem(LAST_BRAIN_CHAT + server.id);
    const last = raw ? (JSON.parse(raw) as BrainSnapshot) : null;
    if (!last?.host_worker?.id || !last.chat_thread_id || transport !== owner || brain()) return;
    const kept = await Storage.getItem(LAST_BRAIN_CONVERSATION + server.id).catch(() => null);
    const shown = kept ? (JSON.parse(kept) as { key?: string; conversation?: CodexConversation }) : null;
    if (transport !== owner || brain()) return;
    if (shown?.key && Array.isArray(shown.conversation?.events)) seedInterfaceConversation(shown.key, shown.conversation);
    applyBrainSnapshot(server, owner, last);
  } catch {
    // Nothing remembered: the first snapshot opens the chat.
  }
}

/**
 * Shows one of Brain's threads on the current computer: a past one read-only,
 * the current one (or none) as Brain's live chat.
 */
export function openBrainThread(threadId: string | null): void {
  const live = brain()?.chat_thread_id;
  routedBrainThread.set(threadId && threadId !== live ? threadId : null);
  const server = current();
  const snapshot = brain();
  if (transport && server && snapshot) applyBrainSnapshot(server, transport, snapshot);
}

let openHost = "";
let stopChat: (() => void) | null = null;

function closeBrainChat(options: { keepThread?: boolean } = {}): void {
  stopChat?.();
  stopChat = null;
  brainChat()?.close();
  brainChat.set(null);
  openHost = "";
  if (!options.keepThread) brainThread.set(initialInterfaceChatThreadState(""));
}

function startWakePoll(owner: Transport): void {
  if (wakeTimer) return;
  wakeTimer = setInterval(() => {
    if (transport === owner && owner.state === "connected") requestBrainSnapshot(owner);
  }, WAKE_POLL_MS);
}

function stopWakePoll(): void {
  if (wakeTimer) clearInterval(wakeTimer);
  wakeTimer = null;
}

export async function addPairedServer(server: Parameters<typeof saveServer>[0]): Promise<void> {
  const saved = await saveServer(server);
  await markOnboarded();
  servers.set(await getServers());
  switchTo(saved);
}

export function resumeConnection(): void {
  transport?.resume();
}

/** The phone's network changed (App.tsx, the hosts' `link.network`): see core/transport.ts `networkChanged`. */
export const networkGeneration = signal(0);
export const networkAvailable = signal(true);
export function networkChanged(online: boolean): void {
  networkAvailable.set(online);
  networkGeneration.set(untracked(networkGeneration) + 1);
  transport?.networkChanged(online);
}

let away = false;

/**
 * The app went out of sight or came back (App.tsx): the computer's frames wait until it is back, but for what has to
 * work out of sight (core/transport.ts `setAway`). A system that freezes the app in the background cuts off whatever
 * call it froze, so the less runs then, the fewer calls it can catch.
 */
export function setConnectionAway(value: boolean): void {
  away = value;
  transport?.setAway(value);
}
