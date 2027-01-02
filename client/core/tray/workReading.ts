import { readableSummary } from "../sessions/activity";
import { workerWhere } from "../sessions/workerPresentation";
import type { Worker } from "../sessions/workers";
import type { WorkListRow } from "../work/list";

export interface OfflineDevice {
  id?: string;
  name: string;
  affected: string[];
}

export type WorkReading = {
  action: string;
  offline: OfflineDevice[];
  running: string[];
};

/** A name is not an identity. An older peer without an ID still gets a
 * warning and its affected steps, but cannot establish a device count. */
export function offlineLabel(devices: readonly OfflineDevice[]): string {
  if (!devices.length) return "";
  return devices.some((device) => !device.id) ? "Offline" : `${devices.length} offline`;
}

// Unreported terminal summaries may contain prompts or screen furniture.
function report(worker?: Worker): string {
  return worker?.phase?.trim() || worker?.event_kind?.trim() ? readableSummary(worker.summary) : "";
}

function actionOf(part: WorkListRow, summary = ""): string {
  const state = part.state?.trim();
  const line = part.line?.trim();
  // Prefer the short, authored state. A long report is still searchable
  // and opens in full, but must not crowd out a short action.
  const choices = [state, summary, line].filter((text): text is string => Boolean(text && text !== part.title));
  return choices.find((text) => text.length <= 48) ?? choices[0] ?? "";
}

/** Resolve each live Session against its own part. The aggregate's words can
 * date from a different part, and a quiet computer is no evidence of a stop. */
export function workReading(row: WorkListRow, sessions: ReadonlyMap<string, Worker>): WorkReading {
  const devices = new Map<string, OfflineDevice>();
  const running = new Set<string>();
  const parts = row.parts?.length ? row.parts : [row];
  const owners = new Map<string, WorkListRow>();
  let action = "";
  for (const part of parts) {
    for (const id of part.sessions ?? []) owners.set(id, part);
    if (part.running_session) owners.set(part.running_session, part);
  }
  for (const id of row.sessions ?? []) if (!owners.has(id)) owners.set(id, row);
  if (row.running_session && !owners.has(row.running_session)) owners.set(row.running_session, row);
  const quiet = new Set<string>();
  for (const id of owners.keys()) {
    const where = workerWhere(sessions.get(id));
    if (where?.away && where.daemonId) quiet.add(where.daemonId);
  }
  for (const [id, part] of owners) {
    const worker = sessions.get(id);
    const where = workerWhere(worker);
    const summary = report(worker) || readableSummary(part.reports?.get(id));
    if (where && (where.away || (where.daemonId && quiet.has(where.daemonId)))) {
      const key = where.daemonId || `session:${id}`;
      const device = devices.get(key) ?? { id: where.daemonId, name: where.name, affected: [] as string[] };
      const affected = summary || (part !== row ? part.title : worker?.name) || part.title;
      if (!device.affected.includes(affected)) device.affected.push(affected);
      devices.set(key, device);
    } else if (id === row.running_session || id === part.running_session || part.executing?.includes(id)) {
      const step = actionOf(part, summary) || (part !== row ? part.title : "");
      running.add(step || worker?.name || part.title);
      if (step && (!action || id === row.running_session)) action = step;
    }
  }
  return { action: action || actionOf(row), offline: [...devices.values()], running: [...running] };
}
