/** From the Expo app's components/terminal/foldToolRuns.ts. */
import type { SemanticActionKind } from "./toolCallSemantics";
import type { TimelineItem } from "./types";
import {
  shouldAutoExpandActivity,
  splitActivityStatusDetail,
} from "./activityModel";
import type { ActivityTimelineItem } from "./activityTypes";
import { PROVIDER_ACTIVITY_ITEM_PREFIX } from "./model";
import { dayKeyFromTimestamp } from "./dates";
import { isQuietTurnEnd } from "./quietTurns";

/** Cache key for a folded run; the run's row itself keeps its first step's id. */
const TOOL_RUN_CACHE_PREFIX = "tool-run:";

type RunBucket =
  | "edit"
  | "command"
  | "read"
  | "search"
  | "code"
  | "image"
  | "other";

// The summary names at most this many kinds, most consequential first. Kinds
// beyond that stay in the row's step count and in the opened run.
const SUMMARY_PRIORITY: readonly RunBucket[] = [
  "edit",
  "command",
  "read",
  "search",
  "code",
  "image",
  "other",
];
const MAX_NAMED_BUCKETS = 3;

function bucketOf(kind: SemanticActionKind, providerToolId?: string): RunBucket {
  // A Codex code-mode cell Codex recorded no call for (toolStep.ts isCodeCell).
  if (kind === "use_tool" && providerToolId === "exec") return "code";
  switch (kind) {
    case "update_files":
      return "edit";
    case "run_command":
    case "test_app":
      return "command";
    case "read_files":
      return "read";
    case "search_code":
      return "search";
    case "view_image":
      return "image";
    default:
      return "other";
  }
}

/**
 * A tool row that carries its kind, in progress, finished or failed (owner 12-24: calls at work stood apart like
 * messages, then collapsed, which made the chat jump; one row from the first call on). Anything the person has to look
 * at stays on its own: a subagent, a streaming row, a block or any row that opens itself, the agent's own words, the
 * choice card and the provider's live row.
 */
export function isFoldableToolRow(
  item: TimelineItem,
): item is ActivityTimelineItem & { semanticKind: SemanticActionKind } {
  if (item.type !== "activity" || !item.semanticKind) return false;
  // A subagent is a piece of work in its own right, not a step to summarise.
  if (item.semanticKind === "delegate_agent") return false;
  if (item.streaming) return false;
  if (item.activityKind) return false;
  if (item.id.startsWith(PROVIDER_ACTIVITY_ITEM_PREFIX)) return false;
  if (item.statusKey?.startsWith("choice:")) return false;
  if (shouldAutoExpandActivity(item)) return false;
  const mark = splitActivityStatusDetail(item.detail, item.tone).mark;
  return item.tone === "running" || mark === null || mark === "ready" || mark === "failed";
}

/** What each kind of call in a run counts: its distinct files for edits and reads, its calls otherwise. */
function runCounts(steps: readonly ActivityTimelineItem[]): Map<RunBucket, Set<string>> {
  const counts = new Map<RunBucket, Set<string>>();
  for (const step of steps) {
    // The agent's reasoning between calls rides in the run; it is no call.
    if (step.activityKind === "reasoning") continue;
    const bucket = bucketOf(step.semanticKind ?? "use_tool", step.providerToolId);
    const keys = counts.get(bucket) ?? new Set<string>();
    counts.set(bucket, keys);
    if (bucket === "edit" || bucket === "read") {
      const paths = step.fileSummaries?.length
        ? step.fileSummaries.map((file) => file.path)
        : (step.files ?? []);
      if (paths.length > 0) {
        for (const path of paths) keys.add(`file:${path}`);
        continue;
      }
    }
    const units = Math.max(1, step.children?.length ?? 0);
    for (let unit = 0; unit < units; unit += 1) {
      keys.add(`${step.id}:${unit}`);
    }
  }
  return counts;
}

/** "Edited 1 file, ran 2 commands": what a folded run did, its most consequential kinds first. */
export function summarizeToolRun(steps: readonly ActivityTimelineItem[]): string {
  const counts = runCounts(steps);
  const present = SUMMARY_PRIORITY.filter((bucket) => counts.has(bucket));
  const named = present.slice(0, MAX_NAMED_BUCKETS);
  const phrases = named.map((bucket) =>
    phraseFor(bucket, counts.get(bucket)!.size),
  );
  return phrases
    .map((phrase, index) =>
      index === 0 ? phrase : phrase.charAt(0).toLowerCase() + phrase.slice(1),
    )
    .join(", ");
}

/** A run's icon: its most consequential kind's. */
const RUN_ICONS: Record<RunBucket, string> = {
  edit: "git-compare",
  command: "terminal",
  read: "reader",
  search: "search",
  code: "code",
  image: "image",
  other: "construct",
};

/** The names of the files a run edited or read, each once, the first three ("plan.md, app.ts"). */
function runFileNames(steps: readonly ActivityTimelineItem[]): string | undefined {
  const names: string[] = [];
  for (const step of steps) {
    const paths = step.fileSummaries?.length
      ? step.fileSummaries.map((file) => file.movePath || file.path)
      : (step.files ?? []);
    for (const path of paths) {
      const name = path.split(/[\\/]/).filter(Boolean).pop();
      // "." or ".." names a directory, never a file.
      if (name && name !== "." && name !== ".." && !names.includes(name)) names.push(name);
    }
  }
  if (!names.length) return undefined;
  return names.length > 3 ? `${names.slice(0, 3).join(", ")} + ${names.length - 3}` : names.join(", ");
}

function phraseFor(bucket: RunBucket, count: number): string {
  const many = count !== 1;
  switch (bucket) {
    case "edit":
      return `Edited ${count} ${many ? "files" : "file"}`;
    case "command":
      return `Ran ${count} ${many ? "commands" : "command"}`;
    case "read":
      return `Read ${count} ${many ? "files" : "file"}`;
    case "search":
      return many ? `Searched ${count} times` : "Searched once";
    case "code":
      return count === 1 ? "Ran code" : count === 2 ? "Ran code twice" : `Ran code ${count} times`;
    case "image":
      return `Viewed ${count} ${many ? "images" : "image"}`;
    default:
      return `Performed ${count} other ${many ? "actions" : "action"}`;
  }
}

export function foldedToolRun(
  steps: ActivityTimelineItem[],
): ActivityTimelineItem {
  const running = steps.filter((step) => step.tone === "running" && step.activityKind !== "reasoning");
  if (running.length) return runInProgress(steps, running);
  const title = summarizeToolRun(steps);
  const last = steps[steps.length - 1];
  const failed = steps.filter((step) => step.tone === "failed").length;
  const timed = steps.filter((step) => step.ledger?.durationMs !== undefined);
  const durationMs = timed.length ? timed.reduce((sum, step) => sum + (step.ledger?.durationMs ?? 0), 0) : undefined;
  const ledger = steps.some((step) => step.ledger);
  return {
    type: "activity",
    // The first step's id: the list keeps that row mounted (and the reading
    // anchor on it) when a lone row becomes a run, and when a run grows.
    id: steps[0].id,
    timestamp: last.timestamp ?? steps[0].timestamp,
    statusKey: "done",
    title,
    // Beside the summary, quiet: what failed, else the files it touched (soft-final SPEC §11 tool row). A Ledger run
    // says its time and failures on its own (owner 11-27): the steps name the files.
    detail: ledger ? undefined : failed ? `${failed} failed` : runFileNames(steps),
    ledger: ledger ? { durationMs, failed: failed || undefined } : undefined,
    tone: "neutral",
    icon: RUN_ICONS[SUMMARY_PRIORITY.find((bucket) => runCounts(steps).has(bucket)) ?? "other"],
    defaultExpanded: false,
    accessibilityLabel: title,
    steps: withRepeatsFolded(steps),
  };
}

/**
 * A run with calls at work: the newest of them, and how many run beside it. The same row, by its id, says what the run
 * did once they are done.
 */
function runInProgress(steps: ActivityTimelineItem[], running: ActivityTimelineItem[]): ActivityTimelineItem {
  const current = running[running.length - 1];
  const count = running.length > 1 ? running.length : undefined;
  return {
    type: "activity",
    id: steps[0].id,
    timestamp: steps[steps.length - 1].timestamp ?? steps[0].timestamp,
    statusKey: "running",
    title: current.title,
    tone: "running",
    icon: current.icon,
    // An older daemon's calls carry no facts; the run at work is the same row for them.
    ledger: { running: count },
    defaultExpanded: false,
    accessibilityLabel: count ? `${current.title}, ${count} running` : `${current.title}, running`,
    steps: withRepeatsFolded(steps),
  };
}

/**
 * Steps next to each other that read the same (a CI run checked again and again, code run twice) are one step with
 * a count; opened, it lists each. A failure, a row with files or a picture, and a thought always stand alone.
 */
function withRepeatsFolded(steps: ActivityTimelineItem[]): ActivityTimelineItem[] {
  const out: ActivityTimelineItem[] = [];
  let same: ActivityTimelineItem[] = [];
  const flush = () => {
    if (same.length > 1) out.push(repeatedStep(same));
    else out.push(...same);
    same = [];
  };
  for (const step of steps) {
    if (same.length && !(repeatable(step) && readsTheSame(same[0], step))) flush();
    if (repeatable(step)) same.push(step);
    else out.push(step);
  }
  flush();
  return out.length === steps.length ? steps : out;
}

function repeatable(step: ActivityTimelineItem): boolean {
  return Boolean(step.ledger) && step.activityKind !== "reasoning" && step.tone !== "failed" && step.tone !== "running" &&
    !step.files?.length && !step.fileSummaries?.length && !step.previewPath;
}

function readsTheSame(left: ActivityTimelineItem, right: ActivityTimelineItem): boolean {
  return left.title === right.title && left.icon === right.icon && left.tone === right.tone &&
    left.ledger?.target === right.ledger?.target && left.ledger?.result === right.ledger?.result && left.ledger?.more === right.ledger?.more;
}

function repeatedStep(same: ActivityTimelineItem[]): ActivityTimelineItem {
  const timed = same.filter((step) => step.ledger?.durationMs !== undefined);
  const durationMs = timed.length ? timed.reduce((sum, step) => sum + (step.ledger?.durationMs ?? 0), 0) : undefined;
  const first = same[0];
  return {
    ...first,
    // Its own id, so opening it never opens its first call (whose id the list below keeps).
    id: `${first.id}:repeats`,
    // Not the first call's own output: each call keeps its own, opened from the list.
    commandText: undefined,
    body: undefined,
    bodyKind: undefined,
    ledger: { ...first.ledger, durationMs },
    accessibilityLabel: `${first.accessibilityLabel ?? first.title}, ${same.length} times`,
    repeats: same,
  };
}

/** `running`: the newest turn is still at work. */
export type ToolRunFolder = (items: TimelineItem[], options?: { running?: boolean }) => TimelineItem[];

/**
 * Folds tool rows next to each other into one row that opens onto the real rows: what
 * it does while calls are at work, what it did once they are done. Runs end at
 * anything else (words, plans, a blocked call) and at a new day. One row stays as it is.
 *
 * Turns that ended without words (quietTurns.ts) share one run (owner 12-25: Brain settles background events that
 * way, and each left a row of its own with a message's gap around it). A turn still at work, or one that then says
 * or shows something, keeps its own run until it ends without words.
 *
 * The folder keeps the group it built for a run while that run's rows are the
 * same objects, so a streaming chunk elsewhere in a long history re-renders
 * no group.
 */
export function createToolRunFolder(): ToolRunFolder {
  let built = new Map<
    string,
    { steps: ActivityTimelineItem[]; group: ActivityTimelineItem }
  >();
  // A subagent's own steps fold the same way. Each subagent keeps its folder so
  // its groups survive a new row object for the same subagent, and its row
  // while the source row is the same object.
  let subagents = new Map<string, SubagentEntry>();
  return (items, options) => {
    const next = new Map<
      string,
      { steps: ActivityTimelineItem[]; group: ActivityTimelineItem }
    >();
    const nextSubagents = new Map<string, SubagentEntry>();
    const out: TimelineItem[] = [];
    let run: ActivityTimelineItem[] = [];
    // How many of the run's steps belong to turns that have ended without words.
    let quiet = 0;
    let changed = false;
    const emit = (run: ActivityTimelineItem[]) => {
      if (run.filter((step) => step.activityKind !== "reasoning").length < 2) {
        // Too short to fold: its calls stand alone, and the thoughts before them read as one.
        const merged = withThoughtsMerged(run);
        if (merged.length !== run.length) changed = true;
        out.push(...merged);
      } else {
        const id = `${TOOL_RUN_CACHE_PREFIX}${run[0].id}`;
        const previous = built.get(id);
        const entry =
          previous && sameSteps(previous.steps, run)
            ? previous
            : { steps: run, group: foldedToolRun(run) };
        next.set(id, entry);
        out.push(entry.group);
        changed = true;
      }
    };
    // `open`: the turn that made the steps since the last quiet end is not another of those.
    const flush = (open: boolean) => {
      if (quiet > 0 && quiet < run.length && (open || run.slice(quiet).some((step) => step.tone === "running"))) {
        emit(run.slice(0, quiet));
        emit(run.slice(quiet));
      } else {
        emit(run);
      }
      run = [];
      quiet = 0;
    };
    // The agent's finished reasoning before or between calls rides in their run (Pi, Grok and agy think before every
    // call): held until the next call takes it in, else put back where it was.
    let held: ActivityTimelineItem[] = [];
    for (const item of items) {
      if (isQuietTurnEnd(item)) {
        changed = true;
        if (run.length) {
          run.push(...held);
          held = [];
          quiet = run.length;
        }
        continue;
      }
      if (isFoldableToolRow(item)) {
        if (run.length && isNewDay(run[run.length - 1], item)) flush(false);
        run.push(...held, item);
        held = [];
        continue;
      }
      if (isRunReasoning(item)) {
        held.push(item as ActivityTimelineItem);
        continue;
      }
      // The person's own message ends the turns before it; anything else may be what the turn at hand has to show.
      flush(!(item.type === "message" && item.role === "user"));
      if (held.length > 1) changed = true;
      out.push(...mergedThoughts(held));
      held = [];
      if (
        item.type === "activity" &&
        item.semanticKind === "delegate_agent" &&
        item.steps?.length
      ) {
        const previous = subagents.get(item.id);
        const entry: SubagentEntry =
          previous && previous.source === item
            ? previous
            : foldSubagent(item, previous?.fold ?? createToolRunFolder());
        nextSubagents.set(item.id, entry);
        out.push(entry.row);
        if (entry.row !== item) changed = true;
        continue;
      }
      out.push(item);
    }
    flush(Boolean(options?.running));
    if (held.length > 1) changed = true;
    out.push(...mergedThoughts(held));
    built = next;
    subagents = nextSubagents;
    return changed ? out : items;
  };
}

/**
 * Mewla for Mac's Brain (owner 12-16, the Mac redesign: "Ran 2 commands" sat between almost every paragraph): a turn's
 * tool rows, and the thoughts between them, move to the end of the turn (before the person's next message),
 * after its words and cards, so the folder makes them one row there. A row that is not foldable (a subagent, a card)
 * stays where it was, and so does everything else; a turn with no foldable call is left as it is.
 */
export function gatherTurnTools(items: TimelineItem[]): TimelineItem[] {
  const out: TimelineItem[] = [];
  let turn: TimelineItem[] = [];
  let changed = false;
  const flush = () => {
    const tools = turn.filter((item) => isFoldableToolRow(item) || isRunReasoning(item));
    if (!tools.some((item) => isFoldableToolRow(item))) {
      out.push(...turn);
    } else {
      const rest = turn.filter((item) => !(isFoldableToolRow(item) || isRunReasoning(item)));
      const next = [...rest, ...tools];
      if (next.some((item, index) => item !== turn[index])) changed = true;
      out.push(...next);
    }
    turn = [];
  };
  for (const item of items) {
    if ((item.type === "message" && item.role === "user") || isQuietTurnEnd(item)) {
      flush();
      out.push(item);
      continue;
    }
    turn.push(item);
  }
  flush();
  return changed ? out : items;
}

function isNewDay(before: TimelineItem, after: TimelineItem): boolean {
  const one = dayKeyFromTimestamp((before as { timestamp?: string }).timestamp);
  const other = dayKeyFromTimestamp((after as { timestamp?: string }).timestamp);
  return Boolean(one && other && one !== other);
}

/** Thoughts in a row with no call to ride in are one quiet line (Grok writes a dozen between two replies). */
function mergedThoughts(held: ActivityTimelineItem[]): ActivityTimelineItem[] {
  if (held.length < 2) return held;
  return [{ ...held[0], body: held.map((thought) => (thought.body ?? "").trim()).filter(Boolean).join("\n\n") }];
}

function withThoughtsMerged(steps: ActivityTimelineItem[]): ActivityTimelineItem[] {
  const out: ActivityTimelineItem[] = [];
  let thoughts: ActivityTimelineItem[] = [];
  for (const step of steps) {
    if (isRunReasoning(step)) {
      thoughts.push(step);
      continue;
    }
    out.push(...mergedThoughts(thoughts), step);
    thoughts = [];
  }
  out.push(...mergedThoughts(thoughts));
  return out;
}

function isRunReasoning(item: TimelineItem): boolean {
  return item.type === "activity" && item.activityKind === "reasoning" && !item.streaming && item.tone !== "running";
}

type SubagentEntry = {
  source: ActivityTimelineItem;
  row: ActivityTimelineItem;
  fold: ToolRunFolder;
};

function foldSubagent(
  source: ActivityTimelineItem,
  fold: ToolRunFolder,
): SubagentEntry {
  const folded = fold(source.steps ?? []) as ActivityTimelineItem[];
  return {
    source,
    fold,
    row: folded === source.steps ? source : { ...source, steps: folded },
  };
}

function sameSteps(
  left: readonly ActivityTimelineItem[],
  right: readonly ActivityTimelineItem[],
): boolean {
  return (
    left.length === right.length &&
    left.every((step, index) => step === right[index])
  );
}
