import { cleanup, computed, effect, keyboardFrame, openUrl, platform, safeArea, signal, Storage, Text, untracked, View, windowSize } from "nsh";
import { isMacApp } from "../mac/app";
import { CAPSULE, capsuleCompactNameWidth, capsuleInset, capsuleNameIsLong, capsuleNameRoom, capsuleRailInset, capsuleTerminalInset, crampedOverKeyboard } from "../../core/shell/capsule";
import { onPhoneLayout, rail, stackWidth } from "../shell/layout";
import { sessionChat } from "../screenfloat/agentDisplays";
import { Capsule, createCapsule } from "../shell/Capsule";
import { CapsuleBack } from "../shell/NavPage";
import { listSessionServices } from "../../core/sessions/services";
import { dshWebServiceURL } from "../../core/sessions/servicesPresentation";
import { Button, Input, type NavStackState } from "nsh/base";
import { createMenuAnchor, showMenu, type MenuItem } from "../kit/Menu";
import { AppSheet } from "../shell/AppSheet";
import { NavPage, PageStack } from "../shell/NavPage";
import { Chat } from "../../core/conversation/chat";
import { chatCacheKey, Draft } from "../../core/conversation/draft";
import { offeredSuggestion } from "../../core/conversation/suggestion";
import { createChatTimeline, isWorkingRow } from "../../core/conversation/timeline";
import { sleepingLine, workingLineShown, workingSince } from "../../core/sessions/activity";
import { rewindMessage, stopTurn } from "../../core/conversation/turn";
import { createMessageEdit, EditChip, editOnTap } from "../chat/messageEdit";
import { resolveBlockedTerminal } from "../../core/session/blockedTerminalSurface";
import { shouldLeaveMissingSession } from "../../core/session/missingSession";
import { resolveInterfaceRenderMode, resolveTerminalRouteWorker, supportsChatInterface, type TerminalRouteSessionHint } from "../../core/session/sessionRoute";
import { endedSessionHint } from "../../core/session/endedSessions";
import { threadIsHere, type Worker } from "../../core/sessions/workers";
import { refusedLine } from "../../core/computer/computerWork";
import { askSessionWork, sessionRefusedBy } from "../computer/sessionWorks";
import { getInterfaceRenderModes, getWorkerAliases, setInterfaceRenderMode, setWorkerAlias, type StoredInterfaceRenderModes } from "../../core/sessions/deviceState";
import { sessionRowModel } from "../../core/sessions/listRow";
import { sessionSkillsPage } from "../../core/extensions/agentExtensionsModel";
import { makeSessionKey } from "../../core/sessions/sessionKeys";
import { presentWorker, workerComputerLabel } from "../../core/sessions/workerPresentation";
import { sessionStateWord } from "../../core/sessions/workerStatusPresentation";
import { resolveComposerModelControl, runtimeSwitchNote } from "../../core/session/sessionModelHelpers";
import { canSwitchModel, getThreadRuntime } from "../../core/session/sessionRequests";
import { chatImage } from "../chat/assets";
import type { ThreadRuntimeSelection } from "../../core/providers/types";
import { ModelSheet } from "../session/ModelSheet";
import { bringSessionRequestsBack, durableAnswered, RequestStack, requestsInView, threadNewest, threadRequests, threadSealed } from "../chat/RequestCard";
import { buildChatComposerPlaceholder } from "../../core/session/chatComposerPresentation";
import { terminalFallback } from "../../core/session/terminalFallback";
import { conversationUnavailableReason, interfaceTimelinePhase, isConversationSyncingReason } from "../../core/session/timelinePhase";
import { compactPathLabel, pathBasename } from "../../core/timeline/pathDisplay";
import { AgentIcon } from "../icons/AgentIcon";
import { workLinkOf } from "../sessions/workLinks";
import { workSurface } from "../work/state";
import { goHome, openCalendarItem } from "../shell/nav";
import { browseWorkspace, openBrainHost } from "../home/Home";
import { canSwitchBrainExecutor } from "../../core/brainMenu";
import { terminalShowing } from "../shell/desktop/keys";
import { lastEditablePrompt } from "../../core/web/composer";
import { DSHPanel } from "../chat/DSHPanel";
import { Composer, DockLine, createComposerText } from "../chat/Composer";
import { ChatTimeline } from "../chat/Timeline";
import { cardActionMessage, type CardAnswer } from "../../core/genui/card";
import { openChatLink, openChatPath, type ChatFiles } from "../chat/links";
import { chatTextLinks } from "../chat/LinkedText";
import { Icon } from "../icons/Icon";
import { HeaderAction, MoreAction, runShellMenuItem, shellMenuItems } from "../shell/HeaderAction";
import { STRIP } from "../../core/mac/strip";
import { ThreadWait } from "../chat/ThreadWait";
import { StateView } from "../kit/wait";
import { derived, preparedRows } from "../kit/derived";
import { brain, connection, current, currentTransport, outbox, problem as connectionProblem, resumeConnection, servers, workers, workersHydrated } from "../session";
import type { Route, SessionCameFrom } from "../shell/routes";
import { openNotificationLink } from "../push/push";
import { switchName } from "../computer/computers";
import { createAwayLine } from "../computer/awayLine";
import { TerminalPane } from "../terminal/TerminalPane";
import { createTerminalAttach } from "../terminal/attach";
import { createAttachmentUploads } from "../more/files/Pages";
import { newSessionOpen, newSessionTarget } from "./NewSession";
import { reloadAliases } from "../sessions/AllSessions";
import { showAlert } from "../shell/alert";
import { getGitRepository } from "../../core/git/requests";
import { gitReview, heldGitReview } from "../more/git/state";
import { headerSize } from "../kit/density";
import { FileDrop } from "../chat/FileDrop";
import type { ComposerAttach } from "../chat/Attach";
import { attachIncoming, type IncomingFiles } from "../more/files/incoming";
import { markNewestUploads } from "../more/files/newestUploads";
import { holdsApp } from "../shell/held";

const MISSING_SESSION_GRACE_MS = 2_500;


/** The person's chat-or-terminal choice per Session, saved on the device (Expo's key). */
const storedModes = signal<StoredInterfaceRenderModes>({});
void getInterfaceRenderModes(Storage).then((modes) => storedModes.set(modes)).catch(() => {});

/**
 * One Session of the current computer: its chat (structured agents) or its
 * terminal, with the terminal kept attached under the chat so switching is
 * instant. The computer is told which Session is on screen. `brain`: Brain's
 * own Session (Brain's menu › Open terminal), its terminal only, titled
 * "Brain", "{agent} · workspace" (SPEC §1.6, §4).
 */
export function Session(props: { nav: NavStackState<Route>; workerId: string; hint?: TerminalRouteSessionHint; brain?: boolean; from?: SessionCameFrom; active: () => boolean }) {
  const server = untracked(current);
  const transport = untracked(currentTransport);
  if (!server || !transport) return <NavPage title="Session"><View class="flex-1 bg-background" /></NavPage>;
  const sessionKey = makeSessionKey(server.id, props.workerId);
  // A Worker that ended and left the list, opened from its Work: what the Work said of it (endedSessions.ts).
  const hint: TerminalRouteSessionHint = { ...endedSessionHint(props.workerId), ...(props.hint ?? {}) };

  const stored = computed(() => workers().find((w) => w.id === props.workerId));
  const wasListed = signal(Boolean(untracked(stored)));
  effect(() => { if (stored()) wasListed.set(true); });
  const worker = computed(() => resolveTerminalRouteWorker({
    storedWorker: stored(),
    // The hint of the tap that opened it knows neither its agent nor its computer: once listed, never back to that.
    leftList: !stored() && wasListed(),
    routeSessionHint: hint,
    sessionKey,
    serverId: server.id,
    workerId: props.workerId,
    // The computer names the host's provider once it sees the host's pane; until then, the executor Brain hosts on.
    brainHostWorker: brain()?.host_worker ? { ...brain()!.host_worker!, provider: brain()!.host_worker!.provider || brain()!.host_executor?.provider } : null,
    brainHostServerId: brain() ? server.id : null,
  }));
  // The Session as last seen: one that ends under the person (its Work closed) keeps its chat and what they typed
  // in its composer, never turning into an empty terminal (Adam 12-04: his long message vanished with the Session).
  const seen = signal<Worker | undefined>(untracked(worker));
  effect(() => {
    const w = worker();
    if (w) seen.set(w);
  });
  const listed = computed(() => Boolean(stored()));
  // Ended: it was here (or its Work named it) and the computer's list no longer has it.
  const ended = computed(() => !props.brain && connection() === "connected" && workersHydrated() && !listed() && (Boolean(hint.ended) || Boolean(seen()) && !worker()));
  // Opened from its Work after it ended: its conversation is read, nothing is sent to it.
  const readOnly = computed(() => Boolean(hint.ended) && ended());
  const shownWorker = () => worker() ?? seen();
  const kind = computed(() => (shownWorker() ? presentWorker(shownWorker()!).kind : "terminal"));
  // One on another computer has its chat here too, unless that computer's Mewla is too old to give it.
  const canChat = computed(() => threadIsHere(shownWorker()) && supportsChatInterface(kind(), shownWorker()?.capabilities));
  const chosenMode = computed(() => resolveInterfaceRenderMode({ kind: kind(), capabilities: shownWorker()?.capabilities, sessionKey, storedModes: storedModes() }));

  // A Session blocked on something no card can answer shows its terminal, once per block.
  const dismissedBlock = signal<string | null>(null);
  const blocked = computed(() => resolveBlockedTerminal({
    status: worker()?.status,
    prompt: worker()?.prompt,
    approvals: worker()?.approvals,
    live: connection() === "connected" && workersHydrated(),
    identity: `${props.workerId}|${worker()?.process_id ?? ""}|${worker()?.started_at ?? ""}`,
    dismissedKey: dismissedBlock(),
  }));
  const mode = computed(() => (props.brain || !canChat() ? "terminal" : blocked().forceTerminal ? "terminal" : chosenMode()));
  // Before the computer's list is in (a reload, a link, a notification's cold start) a Session with a chat still reads
  // as a plain terminal, so the terminal counts as out of sight until then: this screen's width never becomes its size.
  const terminalShown = () => mode() === "terminal" && (Boolean(props.brain) || workersHydrated());
  // A Session this computer ran for another computer's Brain (`lent_to`) whose agent ended: its pane is gone (no
  // process; one that only reported "done" still has it), and nothing is sent to it from here. With no conversation to show (an empty chat once read, or no chat at all) the
  // page says so and leads back, never "Ready, send a message" nor an empty terminal (computers round 5).
  const lentEnded = computed(() => {
    const w = shownWorker();
    return !props.brain && Boolean(w?.lent_to) && !w!.process_id && w!.status !== "running" && w!.status !== "blocked" && w!.status !== "unknown";
  });
  const chooseMode = (next: "chat" | "terminal") => {
    if (next === "chat" && untracked(blocked).blockKey) dismissedBlock.set(untracked(blocked).blockKey);
    storedModes.set({ ...untracked(storedModes), [sessionKey]: next });
    void setInterfaceRenderMode(Storage, sessionKey, next).catch(() => {});
  };

  // The chat: opened once for this Session, closed with the screen.
  const target = untracked(worker) ?? { id: props.workerId, cwd: hint.cwd, command: hint.command, name: hint.name, started_at: hint.startedAt, process_id: undefined };
  const chat = new Chat({
    serverId: server.id,
    transport,
    outbox,
    target: { targetId: props.workerId, workerId: props.workerId, cwd: target.cwd, command: target.command, name: target.name, startedAt: target.started_at, processId: target.process_id },
    readingScope: sessionKey,
  });
  const thread = signal(chat.current);
  const stopThread = chat.onChange((state) => thread.set(state));
  const draft = new Draft(Storage, chatCacheKey(server.id, props.workerId));
  const text = createComposerText(() => draft);
  cleanup(() => {
    stopThread();
    chat.close();
    draft.flush();
  });

  const timeline = createChatTimeline("session");
  // Derived, not computed: an update whose projection a slow phone cut off must not stop the thread (kit/derived.ts).
  const items = preparedRows(() => thread().conversation?.events ?? [], () => timeline(thread(), { onPendingAction: (id, action) => chat.actOnFailed(id, action), screens: true }), []);
  // Its chat in front holds the card of its agent's screen, so that does not float over it as well.
  effect(() => {
    const on = props.active() && mode() === "chat" && items().length > 0;
    untracked(() => { if (on) sessionChat.set(props.workerId); else if (sessionChat() === props.workerId) sessionChat.set(null); });
  });
  cleanup(() => { if (untracked(sessionChat) === props.workerId) sessionChat.set(null); });
  const durableHere = durableAnswered(items);
  const newestHere = threadNewest(items);
  const activity = computed(() => thread().conversation?.activity);
  // The "Working" line only while the agent works on a turn: not over an open request, not once it ended (§11).
  const shownItems = derived(() => workingLineShown(worker(), activity()?.status === "running") ? items() : items().filter((item) => !isWorkingRow(item)));
  effect(() => { if (worker()?.handed === "not_sent") untracked(() => chat.notRead()); });
  const editor = createMessageEdit({
    text,
    brain: false,
    messageRewind: () => worker()?.capabilities?.message_rewind === true,
    rewind: (eventId) => rewindMessage(transport, props.workerId, eventId),
    send: (value) => chat.send(value),
  });
  const handlers = {
    onUserMessage: (item: Parameters<typeof editOnTap>[0]) =>
      editOnTap(item, { editor, connected: untracked(connection) === "connected", running: untracked(activity)?.status === "running" }),
    workingSince: () => workingSince(worker(), activity()?.started_at),
    sleeping: () => sleepingLine(worker()),
    onLink: (url: string) => openLink(url),
    onFile: (path: string) => openPath(path),
    fileIdentity: () => (worker(), sessionFiles.identity()),
    loadImage: (path: string, full?: boolean) => chatImage(transport, server.id, untracked(worker)?.cwd, path, full, untracked(shownWorker)?.computer ? props.workerId : undefined),
    // An agent's card (core/genui/card.ts): a press goes to it as the person's message, an error that it may fix it.
    onCardSend: (answer: CardAnswer) => {
      chat.send(cardActionMessage(answer));
      sends.set(untracked(sends) + 1);
    },
    onCardError: (message: string) => chat.send(message),
  };
  const stoppingFor = signal("");
  /** The person's sends from this screen: each brings the sent message to the top. */
  const sends = signal(0);
  const durability = signal(hint.durabilityWarning ?? "");
  const fallback = computed(() => terminalFallback(connection(), connectionProblem()));
  const notice = signal("");
  // On another computer that is not heard from: the chat stays as last known, and says since when.
  const awayLine = createAwayLine(shownWorker, (text) => notice.set(text));
  // It left the list: whether its computer took back the yes is asked, for the line that says so.
  const goneElsewhere = computed(() => ended() && Boolean(seen()?.computer));
  effect(() => { if (goneElsewhere()) untracked(() => void askSessionWork(props.workerId, { again: true }).catch(() => {})); });
  const away = () => (goneElsewhere() && sessionRefusedBy(props.workerId) ? refusedLine(sessionRefusedBy(props.workerId)) : awayLine());
  // What the Session waits on: its requests, from the same model as the tray (an agent's reported
  // decisions, the prompt the daemon read off its terminal, a question its transcript fills in).
  const requests = threadRequests({ workerId: props.workerId }, () => thread().conversation?.events);
  // Opened, the Session shows again what it asks that was put aside; the foot leaves out what is put aside here.
  bringSessionRequestsBack(props.workerId);
  const requestsHere = requestsInView(requests);
  const sealedHere = threadSealed({ workerId: props.workerId }, () => durableHere(), () => newestHere());
  const pickedRequest = signal("");
  // A DSH Session asks through its own channel; one panel per run of it.
  const dshRun = computed(() => {
    const w = worker();
    return thread().conversation?.source === "dsh_session_jsonl" && w?.process_id && w.started_at ? `${w.process_id}|${w.started_at}` : "";
  });

  const stop = async () => {
    const running = activity();
    if (!running || running.status !== "running") return;
    stoppingFor.set(running.id);
    try {
      await stopTurn(transport, props.workerId);
    } catch {
      stoppingFor.set("");
      notice.set("Could not stop the Session. Try again.");
    }
  };

  // Presence: the computer knows which Session is on screen.
  const tellActive = (id: string) => {
    try {
      transport.send({ type: "set_active_worker", worker_id: id });
    } catch {
      // Offline: told again on reconnect.
    }
  };
  effect(() => {
    if (connection() === "connected") tellActive(props.active() ? props.workerId : "");
  });
  // The computer keeps it per socket: a connection moved onto a new one (still "connected") tells it again.
  cleanup(transport.on("moved", () => tellActive(props.active() ? props.workerId : "")));
  cleanup(() => tellActive(""));

  // What the person typed and has not sent holds the Session on the computer: it is not torn down under them when
  // its Work closes (daemon server/person_hold.go). Told as it changes and again on every connection.
  const hasDraft = computed(() => !props.brain && text.text().trim() !== "");
  let toldDraft: boolean | null = null;
  const tellDraft = (held: boolean) => {
    try {
      transport.send({ type: "session_draft", worker_id: props.workerId, has_draft: held });
      toldDraft = held;
    } catch {
      toldDraft = null; // Offline: told again on reconnect.
    }
  };
  effect(() => {
    const held = hasDraft();
    if (connection() !== "connected") return void (toldDraft = null);
    if (toldDraft !== held) tellDraft(held);
  });
  cleanup(transport.on("moved", () => tellDraft(untracked(hasDraft))));

  // An unknown Session (closed, or a stale link) goes back to the list once the computer has confirmed it.
  let everResolved = Boolean(untracked(worker));
  effect(() => {
    if (worker()) everResolved = true;
    const leave = shouldLeaveMissingSession({ resolved: Boolean(worker()), everResolved, sessionListFresh: connection() === "connected" && workersHydrated(), brainHostKnown: brain() !== null });
    if (!leave) return;
    const timer = setTimeout(() => props.nav.pop(), MISSING_SESSION_GRACE_MS);
    cleanup(() => clearTimeout(timer));
  });

  const aliases = signal<Record<string, string>>({});
  const aliasOf = (id: string) => aliases()[id];
  void getWorkerAliases(Storage).then((a) => aliases.set(a)).catch(() => {});
  const renaming = signal(false);
  const renameValue = signal("");
  holdsApp(renaming);
  // The Work this Session runs, and the Calendar run that started it.
  const link = computed(() => (worker() ? workLinkOf(worker()!) : null));
  const titled = (alias?: string) => {
    if (props.brain) return "Brain";
    const w = shownWorker();
    return w ? sessionRowModel(w, { alias, workTitle: link()?.workTitle, calendarLabel: link()?.calendarLabel }).title : hint.name || "Session";
  };
  const title = computed(() => titled(aliasOf(props.workerId)));
  const openCalendarOrigin = () => {
    const id = untracked(link)?.calendarItemId;
    if (!id) return;
    openCalendarItem(id);
  };

  const saveRename = async () => {
    const name = untracked(renameValue).trim();
    renaming.set(false);
    await setWorkerAlias(Storage, props.workerId, name).catch(() => {});
    aliases.set({ ...untracked(aliases), [props.workerId]: name });
    void reloadAliases();
  };

  const terminate = async () => {
    // As the Expo app did: offline, nothing is asked; the note says why (parity #37).
    if (untracked(connection) !== "connected") {
      notice.set("Your computer is offline.");
      return;
    }
    const { action } = await showAlert({
      title: "Terminate this session?",
      description: "Its terminal and agent stop on your computer.",
      actions: [{ id: "cancel", label: "Cancel", role: "cancel" }, { id: "terminate", label: "Terminate", role: "destructive" }],
    });
    if (action !== "terminate") return;
    try {
      transport.send({ type: "kill_worker", worker_id: props.workerId });
    } catch {
      notice.set("Your computer is offline.");
      return;
    }
    props.nav.pop();
  };
  // A Session the person started whose program ended unexpectedly stays listed until they close it: the terminal's
  // ended notice (shown only once its program has exited, so nothing runs and nothing is asked) closes it. The menu
  // keeps Terminate, with its question: a Session reads "failed" while its program may still run.
  const closable = () => !props.brain && !worker()?.delegated;
  const closeEnded = () => {
    try {
      transport.send({ type: "kill_worker", worker_id: props.workerId });
    } catch {
      notice.set("Your computer is offline.");
      return;
    }
    props.nav.pop();
  };

  // The Session's model, beside Send.
  const connected = () => connection() === "connected";
  const modelOpen = signal(false);
  /** ↑ in the empty composer edits the last message, as Edit in its menu does. */
  const recall = () => {
    const item = lastEditablePrompt(untracked(items), { connected: untracked(connection) === "connected", running: untracked(activity)?.status === "running" });
    if (item?.type === "message") editor.open(item);
  };
  // The terminal owns every key while it shows: the desktop's shortcuts step aside.
  effect(() => {
    if (!props.active() || mode() !== "terminal") return;
    terminalShowing.set(true);
    return () => terminalShowing.set(false);
  });
  const runtime = signal<ThreadRuntimeSelection | null>(null);
  const switchable = computed(() => canSwitchModel(worker()?.capabilities) && connected());
  // An agent links up a moment after its Session starts (Pi's extension, Codex's
  // app-server), so a first miss is asked again a few times.
  effect(() => {
    if (!switchable()) return;
    let stopped = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const load = (attempt: number): void => void getThreadRuntime(transport, props.workerId)
      .then((selection) => { if (!stopped) runtime.set(selection); })
      .catch(() => { if (!stopped && attempt < 4) retry = setTimeout(() => load(attempt + 1), 1500 * 2 ** attempt); });
    untracked(() => load(0));
    return () => {
      stopped = true;
      if (retry) clearTimeout(retry);
    };
  });
  // A model picked while the agent worked is taken when its turn ends: read
  // the runtime again then, until the pick is made, so the chip shows what the
  // agent runs on; a pick the agent did not take says why (11-25: it was only
  // logged on the computer).
  effect(() => {
    if (activity()?.status === "running" || !untracked(runtime)?.pending_model_id) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = (attempt: number): void => {
      timer = setTimeout(() => void getThreadRuntime(transport, props.workerId).then((selection) => {
        if (stopped) return;
        runtime.set(selection);
        if (selection.pending_model_id) {
          if (attempt < 8) read(attempt + 1);
          return;
        }
        const note = runtimeSwitchNote(selection);
        if (note?.kind === "failed") notice.set(note.text);
      }).catch(() => {}), 2000);
    };
    read(0);
    return () => {
      stopped = true;
      if (timer) clearTimeout(timer);
    };
  });
  // A DSH Session's web UI, when the computer runs it.
  const dshWeb = signal<string | null>(null);
  const dshLive = computed(() => kind() === "dsh" && connected() && !worker()?.computer);
  effect(() => {
    if (!dshLive()) return dshWeb.set(null);
    untracked(() => void listSessionServices(transport).then((snapshot) => dshWeb.set(dshWebServiceURL(snapshot.services))).catch(() => dshWeb.set(null)));
  });
  const openGit = () => {
    const cwd = untracked(worker)?.cwd;
    if (cwd) props.nav.push({ name: "git", targetId: props.workerId, cwd, title: untracked(title) });
  };
  // Git is the header's own button, beside the view button, once the computer says the Session's folder is a
  // repository. It asks only that (`repository_only`: no status, no file list, owner 11-14: a checkout's whole
  // status was 4 MB), once per folder while the Session shows and nothing has answered (again after a reconnect):
  // never per render, never polled. The Git page reads the changes itself when it opens.
  const gitCwd = computed(() => (props.brain ? "" : worker()?.cwd ?? ""));
  const repoOf = signal<{ cwd: string; repo: boolean } | null>(null);
  const isRepo = computed(() => repoOf()?.cwd === gitCwd() && repoOf()?.repo === true);
  effect(() => {
    const cwd = gitCwd();
    if (!cwd || !connected() || !props.active()) return;
    untracked(() => {
      if (repoOf()?.cwd === cwd) return;
      void getGitRepository(transport, { targetId: props.workerId, cwd })
        .then((repo) => {
          if (untracked(gitCwd) !== cwd) return;
          // Made here, outside any computation: the button below only ever looks it up.
          const review = repo ? gitReview({ targetId: props.workerId, cwd }) : null;
          repoOf.set({ cwd, repo });
          // One status read of the folder's own (what the Git page reads; the computer lists at most 1000 files), so the
          // button knows whether there is anything to review. After it, the Git page's own reads keep it current.
          void review?.refresh();
        })
        .catch(() => {});
    });
  });
  // The button's colour: the Git state the app already holds for this folder (the review's status), nothing of its own.
  // Anything the Git page would list (changed, staged, untracked) is a change.
  const gitChanged = computed(() => {
    if (!isRepo()) return false;
    const status = heldGitReview({ targetId: props.workerId, cwd: gitCwd() })?.status();
    return status?.available === true && (!status.clean || status.file_count > 0);
  });
  // A turn that ends is when files have changed: read the status again once, not on a timer.
  let turnWasRunning = false;
  effect(() => {
    const running = activity()?.status === "running";
    untracked(() => {
      if (turnWasRunning && !running && isRepo() && connected()) void gitReview({ targetId: props.workerId, cwd: gitCwd() })?.refresh();
      turnWasRunning = running;
    });
  });
  // A Git review of this Session closes when the Session changes folder, as the Expo app's sheet did;
  // the chip then reads the new folder (parity #43).
  effect(() => {
    const cwd = worker()?.cwd;
    if (!cwd) return;
    const routes = untracked(props.nav.routes);
    const kept = routes.filter((route) => !(route.name.startsWith("git") && "targetId" in route && "cwd" in route && route.targetId === props.workerId && route.cwd !== cwd));
    if (kept.length !== routes.length) props.nav.setRoutes(kept);
  });
  // A reply's link and a path the terminal showed (ui/chat/links.ts): a file opens in the preview against
  // this run of the Session (without one it says why, parity #38); a page opens in the browser.
  const sessionFiles: ChatFiles = {
    // The run its files open through: the live one, or once it ended, its last (the daemon's `file_run`), so a Done
    // Session's chat still opens what its agent wrote.
    identity: () => {
      const w = untracked(worker);
      if (w?.file_run) return { workerId: props.workerId, processId: w.file_run.process_id, startedAt: w.file_run.started_at };
      return w?.process_id && w.started_at ? { workerId: props.workerId, processId: w.process_id, startedAt: w.started_at } : null;
    },
    notice: (text) => notice.set(text),
  };
  const requestLinks = chatTextLinks(sessionFiles);
  const openLink = (url: string) => openChatLink(url, sessionFiles);
  const openPath = (path: string) => openChatPath(path, sessionFiles);
  // A preview opened for this Session closes when the Session restarts (another process or start time),
  // as the Expo app's sheet did: it was read with the old generation (parity #44). A generation that is
  // only missing for a moment keeps it.
  effect(() => {
    const w = worker();
    if (!w?.process_id || !w.started_at) return;
    const stale = untracked(props.nav.routes).filter((route) => route.name === "files-preview" && route.identity?.workerId === props.workerId
      && (route.identity.processId !== w.process_id || route.identity.startedAt !== w.started_at));
    for (const route of stale) props.nav.remove(route);
  });

  // Files picked for the next message, uploaded to this computer as they are picked.
  const uploads = createAttachmentUploads();
  markNewestUploads(uploads);
  cleanup(() => uploads.dispose());
  const uploading = () => uploads.items().some((item) => item.status === "uploading" || item.status === "queued");
  const attach: ComposerAttach = { uploads, enabled: connected, onError: (message) => notice.set(message) };
  // Pasted into the field or dropped on the chat: chips, as picked ones.
  const attachDropped = (incoming: IncomingFiles) =>
    void attachIncoming(uploads, incoming).catch((error) => notice.set(error instanceof Error ? error.message : "Could not attach the file."));

  const modelChip = computed(() => resolveComposerModelControl({ capabilities: worker()?.capabilities, connectionConnected: connected(), selection: runtime(), refreshRequired: false }));

  const sendComposer = (value: string): void | false => {
    if (untracked(editor.edit)) {
      void editor.send(value);
      return false;
    }
    // As typed, a leading `/` too: the agent reads it.
    chat.send(value, uploads.ready());
    sends.set(untracked(sends) + 1);
    uploads.clear();
  };

  const placeholder = () => buildChatComposerPlaceholder({
    agentKind: kind(),
    connectionState: connection() === "connected" ? "connected" : connection() === "connecting" ? "connecting" : "offline",
  });
  /**
   * An ended lent Session with nothing of it here: what it was, and the ways out. Back goes to the computer an "Open
   * on …" came from (by its stored id, never a name) and its Work there; All Sessions is this computer's.
   */
  const NothingHere = () => {
    const cur = () => current()?.name || "This computer";
    const origin = () => (props.from ? servers().find((s) => s.id === props.from!.serverId) : undefined);
    const back = () => {
      const from = untracked(origin);
      if (!from) return;
      const work = props.from?.workId;
      const lent = untracked(shownWorker)?.lent_id;
      openNotificationLink(work ? `mewla://brain/work/${encodeURIComponent(work)}?serverId=${encodeURIComponent(from.id)}`
        : lent ? `mewla://sessions/${encodeURIComponent(lent)}?serverId=${encodeURIComponent(from.id)}` : `mewla://brain?serverId=${encodeURIComponent(from.id)}`);
    };
    return (
      <View testID="session-nothing-here" class="flex-1 justify-center">
        <StateView icon="terminal" title="Nothing to read here" testID="session-nothing-state"
          detail={`It ran on ${cur()} for ${shownWorker()?.lent_to}'s Brain and has ended. ${cur()} has nothing of it to show.`}
          actions={[
            ...(origin() ? [{ title: props.from?.workId ? `Back to its Work on ${switchName(origin()!)}` : `Back to ${switchName(origin()!)}`, onPress: back, testID: "session-nothing-back" }] : []),
            { title: "All Sessions", onPress: () => props.nav.push({ name: "allSessions" }), testID: "session-nothing-all" },
          ]} />
      </View>
    );
  };

  /** What an empty chat says: loading, could not load, not available here (Open Terminal), or ready in its folder. */
  const ChatEmpty = () => {
    const conversation = () => thread().conversation;
    const syncing = () => Boolean(conversation() && !conversation()!.available) && isConversationSyncingReason(conversation()?.reason);
    const phase = () => interfaceTimelinePhase({
      itemCount: items().length,
      loading: thread().loading,
      error: thread().error,
      suppressed: false,
      unavailable: Boolean(conversation() && !conversation()!.available && !syncing()),
      syncing: syncing() && conversation()?.reason !== "transcript_not_found",
    });
    // One word per branch, so a branch is made again only when the word changes (loading → empty keeps the wait).
    const kind = computed(() => (phase() === "error" ? "error" : phase() === "unavailable" ? "unavailable" : "wait"));
    return (
      <View testID="chat-empty" class="flex-1">
        <If when={kind() === "wait"}>
          {/* SPEC §16.4: the wait of Brain's thread; the agent's own empty prompt only after a read. */}
          <ThreadWait waiting={() => phase() === "loading"} hasRows={() => items().length > 0} reload={() => chat.reload()}
            reconnect={resumeConnection} computer={() => current()?.name}
            failedAction={{ title: "Open terminal", onPress: () => chooseMode("terminal"), testID: "chat-open-terminal" }}
            empty={() => (<If when={!lentEnded()} else={<NothingHere />}>
              <View class="flex-1 items-center justify-center gap-2 p-8">
                <View class="items-center gap-1.5">
                  <Text class="text-body font-semibold">Ready</Text>
                  <Text class="text-sub text-muted-foreground">Send a message to start.</Text>
                  <If when={worker()?.cwd}>
                    <View class="mt-1 flex-row items-center gap-1.5 rounded-full bg-accent px-2.5 py-1">
                      <Icon name="folder" size={13} />
                      <Text class="text-caption text-muted-foreground line-clamp-1">{compactPathLabel(worker()!.cwd!, { tailSegments: 2, showFullUpTo: 2 })}</Text>
                    </View>
                  </If>
                </View>
              </View>
            </If>)} />
        </If>
        <If when={kind() === "error"}>
          <View class="flex-1 justify-center">
            <StateView icon="alert-circle" title="Couldn't load the chat" detail={thread().error ?? undefined} testID="chat-failed"
              actions={[{ title: "Try again", onPress: () => chat.reload(), testID: "chat-try-again" }, { title: "Open terminal", onPress: () => chooseMode("terminal"), testID: "chat-open-terminal" }]} />
          </View>
        </If>
        <If when={kind() === "unavailable"}>
          <View class="flex-1 items-center justify-center gap-2 p-8">
            <View class="items-center gap-2">
              <Icon name="layers" size={28} />
              <Text class="text-body font-semibold">Chat view is not available here</Text>
              <Text class="text-center text-sub text-muted-foreground">{conversationUnavailableReason(conversation()?.reason)}</Text>
              <Button testID="chat-open-terminal" onPress={() => chooseMode("terminal")} class="mt-1 flex-row items-center gap-1.5 rounded-full border border-border px-3 py-1.5 active:bg-accent">
                <Icon name="terminal" size={16} color="foreground" />
                <Text class="text-sub font-semibold">Open Terminal</Text>
              </Button>
            </View>
          </View>
        </If>
      </View>
    );
  };

  // Mewla for Mac's terminal Attach (DESIGN-MAC.md §2.3.1): its own uploads, the pane's chips and paths, picked from the
  // Session's ⋯ in Mewla for Mac (client/DESIGN.md "Mewla for Mac: chat and inspector"); the phone's stays on its key bar.
  const terminalAttach = platform.os === "macos" ? createTerminalAttach() : undefined;
  const menuAnchor = createMenuAnchor();
  const menuHeld = signal(false);
  const pageStack = PageStack();
  /** Its agent's Skills and Plugins in its folder: the project is the Session's, not a guess. */
  const skillsPage = () => shownWorker()?.computer ? undefined : sessionSkillsPage(kind(), shownWorker()?.cwd);
  // Brain's Session takes what Brain's menu does there, on the same terms (only rows that can act now): it keeps
  // its name, stopping it is Switch executor's, and its workspace is Browse workspace (not a repository to review).
  // Mewla for Mac's bar shows only the view and ⋯: Attach (on the terminal) and Git come first in ⋯, Git with no colour.
  const macItems = (): MenuItem[] => !isMacApp() ? [] : [
    ...(terminalAttach && mode() === "terminal" && terminalAttach.uploads.canAttach() ? [{ id: "attach", label: "Attach File…" }] : []),
    ...(!props.brain && isRepo() ? [{ id: "git", label: gitChanged() ? "Git · changes" : "Git" }] : []),
  ];
  const menuItems = (): MenuItem[] => props.brain
    ? [
      ...(isMacApp() ? shellMenuItems(pageStack) : []),
      ...macItems(),
      ...(switchable() ? [{ id: "model", label: "Model & Effort" }] : []),
      ...(connected() ? [{ id: "workspace", label: "Browse workspace" }] : []),
      ...(connected() && canSwitchBrainExecutor(brain()) ? [{ id: "executor", label: "Switch executor" }] : []),
    ]
    : [
      ...(isMacApp() ? shellMenuItems(pageStack) : []),
      ...macItems(),
      ...(switchable() ? [{ id: "model", label: "Model & Effort" }] : []),
      ...(dshWeb() ? [{ id: "web", label: "Open Web" }] : []),
      { id: "terminal", label: "New Terminal" },
      { id: "rename", label: "Rename" },
      ...(skillsPage() ? [{ id: "skills", label: "Skills" }] : []),
      ...(link() ? [{ id: "work", label: "Open its Work" }] : []),
      ...(link()?.calendarItemId ? [{ id: "calendar", label: "Open in Calendar" }] : []),
      { id: "terminate", label: "Terminate", destructive: true },
    ];
  const hasMenu = computed(() => menuItems().length > 0);
  const menu = async () => {
    menuHeld.set(true);
    const action = await showMenu({ title: isMacApp() ? [untracked(stateWord), untracked(whoLine)].filter(Boolean).join(" · ") || untracked(title) : untracked(title), items: untracked(menuItems), anchor: menuAnchor.node(), testID: "session-menu-popover" }).finally(() => menuHeld.set(false));
    if (runShellMenuItem(pageStack, action)) return;
    if (action === "attach") terminalAttach?.attach();
    else if (action === "git") openGit();
    else if (action === "workspace") browseWorkspace();
    else if (action === "executor") openBrainHost();
    else if (action === "calendar") openCalendarOrigin();
    else if (action === "model") modelOpen.set(true);
    else if (action === "skills") {
      const page = untracked(skillsPage);
      if (page) props.nav.push({ name: "extensions-agent", scope: page.scope, project: page.project });
    }
    else if (action === "work") {
      const work = untracked(link)?.work;
      if (work) props.nav.push({ name: "workFile", id: work.id });
    } else if (action === "web") {
      const url = untracked(dshWeb);
      if (url) void openUrl(url).catch(() => notice.set("Could not open DSH Web."));
    }
    else if (action === "terminal") {
      newSessionTarget.set(props.workerId);
      newSessionOpen.set(true);
    } else if (action === "rename") {
      renameValue.set(aliasOf(props.workerId) ?? "");
      renaming.set(true);
    } else if (action === "terminate") void terminate();
  };

  // The folder, unless the title already is it (a Session without a name of its own): "proj", not "proj / proj · Idle".
  const projectWord = () => {
    const folder = worker()?.cwd ? pathBasename(worker()!.cwd!) : "";
    return [elsewhere(), folder && folder !== title() ? folder : ""].filter(Boolean).join(" · ");
  };
  /** "on Mini": where it runs, when that is another computer. */
  const elsewhere = () => (shownWorker()?.computer ? workerComputerLabel(shownWorker()!) : "");

  // The capsule header on a phone (SPEC §11, core/shell/capsule.ts): it collapses while the person reads the
  // chat, and comes back at the newest end, on a tap of its name, and when something needs them. The terminal
  // has it collapsed: a tap on the name brings it over the top rows, the next touch in the terminal folds it.
  const capsuled = onPhoneLayout();
  // What is said over the terminal starts below the Work's bar, which floats over its first 40 on a phone; the
  // terminal's own notices go below the Session's.
  const notesTop = () => (capsuled && brainWork() ? 52 : 12);
  const notesHeight = signal(0);
  /** The composer's height, floating over the chat. */
  const composerOver = signal(0);
  const capsule = createCapsule({ collapsed: untracked(mode) === "terminal" });
  // With the side rail up Back and the actions are the rail's: the capsule keeps the mark and the name, on one line.
  const inset = () => (rail() ? capsuleRailInset(safeArea().top) : capsuleInset(safeArea().top));
  // The terminal over the keyboard of a phone held sideways: the capsule steps aside and the terminal takes its row.
  const cramped = () => mode() === "terminal" && crampedOverKeyboard(windowSize().height, keyboardFrame().height);
  // Blocked, it waits on the person, unless Brain delegated it and it stopped on its own report: that is Brain's
  // to answer (a prompt or an approval on its terminal is a request above), owner 2026-11-13, shot 11.
  const blockedOnYou = () => worker()?.status === "blocked" && worker()?.delegated !== true;
  const needsYou = computed(() => requests().length > 0 || blockedOnYou());
  const offline = computed(() => connection() !== "connected");
  // One more thing that needs the person (a second request too), or the connection going: it expands.
  const asks = computed(() => requests().length + (blockedOnYou() ? 1 : 0));
  let asked = untracked(asks);
  let wasOffline = untracked(offline);
  effect(() => {
    const now = asks();
    const away = offline();
    const more = now > asked || (away && !wasOffline);
    asked = now;
    wasOffline = away;
    if (more) untracked(capsule.expand);
  });
  // A Session opens expanded on its chat and collapsed on its terminal; changing view does the same.
  let shownMode = untracked(mode);
  effect(() => {
    const now = mode();
    if (now === shownMode) return;
    shownMode = now;
    untracked(now === "terminal" ? capsule.collapse : capsule.expand);
  });
  // The agent's mark, with a red dot at its corner while it needs you (present or absent: a shape, not a colour pair).
  const mark = () => (
    <View style={{ width: CAPSULE.mark, height: CAPSULE.mark }}>
      {/* Its slot is the mark's own box: the default slot (16 larger) spilled out of it, low and over the name. */}
      <AgentIcon kind={kind()} size={CAPSULE.mark} slot={CAPSULE.mark} bare />
      <If when={needsYou()}>
        <View testID="capsule-needs-you" accessibilityLabel="Needs you" class="absolute rounded-full border-sheet-surface bg-seal"
          style={{ width: CAPSULE.dot.size, height: CAPSULE.dot.size, borderWidth: CAPSULE.dot.ring, right: CAPSULE.dot.right, bottom: CAPSULE.dot.bottom }} />
      </If>
    </View>
  );
  // The room the expanded name has (its button grows to fill the capsule, whatever the name's style): a name that fits
  // it in one line of 17/600 keeps that line (wave-5 designer veto).
  const nameRoom = signal<number | null>(null);
  const nameIsLong = () => capsuleNameIsLong(title(), nameRoom());
  const nameStyle = () => {
    if (capsule.collapsed()) return { ...CAPSULE.nameCompact, lines: 1 };
    if (rail()) return { ...CAPSULE.name, lines: 1 };
    // Where it runs is the second line, so its name keeps to one.
    if (elsewhere()) return { ...(nameIsLong() ? CAPSULE.nameLong : CAPSULE.name), lines: 1 };
    return nameIsLong() ? { ...CAPSULE.nameLong, lines: 2 } : { ...CAPSULE.name, lines: 1 };
  };
  // The Brain Work this Session works on, while it is open: one bar under the header leads back to it (owner 12-09).
  const brainWork = computed(() => (props.brain ? undefined : workSurface().slips.find((slip) => slip.sessionId === props.workerId || slip.workerSessions?.some((w) => w.session_id === props.workerId))));
  const WorkBar = () => (
    <Button testID="session-work-bar" accessibilityLabel={`Open the Work: ${brainWork()!.title}`} onPress={() => props.nav.push({ name: "workDetail", workId: brainWork()!.workId })} hitSlop={{ top: 2, bottom: 2 }}
      class="min-h-[40px] flex-row items-center gap-2 rounded-xl bg-card px-3 active:opacity-70">
      <Text class="min-w-0 flex-1 text-sub line-clamp-1">{brainWork()!.title}</Text>
      <Icon name="chevron-right" size={16} color="muted-foreground" />
    </Button>
  );
  const DurabilityWarning = () => (
    <View testID="durability-warning" class="flex-row items-start gap-2 rounded-xl border border-border bg-card px-3 py-2.5">
      <Icon name="alert-circle" size={18} color="muted-foreground" />
      <View class="flex-1 gap-0.5">
        <Text class="text-sub font-semibold">Not confirmed durable</Text>
        <Text class="text-sub text-muted-foreground">{durability()}</Text>
      </View>
      <Button testID="durability-dismiss" accessibilityLabel="Dismiss durability warning" onPress={() => durability.set("")} class="active:opacity-60">
        <Text class="text-sub font-semibold text-primary">Dismiss</Text>
      </Button>
    </View>
  );
  // The trailing actions, Git, the view and ⋯, as one group (CAPSULE.action): 36 round with 2 between, so the
  // glyphs sit 16 apart; each press is 44 high and reaches half the gap. The desktop and web bar use the same group
  // with its hover and focus rings. Git sits first, only for a Session in a repository.
  const ACTION = CAPSULE.action;
  const actionSlop = { top: ACTION.slop, bottom: ACTION.slop, left: ACTION.gap / 2, right: ACTION.gap / 2 };
  const actionStyle = { width: ACTION.size, height: ACTION.size };
  const head = headerSize();
  // On the Mac's bar the actions are 28 with 16 icons (RESULT-DESIGN-PAIRS #4); the phone's capsule keeps its own.
  const barStyle = head.action ? { width: head.action, height: head.action } : actionStyle;
  const attachHover = signal(false);
  const stateWord = () => (connection() !== "connected" ? "Offline" : ended() ? "Ended" : shownWorker() ? sessionStateWord(shownWorker()!) : "Idle");
  // Mewla for Mac's bar has no second line: who runs it and where are the mark's label and the ⋯ menu's title.
  const whoLine = () => props.brain
    ? `${worker() ? presentWorker(worker()!).typeLabel : "Brain"} · workspace`
    : [shownWorker() ? presentWorker(shownWorker()!).typeLabel : "", worker()?.cwd ? pathBasename(worker()!.cwd!) : ""].filter(Boolean).join(" · ");
  const viewLabel = () => (mode() === "chat" ? "Show terminal" : "Show chat");
  const switchView = () => (props.brain ? goHome() : chooseMode(untracked(mode) === "chat" ? "terminal" : "chat"));
  // Mewla for Mac's bar (client/DESIGN.md "The strip"; owner 12-17): the view, then ⋯ at the far right with the menu (the
  // bar's right-click opens it too); the title is plain.
  const macActions = () => (
    <View testID="session-actions" class="flex-row items-center" style={{ gap: STRIP.gap }}>
      <If when={props.brain || canChat()}><HeaderAction testID="session-mode" label={viewLabel()} icon={mode() === "chat" ? "pane-terminal" : "pane-chat"} onPress={switchView} /></If>
      <If when={hasMenu()}><MoreAction ref={menuAnchor.ref} testID="session-menu" label="Session menu" held={menuHeld()} onPress={() => void menu()} /></If>
    </View>
  );
  const actions = (bar: boolean) => {
    const look = `items-center justify-center rounded-full active:bg-accent${bar ? " hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2" : ""}`;
    return (
      <View testID="session-actions" class={`shrink-0 flex-row items-center${bar ? " ml-1.5" : ""}`} style={{ gap: ACTION.gap, marginRight: bar ? 0 : ACTION.end }}>
        {/* 28, radius 8, the paperclip 16: soft at rest, ink on the well on hover, held on the well while the picker is open,
            40 % when it can't attach. Only while the page shows the terminal. */}
        <If when={bar && terminalAttach && mode() === "terminal"}>
          <Button testID="session-attach" accessibilityLabel="Attach" onPress={terminalAttach!.attach} disabled={!terminalAttach!.uploads.canAttach()}
            onMouseEnter={() => attachHover.set(true)} onMouseLeave={() => attachHover.set(false)}
            class={`items-center justify-center rounded-lg disabled:opacity-40 ${terminalAttach!.uploads.picking() ? "bg-accent" : "hover:bg-accent active:bg-accent"}`} style={barStyle}>
            <Icon name="attach" size={head.actionIcon} color={terminalAttach!.uploads.picking() || (attachHover() && terminalAttach!.uploads.canAttach()) ? "foreground" : "muted-foreground"} />
          </Button>
        </If>
        <If when={isRepo()}>
          <Button testID="session-git" accessibilityLabel={gitChanged() ? "Git, changes" : "Git"} onPress={openGit} hitSlop={actionSlop} class={look} style={bar ? barStyle : actionStyle}>
            <Icon name="git-branch" size={bar ? head.actionIcon : 22} color={gitChanged() ? "warning" : "foreground"} />
          </Button>
        </If>
        {/* Chat or terminal, remembered per Session (SPEC §4): one button showing the other view, only where the Session has a
            chat. Brain's chat is home's, so on Brain's terminal the button goes back there. */}
        <If when={props.brain || canChat()}>
          <Button testID="session-mode" accessibilityLabel={mode() === "chat" ? "Show terminal" : "Show chat"} onPress={() => (props.brain ? goHome() : chooseMode(untracked(mode) === "chat" ? "terminal" : "chat"))}
            hitSlop={actionSlop} class={look} style={bar ? barStyle : actionStyle}>
            <Icon name={mode() === "chat" ? "terminal" : "chat"} size={bar ? head.actionIcon : 22} color="foreground" />
          </Button>
        </If>
        <If when={hasMenu()}>
          <Button ref={menuAnchor.ref} testID="session-menu" accessibilityLabel="Session menu" onPress={() => void menu()} hitSlop={actionSlop} class={look} style={bar ? barStyle : actionStyle}>
            <Icon name="more-horizontal" size={bar ? head.actionIcon : 22} color="foreground" />
          </Button>
        </If>
      </View>
    );
  };
  // Collapsed, the name is a tap that expands; on the terminal, expanded, it folds the capsule again.
  const pressName = () => {
    if (untracked(capsule.collapsed)) capsule.expand();
    else if (untracked(mode) === "terminal") capsule.collapse();
  };
  const capsuleHeader = () => (
    <Capsule collapsed={capsule.collapsed} compact={Boolean(rail())} hidden={cramped} twoLines={() => !rail() && (nameIsLong() || Boolean(elsewhere()))} below={<><If when={brainWork()}><WorkBar /></If><If when={durability()}><DurabilityWarning /></If></>}>
      <If when={!rail()}><CapsuleBack /></If>
      {/* The name gets the room; a long one takes two balanced lines ending in "…" before the controls. Collapsed,
          one line of 15, ending in "…" at min(200, 52 % of the width). */}
      <Button testID="capsule-name" accessibilityLabel={capsule.collapsed() ? `${title()}, show the header` : title()} onPress={pressName}
        onLayout={({ bounds }) => {
          if (!untracked(capsule.collapsed) && !untracked(rail)) nameRoom.set(capsuleNameRoom(bounds.size.width));
        }}
        class="min-w-0 flex-row items-center rounded-full active:bg-accent"
        style={{ height: CAPSULE.control, gap: CAPSULE.markGap, paddingLeft: CAPSULE.padding, paddingRight: 6, flexGrow: capsule.collapsed() ? 0 : 1, flexShrink: 1 }}>
        {mark()}
        <View testID="session-status" class="min-w-0 shrink" style={{ maxWidth: capsule.collapsed() ? capsuleCompactNameWidth(stackWidth()) : undefined }}>
          <Text role="header" class={`font-semibold text-foreground ${nameStyle().lines === 2 ? "line-clamp-2" : "line-clamp-1"}`}
            style={{ fontSize: nameStyle().size, lineHeight: nameStyle().line }}>{title()}</Text>
          <If when={elsewhere() && !capsule.collapsed() && !rail()}><Text testID="session-elsewhere-line" class="text-caption text-muted-foreground line-clamp-1">{elsewhere()}</Text></If>
        </View>
      </Button>
      <If when={!capsule.collapsed() && !rail()}>{actions(false)}</If>
    </Capsule>
  );
  // Made once, here: a call in the page's props would be one of the getters NSH re-reads.
  const header = capsuled ? capsuleHeader() : undefined;
  // The Mac's bar actions, made once too: made again on each read, ⋯'s anchor was a copy never mounted, and its menu
  // opened at the window's top left, over the traffic lights (owner 12-17).
  const macBar = isMacApp() ? macActions() : undefined;

  return (
    <NavPage title={title()} column={mode() === "terminal" ? "full" : "reading"} headerColumn={isMacApp() ? "full" : undefined} capsule={header}
      // The side rail's: Stop while a turn runs, Git in a repository, the view, ⋯ (the capsule's actions, in its order).
      rail={[
        { id: "stop", transient: true, icon: "stop", label: stoppingFor() === activity()?.id ? "Stopping" : "Stop", onPress: () => void stop(), shown: () => activity()?.status === "running" && connection() === "connected" },
        { id: "session-git", icon: "git-branch", tone: gitChanged() ? "warning" : undefined, label: gitChanged() ? "Git, changes" : "Git", onPress: openGit, shown: () => isRepo() },
        { id: "session-mode", icon: mode() === "chat" ? "terminal" : "chat", label: mode() === "chat" ? "Show terminal" : "Show chat", onPress: () => (props.brain ? goHome() : chooseMode(untracked(mode) === "chat" ? "terminal" : "chat")), shown: () => Boolean(props.brain) || canChat() },
        { id: "session-menu", icon: "more-horizontal", label: "Session menu", onPress: () => void menu(), shown: () => hasMenu(), ref: menuAnchor.ref },
      ]}
      // One row holds the text and the controls (SPEC §11 Session header), as wide as the bar: the title gets
      // the room, the two lines end in "…" before the view button and ⋯; in the second the project
      // truncates and the state word never does. A Calendar run's title is already its run: the second line
      // is never the title again.
      {...(isMacApp() ? { headerRight: macBar, headerMenu: () => void menu() } : {})}
      headerTitle={<If when={isMacApp()} else={
        <View class="min-w-0 flex-1 flex-row items-center">
          <AgentIcon kind={kind()} size={head.mark} />
          {/* The phone's two lines; the Mac's one: the title, then its subtitle 6 after (RESULT-DESIGN-PAIRS #4). */}
          <View class={head.oneLine ? "ml-2 min-w-0 flex-1 flex-row items-baseline gap-1.5" : "ml-2 min-w-0 flex-1"}>
            {/* On the Mac's one line the title gives way first (the inspector is 440–500 wide), then the state, never under the controls. */}
            <Text role="header" class={`${head.name} text-foreground line-clamp-1${head.oneLine ? " min-w-0" : ""}`} style={head.oneLine ? { flexShrink: 1 } : undefined}>{title()}</Text>
            <If when={props.brain} else={<If when={shownWorker()}><View testID="session-status" class={head.oneLine ? "min-w-0 shrink flex-row" : "min-w-0 flex-row"}>
                <If when={projectWord()}><Text testID="session-project" class={`min-w-0 shrink ${head.sub} text-muted-foreground line-clamp-1`}>{projectWord()}</Text></If>
                <Text testID="session-state" class={`shrink-0 ${head.sub} text-muted-foreground line-clamp-1`}>{`${projectWord() ? " · " : ""}${connection() !== "connected" ? "Offline" : ended() ? "Ended" : sessionStateWord(shownWorker()!)}`}</Text>
              </View></If>}><Text testID="session-status" class={`${head.oneLine ? "min-w-0 shrink " : ""}${head.sub} text-muted-foreground line-clamp-1`}>{`${worker() ? presentWorker(worker()!).typeLabel : "Brain"} · workspace`}</Text></If>
          </View>
          {actions(true)}
        </View>
      }>
        {/* Mewla for Mac's strip (client/DESIGN.md "The strip"; CHROME-SPEC 12-17): the title alone, plain; the state, who runs it and where are the title's label and the ⋯ menu's first line (the left pane's row shows the state's mark). */}
        <View testID="session-title" accessible accessibilityLabel={whoLine() ? `${stateWord()} · ${whoLine()}` : stateWord()} class="min-w-0 flex-1 flex-row items-center">
          <Text role="header" class={`min-w-0 shrink ${head.name} text-foreground line-clamp-1`}>{title()}</Text>
        </View>
      </If>}>
      <View class="flex-1 bg-background">
        <If when={!capsuled && brainWork()}><View class="mx-3 mt-2"><WorkBar /></View></If>
        <If when={!capsuled && durability()}><View class="mx-3 mt-2"><DurabilityWarning /></View></If>
        <View class="flex-1">
          {/* Under a capsule the terminal starts below the collapsed one: an expanded capsule floats over its top
              rows and never resizes it, and the next touch in the terminal folds it again (seen, not taken). */}
          <View class="absolute inset-0 flex-col" style={{ display: mode() === "terminal" ? "flex" : "none", top: capsuled ? (cramped() ? safeArea().top : capsuleTerminalInset(safeArea().top)) : 0 }}
            onTouchStartCapture={capsuled ? () => capsule.collapse() : undefined}>
            <TerminalPane transport={transport} targetId={props.workerId} active={() => props.active() && terminalShown()} onOpenPath={(path) => openPath(path)} attach={terminalAttach}
              onClose={closable() ? closeEnded : undefined}
              noticeTop={() => notesTop() + (notesHeight() > 0 ? notesHeight() + 8 : 0)}
              program={() => (props.brain ? brain()?.host_worker?.provider || brain()?.host_executor?.provider : undefined) || (kind() === "terminal" ? undefined : kind())} />
            <View testID="terminal-notes" class="absolute left-3 right-3 gap-2" style={{ pointerEvents: "box-none", top: notesTop() }}
              onLayout={({ bounds }) => notesHeight.set(bounds.size.height)}>
            <If when={fallback()}><View testID="terminal-offline" class="gap-1.5 rounded-xl border border-border bg-card px-3 py-3">
                <Text class="text-body font-semibold">{fallback()!.title}</Text>
                <Text class="text-sub text-muted-foreground">{fallback()!.detail}</Text>
                <Text class="text-caption text-muted-foreground">{fallback()!.hint}</Text>
                <If when={!fallback()!.busy}><Button testID="terminal-offline-retry" onPress={() => resumeConnection()} class="mt-1 self-start rounded-full border border-border px-3 py-1.5 active:bg-accent">
                    <Text class="text-sub font-semibold">Retry</Text>
                  </Button></If>
              </View></If>
            {/* The chat shows its notes above the composer; the terminal shows them here (parity #37). */}
            <If when={away() && mode() === "terminal"}><View testID="terminal-away" class="rounded-xl border border-border bg-card px-3 py-2.5"><Text class="text-sub text-foreground">{away()}</Text></View></If>
            <If when={notice() && mode() === "terminal"}><View testID="terminal-notice" onPress={() => notice.set("")}
                class="rounded-xl border border-border bg-card px-3 py-2.5"><Text class="text-sub text-foreground">{notice()}</Text></View></If>
            </View>
          </View>
          {/* Its agent ended and it ran for another computer's Brain: its pane is gone, so no empty terminal. */}
          <If when={lentEnded() && mode() === "terminal"}><View class="absolute inset-0 bg-background"><NothingHere /></View></If>
          <If when={mode() === "chat"}><FileDrop testID={`file-drop-session-${props.workerId}`} class="absolute inset-0 bg-background" onFiles={() => attachDropped}>
              <ChatTimeline testID="session-chat" screens={{ thread: props.workerId }} items={shownItems} handlers={handlers} empty={() => <ChatEmpty />} scope={sessionKey} sent={sends} shown={() => props.active() && mode() === "chat"}
                capsule={capsuled ? { top: inset, reading: capsule.reading } : undefined}
                foot={{
                  shown: () => requestsHere().length > 0 || sealedHere().length > 0,
                  render: (anchor) => <RequestStack links={requestLinks} anchor={anchor} durable={durableHere} newest={newestHere} thread={{ workerId: props.workerId }} cards={requests} picked={pickedRequest} notice={(text) => notice.set(text)} draft={() => draft} onOpenTerminal={() => chooseMode("terminal")} />,
                }}
                requests={() => requestsHere().length} under={composerOver} />
              <If when={!readOnly() && !(lentEnded() && items().length === 0)}><Composer over={composerOver} text={text} placeholder={placeholder} autoFocus={hint.focusComposer} canSend={() => !uploading()} attached={() => uploads.ready().length > 0} onSend={sendComposer}
                running={() => activity()?.status === "running" && shownWorker()?.handed !== "not_sent"} stopping={() => stoppingFor() === activity()?.id} canStop={() => connection() === "connected"}
                onStop={() => void stop()} active={() => props.active() && mode() === "chat"} onRecall={recall}
                suggestion={() => offeredSuggestion(thread(), requestsHere().length > 0)}
                onFiles={attachDropped}
                attach={attach}
                beside={{
                  shown: () => Boolean(modelChip()),
                  // The Session's model beside Send while the composer is open: one line, cut short, never pushing Send.
                  render: () => <If when={modelChip()}><Button hitSlop={{ top: 4, bottom: 4 }} testID="model-chip" accessibilityLabel={modelChip()!.accessibilityLabel} onPress={() => modelOpen.set(true)}
                      class="h-9 max-w-full min-w-0 flex-row items-center gap-0.5 rounded-full px-2.5 active:bg-accent">
                      <If when={modelChip()!.pending}><Icon name="waiting" size={13} color="muted-foreground" /></If>
                      <Text testID="model-chip-label" class="min-w-0 shrink text-sub text-muted-foreground line-clamp-1">{modelChip()!.label}</Text>
                      <Icon name="chevron-down" size={14} color="muted-foreground" />
                    </Button></If>,
                }}>
                <If when={editor.edit()}><EditChip editor={editor} /></If>
                <Each of={dshRun() ? [dshRun()] : []} key={(run) => run}>{(run) => <DSHPanel transport={transport} run={{ workerId: props.workerId, processId: Number(run().split("|")[0]), startedAt: Number(run().split("|")[1]) }} />}</Each>
                <If when={away()}><DockLine testID="session-away">{away()}</DockLine></If>
                <If when={notice()}><DockLine testID="session-toast" onPress={() => notice.set("")}>{notice()}</DockLine></If>
              </Composer></If>
            </FileDrop></If>
        </View>
      </View>
      <ModelSheet open={modelOpen} onClose={() => modelOpen.set(false)} transport={transport} workerId={props.workerId} onRuntime={(selection) => runtime.set(selection)} />
      <AppSheet open={renaming()} onOpenChange={({ open }) => renaming.set(open)} popupClass="rounded-t-(--radius-sheet) bg-background py-4 gap-3" sidePadding={16} backdropClass="bg-black/40">
        <View class="gap-3 pb-6">
          <Text class="text-body font-semibold">Rename</Text>
          <Input testID="rename-input" value={renameValue()} placeholder={titled() /* its own name: what an empty field gives it */} onChange={({ value }) => renameValue.set(value)}
            class="rounded-xl border border-border bg-card px-3.5 py-2.5 text-body" />
          <View class="flex-row justify-end gap-4">
            <Button onPress={() => renaming.set(false)}><Text class="text-body text-muted-foreground">Cancel</Text></Button>
            <Button testID="rename-save" onPress={() => void saveRename()}><Text class="text-body font-semibold text-primary">Save</Text></Button>
          </View>
        </View>
      </AppSheet>
    </NavPage>
  );
}
