/**
 * A request's card in a thread (soft-final SPEC §1.1, §1.2, §11 Request card): the same object the
 * tray lists, drawn where it is answered. Brain's thread shows Brain's own requests and those of
 * the Sessions working for Brain's Work; a Session's thread shows its own. Pure: the screens
 * answer through `core/conversation/turn` with what a card names.
 */
import type { ConversationChoice } from "../conversation/conversation";
import { buildApprovalPrompt, buildMenuPrompt, type TerminalActionPrompt } from "../session/terminalActionPrompt";
import { isTrustPrompt, promptLines } from "../sessions/activity";
import type { AgentKind, TerminalFlavor } from "../sessions/workerPresentation";
import type { Worker, WorkerPrompt } from "../sessions/workers";
import type { TrayRequest } from "../tray/model";
import { choiceFromPrompt } from "./claudeChoiceModel";
import { promptRequestKey } from "./types";

/** How a question's answers go back: Brain's chat question (`answer_choice`), or a terminal's choice prompt (`answer_prompt`). */
export type ChoiceRoute = { via: "choice"; workerId: string; callId: string } | { via: "prompt"; workerId: string; promptId: string };

export type RequestCardBody =
  /** A question: one step per question, then Submit. */
  | { kind: "choice"; choice: ConversationChoice; route: ChoiceRoute }
  /** An approval, or a menu the terminal shows: Deny and Approve, or the menu's rows. */
  | { kind: "action"; prompt: TerminalActionPrompt; workerId: string; /** A plan to approve: its text, read whole before its answers. */ plan?: string }
  /** Blocked on something the computer could not read: its only action is the terminal (SPEC §2.7). */
  | { kind: "attention"; workerId: string; detail: string }
  /** An agent's sign-in: its page, the code to enter there or the field for the code the page gives, and its keys (Cancel). */
  | { kind: "signin"; workerId: string; promptId: string; link: string; code?: string; input?: string; options: TerminalActionPrompt["options"] };

export interface RequestCard {
  /** The tray request's key: the row and the card are one object. */
  key: string;
  /** The top line's kind: "Brain asks", "Approve", "Trust this folder?", "Needs you". */
  label: string;
  /** The question or what is asked: the stacked row and the sealed line read it. */
  title: string;
  /** Who asks, at the top line's right. */
  source: string;
  /** What is asked, short: a stacked row's words (the tray request's `ask`). */
  ask?: string;
  /** The plain sentence that heads the card in place of the prompt's own question (the Worker's `asking`). */
  says?: string;
  /** Brain's thread shows it (Brain's own, or a Session working for Brain's Work); a Session's thread always does. */
  inBrain: boolean;
  /** The Session the source opens; Brain's own chat question has none (it is Brain's thread). */
  sourceWorkerId?: string;
  /** Brain's own Session blocked on a prompt: the source reads "Terminal" and opens Brain's terminal. */
  terminal?: boolean;
  agent?: AgentKind;
  flavor?: TerminalFlavor;
  body: RequestCardBody;
}

/** A request answered, or passed, here: the thread keeps its quiet line (SPEC §1.2 "An answered request"). */
export interface SealedRequest {
  key: string;
  /** "Approved", "Denied", "You chose", "Answered", "Not answered". */
  verb: string;
  answer: string;
  /** A command's answer reads in mono. */
  mono?: boolean;
  title: string;
  source: string;
  /** The threads it shows in: Brain's, and the Session that asked. */
  brain: boolean;
  workerId?: string;
  /** When the computer recorded the answer (ms); a line sealed here waits for that record. */
  at?: number;
  /** Brain answered it: Brain's own step in its thread already says so. */
  byBrain?: boolean;
}

export interface RequestCardsInput {
  /** The open requests (the tray's Needs you), oldest first. */
  requests: readonly TrayRequest[];
  workers: readonly Worker[];
  brainHost?: { id: string; prompt?: WorkerPrompt } | null;
  /** Brain's pending chat question, read from its transcript. */
  brainChoice?: { callId: string; choice: ConversationChoice } | null;
  /** A Session's own pending question from its transcript, which fills a terminal choice prompt's options. */
  transcriptChoice?: { workerId: string; callId: string; choice: ConversationChoice } | null;
}

/** The thread a card list is for: Brain's, or one Session's. */
export type RequestThread = { brain: true } | { brain?: false; workerId: string };

function promptLabel(prompt: WorkerPrompt, brain: boolean): string {
  if (prompt.kind === "signin") return "Sign in";
  if (brain) return "Brain asks";
  if (isTrustPrompt(prompt)) return "Trust this folder?";
  if (prompt.kind === "approval" || prompt.kind === "permission") return "Approve";
  return "Needs you";
}

/** One request's card, or null for one with no card (an alert, a grant, a Work's question). */
export function requestCardOf(request: TrayRequest, input: RequestCardsInput): RequestCard | null {
  const hostId = input.brainHost?.id;
  const base = { key: request.key, title: request.title, source: request.source, ask: request.ask, says: request.says, inBrain: request.where === "brain", agent: request.agent, flavor: request.flavor };
  if (request.kind === "choice" && request.key.startsWith("brain-choice:")) {
    const pending = input.brainChoice;
    if (!pending || !hostId || `brain-choice:${pending.callId}` !== request.key) return null;
    return { ...base, label: "Brain asks", body: { kind: "choice", choice: pending.choice, route: { via: "choice", workerId: hostId, callId: pending.callId } } };
  }
  const workerId = request.workerId;
  if (!workerId) return null;
  const isHost = workerId === hostId;
  const worker = isHost ? undefined : input.workers.find((w) => w.id === workerId);
  const source = isHost ? { sourceWorkerId: workerId, terminal: true } : { sourceWorkerId: workerId };
  if (request.kind === "approval") {
    const approvalId = request.key.slice(`approval:${workerId}:`.length);
    const approval = worker?.approvals?.find((a) => a.id === approvalId);
    if (!approval) return null;
    // An agent's own question (agy's ask_question) asks, like Claude's; it is not an approval.
    const label = approval.kind === "question" ? "Needs you" : "Approve";
    return { ...base, ...source, label, body: { kind: "action", prompt: buildApprovalPrompt(approval, workerId), workerId } };
  }
  if (request.kind === "prompt") {
    const prompt = isHost ? input.brainHost?.prompt : worker?.prompt;
    if (!prompt || request.key !== promptRequestKey(workerId, prompt)) return null;
    const label = promptLabel(prompt, isHost);
    if (prompt.kind === "choice") {
      const transcript = input.transcriptChoice?.workerId === workerId ? input.transcriptChoice : null;
      const choice = choiceFromPrompt(prompt, transcript);
      // A question whose options only the transcript holds, read without it: the terminal answers it.
      if (!choice) return { ...base, ...source, label, body: { kind: "attention", workerId, detail: request.title } };
      return { ...base, ...source, label, body: { kind: "choice", choice, route: { via: "prompt", workerId, promptId: prompt.id } } };
    }
    if (prompt.kind === "signin" && prompt.link) {
      const options = (prompt.options ?? []).map((option) => ({ id: String(option.number), label: option.label, number: option.number }));
      return { ...base, ...source, label, body: { kind: "signin", workerId, promptId: prompt.id, link: prompt.link, code: prompt.code, input: prompt.input, options } };
    }
    const menu = buildMenuPrompt(prompt, workerId);
    if (!menu) return { ...base, ...source, label, body: { kind: "attention", workerId, detail: request.title } };
    return { ...base, ...source, label, body: { kind: "action", prompt: menu, workerId, ...(prompt.kind === "plan" && menu.requestText ? { plan: menu.requestText } : {}) } };
  }
  if (request.kind === "attention") return { ...base, ...source, label: "Needs you", body: { kind: "attention", workerId, detail: request.title } };
  return null;
}

/** Whether a request shows in a thread: Brain's shows `where: "brain"`; a Session's shows its own. */
export function requestInThread(request: TrayRequest, thread: RequestThread): boolean {
  if (thread.brain) return request.where === "brain";
  return request.workerId === thread.workerId && (request.where === "session" || request.where === "brain");
}

/** The open request cards of one thread, oldest first; a request the app cannot draw yet is left to the tray. */
export function requestCardsOf(input: RequestCardsInput, thread: RequestThread): RequestCard[] {
  const out: RequestCard[] = [];
  for (const request of input.requests) {
    if (!requestInThread(request, thread)) continue;
    const card = requestCardOf(request, input);
    if (card) out.push(card);
  }
  return out;
}

/** The open card of a stack: the one the person picked while it is open, else the oldest. */
export function openCardKey(cards: readonly RequestCard[], picked: string | null | undefined): string {
  if (picked && cards.some((card) => card.key === picked)) return picked;
  return cards[0]?.key ?? "";
}

/** A line that does not start like a sentence (a capital, then a lowercase letter): a command, a path. */
export const looksLikeCommand = (line: string) => Boolean(line) && !/^[A-Z][a-z]/.test(line);

/**
 * A terminal prompt's request as a card shows it: the question (its last line that asks), the command, and the
 * agent's description. Claude prints the description above or below the command, so the command is the first line
 * that does not start like a sentence (a capital and a lowercase letter), else the first line. The agent's
 * "Tip:" advert and "This command requires approval" are dropped: the card already says Approve. The daemon
 * should send these as fields (its prompt parser has them as lines only).
 */
export function promptParts(text: string, known?: string): { question: string; command: string; notes: string } {
  const lines = promptLines(text);
  const question = [...lines].reverse().find((line) => line.endsWith("?")) ?? "";
  const rest = lines.filter((line) => line !== question);
  if (known) {
    // The daemon named the call: it is the command, and the lines that print it ("Read(/etc/hostname)", a
    // wrapped command's parts) go, compared without whitespace; the rest is the description.
    const bare = (line: string) => line.replace(/\s+/g, "");
    const call = bare(known);
    return { question, command: known, notes: rest.filter((line) => !bare(line).includes(call) && !call.includes(bare(line))).join(" ") };
  }
  const command = rest.find(looksLikeCommand) ?? rest[0] ?? "";
  return { question, command, notes: rest.filter((line) => line !== command).join(" ") };
}

/** A sealed line's words for an action card's answer. */
export function sealAction(card: RequestCard, optionLabel: string, deny: boolean): Pick<SealedRequest, "verb" | "answer" | "mono"> {
  if (card.body.kind !== "action") return { verb: "Answered", answer: optionLabel };
  const command = promptParts(card.body.prompt.requestText ?? "", card.body.prompt.commandText).command;
  if (card.label === "Approve") return deny ? { verb: "Denied", answer: command || optionLabel, mono: Boolean(command) } : { verb: "Approved", answer: command || optionLabel, mono: Boolean(command) };
  return { verb: "You chose", answer: optionLabel };
}

/** Whether a sealed line shows in a thread. */
export function sealedInThread(sealed: SealedRequest, thread: RequestThread): boolean {
  return thread.brain ? sealed.brain : sealed.workerId === thread.workerId;
}

/**
 * The answered lines a thread's foot shows (the five newest): what was just answered, until the thread moves on.
 * The foot is now, not history. A line the thread holds as its own answered row is that row; one Brain answered is
 * Brain's own step in its thread; and once the thread has a row newer than the answer, the answer is history and the
 * foot lets it go. Owner 2026-11-17: two "Approved" lines of a delegated Worker's command, which no thread holds as a
 * row, stayed above Brain's composer for as long as the app ran, with no way to close them.
 */
export function footSealed(sealed: readonly SealedRequest[], thread: RequestThread, held?: ReadonlySet<string>, newest?: number): SealedRequest[] {
  return sealed
    .filter((s) => sealedInThread(s, thread) && !held?.has(s.key) && !s.byBrain && !(s.at != null && newest != null && newest > s.at))
    .slice(-5);
}

/** When a thread's newest row happened (ms): its last rows are its newest, a row placed where it was asked aside. */
export function newestRowAt(rows: readonly { timestamp?: string }[]): number | undefined {
  let newest: number | undefined;
  for (let index = rows.length - 1; index >= 0 && index >= rows.length - 20; index -= 1) {
    const at = rows[index]!.timestamp ? Date.parse(rows[index]!.timestamp!) : NaN;
    if (Number.isFinite(at) && (newest == null || at > newest)) newest = at;
  }
  return newest;
}

/**
 * An option row's words (SPEC §11 Request card, "A row"): the label is the text up to the first " · ", the rest
 * (else the option's description) the soft line under it. The agent's own numbering ("2. ") and a trailing "›"
 * are its terminal's, not the option's.
 */
export function optionParts(label: string, description?: string): { label: string; detail: string; recommended: boolean } {
  let bare = label.replace(/^\s*\d+[.)]\s+/, "").replace(/\s*›\s*$/, "").trim();
  // Claude's AskUserQuestion marks the option it recommends by ending its label "(Recommended)" (the wire has no
  // field for it): that is a tag on the row, not the option's text (SPEC §11 "Brain's pick").
  const recommended = /\s*\(recommended\)$/i.test(bare);
  if (recommended) bare = bare.replace(/\s*\(recommended\)$/i, "").trim();
  const at = bare.indexOf(" · ");
  if (at < 0) return { label: bare, detail: description?.trim() ?? "", recommended };
  return { label: bare.slice(0, at).trim(), detail: bare.slice(at + 3).trim() || description?.trim() || "", recommended };
}

/** A stacked request row's room (SPEC §11): 16 padding each side, the 8 pt dot and its 10 gap, the 16 pt logo and its 6 gap, 10 before it. */
const STACKED = { pad: 32, dot: 18, logo: 22, between: 10 } as const;
/** An average character of 15 pt text, as a share of its size (semibold ask, regular source). The source never shrinks, so a miss cuts only the ask. */
const STACKED_CHAR = { ask: 0.52, source: 0.49 } as const;

/**
 * Whether a stacked request row shows its source's name beside the ask (craft V02): one line is cut in one place
 * only. The ask keeps its room; the source's name shows whole or not at all (its logo stays). Unmeasured: it shows.
 */
export function stackedSourceFits(row: number | null, ask: string, source: string, size = 15): boolean {
  if (row === null || !source) return true;
  const askWidth = ask.length * size * STACKED_CHAR.ask;
  const sourceWidth = source.length * size * STACKED_CHAR.source;
  return STACKED.pad + STACKED.dot + askWidth + STACKED.between + STACKED.logo + sourceWidth <= row;
}
