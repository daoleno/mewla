// What the store pictures show (docs/internal/store-listing): the landing page's own everyday stories (mewla.ai: Monday's
// sales meeting, the venue for 80 guests, the home server, the weekly roundup) on the fixture's made-up computer
// "workbench", at 9:41 in the morning, as the status bar says. All of it is invented; no store names, no phone names.
import { installPlatform, platform } from "../../../core/platform";
import { FakeDaemon, type FakeDaemonState } from "../../testing/fakeDaemon";
import { scenario } from "../scenario";

/** Which moment of Brain's chat is on the screen; every scene opens the same Work, Sessions, Calendar and computers.
 *  `day` and `tickets` are the homepage's (scripts/shots/product-shots.sh home), which shows `venues` and `ask` too. */
export type StoreScene = "morning" | "goal" | "ask" | "venues" | "session" | "day" | "tickets";

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

interface Agent { id: string; provider: "claude" | "codex" | "opencode" | "agy"; name: string; act: string; minutes: number; work?: string; done?: boolean }

const SALES = "w-sales";
const VENUE = "w-venue";
const ASK_MESSAGE = "store-ask";
const CLEAR_LOGS = "sudo journalctl --vacuum-size=2G";

const AGENTS: Agent[] = [
  { id: "totals", provider: "claude", name: "Sales totals", act: "Matching 412 orders", minutes: 9, work: SALES },
  { id: "feedback", provider: "codex", name: "Feedback", act: "Reading 38 replies", minutes: 8, work: SALES },
  { id: "slides", provider: "claude", name: "Slides", act: "Building the deck", minutes: 6, work: SALES },
  { id: "forecast", provider: "opencode", name: "Next month's forecast", act: "Checking three scenarios", minutes: 5, work: SALES },
  { id: "handout", provider: "codex", name: "One-page handout", act: "Writing the summary", minutes: 3, work: SALES },
  { id: "venues", provider: "codex", name: "Venue for 80 guests", act: "Comparing 14 places", minutes: 14, work: VENUE },
  { id: "invites", provider: "claude", name: "Invitation letters", act: "Drafting for 80 guests", minutes: 4 },
  { id: "server", provider: "claude", name: "Home server", act: "Replacing a failing disk check", minutes: 11 },
  { id: "translate", provider: "opencode", name: "German translation", act: "Translating 38 strings", minutes: 8 },
  { id: "checkout", provider: "codex", name: "Flaky checkout test", act: "Rerunning the suite", minutes: 4 },
  { id: "photos", provider: "claude", name: "Trip photos", act: "Sorting 212 photos", minutes: 17 },
];

function state(scene: StoreScene): FakeDaemonState {
  const now = Date.now();
  const ago = (ms: number) => new Date(now - ms).toISOString();
  const today = (hhmm: string, days = 0) => {
    const [h, m] = hhmm.split(":").map(Number);
    const d = new Date(now);
    d.setDate(d.getDate() + days);
    d.setHours(h, m, 0, 0);
    return d.toISOString();
  };
  let seq = 0;
  const event = (fields: Record<string, unknown>, minutes: number) => ({ id: `store-${++seq}`, seq, timestamp: ago(minutes * MIN), ...fields });
  const user = (body: string, minutes: number) => event({ kind: "user_message", role: "user", body }, minutes);
  const reply = (body: string, minutes: number) => event({ kind: "assistant_message", role: "assistant", body }, minutes);
  const card = (work: string, title: string, session: string, body: string, minutes: number, patch: Record<string, unknown> = {}) =>
    event({ kind: "status", source: "work_result", status: "session.done", title, body, work_id: work, work_session_id: session, session_name: title,
      unread: false, work_review_state: "resolved", work_session_state: "finalized", work_result_current: true, ...patch }, minutes);
  const running = (work: string, title: string, session: string, minutes: number) => card(work, title, session, "", minutes, { work_result_current: false });

  const asking = scene === "ask";
  const agents = scene === "morning" || scene === "day" || scene === "tickets" ? AGENTS.slice(5) : AGENTS;
  const sessions = agents.map((a) => ({
    id: a.id, name: a.name, status: "running", project: "workbench", cwd: `/home/me/${a.id}`, command: a.provider, provider: a.provider === "agy" ? "antigravity" : a.provider,
    delegated: true, summary: "", last_output_lines: [], started_at: ago(HOUR), updated_at: ago(MIN), activity: a.act, running_since: ago(a.minutes * MIN),
  }));
  if (scene === "session") Object.assign(sessions.find((s) => s.id === "server")!, { status: "blocked", asking: "Asks permission to run a command: Clear the old logs.",
    approvals: [{ id: "ap-logs", kind: "permission", tool: "Bash", summary: CLEAR_LOGS, options: [{ id: "allow", label: "Approve", scope: "once" }, { id: "deny", label: "Deny", scope: "deny" }] }] });
  const workOf = (id: string, title: string, summary: string, percent: number) => ({
    work_id: id, revision: 2, title, status: "running", progress_mode: "owned", unread_result: false, attempt_session_id: AGENTS.find((a) => a.work === id)!.id, attempt_delegated: true,
    progress: { stage: "moving", percent }, summary, created_at: ago(12 * MIN), updated_at: ago(MIN),
    worker_sessions: AGENTS.filter((a) => a.work === id).map((a) => ({
      session_id: a.id, name: a.name, provider: a.provider === "agy" ? "antigravity" : a.provider, state: "running", summary: a.act, live: true,
      joined_at: ago((a.minutes + 1) * MIN), updated_at: ago(MIN), phase: "working",
    })),
  });

  const block = "```mewla-ask\nBook Garden Hall for Friday evening?\n+ Book it\n- Keep looking\n```";
  const table = "| Venue | Seats | Price |\n| --- | --- | --- |\n| **Garden Hall** | 90 | $850 |\n| River Loft | 85 | $1,200 |\n| The Old Mill | 120 | $1,450 |";
  const threads: Partial<Record<StoreScene, Record<string, unknown>[]>> = {
    morning: [
      user("Before Monday: the sales deck, a venue for 80 guests, and check why the home server is slow. I'm off to bed.", 9 * 60 + 50),
      reply("On it. Sleep well, I will only wake you if something needs you.", 9 * 60 + 49),
      card(SALES, "Monday's sales deck", "slides", "12 slides, checked.", 6 * 60 + 12),
      card("w-server", "Home server", "server", "Cleared 38 GB of old logs.", 4 * 60 + 40),
      card(VENUE, "Venue for 80 guests", "venues", "Garden Hall, $850.", 3 * 60 + 5),
      reply("Good morning! All three are done.", 1),
    ],
    day: [
      user("How did I sleep, and what's on today?", 3),
      reply("You slept **7 h 10 min**, 40 minutes more than last week.\n\nThree things today:\n\n- **11:00** Call Garden Hall\n- **2:30** Collect this week's sales\n- **6:00** Water the plants", 2),
    ],
    tickets: [
      user("Saturday's concert is sold out. Tell me if two seats come back.", 10 * 60 + 31),
      reply("I check the ticket page every 10 minutes and write when something changes.", 10 * 60 + 30),
      reply("Two seats are back: **row F, $64 each**.", 3 * 60 + 1),
    ],
    goal: [
      user("Get Monday's sales meeting ready.", 12),
      reply("Five agents are on it. I check each part, then put it together.", 11),
      running(SALES, "Monday's sales meeting", "totals", 10),
    ],
    ask: [
      user("Find a venue for 80 guests on Friday, under $1,000.", 62),
      { ...reply(`Garden Hall fits best: 90 seats, $850.\n\n${block}`, 2), id: ASK_MESSAGE },
    ],
    venues: [
      user("Find a venue for 80 guests on Friday, under $1,000.", 62),
      reply(`I looked at 14 places. Three are free on Friday:\n\n${table}`, 40),
      user("Garden Hall. Write the invitation.", 38),
      reply("> Join us at Garden Hall on Friday!", 36),
    ],
  };
  threads.session = threads.goal;
  const run = (command: string, minutes: number) => event({ kind: "tool_call", role: "assistant", call_id: `store-c${seq + 1}`, tool_name: "Bash", title: command,
    input: JSON.stringify({ command }), status: "completed" }, minutes);
  const server = [
    user("Why is the home server slow?", 11),
    run("df -h /", 10), run("sudo du -xh /var --max-depth=2", 9), run("journalctl --disk-usage", 9),
    reply("The disk is almost full: 38 GB of old logs.\n\n```\nFilesystem  Size  Used  Use%\n/dev/sda2   234G  225G   96%\n```", 8),
    user("Keep 2 GB, clear the rest.", 3),
  ];
  const base = scenario();
  const { timezone } = base.calendar_items![0];
  const events: [number, string, "bell" | "sync" | "flash", string][] = [
    [0, "11:00", "bell", "Call Garden Hall"], [0, "14:30", "flash", "Collect this week's sales"], [0, "18:00", "sync", "Water the plants"],
    [1, "09:00", "flash", "Weekly roundup"], [1, "16:00", "bell", "Book the train"], [3, "10:00", "bell", "Renew the passport"],
    [4, "22:00", "flash", "Back up the photos"], [6, "09:00", "flash", "Plan next week"], [9, "14:00", "bell", "Dentist"],
  ];
  return {
    ...base,
    brain: {
      chat_thread_id: "t-now",
      host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me/workspace", command: "claude", provider: "claude", started_at: ago(6 * HOUR) },
      current_work: scene === "morning" || scene === "day" || scene === "tickets" ? [] : [
        workOf(SALES, "Monday's sales meeting", "The numbers, the feedback, the slides and a one-page handout.", 60),
        workOf(VENUE, "Venue for 80 guests", "A place for 80 guests on Friday, under $1,000.", 80),
      ],
      open_work: [],
      asks: asking ? [{ id: "ask-venue", work_id: VENUE, question: "Book Garden Hall for Friday evening?", choices: ["Book it", "Keep looking"], recommended: "Book it",
        thread_id: "t-now", places: [{ message_id: ASK_MESSAGE, block: 0 }], asked_at: ago(2 * MIN), state: "open" }] : [],
    },
    worker_sessions: sessions,
    conversations: { ...base.conversations, server, "brain-host": threads[scene]! },
    history: { "t-now": threads[scene]! },
    work_items: [],
    calendar_items: events.map(([day, time, kind, title], i) => {
      const when = today(time, day);
      const item = { id: `cal-${i}`, title, status: "scheduled", next_at: when, timezone, created_at: ago(7 * DAY), updated_at: ago(DAY), revision: 1 };
      if (kind === "flash") return { ...item, kind: "scheduled_action", due_at: when, recurrence: title.startsWith("Weekly") ? "weekly" : "none", action_instruction: title, action_cwd: "/home/me" };
      return { ...item, kind: "reminder", notify_at: when, acked_at: when, recurrence: kind === "sync" ? "daily" : "none" };
    }),
  };
}

/** Installs the fixture computer on this scene. Each entry (MorningApp.tsx, …) calls it once, after `../../App`. */
export function playStore(scene: StoreScene): void {
  const daemon = new FakeDaemon({ ...state(scene), admitsInput: { reply: "On it." } });
  const secure = new Map<string, string>();
  installPlatform({
    ...platform(),
    secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
    openSocket: () => daemon.open(),
  });
}
