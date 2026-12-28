import type { BrainWorkShown } from "./types";
import type { WorkDeliverable, WorkThreadItem } from "./thread";

/**
 * A Work's Process as the page draws it in place (owner 12-09): one plain row per round of a Worker, newest last.
 * The rows come from the steps the progress judge wrote (daemon brain/shown.go ShownStep); a Work judged before them
 * has none, and its rows are counted from its thread instead (what the person said, what each Worker delivered, the
 * judge's lines, how it ended). No text is parsed here.
 */

export type StepKind = "delivered" | "sent_back" | "asked" | "accepted" | "waiting";

export type ProcessChip = WorkDeliverable;

export type ProcessRow =
  /** A round that ended: when it ran (`from`..`at`), what it came back with, how it ended and why. */
  | { type: "round"; id: string; from?: number; at: number; kind: StepKind; text: string; note?: string; session?: string; chips: ProcessChip[] }
  /** A Worker running now: the row the Session button is solid on. */
  | { type: "live"; id: string; from?: number; text: string; session: string }
  /** What Brain wrote on where the Work stands (`brain`, not in its chat); else a row of a Work judged before steps, counted from its thread. */
  | { type: "line"; id: string; at: number; what: "you" | "answer" | "brain" | "started" | "delivered" | "status" | "stopped" | "closed"; text?: string; session?: string; chips: ProcessChip[] };

/** The Workers running on the Work now, as the page's worker lines know them. */
export type LiveWorker = { session: string; since?: number; name: string };

export type ProcessInput = {
  shown?: BrainWorkShown;
  thread: readonly WorkThreadItem[];
  deliverables: readonly WorkDeliverable[];
  /** The Workers running now. */
  live: readonly LiveWorker[];
  /** When the Work began (ISO): where its first round starts. */
  created?: string;
};

/** At most this many chips beside a round; pull requests first. */
export const PROCESS_CHIPS = 5;

const KINDS: readonly string[] = ["delivered", "sent_back", "asked", "accepted", "waiting"];

const time = (at: string | undefined) => {
  const ms = at ? Date.parse(at) : NaN;
  return Number.isFinite(ms) ? ms : undefined;
};

/** The deliverables a round brought: made after the round before it ended, up to its own end. */
function chipsBetween(deliverables: readonly WorkDeliverable[], from: number | undefined, to: number): ProcessChip[] {
  const within = deliverables.filter((d) => {
    const at = time(d.at);
    return at !== undefined && at <= to && (from === undefined || at > from);
  });
  const prs = within.filter((d) => d.kind === "pull_request");
  const rest = within.filter((d) => d.kind !== "pull_request");
  return [...prs, ...rest].slice(0, PROCESS_CHIPS);
}

/** What Brain wrote on where the Work stands: its chat leaves it out (daemon brain/aside.go), so it is here. */
function brainLine(item: WorkThreadItem): ProcessRow[] {
  const text = item.kind === "brain" && item.state === "progress" ? item.text?.trim() : "";
  return text ? [{ type: "line", id: item.id, at: time(item.at) ?? 0, what: "brain", text, chips: [] }] : [];
}

function linesFromThread(input: ProcessInput): ProcessRow[] {
  const rows: ProcessRow[] = [];
  let started = false;
  for (const item of input.thread) {
    const at = time(item.at) ?? 0;
    switch (item.kind) {
      case "person":
        if (item.text?.trim()) rows.push({ type: "line", id: item.id, at, what: "you", text: item.text.trim(), chips: [] });
        break;
      case "question":
        if (item.answer?.trim()) rows.push({ type: "line", id: item.id, at, what: "answer", text: item.answer.trim(), chips: [] });
        break;
      case "dispatch":
        // One "Started" for a Worker's first brief; a later brief to the same Worker is not another start.
        if (item.session_id && !started) rows.push({ type: "line", id: item.id, at, what: "started", session: item.session_id, chips: [] });
        if (item.session_id) started = true;
        break;
      case "worker": {
        const keys = new Set(item.files ?? []);
        const chips = input.deliverables.filter((d) => keys.has(d.key)).slice(0, PROCESS_CHIPS);
        rows.push({ type: "line", id: item.id, at, what: "delivered", session: item.session_id, chips });
        break;
      }
      case "brain":
        rows.push(...brainLine(item));
        break;
      case "updates":
        for (const line of item.lines ?? []) {
          const text = line.text.trim();
          if (text) rows.push({ type: "line", id: `${item.id}:${line.at}`, at: time(line.at) ?? at, what: "status", text, chips: [] });
        }
        break;
      case "system":
        if (item.state === "stopped") rows.push({ type: "line", id: item.id, at, what: "stopped", text: item.text, session: item.session_id, chips: [] });
        else if (item.state === "done" || item.state === "closed" || item.state === "cancelled") rows.push({ type: "line", id: item.id, at, what: "closed", chips: [] });
        break;
      default:
        break;
    }
  }
  rows.sort((a, b) => (a.type === "line" && b.type === "line" ? a.at - b.at : 0));
  // The judge's lines say where the Work stands, again and again with a word changed: of a run of them with nothing
  // else between, the newest is the one that stands.
  return rows.filter((row, index) => !(row.type === "line" && row.what === "status" && (rows[index + 1] as ProcessRow | undefined)?.type === "line" && (rows[index + 1] as { what?: string }).what === "status"));
}

function roundsFromSteps(input: ProcessInput): ProcessRow[] {
  const rows: ProcessRow[] = [];
  let from = time(input.created);
  for (const step of input.shown?.steps ?? []) {
    const at = time(step.at);
    if (at === undefined || !KINDS.includes(step.kind) || !step.text) continue;
    if (from !== undefined && from > at) from = undefined; // a range never runs backwards
    rows.push({
      type: "round", id: `step:${step.at}`, from, at, kind: step.kind as StepKind, text: step.text, note: step.note || undefined,
      session: step.session_id || undefined, chips: chipsBetween(input.deliverables, from, at),
    });
    from = at;
  }
  return rows;
}

/** A Work's Process rows, oldest first; the Workers running now close them. `mode` says which source they came from. */
export function processRows(input: ProcessInput): { mode: "steps" | "lines"; rows: ProcessRow[] } {
  const steps = roundsFromSteps(input);
  const mode = steps.length ? "steps" : "lines";
  const at = (row: ProcessRow) => (row.type === "live" ? Infinity : row.at);
  const rows = mode === "steps" ? [...steps, ...input.thread.flatMap(brainLine)].sort((a, b) => at(a) - at(b)) : linesFromThread(input);
  const last = steps.length ? (steps[steps.length - 1] as Extract<ProcessRow, { type: "round" }>).at : undefined;
  const alone = input.live.length === 1;
  for (const worker of input.live) {
    const text = alone ? input.shown?.line?.trim() || worker.name : worker.name;
    // The judge's newest line is what the running row says (owner 12-17): it is never also a line above it.
    for (let i = rows.length - 1; i >= 0; i--) {
      const row = rows[i]!;
      if (row.type === "line" && row.what === "status" && row.text === text) { rows.splice(i, 1); break; }
    }
    rows.push({ type: "live", id: `live:${worker.session}`, from: worker.since ?? last, text, session: worker.session });
  }
  return { mode, rows };
}

/** How many of the newest rows stay out of "Earlier": the page stays calm on a long Work. */
const RECENT = { steps: 2, lines: 4 } as const;
/** Fewer rows than this show whole: folding two rows away is no relief. */
const WHOLE = { steps: 4, lines: 8 } as const;

export function foldProcess<T>(rows: readonly T[], mode: "steps" | "lines"): { earlier: T[]; recent: T[] } {
  if (rows.length <= WHOLE[mode]) return { earlier: [], recent: [...rows] };
  const cut = rows.length - RECENT[mode];
  return { earlier: rows.slice(0, cut), recent: rows.slice(cut) };
}

/** The count the Process row ends with: the rounds, not the lines of a thread. */
export function processCount(rows: readonly ProcessRow[]): number {
  return rows.length;
}

/**
 * The Worker's own report behind a row, for the sheet it opens: a round's is the last report its Worker sent by the
 * time the round ended (and after the round before it), a delivery line's is its own item.
 */
export function reportOf(row: ProcessRow, thread: readonly WorkThreadItem[]): WorkThreadItem | undefined {
  if (row.type === "line") return row.what === "delivered" ? thread.find((item) => item.id === row.id && item.kind === "worker" && item.text?.trim()) : undefined;
  if (row.type !== "round") return undefined;
  const slack = 2 * 60_000;
  let found: WorkThreadItem | undefined;
  for (const item of thread) {
    if (item.kind !== "worker" || !item.text?.trim() || (row.session && item.session_id && item.session_id !== row.session)) continue;
    const at = time(item.at);
    if (at === undefined || at > row.at + slack || (row.from !== undefined && at < row.from - slack)) continue;
    found = item;
  }
  return found;
}
