/**
 * A Brain reply about several Works, one part per Work (owner 12-04: two Works' next steps read as one wall of
 * prose). Brain opens each part with a line holding only the Work's link, `[<title>](mewla://brain/work/<work_id>)`
 * (the app's own link for a Work, core/web/places.ts); the thread draws that line as the Work's header. Read from the
 * reply's parsed document, never its Markdown: a link in code stays code, and a link inside a sentence stays a link
 * (which opens the Work too).
 */
import type { MarkBlock, MarkDocument, MarkInline } from "../history/mark";
import type { TrayRequest, TrayRow } from "../tray/model";

const PREFIX = "mewla://brain/work/";

/** The custom node a header line becomes: `renderCustom` draws it (ui/chat/Timeline.tsx). */
export const WORK_HEADER = "work-header";

export interface WorkHeaderNode {
  type: "custom";
  name: typeof WORK_HEADER;
  /** `again`: the reply headed a part with this Work before; its screen is there. */
  attributes: { id: string; label: string; again?: string };
}

/** The Work a link names: its id, or null for any other link. */
export function workLinkId(url: string): string | null {
  if (!url.startsWith(PREFIX)) return null;
  const rest = url.slice(PREFIX.length).replace(/\/$/, "");
  let id = rest;
  try {
    id = decodeURIComponent(rest);
  } catch {
    // Not percent-encoded: as written.
  }
  return /^[\w.:-]+$/.test(id) ? id : null;
}

/** Whether a reply's Work id is this Work's: whole, or the short form Brain also writes. */
export function namesWork(written: string, work: string): boolean {
  return written === work || (written.length >= 8 && work.startsWith(written));
}

/** Whether a reply may hold a Work's link: only such a reply is read for headers. */
export function mayNameWork(markdown: string): boolean {
  return markdown.includes(PREFIX);
}

/** A line that opens with a Work's link, as `markWorkHeaders` reads it: emphasis or a list's mark before it fine. */
const HEADS = /^[\s>*_#-]*\[[^\]\n]*\]\(<?mewla:\/\/brain\/work\/([^)>\s]+)/gm;

/** The Works a reply heads a part with, read from its Markdown: which replies a Work's pictures may stand in. */
export function headedWorks(markdown: string): string[] {
  const ids = [...markdown.matchAll(HEADS)].map((match) => workLinkId(PREFIX + match[1]!)).filter((id): id is string => id !== null);
  return [...new Set(ids)];
}

/** Text around the link that says nothing: blanks and the colon or dash that end a heading. */
const QUIET = /^[\s:：—–\-·]*$/;

function plain(content: readonly MarkInline[]): string {
  return content.map((node) => (typeof node.text === "string" ? node.text : typeof node.code === "string" ? node.code : Array.isArray(node.content) ? plain(node.content) : "")).join("");
}

/** The Work link `node` is, bold or italic around it fine; else null. */
function workLink(node: MarkInline): { url: string; content: MarkInline[] } | null {
  if (node.type === "link" && typeof node.url === "string" && workLinkId(node.url)) return { url: node.url, content: (node.content ?? []) as MarkInline[] };
  if ((node.type === "strong" || node.type === "emphasis") && Array.isArray(node.content)) {
    const said = node.content.filter((n) => !(n.type === "text" && QUIET.test(n.text ?? "")));
    return said.length === 1 ? workLink(said[0]) : null;
  }
  return null;
}

/** Words that carry on the sentence the link began ("… is waiting"): the link is its subject, not its heading. */
const CARRIES_ON = /^[a-z,.;'’)]/;

/**
 * A line that heads a Work's part: its first words are only that Work's link (bold or a closing colon around it
 * fine), and what follows on it, if anything, is a sentence of its own ("[Deposit refund](…) 在等中介回复",
 * "[Deposit refund](…): waiting"), which stays under the header. Brains write the link alone on its line or at the
 * head of the part's first line.
 */
function leadingLink(content: readonly MarkInline[] | undefined): { url: string; content: MarkInline[]; rest: MarkInline[] } | null {
  if (!content) return null;
  let at = 0;
  while (at < content.length && content[at].type === "text" && QUIET.test(content[at].text ?? "")) at++;
  if (at >= content.length) return null;
  const link = workLink(content[at]);
  if (!link) return null;
  const rest = content.slice(at + 1);
  // The separator that ends the heading (blanks, a colon, a dash, a line break) is the header's, not the text's.
  while (rest.length && (rest[0].type === "break" || (rest[0].type === "text" && QUIET.test(rest[0].text ?? "")))) rest.shift();
  if (rest.length && rest[0].type === "text") {
    const text = (rest[0].text ?? "").replace(/^[\s:：—–\-·]+/, "");
    if (CARRIES_ON.test(text) && !/^[\s]*[:：—–\-·]/.test(rest[0].text ?? "")) return null;
    rest[0] = { ...rest[0], text };
  }
  return { ...link, rest };
}

/**
 * The document with each Work's heading line made that Work's header (a new document; the one given is not
 * changed); words after the link on that line stay as a paragraph under it. While the reply streams, `source` is
 * its text so far: a link whose address has not closed in it yet (`…/work/2b0c` of a longer id) stays a link until it
 * has, so a header never shows a cut id.
 */
export function markWorkHeaders<T extends MarkDocument>(document: T, source?: string): T {
  let changed = false;
  const headed = new Set<string>();
  const blocks = document.blocks.flatMap((block): MarkBlock[] => {
    if (block.type !== "paragraph" && block.type !== "heading") return [block];
    const link = leadingLink(block.content);
    // A heading is a header only when the link is all of it.
    if (!link || (block.type === "heading" && link.rest.length)) return [block];
    if (source !== undefined && !source.includes(`${link.url})`) && !source.includes(`${link.url}>`) && !source.includes(`${link.url} `)) return [block];
    // The newest line, the link alone so far: a header once its line ends, so words that carry on its sentence
    // ("… is waiting") never take a header back.
    if (source !== undefined && !link.rest.length && block === document.blocks[document.blocks.length - 1]) {
      const end = source.lastIndexOf(link.url);
      if (end < 0 || !source.slice(end + link.url.length).includes("\n")) return [block];
    }
    changed = true;
    const id = workLinkId(link.url)!;
    const node: WorkHeaderNode = { type: "custom", name: WORK_HEADER, attributes: { id, label: plain(link.content).trim(), ...(headed.has(id) ? { again: "1" } : {}) } };
    headed.add(id);
    return link.rest.length ? [node as unknown as MarkBlock, { type: "paragraph", content: link.rest }] : [node as unknown as MarkBlock];
  });
  return changed ? { ...document, blocks } : document;
}

/**
 * A header's Work as the tray shows it (title, what it is doing, its state), so the reply and the tray say the same;
 * one that waits on you is its request (what is asked, a red dot, "Needs you"); a Work the tray no longer lists
 * (closed long ago, another chat's) is the words Brain wrote for it.
 */
export function workHeaderRow(rows: readonly TrayRow[], needs: readonly TrayRequest[], id: string, label: string): TrayRow {
  const target = { open: "work", workId: id } as const;
  const asks = needs.find((r) => r.workId === id);
  if (asks) {
    const tile = asks.agent && asks.flavor ? { kind: "agent" as const, agent: asks.agent, flavor: asks.flavor } : { kind: "brain" as const };
    return { key: `work:${id}`, title: asks.source || label || "Work", line: asks.ask ?? asks.title, end: "Needs you", needs: true, tile, target };
  }
  const row = rows.find((r) => r.target.open === "work" && r.target.workId === id);
  if (row) return row;
  return { key: `work:${id}`, title: label || "Work", line: "", end: "", tile: { kind: "brain" }, target };
}

/** A header of a reply on screen: the Work it names (its whole id or the short form Brain also writes) and its top in the list. */
export type HeaderPlace = { work: string; top: number };

/** The least of a part that must show, in points, to count as on screen. */
const PART_SHOWN = 48;

/**
 * Which of `works` a reply shows in a list `viewport` tall: a Work with a part of its own when that part is on screen,
 * one a reply without parts links when the reply is. In a reply with parts the others are news by its opening lines
 * (daemon brain/told.go), so they show while those do. A part ends where the next begins, the last with the reply.
 */
export function worksOnScreen(works: readonly string[], headers: readonly HeaderPlace[], viewport: number): string[] {
  const parts = [...headers].sort((a, b) => a.top - b.top).map((header, index, all) => ({ ...header, end: all[index + 1]?.top ?? Infinity }));
  const opening = !parts.length || parts[0]!.top >= PART_SHOWN;
  return works.filter((work) => {
    const own = parts.filter((part) => namesWork(part.work, work));
    return own.length ? own.some((part) => part.top <= viewport - PART_SHOWN && part.end >= PART_SHOWN) : opening;
  });
}
