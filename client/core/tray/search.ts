import type { TrayLists } from "./settle";
import type { TrayRequest, TrayRow } from "./model";

export function searchWork(lists: TrayLists, query: string): TrayLists {
  const text = query.trim().toLowerCase();
  const matches = (row: TrayRequest | TrayRow) => {
    const words = "target" in row ? [row.line, row.end, row.condition, row.summary, row.reading?.action, ...row.reading?.offline.map((device) => device.name) ?? []] : [row.source, row.question, row.ask];
    return [row.title, row.project, ...words].some((word) => word?.toLowerCase().includes(text));
  };
  return {
    needs: lists.needs.filter(matches), stuck: lists.stuck.filter(matches), progress: lists.progress.filter(matches),
    waiting: lists.waiting.filter(matches), done: lists.done.filter(matches), today: [],
  };
}
