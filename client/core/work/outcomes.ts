/**
 * The top of a Work's page (owner 12-09, V3 "由结局算出"): the Work read from its outcomes as the daemon's judge marks
 * them (`judgedProgress.ts`), never from what an agent wrote for another. One sentence computed from the marks and the
 * Work's state, no model call, in the language the outcomes are written in (the judge writes them in the person's);
 * the outcomes with what is not done first and the done ones folded when many; beside each, the deliverables the judge
 * attached as its proof. A deliverable no outcome claims is only in Process, with the rest of the thread.
 */
import type { JudgedOutcome } from "./judgedProgress";
import type { WorkDeliverable, WorkThreadItem } from "./thread";

/** Where a Work stands, as its sentence says it. */
export type WorkPageState =
  | "needs"
  | "running"
  | "reviewing"
  | "with_brain"
  | "waiting"
  | "queued"
  | "snoozed"
  | "failed"
  | "done"
  | "cancelled";

/**
 * The state of a Work from its slip (`surface.ts`: its group and the word its head shows), or from the computer's
 * status once it closed.
 */
export function workPageState(work: { closed?: "done" | "cancelled"; group?: string; label?: string }): WorkPageState {
  if (work.closed) return work.closed;
  switch (work.label) {
    case "Needs you":
      return "needs";
    case "Snoozed":
      return "snoozed";
    case "With Brain":
      return "with_brain";
    case "Failed":
      return "failed";
    case "Reviewing":
    case "Needs review":
    case "Ready":
      return "reviewing";
  }
  switch (work.group) {
    case "needs":
      return "needs";
    case "running":
      return "running";
    case "back":
      return "reviewing";
    case "queued":
      return "queued";
  }
  return "waiting";
}

export type OutcomeLanguage = "zh" | "ja" | "ko" | "en";

/** The language the outcomes are written in, by their script (as the daemon's `inLanguage` reads it). */
export function outcomeLanguage(texts: readonly string[]): OutcomeLanguage {
  let han = 0;
  let kana = 0;
  let hangul = 0;
  for (const char of texts.join("")) {
    if (/[\p{Script=Hiragana}\p{Script=Katakana}]/u.test(char)) kana++;
    else if (/\p{Script=Hangul}/u.test(char)) hangul++;
    else if (/\p{Script=Han}/u.test(char)) han++;
  }
  if (kana > 0) return "ja";
  if (hangul >= 2) return "ko";
  if (han >= 2) return "zh";
  return "en";
}

type Counts = { total: number; done: number };
type Phrase = (c: Counts) => string;

/** Each language's words: how many are done, then what happens now. */
const WORDS: Record<OutcomeLanguage, { count: Phrase; closed: Phrase; allDone: Phrase; cancelled: Phrase; now: Record<Exclude<WorkPageState, "done" | "cancelled">, (c: Counts) => string> }> = {
  zh: {
    count: ({ total, done }) => (done === total ? `${total} 项全部做完` : done === 0 ? `${total} 项都还没做完` : `${total} 项做完 ${done} 项`),
    closed: ({ total, done }) => `${total} 项里还有 ${total - done} 项没做完。`,
    allDone: ({ total }) => `${total} 项全部做完。`,
    cancelled: ({ total, done }) => `已取消，${total} 项做完 ${done} 项。`,
    now: {
      needs: ({ total, done }) => (done > 0 && done < total ? "剩下的等你。" : "有件事等你。"),
      running: ({ total, done }) => (done === total ? "Worker 在收尾。" : "Worker 在做。"),
      reviewing: () => "Brain 在看结果。",
      with_brain: () => "Brain 在看你的回复。",
      waiting: () => "先停在这里。",
      queued: () => "还没开始做。",
      snoozed: () => "你让它晚点再说。",
      failed: () => "Worker 出错了，Brain 会处理。",
    },
  },
  ja: {
    count: ({ total, done }) => (done === total ? `${total} 件すべて完了` : done === 0 ? `${total} 件はまだ完了していません` : `${total} 件中 ${done} 件完了`),
    closed: ({ total, done }) => `${total} 件中 ${total - done} 件が未完了です。`,
    allDone: ({ total }) => `${total} 件すべて完了。`,
    cancelled: ({ total, done }) => `取り消しました。${total} 件中 ${done} 件完了。`,
    now: {
      needs: ({ total, done }) => (done > 0 && done < total ? "残りはあなた待ちです。" : "あなたの返事待ちです。"),
      running: ({ total, done }) => (done === total ? "Worker が仕上げ中です。" : "Worker が作業中です。"),
      reviewing: () => "Brain が結果を確認中です。",
      with_brain: () => "Brain があなたの返事を確認中です。",
      waiting: () => "いまは止めています。",
      queued: () => "まだ始まっていません。",
      snoozed: () => "あとで再開します。",
      failed: () => "Worker が失敗しました。Brain が対応します。",
    },
  },
  ko: {
    count: ({ total, done }) => (done === total ? `${total}개 모두 완료` : done === 0 ? `${total}개 모두 아직 안 끝남` : `${total}개 중 ${done}개 완료`),
    closed: ({ total, done }) => `${total}개 중 ${total - done}개가 끝나지 않았습니다.`,
    allDone: ({ total }) => `${total}개 모두 완료.`,
    cancelled: ({ total, done }) => `취소됨. ${total}개 중 ${done}개 완료.`,
    now: {
      needs: ({ total, done }) => (done > 0 && done < total ? "나머지는 당신을 기다립니다." : "당신의 답을 기다립니다."),
      running: ({ total, done }) => (done === total ? "Worker가 마무리 중입니다." : "Worker가 작업 중입니다."),
      reviewing: () => "Brain이 결과를 보고 있습니다.",
      with_brain: () => "Brain이 당신의 답을 보고 있습니다.",
      waiting: () => "잠시 멈춰 있습니다.",
      queued: () => "아직 시작 전입니다.",
      snoozed: () => "나중에 다시 봅니다.",
      failed: () => "Worker가 실패했습니다. Brain이 처리합니다.",
    },
  },
  en: {
    count: ({ total, done }) => (done === total ? `All ${total} done` : done === 0 ? `None of ${total} done yet` : `${done} of ${total} done`),
    closed: ({ total, done }) => `${total - done} of ${total} not done.`,
    allDone: ({ total }) => `All ${total} done.`,
    cancelled: ({ total, done }) => `Cancelled with ${done} of ${total} done.`,
    now: {
      needs: ({ total, done }) => (done > 0 && done < total ? "the rest waits on you." : "one thing waits on you."),
      running: ({ total, done }) => (done === total ? "a Worker is finishing." : "a Worker is on it."),
      reviewing: () => "Brain is reading the result.",
      with_brain: () => "Brain is reading your reply.",
      waiting: () => "on hold.",
      queued: () => "not started yet.",
      snoozed: () => "snoozed.",
      failed: () => "a Worker failed; Brain is on it.",
    },
  },
};

const JOIN: Record<OutcomeLanguage, string> = { zh: "，", ja: "。", ko: ". ", en: ", " };

/**
 * The page's one sentence: how many outcomes are done and what happens now, from the marks and the state alone. Empty
 * when the Work has no outcomes yet.
 */
export function workSentence(outcomes: readonly JudgedOutcome[], state: WorkPageState): string {
  const listed = outcomes.filter((outcome) => outcome.text.trim());
  if (!listed.length) return "";
  const counts = { total: listed.length, done: listed.filter((outcome) => outcome.state === "done").length };
  const language = outcomeLanguage(listed.map((outcome) => outcome.text));
  const words = WORDS[language];
  if (state === "done") return counts.done === counts.total ? words.allDone(counts) : words.closed(counts);
  if (state === "cancelled") return words.cancelled(counts);
  return `${words.count(counts)}${JOIN[language]}${words.now[state](counts)}`;
}

/** The word a closed Work's head shows: Done only when every outcome is; Closed when one is unmet. */
export function closedWord(outcomes: readonly JudgedOutcome[]): "Done" | "Closed" {
  return outcomes.some((outcome) => outcome.text.trim() && outcome.state !== "done") ? "Closed" : "Done";
}

/** Done outcomes fold behind one "Done N" row when something is still not done and more than this many are done. */
export const DONE_UNFOLDED = 4;

/**
 * The outcomes as the page lists them: what is not done first (under way before not started, each in the judge's
 * order), then what is done, folded when there is something not done and the done ones are many.
 */
export function outcomeSections(outcomes: readonly JudgedOutcome[]): { open: JudgedOutcome[]; done: JudgedOutcome[]; fold: boolean } {
  const listed = outcomes.filter((outcome) => outcome.text.trim());
  const open = [...listed.filter((outcome) => outcome.state === "doing"), ...listed.filter((outcome) => outcome.state === "todo")];
  const done = listed.filter((outcome) => outcome.state === "done");
  return { open, done, fold: open.length > 0 && done.length > DONE_UNFOLDED };
}

/** The deliverables an outcome's proof names that the page has, in the judge's order; a key it lacks is skipped. */
export function outcomeProofs(outcome: JudgedOutcome, deliverables: readonly WorkDeliverable[]): WorkDeliverable[] {
  const byKey = new Map(deliverables.map((d) => [d.key, d] as const));
  const keys = Array.isArray(outcome.proof) ? outcome.proof.filter((key): key is string => typeof key === "string") : [];
  return [...new Set(keys)].map((key) => byKey.get(key)).filter((d): d is WorkDeliverable => Boolean(d));
}

/**
 * What the person said on this page and Brain's answer since: the thread's own words (a message, an answered question,
 * Brain's reply) that were not in it when the page opened. Read by id, never by time (two clocks).
 */
export function exchangeSince(thread: readonly WorkThreadItem[], before: ReadonlySet<string>): WorkThreadItem[] {
  return thread.filter((item) => !before.has(item.id) && (item.kind === "person" || item.kind === "brain" || (item.kind === "question" && Boolean(item.answer))));
}
