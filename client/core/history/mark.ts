/**
 * Find's words lit in a thread (history/Find.tsx): every place the search's words stand in a message's text, in
 * whatever Markdown holds it (a list, bold, a heading, a link, a table cell, code), is marked the way the search
 * itself reads the words: whitespace-separated terms, any case, anywhere in a word (daemon/memorysearch/find.go),
 * so a Chinese word is a match inside a run of characters as a Latin one is inside a word.
 *
 * A mark is the text in `strong`, and in the row Find stepped to also in `highlight` (the app gives it its shade).
 * The document types are the shape of NSH's TextView document, written here as plain data (core never imports nsh).
 */

/** What a search looks for: its whitespace-separated terms, in lower case. */
export function findTerms(query: string): string[] {
  return query.split(/\s+/).map((term) => term.toLowerCase()).filter(Boolean);
}

export interface TextRun {
  text: string;
  hit: boolean;
}

/** `text` cut into runs, each match (of any term, overlaps joined) a run of its own; one plain run when nothing matches. */
export function markRuns(text: string, terms: readonly string[]): TextRun[] {
  if (!text || terms.length === 0) return [{ text, hit: false }];
  const lower = text.toLowerCase();
  // A letter whose lower case has another length would shift every offset after it: mark nothing rather than the wrong text.
  if (lower.length !== text.length) return [{ text, hit: false }];
  const marked = new Array<boolean>(text.length).fill(false);
  let any = false;
  for (const term of terms) {
    if (!term) continue;
    for (let at = lower.indexOf(term); at >= 0; at = lower.indexOf(term, at + term.length)) {
      marked.fill(true, at, at + term.length);
      any = true;
    }
  }
  if (!any) return [{ text, hit: false }];
  const runs: TextRun[] = [];
  for (let i = 0; i < text.length; ) {
    let j = i;
    while (j < text.length && marked[j] === marked[i]) j++;
    runs.push({ text: text.slice(i, j), hit: marked[i] });
    i = j;
  }
  return runs;
}

export interface MarkInline {
  type: string;
  text?: string;
  code?: string;
  content?: MarkInline[];
  [key: string]: unknown;
}

interface MarkCell {
  content: MarkInline[];
  colspan?: number;
}

export interface MarkBlock {
  type: string;
  content?: MarkInline[];
  summary?: MarkInline[];
  children?: MarkBlock[];
  items?: { children: MarkBlock[]; checked?: boolean }[];
  head?: MarkCell[];
  rows?: MarkCell[][];
  code?: string;
  [key: string]: unknown;
}

export interface MarkDocument {
  blocks: MarkBlock[];
  footnotes?: { children: MarkBlock[]; [key: string]: unknown }[];
}

/** A matched run as inline content: bold ink, and shaded in the row Find is at. */
function lit(inner: MarkInline, shaded: boolean): MarkInline {
  const strong: MarkInline = { type: "strong", content: [inner] };
  return shaded ? { type: "highlight", content: [strong] } : strong;
}

function markInlines(content: MarkInline[], terms: readonly string[], shaded: boolean): MarkInline[] {
  const out: MarkInline[] = [];
  for (const node of content) {
    if (node.type === "text" && typeof node.text === "string") {
      for (const run of markRuns(node.text, terms)) {
        const text: MarkInline = { type: "text", text: run.text };
        out.push(run.hit ? lit(text, shaded) : text);
      }
    } else if (node.type === "code" && typeof node.code === "string") {
      for (const run of markRuns(node.code, terms)) {
        const code: MarkInline = { type: "code", code: run.text };
        out.push(run.hit ? lit(code, shaded) : code);
      }
    } else if (Array.isArray(node.content)) {
      out.push({ ...node, content: markInlines(node.content, terms, shaded) });
    } else {
      out.push(node);
    }
  }
  return out;
}

function markBlocks(blocks: MarkBlock[], terms: readonly string[], shaded: boolean): MarkBlock[] {
  return blocks.map((block) => {
    const next: MarkBlock = { ...block };
    if (block.type === "codeBlock") {
      // The code as inline content, which a view shows when its plain text is the code (no syntax colors in a block with a match).
      if (typeof block.code === "string" && markRuns(block.code, terms).some((run) => run.hit)) next.content = markInlines([{ type: "text", text: block.code }], terms, shaded);
      return next;
    }
    if (block.content) next.content = markInlines(block.content, terms, shaded);
    if (block.summary) next.summary = markInlines(block.summary, terms, shaded);
    if (block.children) next.children = markBlocks(block.children, terms, shaded);
    if (block.items) next.items = block.items.map((item) => ({ ...item, children: markBlocks(item.children, terms, shaded) }));
    const cell = (c: MarkCell): MarkCell => ({ ...c, content: markInlines(c.content, terms, shaded) });
    if (block.head) next.head = block.head.map(cell);
    if (block.rows) next.rows = block.rows.map((row) => row.map(cell));
    return next;
  });
}

/** `document` with every match of `terms` marked (a new document; the one given is not changed). */
export function markDocument<T extends MarkDocument>(document: T, terms: readonly string[], shaded: boolean): T {
  if (terms.length === 0) return document;
  return {
    ...document,
    blocks: markBlocks(document.blocks, terms, shaded),
    ...(document.footnotes ? { footnotes: document.footnotes.map((note) => ({ ...note, children: markBlocks(note.children, terms, shaded) })) } : {}),
  };
}
