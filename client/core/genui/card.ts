/**
 * An agent's UI card in a reply (daemon/genui): one TSX module in a ```mewla-ui block, which the computer builds and
 * the app runs in an engine of its own inside the chat row (ui/chat/genui). Here: reading the blocks, a card's
 * identity, and the two messages a card sends its agent, as the person's (a press) or as Mewla's (its error), which
 * the thread itself keeps, so every device and every restart reads the same state.
 */

export const CARD_LANGUAGE = "mewla-ui";
export const CARD_ACTION_LANGUAGE = "mewla-ui-action";
export const CARD_ERROR_LANGUAGE = "mewla-ui-error";

export const isCardLanguage = (language: string | undefined): boolean => (language ?? "").trim().toLowerCase() === CARD_LANGUAGE;

/** What a card sent: the label the person's message says and the values the agent reads. */
export interface CardAnswer {
  card: string;
  label: string;
  context: Record<string, unknown>;
}

/** A card's id: the same card has the same id on every device and in every reply that repeats it. */
export function cardId(source: string): string {
  // FNV-1a over UTF-16 code units, twice with different offsets: 64 bits in 16 hex digits.
  const text = source.trim();
  let a = 0x811c9dc5;
  let b = 0x01000193 ^ text.length;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    a = Math.imul(a ^ c, 0x01000193) >>> 0;
    b = Math.imul(b ^ c, 0x01000193 ^ 0x5bd1e995) >>> 0;
  }
  return a.toString(16).padStart(8, "0") + b.toString(16).padStart(8, "0");
}

/** A card's name for the person: its module's first line when that is a `//` comment ("// Split the bill"); an answer
 * (daemon/genui answer.go) without one goes by its first line when that is a heading ("# Split the bill"). */
export function cardTitle(source: string): string {
  const first = source.trim().split("\n", 1)[0]?.trim() ?? "";
  if (first.startsWith("//")) return first.slice(2).trim().slice(0, 80);
  if (first.startsWith("#") && isCardAnswer(source)) return first.replace(/^#+/, "").trim().slice(0, 80);
  return "";
}

/** Whether a card is written as an answer (Markdown, markup and scripts) rather than a TSX module. */
export function isCardAnswer(source: string): boolean {
  return !/^[ \t]*(?:export\s+default\b|import\s+(?:\{|\*|"|'|type\s|[A-Za-z_$][\w$]*\s*(?:,|\s+from\b)))/m.test(source);
}

const FENCE = /^ {0,3}(`{3,}|~{3,})[ \t]*([^\s`]*)[^\n]*$/;

/** The card blocks of a reply's text, in order: each one's code so far and whether its fence has closed. */
export function cardBlocks(text: string): { code: string; closed: boolean }[] {
  const blocks: { code: string; closed: boolean }[] = [];
  const lines = text.split("\n");
  let open: { mark: string; card: boolean; lines: string[] } | null = null;
  for (const line of lines) {
    const fence = FENCE.exec(line);
    if (!open) {
      if (fence) open = { mark: fence[1]!, card: isCardLanguage(fence[2]), lines: [] };
      continue;
    }
    if (fence && fence[1]![0] === open.mark[0] && fence[1]!.length >= open.mark.length && line.trim() === fence[1]) {
      if (open.card) blocks.push({ code: open.lines.join("\n"), closed: true });
      open = null;
      continue;
    }
    open.lines.push(line);
  }
  if (open?.card) blocks.push({ code: open.lines.join("\n"), closed: false });
  return blocks;
}

/** Which of a reply's card blocks a block's code is (its place among them), or -1. A block still being written is the
 * last; its code may have grown since the text it was drawn from. */
export function cardOrdinal(text: string, code: string): number {
  const blocks = cardBlocks(text);
  const body = code.trim();
  for (let i = 0; i < blocks.length; i++) {
    if (blocks[i]!.code.trim() === body) return i;
  }
  for (let i = blocks.length - 1; i >= 0; i--) {
    if (blocks[i]!.code.trim().startsWith(body)) return i;
  }
  return -1;
}

/** The person's press as their message: the label they see, then the card's values for the agent. */
export function cardActionMessage(answer: CardAnswer): string {
  const label = answer.label.trim() || "Done";
  return `${label}\n\n\`\`\`${CARD_ACTION_LANGUAGE}\n${JSON.stringify({ card: answer.card, label, context: answer.context ?? {} })}\n\`\`\``;
}

/** A card that would not show, told to its agent: what failed, in the compiler's or the runtime's words. */
export function cardErrorMessage(error: { card: string; title: string; message: string; kind: "compile" | "refused" | "runtime" }): string {
  const name = error.title ? `The card "${error.title}"` : "Your card";
  const what = error.kind === "runtime" ? "failed while it ran" : error.kind === "refused" ? "was refused" : "did not compile";
  const detail = error.message.trim().slice(0, 3000);
  return `${name} ${what}, so the person sees only your text. Fix it (check it with mewla ui check FILE) and send the card again.\n\n\`\`\`${CARD_ERROR_LANGUAGE}\n${JSON.stringify({ card: error.card, kind: error.kind })}\n${detail}\n\`\`\``;
}

const blockAtEnd = (language: string) => new RegExp("\\n*```" + language + "\\n([\\s\\S]*?)\\n```\\s*$");
const ACTION_BLOCK = blockAtEnd(CARD_ACTION_LANGUAGE);
const ERROR_BLOCK = blockAtEnd(CARD_ERROR_LANGUAGE);

/** A press read back from the person's message; null for any other message. */
export function readCardAction(body: string | undefined): CardAnswer | null {
  if (!body || !body.includes(CARD_ACTION_LANGUAGE)) return null;
  const match = ACTION_BLOCK.exec(body);
  if (!match) return null;
  try {
    const parsed = JSON.parse(match[1]!) as Partial<CardAnswer>;
    if (typeof parsed.card !== "string" || typeof parsed.label !== "string") return null;
    const context = parsed.context && typeof parsed.context === "object" && !Array.isArray(parsed.context) ? parsed.context : {};
    return { card: parsed.card, label: parsed.label, context };
  } catch {
    return null;
  }
}

/** A card error read back from the message that reported it: the card's id and what kind; null for others. */
export function readCardError(body: string | undefined): { card: string; kind: string } | null {
  if (!body || !body.includes(CARD_ERROR_LANGUAGE)) return null;
  const match = ERROR_BLOCK.exec(body);
  if (!match) return null;
  try {
    const parsed = JSON.parse(match[1]!.split("\n", 1)[0]!) as { card?: unknown; kind?: unknown };
    return typeof parsed.card === "string" ? { card: parsed.card, kind: String(parsed.kind ?? "") } : null;
  } catch {
    return null;
  }
}

/** The person's message as the thread shows it: a press is its label; a card's error report is a short note. */
export function cardMessageWords(body: string | undefined): string | undefined {
  const action = readCardAction(body);
  if (action) return action.label;
  if (readCardError(body)) return "Sent the card's error to the agent";
  return body;
}

/** What the cards in a thread have had: each card's last press, and the cards whose error was reported. */
export interface CardThread {
  answers: ReadonlyMap<string, CardAnswer>;
  reported: ReadonlySet<string>;
}

export function cardThread(items: readonly { type: string; role?: string; body?: string }[]): CardThread {
  const answers = new Map<string, CardAnswer>();
  const reported = new Set<string>();
  for (const item of items) {
    if (item.type !== "message" || item.role !== "user") continue;
    const action = readCardAction(item.body);
    if (action) answers.set(action.card, action);
    const error = readCardError(item.body);
    if (error) reported.add(error.card);
  }
  return { answers, reported };
}

export function sameCardThread(a: CardThread, b: CardThread): boolean {
  if (a.answers.size !== b.answers.size || a.reported.size !== b.reported.size) return false;
  for (const [id, answer] of a.answers) {
    const other = b.answers.get(id);
    if (!other || other.label !== answer.label || JSON.stringify(other.context) !== JSON.stringify(answer.context)) return false;
  }
  for (const id of a.reported) if (!b.reported.has(id)) return false;
  return true;
}

/**
 * Whether a card's block is whole in a reply's text: its closing fence has arrived. A reply still streaming shows a
 * card as soon as its block closes, before the rest of the reply.
 */
export function cardBlockClosed(text: string, source: string): boolean {
  const body = source.trimEnd();
  const at = body ? text.indexOf(body) : -1;
  if (at < 0) return false;
  return /^\s*\n```/.test(text.slice(at + body.length));
}

/** The text that stands for a card where it cannot be drawn (a push, a summary, a copy): its title. */
export function cardStandIn(source: string): string {
  const title = cardTitle(source);
  return title ? `[Card: ${title}]` : "[Card]";
}

/** A reply's text with each card block replaced by its stand-in (notifications, summaries, copies). */
export function withoutCardCode(text: string): string {
  if (!text.includes("```" + CARD_LANGUAGE)) return text;
  return text.replace(new RegExp("```" + CARD_LANGUAGE + "[^\\n]*\\n([\\s\\S]*?)(?:\\n```|$)", "g"), (_, source: string) => cardStandIn(source));
}
