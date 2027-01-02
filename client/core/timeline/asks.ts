/**
 * What Brain asks the person in a reply (daemon/asks): a ```mewla-ask block, a question with its answers or, without
 * answers, something only the person can do. The computer keeps each ask until it is settled (`brain_snapshot.asks`);
 * here: reading the blocks as the computer does, which ask a block is, and what its card says.
 */
import type { CalendarTransport } from "../calendar/calendar";
import type { Frame } from "../transport";

export const ASK_LANGUAGE = "mewla-ask";

export const isAskLanguage = (language: string | undefined): boolean => (language ?? "").trim().split(/\s/, 1)[0]!.toLowerCase() === ASK_LANGUAGE;

/** The button of something to do, and the answer it sends (daemon/asks Done). */
export const ASK_DONE = "Done";

/** One ask as the computer keeps it (daemon/asks Ask). */
export interface BrainAsk {
  id: string;
  todo?: boolean;
  question: string;
  choices?: string[];
  recommended?: string;
  /** The kind of phone data its button opens on the phone (core/phone/data.ts KINDS); the computer sets it, never the reply's words. */
  connect?: string;
  work_id?: string;
  thread_id?: string;
  /** The blocks that ask it, oldest first, and the ones that settled it: a reply's id and the block's place in it. */
  places: { message_id: string; block: number }[];
  settles?: { message_id: string; block: number }[];
  asked_at: string;
  closed_at?: string;
  state: "open" | "answered" | "settled" | "dismissed";
  answer?: string;
}

/** An ask block's own words. */
export interface AskBlock {
  id?: string;
  settled: boolean;
  /** What settled it, for a settled block. */
  answer: string;
  question: string;
  choices: string[];
  recommended?: string;
  todo: boolean;
}

/** `brain_snapshot.asks`, or none from a computer that keeps no asks. */
export function asksOfSnapshot(snapshot: object | null | undefined): BrainAsk[] {
  const list = (snapshot as { asks?: unknown } | null | undefined)?.asks;
  return Array.isArray(list) ? (list as BrainAsk[]).filter((ask) => ask && typeof ask.id === "string" && typeof ask.question === "string" && Array.isArray(ask.places)) : [];
}

const FENCE = /^ {0,3}(`{3,}|~{3,})[ \t]*([^`]*)$/;
const ANSWER = /^\s*([-+*•])\s+(.+)$/;
/** Codex at times closes a block that ends its reply with two backticks: no part of the ask (daemon/asks strayFence). */
const STRAY_FENCE = /^`{1,2}$/;
const MAX_CHOICES = 4;

type Run = { ask: false; lines: string[] } | { ask: true; info: string; lines: string[] };

/** A reply's lines as runs: each ask block, and the text between. A block in another fence is that fence's text. */
function runs(text: string): Run[] {
  const out: Run[] = [];
  let plain: string[] = [];
  let mark = "";
  let block: { ask: true; info: string; lines: string[] } | null = null;
  const flush = () => {
    if (plain.length) out.push({ ask: false, lines: plain });
    plain = [];
  };
  for (const line of text.split("\n")) {
    const fence = FENCE.exec(line);
    if (mark) {
      const closes = Boolean(fence && fence[1]![0] === mark[0] && fence[1]!.length >= mark.length && !fence[2]!.trim());
      if (!block) plain.push(line);
      else if (closes) {
        out.push(block);
        block = null;
      } else block.lines.push(line);
      if (closes) mark = "";
      continue;
    }
    if (fence) {
      mark = fence[1]!;
      if (isAskLanguage(fence[2])) {
        flush();
        block = { ask: true, info: fence[2]!.trim(), lines: [] };
        continue;
      }
    }
    plain.push(line);
  }
  flush();
  if (block) out.push(block);
  return out;
}

export function parseAsk(info: string, source: string): AskBlock {
  const words = info.trim().split(/\s+/).slice(1).filter((word) => !/^(?:work|connect)=/i.test(word));
  const settled = words.some((word) => word.toLowerCase() === "settled");
  const id = words.find((word) => word.toLowerCase() !== "settled" && word.toLowerCase() !== "todo");
  const lines = source.split("\n").map((line) => line.trim()).filter((line) => line && !STRAY_FENCE.test(line));
  if (settled) return { ...(id ? { id } : {}), settled, answer: lines.join(" "), question: "", choices: [], todo: false };
  const question: string[] = [];
  const choices: string[] = [];
  let recommended: string | undefined;
  for (const line of lines) {
    const answer = ANSWER.exec(line);
    if (!answer || question.length === 0) {
      if (choices.length === 0) question.push(line);
      continue;
    }
    const choice = answer[2]!.trim();
    if (choices.length >= MAX_CHOICES || choices.includes(choice)) continue;
    choices.push(choice);
    if (answer[1] === "+") recommended ??= choice;
  }
  return { ...(id ? { id } : {}), settled, answer: "", question: question.join("\n"), choices, ...(recommended ? { recommended } : {}), todo: choices.length === 0 };
}

/** The answers as they are listed: the one Brain recommends first, the others as Brain wrote them. */
export function recommendedFirst(choices: readonly string[], recommended?: string): string[] {
  return recommended && choices.includes(recommended) ? [recommended, ...choices.filter((choice) => choice !== recommended)] : [...choices];
}

const LISTED = /^(?:[·•*+-]|\d+[.)])\s/;
const ADDRESS = /https?:\/\//i;

/** A question's two parts, each with its lines: what it asks, and the list or the addresses it gives after that. */
export function questionParts(text: string): { lead: string; rest: string } {
  const lines = text.split("\n").map((line) => line.trim()).filter(Boolean);
  const at = lines.findIndex((line, index) => index > 0 && (LISTED.test(line) || ADDRESS.test(line)));
  return at < 0 ? { lead: lines.join("\n"), rest: "" } : { lead: lines.slice(0, at).join("\n"), rest: lines.slice(at).join("\n") };
}

/** A question as a title of two lines: what it asks, without its list, its addresses and their marks. */
export function questionTitle(text: string): string {
  return questionParts(text).lead.replace(/\[([^\]]+)\]\([^)]*\)/g, "$1").replace(/\*\*|`/g, "").replace(/\s+/g, " ").trim();
}

/** The ask blocks of a reply's text, in the order the computer counts them. */
export function askBlocks(text: string): { info: string; source: string }[] {
  return runs(text).flatMap((run) => (run.ask ? [{ info: run.info, source: run.lines.join("\n") }] : []));
}

/** Whether a reply offers a kind of phone data that was off (`connect=<kind>`), taken since or not. */
export const offersKind = (text: string): boolean => askBlocks(text).some((block) => /\sconnect=\S/i.test(block.info));

/** Which of a reply's ask blocks a drawn block is (its place among them), or -1: `nth` of those with the same text. */
export function askOrdinal(text: string, source: string): number {
  const blocks = askBlocks(text);
  const body = source.trim();
  const exact = blocks.findIndex((block) => block.source.trim() === body);
  if (exact >= 0) return exact;
  for (let i = blocks.length - 1; i >= 0; i--) if (blocks[i]!.source.trim().startsWith(body)) return i;
  return -1;
}

/** The ask a block asks (or settles), as the computer keeps it, and whether it is the newest block that asks it. */
export function askAt(asks: readonly BrainAsk[], messageId: string, block: number): { ask: BrainAsk; newest: boolean } | null {
  const here = (place: { message_id: string; block: number }) => place.message_id === messageId && place.block === block;
  for (const ask of asks) {
    const at = ask.places.findIndex(here);
    if (at >= 0) return { ask, newest: at === ask.places.length - 1 };
    if (ask.settles?.some(here)) return { ask, newest: false };
  }
  return null;
}

/** Whether a reply says anything beside its ask blocks. */
export const saysMoreThanAsks = (text: string): boolean => runs(text).some((run) => !run.ask && run.lines.some((line) => line.trim()));

/** A reply's text with each ask as plain words (a copy, a comic, a line that names it). */
export function readableAsks(text: string): string {
  if (!text.includes(ASK_LANGUAGE)) return text;
  return runs(text)
    .flatMap((run) => {
      if (!run.ask) return run.lines;
      const ask = parseAsk(run.info, run.lines.join("\n"));
      if (ask.settled) return ask.answer ? [`✓ ${ask.answer}`] : [];
      return ask.question ? [ask.question, ...ask.choices.map((choice) => `- ${choice}`)] : [];
    })
    .join("\n")
    .trim();
}

/** Sends the person's answer to Brain as their message; the computer closes the ask once Brain has it. */
export async function answerAsk(transport: CalendarTransport, id: string, text: string): Promise<void> {
  await askAction(transport, { id, action: "answer", text });
}

/** Takes an ask off the person's list for good; Brain is not messaged. */
export async function dismissAsk(transport: CalendarTransport, id: string): Promise<void> {
  await askAction(transport, { id, action: "dismiss" });
}

async function askAction(transport: CalendarTransport, message: Record<string, unknown>): Promise<void> {
  try {
    await transport.request<Frame>("brain_ask_action", message, { reply: "brain_ask_action", errors: ["error", "brain_ask_action_failed"], timeoutMs: 30_000 });
  } catch (error) {
    const said = error instanceof Error ? error.message : "";
    throw new Error(/timed out/.test(said) ? "Timed out. Brain may still have your answer." : said || "Couldn't send. Try again.");
  }
}
