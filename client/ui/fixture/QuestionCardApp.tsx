// Brain asks a Work's question on the fixture computer (client/scripts/shots/question-card.js, with --entry; or
// `nsh dev --target web --port N fixture/QuestionCardApp.tsx` for a real mouse): the card's rows at rest, under the
// pointer, pressed, with the keyboard, in flight (the computer takes 1.2 s) and taken.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const session = "mh-question";
const QUESTION = "The plaza fix is live on test. Prod has zero channels, so the plaza stays empty there until a channel is added: do I add the Gemini channel to prod now, with the same group and mappings as test, or wait for your review of the test setup first?";
const current_work = [{
  work_id: "w-question", revision: 1, title: "ArcAIProdCloudflare", status: "needs_input", unread_result: false, attempt_session_id: session,
  question: QUESTION, choices: ["Add it to prod now", "Wait for my review", "Skip the plaza for now"], recommended: "Wait for my review", attention_since: new Date().toISOString(),
  worker_sessions: [{ session_id: session, name: "ArcAIProdCloudflare", provider: "claude", state: "running", summary: "Plaza fix done", live: true, joined_at: "2026-11-13T09:00:00Z", updated_at: "2026-11-13T09:01:00Z" }],
}];
const brainThread = (base.conversations?.["brain-host"] ?? []) as Record<string, unknown>[];
const result = {
  id: "wr-question", seq: 9999, timestamp: new Date().toISOString(), kind: "status", source: "work_result", status: "session.needs_input",
  title: "ArcAIProdCloudflare", body: "Plaza fix done", work_id: "w-question", work_session_id: session, session_name: "ArcAIProdCloudflare", unread: false,
  work_review_state: "queued", work_session_state: "open", work_result_current: true,
};
class Slow extends FakeDaemon {
  receive(socket: Parameters<FakeDaemon["receive"]>[0], frame: Parameters<FakeDaemon["receive"]>[1]): void {
    if (frame.type === "brain_work_action") return void setTimeout(() => super.receive(socket, frame), 1200);
    super.receive(socket, frame);
  }
}
const daemon = new Slow({
  ...base,
  // No Calendar: its reminder modal would cover the card.
  calendar_items: [],
  brain: { ...(base.brain as object), current_work: [...(((base.brain as { current_work?: unknown[] }).current_work) ?? []), ...current_work] },
  conversations: { ...base.conversations, "brain-host": [...brainThread, result] },
  replies: { ...base.replies, brain_work_action: { type: "brain_work_action", status: "ok", admission: "accepted" } },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
