/**
 * What a Session is doing, in words, for its tray row's line (SPEC §11 Tray row: "the line 15/20 soft").
 * Never the terminal's own text: `last_output_lines` is the provider's screen (its status footer, the
 * prompt Brain pasted in), so it is never read here.
 */
import { collapsedToolLabel } from "../timeline/toolCallSemantics";
import { DateStyle, formatDate } from "../timeline/dates";
import type { Worker, WorkerApproval, WorkerPrompt } from "./workers";
import { HANDED_WORD } from "./workerStatusPresentation";

/**
 * A provider's status footer as the daemon read it off the terminal ("⏵⏵ bypass permissions on (shift+tab
 * to cycle)", "⏸ manual mode on · ? for shortcuts"): the screen's chrome, never what the thing is doing.
 * Claude Sessions on current daemons report it as their summary.
 */
export function isTerminalFooter(text: string | undefined): boolean {
  const line = text?.trim() ?? "";
  if (!line) return false;
  return /^[⏵⏸⏴⏯▶►]/u.test(line) || /shift\s*\+\s*tab to cycle|\?\s*for shortcuts/i.test(line);
}

/** A summary as a row shows it: one line, and nothing when it is the terminal's footer. */
export function readableSummary(text: string | undefined): string {
  const line = text?.replace(/\s+/g, " ").trim() ?? "";
  return line && !isTerminalFooter(line) ? line : "";
}

/**
 * The words `sessionActivity` falls back to that only name the state: "Working" under Running, "Idle" under
 * Idle, "Done" under Done. They repeat the row's section and its dot, so a row says something else instead.
 * A phase ("Verifying"), "Failed" and what it asks you say something, so they are not here.
 */
export const BARE_STATE_WORDS: ReadonlySet<string> = new Set(["Working", "Idle", "Waiting", "Done"]);

/** An AskUserQuestion "approval" is a question in the chat, not a decision. */
export function isQuestionApproval(approval: WorkerApproval): boolean {
  return approval.tool?.trim().toLowerCase() === "askuserquestion";
}

/** A prompt line that says nothing about this request: the agent's tips and its "requires approval" boilerplate. */
export const isPromptNoise = (line: string) => /^tip:/i.test(line) || /^this command requires approval\.?$/i.test(line);

/**
 * A prompt's request as lines that say something: trimmed, without the noise. Older daemons send Claude's Tip
 * too, and a narrow terminal wraps it ('… choose "switch to auto' / 'mode" below'): a Tip goes with the lines
 * that close its open quote, and a first line that only closes a quote is such a tail.
 */
export function promptLines(text: string): string[] {
  const out: string[] = [];
  let inTip = false;
  const odd = (line: string) => (line.match(/"/g)?.length ?? 0) % 2 === 1;
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    // A daemon that strips the Tip's first line (main 3f244931) leaves its wrapped tail ('mode" below') first.
    if (out.length === 0 && !inTip && line && odd(line) && !/^tip:/i.test(line)) continue;
    if (inTip) {
      if (line && (line.match(/"/g)?.length ?? 0) % 2 === 1) inTip = false;
      continue;
    }
    if (/^tip:/i.test(line)) {
      inTip = (line.match(/"/g)?.length ?? 0) % 2 === 1;
      continue;
    }
    if (line && !isPromptNoise(line)) out.push(line);
  }
  return out;
}

/** What a terminal prompt asks: the open question, else the call's line (`summary`), else the request's first line past tips, else its title. */
export function promptTitle(prompt: WorkerPrompt): string {
  if (prompt.kind === "signin") return prompt.title || "Sign in";
  if (prompt.kind === "choice") return prompt.questions?.find((q) => !q.answered)?.question || prompt.title || "A question";
  // The call the prompt is for, as the daemon names it (WIRE §7): "curl -sI https://example.org", "/etc/hostname".
  if (prompt.summary) return prompt.summary;
  const request = prompt.request ? promptLines(prompt.request)[0] : undefined;
  return request || prompt.title || "Waiting for confirmation";
}

/** The input field a call's one-line summary (the daemon's `summary`: the command, the file, the URL) stands for. */
const SUMMARY_FIELD: Record<string, string> = {
  Bash: "command", Read: "file_path", Edit: "file_path", MultiEdit: "file_path", Write: "file_path", NotebookEdit: "notebook_path",
  Grep: "pattern", Glob: "pattern", WebFetch: "url", WebSearch: "query", Task: "description",
};

/**
 * A tool call in the thread's tool-row words ("Run ping -c 50 127.0.0.1", "Edit src/pricing.tsx"), from its tool and the
 * one line the daemon gives for it: the tray, the stacked rows and the card say a call the way its row says it.
 */
export function toolWords(tool: string | undefined, summary: string | undefined): string {
  const line = summary?.split(/\r?\n/)[0]?.trim() ?? "";
  if (!tool?.trim()) return line;
  const field = SUMMARY_FIELD[tool.trim()] ?? "command";
  const input = line ? JSON.stringify({ [field]: line }) : undefined;
  return collapsedToolLabel({ toolName: tool.trim(), input, command: field === "command" && line ? line : undefined }).title || line;
}

/**
 * What a request asks, short, for the line under its source (SPEC §11 Tray row, Needs you): the request's summary,
 * a call in its tool row's words, a folder trust as "Trust this folder?", else the question or its first line.
 */
/**
 * A folder-trust prompt: Claude's "Yes, I trust this folder", Codex's "Do you trust the contents of this directory?".
 * The word alone is not one: Claude's security notes say "only use it with code you trust".
 */
export function isTrustPrompt(prompt: WorkerPrompt): boolean {
  if (prompt.kind !== "startup") return false;
  const asks = /\btrust (?:this|the) (?:folder|files|contents|directory|workspace)\b/i;
  return asks.test(`${prompt.title} ${prompt.request ?? ""}`) || (prompt.options ?? []).some((option) => asks.test(option.label));
}

/** The longest question a row shows whole as its ask; a longer one gives its short name instead (craft plan V07). */
const ASK_WHOLE = 32;

export function promptAsk(prompt: WorkerPrompt): string {
  if (prompt.kind === "signin") return prompt.title || "Sign in";
  if (isTrustPrompt(prompt)) return "Trust this folder?";
  if (prompt.kind === "choice") {
    // A question too long for one row reads by its own short name: Claude's header chip ("Trial length"), else the
    // prompt's title when that is not the question again.
    const open = prompt.questions?.find((q) => !q.answered);
    const question = open?.question?.trim() ?? "";
    const title = prompt.title?.trim() ?? "";
    if (question && question.length > ASK_WHOLE) return open?.header?.trim() || (title && title !== question && title.length <= ASK_WHOLE ? title : question);
  }
  if ((prompt.kind === "permission" || prompt.kind === "approval") && prompt.tool) return toolWords(prompt.tool, prompt.summary);
  return promptTitle(prompt);
}

/** A reported decision, short: its call in the tool row's words, else its summary's first line. */
export function approvalAsk(approval: WorkerApproval): string {
  return approval.tool ? toolWords(approval.tool, approval.summary) : approvalTitle(approval);
}

/** What a reported decision asks: its summary's first line, else its tool. */
export function approvalTitle(approval: WorkerApproval): string {
  return approval.summary?.split(/\r?\n/)[0]?.trim() || approval.tool || "Waiting for confirmation";
}

/**
 * An agent asleep within its turn until a time it named (Codex's Persistent mode, whose own footer says "∞ Sleeping"):
 * it is at work, a message wakes it. Empty while it is awake.
 */
export function sleepingLine(worker: Pick<Worker, "status" | "asleep_until"> | undefined): string {
  if (!worker?.asleep_until || worker.status !== "running") return "";
  return `∞ Sleeping until ${formatDate(new Date(worker.asleep_until), DateStyle.time)}`;
}

/** A reported phase as the line says it while nothing else is reported. */
const PHASE_WORDS: Record<string, string> = {
  starting: "Starting",
  reading: "Reading",
  planning: "Planning",
  working: "Working",
  verifying: "Verifying",
  reporting: "Reporting",
};

/**
 * The line, in order: what it asks you (a decision, the prompt on its terminal, "Waiting for you"); what it
 * reported through `mewla worker progress` (a summary sent with a phase or an event kind, while it runs or
 * once it is done); else its state in a word ("Working", "Verifying", "Idle", "Done"). A summary without a
 * report is the daemon reading the terminal, and a blocked, failed or idle Session's summary is the screen's
 * last line even after a report, so those fall to the word.
 */
export function sessionActivity(worker: Pick<Worker, "status" | "summary" | "phase" | "event_kind" | "needs_attention" | "prompt" | "approvals" | "asking" | "activity" | "activity_tool" | "activity_summary" | "progress_refused" | "relaunch" | "handed" | "asleep_until">): string {
  if (worker.asking) return worker.asking;
  const decision = (worker.approvals ?? []).find((approval) => !isQuestionApproval(approval));
  if (decision) return approvalTitle(decision);
  if (worker.prompt) return promptTitle(worker.prompt);
  if (worker.needs_attention) return "Waiting for you";
  // Its report did not land, so what it said reached no one: say so, with the computer's reason.
  if (worker.progress_refused) return `Report not recorded: ${worker.progress_refused.replace(/^progress report refused:\s*/i, "")}`;
  // Its agent's program ended and Mewla started it again, or would not: the computer's words, until the agent shows more.
  if (worker.relaunch) return worker.relaunch.line;
  // What it was last handed is not read yet, or never was: neither the turn before it nor the tool still running says so.
  if (worker.handed) return HANDED_WORD[worker.handed];
  const sleeping = sleepingLine(worker);
  if (sleeping) return sleeping;
  // The tool call it started last, from its hook (WIRE §9): data, not terminal text, so no footer gate. With its
  // parts it reads as its tool row does ("Run ping …"); a daemon from before them sends the line alone.
  if (worker.status === "running" && worker.activity_tool) return toolWords(worker.activity_tool, worker.activity_summary) || worker.activity || "";
  if (worker.status === "running" && worker.activity) return worker.activity;
  const reported = Boolean(worker.event_kind?.trim() || worker.phase?.trim()) && (worker.status === "running" || worker.status === "done");
  const summary = reported ? readableSummary(worker.summary) : "";
  if (summary) return summary;
  switch (worker.status) {
    case "running": return PHASE_WORDS[worker.phase?.trim().toLowerCase() ?? ""] ?? "Working";
    case "blocked": return "Waiting";
    case "done": return "Done";
    case "failed": return "Failed";
    default: return "Idle";
  }
}

/**
 * How long the current turn has run, in SPEC §11's one form (the Working line, tray rows, Work card and Work
 * detail rows): "16s" under a minute, "12m" under an hour, "2h 57m" under a day, then "1d 3h". Units always,
 * and a space between the parts, so it never reads as a clock. Empty without a start.
 */
export function elapsedShort(since: number | undefined, now: number): string {
  if (!since || !Number.isFinite(since)) return "";
  const seconds = Math.max(0, Math.floor((now - since) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  const parts = (big: number, bigUnit: string, small: number, smallUnit: string) => (small ? `${big}${bigUnit} ${small}${smallUnit}` : `${big}${bigUnit}`);
  return hours < 24 ? parts(hours, "h", minutes % 60, "m") : parts(Math.floor(hours / 24), "d", hours % 24, "h");
}

/**
 * Whether a Session's thread shows its "Working" line (SPEC §11 Working line): only while the agent works on a
 * turn, so never while one of its requests is open (a prompt, a decision) nor once the daemon says it is
 * blocked or ended. An idle-or-older daemon's `unknown` leaves it to the transcript's own activity.
 */
export function workingLineShown(worker: Pick<Worker, "status" | "prompt" | "approvals" | "handed"> | undefined, transcriptRunning: boolean): boolean {
  if (!transcriptRunning) return false;
  if (!worker) return true;
  // Its agent stopped without the message: a transcript cut off mid-turn still reads as running.
  if (worker.handed === "not_sent") return false;
  if (worker.prompt || (worker.approvals ?? []).some((approval) => !isQuestionApproval(approval))) return false;
  return worker.status === "running" || worker.status === "unknown";
}

/** When the Working line's run began: the daemon's `running_since` (WIRE §9), else the transcript's turn start. */
export function workingSince(worker: Pick<Worker, "running_since"> | undefined, transcriptStart: string | undefined): string | undefined {
  return worker?.running_since ? new Date(worker.running_since).toISOString() : transcriptStart;
}
