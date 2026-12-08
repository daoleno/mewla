/**
 * A Work's page as one thread, and what the Work produced (daemon brain/work_thread.go, work_deliverables.go): the
 * daemon builds both from its records; this reads them defensively (a daemon before them sends neither) and lays the
 * thread out for the page. No text is parsed here.
 */

export type WorkThreadKind = "person" | "dispatch" | "worker" | "question" | "brain" | "system" | "updates";

export type WorkThreadLine = { at: string; text: string };

export type WorkThreadItem = {
  id: string;
  kind: WorkThreadKind;
  at: string;
  text?: string;
  clipped?: boolean;
  session_id?: string;
  name?: string;
  executor_id?: string;
  /** A Worker result's (done, failed, needs_input, uncertain) or a system line's (stopped, done, cancelled, closed, snoozed). */
  state?: string;
  choices?: string[];
  answer?: string;
  lines?: WorkThreadLine[];
  /** Keys of the deliverables this item named. */
  files?: string[];
};

export type WorkDeliverableKind = "image" | "video" | "pdf" | "html" | "document" | "folder" | "pull_request" | "page";

export type WorkDeliverable = {
  key: string;
  kind: WorkDeliverableKind;
  path?: string;
  workspace_path?: string;
  url?: string;
  name: string;
  title?: string;
  repo?: string;
  number?: number;
  /** A pull request's: "open", "merged", "closed"; absent until known. */
  state?: string;
  images?: string[];
  count?: number;
  index?: boolean;
  at: string;
  modified_at?: string;
  from?: string;
};

const KINDS: readonly WorkThreadKind[] = ["person", "dispatch", "worker", "question", "brain", "system", "updates"];
const DELIVERABLE_KINDS: readonly WorkDeliverableKind[] = ["image", "video", "pdf", "html", "document", "folder", "pull_request", "page"];

const str = (value: unknown) => (typeof value === "string" ? value : undefined);
const strs = (value: unknown) => (Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : undefined);

export function parseWorkThread(raw: unknown): WorkThreadItem[] {
  if (!Array.isArray(raw)) return [];
  const out: WorkThreadItem[] = [];
  for (const entry of raw) {
    if (!entry || typeof entry !== "object") continue;
    const e = entry as Record<string, unknown>;
    const kind = e.kind as WorkThreadKind;
    if (!str(e.id) || !str(e.at) || !KINDS.includes(kind)) continue;
    const lines = Array.isArray(e.lines)
      ? e.lines.filter((l): l is WorkThreadLine => !!l && typeof (l as WorkThreadLine).text === "string" && typeof (l as WorkThreadLine).at === "string")
      : undefined;
    if (kind === "updates" && !lines?.length) continue;
    out.push({
      id: e.id as string, kind, at: e.at as string, text: str(e.text), clipped: e.clipped === true,
      session_id: str(e.session_id), name: str(e.name), executor_id: str(e.executor_id), state: str(e.state),
      choices: strs(e.choices), answer: str(e.answer), lines, files: strs(e.files),
    });
  }
  return out;
}

export function parseWorkDeliverables(raw: unknown): WorkDeliverable[] {
  if (!Array.isArray(raw)) return [];
  const out: WorkDeliverable[] = [];
  for (const entry of raw) {
    if (!entry || typeof entry !== "object") continue;
    const e = entry as Record<string, unknown>;
    const kind = e.kind as WorkDeliverableKind;
    if (!str(e.key) || !DELIVERABLE_KINDS.includes(kind)) continue;
    const url = str(e.url);
    if ((kind === "pull_request" || kind === "page") && !(url && /^https?:\/\//.test(url))) continue;
    if (kind !== "pull_request" && kind !== "page" && !str(e.path)) continue;
    out.push({
      key: e.key as string, kind, path: str(e.path), workspace_path: str(e.workspace_path), url, name: str(e.name) ?? (e.key as string),
      title: str(e.title), repo: str(e.repo), number: typeof e.number === "number" ? e.number : undefined, state: str(e.state),
      images: strs(e.images), count: typeof e.count === "number" ? e.count : undefined, index: e.index === true,
      at: str(e.at) ?? "", modified_at: str(e.modified_at), from: str(e.from),
    });
  }
  return out;
}

/** A brief's first line, as one dispatch row reads it: no heading marks. */
export function briefLine(text: string | undefined): string {
  const line = (text ?? "").split("\n").map((l) => l.trim()).find(Boolean) ?? "";
  return line.replace(/^#+\s*/, "");
}

/** A pull request's state in words: Open, Merged, Closed; none while unknown. */
export function pullRequestState(state: string | undefined): string | undefined {
  switch ((state ?? "").toLowerCase()) {
    case "open":
      return "Open";
    case "merged":
      return "Merged";
    case "closed":
      return "Closed";
    default:
      return undefined;
  }
}

/** A card's second line: what sort of thing it is ("Markdown", "Page", "PDF", "13 images", "freeride-ai/perpetuo"). */
export function deliverableType(d: WorkDeliverable): string {
  switch (d.kind) {
    case "image":
      return "Image";
    case "video":
      return "Video";
    case "pdf":
      return "PDF";
    case "html":
      return "Page";
    case "document": {
      const ext = d.name.split(".").pop()?.toLowerCase();
      return ext === "md" ? "Markdown" : ext === "csv" ? "CSV" : ext === "json" ? "JSON" : "Text";
    }
    case "folder":
      return d.index ? "Page" : `${d.count ?? 0} image${d.count === 1 ? "" : "s"}`;
    case "pull_request":
      return d.repo?.split("/").pop() ?? "Pull request";
    case "page":
      return "Web page";
  }
}

/** Every picture of a Work's deliverables, newest first: the viewer steps through them. */
export function deliverablePictures(deliverables: readonly WorkDeliverable[]): { key: string; src: string; alt: string }[] {
  const out: { key: string; src: string; alt: string }[] = [];
  const seen = new Set<string>();
  const add = (path: string) => {
    if (seen.has(path)) return;
    seen.add(path);
    out.push({ key: `deliverable:${path}`, src: path, alt: path.split("/").pop() ?? path });
  };
  for (const d of deliverables) {
    if (d.kind === "image" && d.path) add(d.path);
    if (d.kind === "folder" && !d.index) d.images?.forEach(add);
  }
  return out;
}

export type WorkThreadRow = { type: "day"; key: string; at: string } | { type: "item"; item: WorkThreadItem };

/**
 * The thread as the page draws it: the newest `shown` items (all when `shown` is undefined), a day marker before the
 * first item of each day (`dayKey` names an item's day where the person is), and how many older items it folded.
 */
export function workThreadRows(items: readonly WorkThreadItem[], dayKey: (at: string) => string, shown?: number): { earlier: number; rows: WorkThreadRow[] } {
  const start = shown === undefined ? 0 : Math.max(0, items.length - shown);
  const rows: WorkThreadRow[] = [];
  let day = "";
  for (const item of items.slice(start)) {
    const key = dayKey(item.at);
    if (key && key !== day) {
      rows.push({ type: "day", key, at: item.at });
      day = key;
    }
    rows.push({ type: "item", item });
  }
  return { earlier: start, rows };
}

/** How many of the newest items a page opens with: the last few that matter, never fewer than the open question's. */
export const WORK_THREAD_SHOWN = 8;
