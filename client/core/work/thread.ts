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
  /** The page has the first 3,000 characters of it (the daemon's thread limit). */
  clipped?: boolean;
  /** A Worker's report kept only as its first line (160 bytes): the rest was not kept anywhere the page can read. */
  cut?: boolean;
  session_id?: string;
  name?: string;
  executor_id?: string;
  /** A Worker result's (done, failed, needs_input, uncertain) or a system line's (stopped, done, cancelled, closed, snoozed); "progress": Brain's words the chat leaves out. */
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
  /**
   * A file on another computer (its Worker ran there): that computer's pinned daemon id, its name, and the file's
   * path there (`remote_path`; such a file has no `path`, which an app from before would open here). It opens by
   * the id, read from that computer, never from this one. With only a name the page cannot tell which computer of
   * that name holds it.
   */
  computer?: string;
  computer_name?: string;
  remote_path?: string;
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
      id: e.id as string, kind, at: e.at as string, text: str(e.text), clipped: e.clipped === true, cut: e.cut === true,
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
    // Another computer's file has only its path there: whatever else it carries is never read as one here.
    const computer = str(e.computer), computerName = str(e.computer_name);
    const elsewhere = Boolean(computer || computerName);
    const path = elsewhere ? undefined : str(e.path);
    const remotePath = elsewhere ? str(e.remote_path) : undefined;
    if (kind !== "pull_request" && kind !== "page" && !path && !remotePath) continue;
    out.push({
      key: e.key as string, kind, path, workspace_path: elsewhere ? undefined : str(e.workspace_path), url, name: str(e.name) ?? (e.key as string),
      title: str(e.title), repo: str(e.repo), number: typeof e.number === "number" ? e.number : undefined, state: str(e.state),
      images: elsewhere ? undefined : strs(e.images), count: typeof e.count === "number" ? e.count : undefined, index: e.index === true,
      at: str(e.at) ?? "", modified_at: str(e.modified_at), from: str(e.from),
      computer, computer_name: computerName, remote_path: remotePath,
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
    // Another computer's pictures open in its file preview, read from there; the viewer reads this computer.
    if (deliverableElsewhere(d)) continue;
    if (d.kind === "image" && d.path) add(d.path);
    if (d.kind === "folder" && !d.index) d.images?.forEach(add);
  }
  return out;
}

export type WorkThreadRow =
  | { type: "day"; key: string; at: string }
  /** One item; `follows` when Brain spoke just before it too, so its mark and name are not drawn again. */
  | { type: "item"; item: WorkThreadItem; follows?: boolean }
  /** Two or more quiet items in a row (briefs sent, progress pings, state changes), as one line: "N updates". */
  | { type: "quiet"; id: string; at: string; items: WorkThreadItem[]; count: number };

/** The items that are only a quiet grey line: a brief sent, progress pings, a state change. */
export const QUIET_KINDS: readonly WorkThreadKind[] = ["dispatch", "updates", "system"];
const quiet = (item: WorkThreadItem) => QUIET_KINDS.includes(item.kind);
/** How many updates a quiet item holds: a run of pings counts each. */
const updates = (item: WorkThreadItem) => (item.kind === "updates" ? item.lines?.length ?? 1 : 1);

/**
 * The thread as the page draws it, oldest first: consecutive quiet items merged into one "N updates" row, the newest
 * `shown` rows (all when undefined), `hide` left out (the result the page already shows at its top), Brain's
 * consecutive messages marked as one speaker's, and a day marker before each day only when the rows span more than
 * one day (`dayKey` names an item's day where the person is). `earlier` counts the items folded away.
 */
export function workThreadRows(
  items: readonly WorkThreadItem[],
  dayKey: (at: string) => string,
  options: { shown?: number; hide?: string } = {},
): { earlier: number; rows: WorkThreadRow[] } {
  const merged: Exclude<WorkThreadRow, { type: "day" }>[] = [];
  let run: WorkThreadItem[] = [];
  const flush = () => {
    if (run.length === 1) merged.push({ type: "item", item: run[0]! });
    else if (run.length > 1) merged.push({ type: "quiet", id: `quiet:${run[0]!.id}`, at: run[0]!.at, items: run, count: run.reduce((n, item) => n + updates(item), 0) });
    run = [];
  };
  for (const item of items) {
    if (item.id === options.hide) continue;
    if (quiet(item)) {
      run.push(item);
      continue;
    }
    flush();
    merged.push({ type: "item", item });
  }
  flush();
  const start = options.shown === undefined ? 0 : Math.max(0, merged.length - options.shown);
  const earlier = merged.slice(0, start).reduce((n, row) => n + (row.type === "quiet" ? row.items.length : 1), 0);
  const kept = merged.slice(start);
  const at = (row: (typeof kept)[number]) => (row.type === "quiet" ? row.at : row.item.at);
  const days = new Set(kept.map((row) => dayKey(at(row))).filter(Boolean));
  const rows: WorkThreadRow[] = [];
  let day = "";
  let previous: WorkThreadRow | undefined;
  for (const row of kept) {
    const key = dayKey(at(row));
    if (days.size > 1 && key && key !== day) {
      rows.push({ type: "day", key, at: at(row) });
      day = key;
    }
    const last = rows[rows.length - 1];
    const follows = row.type === "item" && row.item.kind === "brain" && last === previous && previous?.type === "item" && previous.item.kind === "brain";
    const out: WorkThreadRow = row.type === "item" && follows ? { ...row, follows: true } : row;
    rows.push(out);
    previous = out;
  }
  return { earlier, rows };
}

/** The last thing a Worker reported with words: a finished Work's result, shown at the top of its page. */
export function lastWorkerResult(items: readonly WorkThreadItem[]): WorkThreadItem | undefined {
  for (let index = items.length - 1; index >= 0; index--) {
    const item = items[index]!;
    if (item.kind === "worker" && item.text?.trim()) return item;
  }
  return undefined;
}

/** A Work's deliverables in the page's row: its pull requests (one chip) apart from everything else. */
export function splitDeliverables(deliverables: readonly WorkDeliverable[]): { prs: WorkDeliverable[]; files: WorkDeliverable[] } {
  return { prs: deliverables.filter((d) => d.kind === "pull_request"), files: deliverables.filter((d) => d.kind !== "pull_request") };
}

/** The pull requests' chip: "PR #12 · merged", "5 PRs · merged", "3 PRs · 2 merged, 1 open"; a state only when known. */
export function pullRequestChip(prs: readonly WorkDeliverable[]): string {
  const counts = new Map<string, number>();
  for (const pr of prs) {
    const word = pullRequestState(pr.state)?.toLowerCase();
    if (word) counts.set(word, (counts.get(word) ?? 0) + 1);
  }
  const known = [...counts.values()].reduce((a, b) => a + b, 0);
  const head = prs.length === 1 ? `PR #${prs[0]!.number ?? ""}` : `${prs.length} PRs`;
  if (!counts.size) return head;
  if (counts.size === 1 && known === prs.length) return `${head} · ${[...counts.keys()][0]}`;
  return `${head} · ${[...counts].map(([word, n]) => `${n} ${word}`).join(", ")}`;
}

/**
 * A pull request's repository in the list, only when it tells the rows apart: the list spans several repositories,
 * and this one is not the Work's project ("perpetuo" under project Perpetuo says nothing).
 */
export function pullRequestRepo(pr: WorkDeliverable, prs: readonly WorkDeliverable[], project: string | undefined): string | undefined {
  const name = (d: WorkDeliverable) => d.repo?.split("/").pop()?.toLowerCase() ?? "";
  const repo = pr.repo?.split("/").pop();
  if (!repo || new Set(prs.map(name)).size < 2) return undefined;
  return project && repo.toLowerCase() === project.trim().toLowerCase() ? undefined : repo;
}

/** A deliverable's short name in the row: a page's or document's title, else its file name; a web page its address. */
export function deliverableName(d: WorkDeliverable): string {
  if (d.kind === "page") return (d.url ?? d.name).replace(/^https?:\/\//, "").replace(/\/$/, "");
  if (d.kind === "folder" && !d.index) return d.name;
  return d.title?.trim() || d.name;
}

/** A deliverable on another computer: read from there when opened, never looked for here. */
export function deliverableElsewhere(d: WorkDeliverable): boolean {
  return Boolean(d.computer || d.computer_name);
}
