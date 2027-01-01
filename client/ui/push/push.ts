import { effect, host, locale, platform, Storage, lifecycle, untracked } from "nsh";
import { tray, wantedRequest } from "../tray/state";
import { openedForSomething } from "../whatsnew/state";
import { parseLink, pushLink } from "../../core/push/links";
import { liveAnswerOf, liveAnswerRequestId, widgetAddress, type LiveAnswer } from "../../core/push/live";
import { ensurePermission, expoPushToken, registerPushMessage, type DeviceToken, type PushHost } from "../../core/push/registration";
import { NotificationReporter } from "../../core/push/report";
import type { StoredServer } from "../../core/storedServerContract";
import type { Transport } from "../../core/transport";
import { startCalendarAlerts } from "../calendar/alerts";
import { deviceZone } from "../calendar/clock";
import { refreshReminders, reminderLinks, startReminderBanner } from "../calendar/ReminderBanner";
import { closeEditor } from "../calendar/Editor";
import { onBandChange } from "../more/extensions/bandState";
import { clearCalendarAlerts, loadStrongAlerts, onStrongAlertsChange, strongAlerts } from "../calendar/state";
import { current, currentTransport, onTransport, openBrainThread, ready, servers, switchTo } from "../session";
import { goHome, openCalendarItem, openPage, openSession } from "../shell/nav";
import { brainAboutWork } from "../work/AboutWork";
import { replyTo } from "../chat/hold/quote";
import { workLinks } from "../work/links";
import { showAlert } from "../shell/alert";

/**
 * Notifications and the Live surfaces, for the one current computer: this phone's push
 * registration with it (on every connection), whether the app is in front (Watch decides
 * from it whether to push), a tapped push opening the page it is about, the live
 * notification / Live Activity and the home-screen widgets following its live state,
 * and the calendar's own alerts. Links from notifications, alerts and widgets all go
 * through `openNotificationLink`.
 */
const os = platform.os === "ios" || platform.os === "android" ? platform.os : null;
const hosted = host.available() && os !== null;

const pushHost: PushHost = {
  permission: () => host.call<{ granted: boolean }>("push.permission"),
  requestPermission: () => host.call<boolean>("push.requestPermission", undefined, { timeout: 0 }),
  deviceToken: () => host.call<DeviceToken>("push.deviceToken", undefined, { timeout: 60_000 }),
};

let token: Promise<string | null> | null = null;
/** Why this install has no push token, when it has none: the phone is the only place that shows it. */
let pushProblem = "";
let pushProblemReported = "";
/**
 * This install's Expo token, once notifications are allowed. A connection only looks: the system's question comes the
 * first time there is something to tell the person (`askAtFirstNeed`), never over the first run's "Brain is home"
 * (craft V19; Brain 12-06). `ask`: may ask (once in the app's life).
 */
function expoToken(ask = false): Promise<string | null> {
  token ??= (async () => {
    const allowed = ask ? await ensurePermission(pushHost, Storage) : (await pushHost.permission()).granted;
    refreshReminders();
    if (!allowed) pushProblem = "notification permission not granted";
    return allowed ? expoPushToken(pushHost, Storage, (input, init) => fetch(input, init)) : null;
  })()
    .catch((error) => {
      pushProblem = error instanceof Error ? error.message : String(error);
      console.warn("push not registered:", pushProblem);
      return null;
    })
    .then((value) => {
      // Retry on the next connection: the permission may come later, a network error pass.
      if (!value) token = null;
      return value;
    });
  return token;
}

let liveCapable: Promise<boolean> | null = null;
const liveSupported = () => (liveCapable ??= host.call<boolean>("live.supported").then(Boolean, () => false));

async function register(transport: Transport, server: StoredServer, ask = false): Promise<void> {
  const expo = await expoToken(ask);
  if (!expo) return reportUnregistered(transport);
  if (!os || transport.state !== "connected") return;
  const message = registerPushMessage(server.id, expo, {
    timeZone: await deviceZone(),
    locale: locale(),
    platform: os,
    strongAlerts: strongAlerts(),
    liveState: await liveSupported(),
    // Android only (another app that reads them, or a band): iOS has no way for one app to read another's numbers, and its host has no such call.
    countsRead: await host.call<boolean>("live.countsRead").then(Boolean, () => false),
  });
  try {
    transport.send(message);
  } catch {
    // Dropped meanwhile: every connection registers again.
  }
}

/**
 * Without a push token the computer cannot reach this phone while the app is closed: the live notification and
 * widgets keep the last state the open app saw (12-03). The computer's log says why, once per cause.
 */
function reportUnregistered(transport: Transport): void {
  if (!pushProblem || pushProblem === pushProblemReported || transport.state !== "connected") return;
  try {
    transport.send({ type: "client_diagnostic", name: "push_unregistered", request_id: os ?? "app", body: pushProblem });
    pushProblemReported = pushProblem;
  } catch {
    // The next connection says it.
  }
}

function sendAppState(transport: Transport | null): void {
  if (transport?.state !== "connected") return;
  try {
    transport.send({ type: "app_state", app_state: lifecycle() });
  } catch {
    // The next connection reports it.
  }
}

const reporter = new NotificationReporter();

// One request at a time: the daemon keeps one widget token per device, so a second request would replace the first's.
let provisioning = false;

/** The live notification and widgets catch up with the computer's live state, and the widgets get their own token. */
async function syncLive(transport: Transport): Promise<void> {
  if (!(await liveSupported())) return;
  transport.request<{ live?: unknown }>("live_state_get", {}, { reply: "live_state", timeoutMs: 10_000 })
    .then((frame) => frame.live && host.call("live.apply", { state: JSON.stringify(frame.live) }), () => undefined);
  if (provisioning) return;
  if ((await host.call<string>("live.widgetState").catch(() => "ok")) !== "none") return tellWidgetAddress(transport);
  const at = widgetAddress(transport.server);
  if (!at) return void host.call("live.configureWidgetPushed").catch(() => {});
  provisioning = true;
  try {
    const frame = await transport.request<{ token?: string }>("widget_token_issue", {}, { reply: "widget_token", timeoutMs: 10_000 });
    if (frame.token && currentTransport() === transport) await host.call("live.configureWidget", { ...at, token: String(frame.token) });
  } catch {
    // The next connection asks again.
  } finally {
    provisioning = false;
  }
}

/** The widgets fetch where the app now reaches the computer: once its transport key is known, only encrypted. */
function tellWidgetAddress(transport: Transport): void {
  const at = widgetAddress(transport.server);
  if (at && currentTransport() === transport) void host.call("live.widgetAddress", at).catch(() => {});
}

let pendingAnswer: LiveAnswer | null = null;

/** The answer a live notification's chip or a widget carries, sent once (a stable request id) when connected. */
function sendLiveAnswer(transport: Transport | null): void {
  const answer = pendingAnswer;
  if (!answer || transport?.state !== "connected") return;
  pendingAnswer = null;
  const requestId = liveAnswerRequestId(answer);
  const failed = (message: string) => {
    stops.forEach((stop) => stop());
    void showAlert({ title: "Couldn't send that answer", description: message, actions: [{ id: "ok", label: "OK" }] }).catch(() => {});
  };
  const timer = setTimeout(() => failed("Timed out. The answer may still have reached Brain."), 30_000);
  const stops = [
    () => clearTimeout(timer),
    transport.on("live_answer", (frame) => frame.request_id === requestId && stops.forEach((stop) => stop())),
    transport.on("error", (frame) => {
      if (frame.request_id === requestId) failed(String(frame.message || "That answer could not be sent."));
    }),
  ];
  try {
    transport.send({ type: "live_answer", request_id: requestId, question_id: answer.questionId, choice_index: answer.choiceIndex });
  } catch {
    pendingAnswer = answer;
    stops.forEach((stop) => stop());
  }
}

let waitingLink: string | null = null;

/**
 * Opens what a notification, an alert or a widget points at: its computer first (one
 * that is paired; another computer's link opens nothing of it), then the page.
 */
export function openNotificationLink(url: string): void {
  // The person came for this: What's New waits until they come back to Brain on their own.
  openedForSomething();
  // A cold start's tap comes before the computers are loaded: it waits for them.
  if (!ready()) {
    waitingLink = url;
    return;
  }
  const link = parseLink(url);
  if (!link) return;
  const serverId = link.params.serverId;
  if (serverId && serverId !== current()?.id) {
    const target = servers().find((s) => s.id === serverId);
    if (!target) return;
    // The editor holds the last computer's item: it closes with the switch.
    closeEditor();
    switchTo(target);
    openNotificationLink(url);
    return;
  }
  // Each opens its page on home, so Back leads home (SPEC §3.8).
  switch (link.section) {
    case "computer":
      if (link.path[0] === "providers") return openPage({ name: "computer" }, { name: "settings-providers" });
      return;
    case "calendar": {
      const id = link.params.id;
      if (!id) return openPage({ name: "calendar" });
      return openPage({ name: "calendar" }, { name: "item", id }, ...(link.params.run ? [{ name: "run" as const, itemId: id, runId: link.params.run }] : []));
    }
    case "live":
      goHome();
      pendingAnswer = liveAnswerOf(link);
      sendLiveAnswer(currentTransport());
      return;
    case "brain":
      // A Brain notification names its thread: a past one opens read-only.
      if (link.params.thread) openBrainThread(link.params.thread);
      if (link.path[0] === "work" && link.path[1]) return openPage({ name: "workDetail", workId: link.path[1] });
      return goHome();
    case "sessions":
      // mewla://sessions/<id> opens that Session of the current computer; the inbox push opens the tray.
      // `from` and `work`: an "Open on …" that switched here, so a Session with nothing to read leads back.
      if (link.path[0]) return openPage({ name: "session", workerId: link.path[0], ...(link.params.from ? { from: { serverId: link.params.from, ...(link.params.work ? { workId: link.params.work } : {}) } } : {}) });
      // `ask`: the question the notification is about opens in its Needs you row, ready to answer (tray/NeedsYou.tsx).
      goHome({ tray: true });
      return wantedRequest.set(link.params.ask ?? "");
    case "friends": {
      // Friends' own pushes: its drafts, its notifications, or a post it made by itself.
      if (link.path[0] === "post" && link.path[1]) return openPage({ name: "computer" }, { name: "friends" }, { name: "friends-post", id: link.path[1] });
      const list = link.path[0] === "drafts" ? "friends-drafts" : link.path[0] === "notifications" ? "friends-notifications" : null;
      return openPage({ name: "computer" }, { name: "friends" }, ...(list ? [{ name: list } as const] : []));
    }
  }
}

/**
 * The first time something needs the person while the app is in front (a request, a question: the tray's Needs you),
 * the system asks for notifications, so the next one can reach them when the app is away; then this phone registers.
 * Once per run; `ensurePermission` asks at most once in the app's life.
 */
function askAtFirstNeed(): void {
  let asked = false;
  effect(() => {
    if (asked || lifecycle() !== "active" || tray().needs.length === 0) return;
    asked = true;
    untracked(() => {
      token = null;
      const transport = currentTransport();
      const server = current();
      if (transport && server) void register(transport, server, true);
      else void expoToken(true);
    });
  });
}

export function startNotifications(): void {
  // From a Work's page, over it: Back returns to the Work (a notification's own link opens on home instead).
  workLinks.openSession = (sessionId: string) => openSession(sessionId);
  workLinks.openCalendarItem = (itemId, runId) => openCalendarItem(itemId, runId);
  // Ask Brain on a Work's page: Brain's chat with the Work attached to the draft; the person types, nothing is sent.
  workLinks.askBrain = (work) => {
    replyTo(null);
    brainAboutWork.set(work);
    goHome();
  };
  startCalendarAlerts();
  // Calendar's Enable granted notifications: register this phone now.
  reminderLinks.granted = () => {
    token = null;
    const transport = currentTransport();
    const server = current();
    if (transport && server) void register(transport, server);
  };
  effect(() => {
    if (!ready() || waitingLink === null) return;
    const url = waitingLink;
    waitingLink = null;
    openNotificationLink(url);
  });
  if (!hosted) return;
  askAtFirstNeed();

  void loadStrongAlerts();
  startReminderBanner();
  onTransport((transport, server) => {
    void host.call("live.setCurrentServer", { serverId: server.id }).catch(() => {});
    const connected = () => {
      sendAppState(transport);
      void register(transport, server);
      reporter.flush(server.id, (report) => transport.send({ ...report }));
      sendLiveAnswer(transport);
      void syncLive(transport);
    };
    // Out of sight too (Transport `whileAway`): a notification's answer goes out, and the live notification and
    // widgets keep up, with the app in the background.
    const stops = [
      transport.on("connected", connected, { whileAway: true }),
      // The computer keeps the app's state per socket: a moved connection's new socket is told it again.
      transport.on("moved", () => {
        sendAppState(transport);
        tellWidgetAddress(transport);
      }, { whileAway: true }),
      transport.on("live_state", (frame) => {
        if (frame.live) void host.call("live.apply", { state: JSON.stringify(frame.live) }).catch(() => {});
      }, { whileAway: true }),
      onStrongAlertsChange(() => void register(transport, server)),
      onBandChange(() => void register(transport, server)),
    ];
    if (transport.state === "connected") connected();
    return () => stops.forEach((stop) => stop());
  });
  // Another computer: the calendar editor of the last one closes (the stack returns home in the shell).
  let lastServer: string | null = null;
  effect(() => {
    const id = current()?.id ?? null;
    if (lastServer && id !== lastServer) closeEditor();
    if (id) lastServer = id;
  });
  // No computer left: nothing of the last one may stay on the phone.
  effect(() => {
    if (current()) return;
    void host.call("live.setCurrentServer", { serverId: "" }).catch(() => {});
    clearCalendarAlerts();
  });
  effect(() => {
    lifecycle();
    sendAppState(currentTransport());
  });
  host.on<{ data?: Record<string, string> }>("push.opened", (payload) => {
    const data = payload?.data;
    const server = reporter.tapped(data);
    const transport = currentTransport();
    if (server && server === current()?.id && transport?.state === "connected") reporter.flush(server, (report) => transport.send({ ...report }));
    const url = pushLink(data);
    if (url) openNotificationLink(url);
  });
}
