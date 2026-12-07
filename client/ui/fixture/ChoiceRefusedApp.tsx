// Brain asks a one-question card and the computer refuses the answer while the question is still open
// (client/scripts/shots/choice-refused.js, with --entry; owner 12-08): the card says why and offers the Session.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const asked = {
  id: "claude-tool:toolu_1", seq: 999, timestamp: new Date().toISOString(), kind: "tool", tool_name: "AskUserQuestion", call_id: "toolu_1",
  choice: { kind: "AskUserQuestion", state: "pending", questions: [
    { header: "Reviewer login", question: "The app has no change-password feature. How should Play's reviewers get a working sign-in?", options: [
      { label: "Dedicated reviewer account via invitation (Recommended)", description: "A separate account through the normal sign-up flow; no database write." },
      { label: "Direct database password update", description: "One UPDATE on the account's credential row, authorized by you." },
    ] },
  ] },
};
const brainThread = (base.conversations?.["brain-host"] ?? []) as Record<string, unknown>[];
const daemon = new FakeDaemon({
  ...base,
  conversations: { ...base.conversations, "brain-host": [...brainThread, asked] },
  replies: { ...base.replies, answer_choice: { type: "error", code: "answer_choice_refused", message: "The Terminal doesn't show this question; answer it there." } },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
