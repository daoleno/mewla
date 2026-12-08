// Shared by FilesReaderApp and GitReaderApp (the wide layout's two readers beside their lists, client/ui/shell/WideInsets.test.tsx):
// a FakeDaemon that answers a notes folder, one text file and one changed file, and a page opened once the app is up.
// Invented names. Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { openPage } from "../shell/nav";
import type { Route } from "../shell/routes";
import { scenario } from "./scenario";

const base = scenario();
const patch = ["diff --git a/ratelimit/window.go b/ratelimit/window.go", "--- a/ratelimit/window.go", "+++ b/ratelimit/window.go", "@@ -10,4 +10,5 @@ func (w *Window) Allow() bool {",
  " \tnow := w.clock.Now()", "-\tif now.Sub(w.start) > w.size {", "+\tif now.Sub(w.start) >= w.size {", "+\t\tw.count = 0", " \t\tw.start = now", " \t}"].join("\n");
const status = {
  available: true, repo_root: "/home/me/work/atlas-api", repo_name: "atlas-api", branch: "fix/rate-limit-window", has_commits: true, clean: false,
  file_count: 2, staged_file_count: 0, unstaged_file_count: 2, untracked_file_count: 0, additions: 4, deletions: 1,
  files: [
    { path: "ratelimit/window.go", status: "modified", staged: false, unstaged: true, untracked: false, working_additions: 3, working_deletions: 1 },
    { path: "ratelimit/clock.go", status: "modified", staged: false, unstaged: true, untracked: false, working_additions: 1 },
  ],
};
const entries = ["today.md", "plan.md", "deploy-notes.md"].map((name) => ({ name, path: `notes/${name}`, kind: "file" }));
const note = "# Tonight's deploy\n\nThe rate-limit window fix ships at 23:30 once the tests are green.\n\n- Roll back with the previous tag\n- Tell the docs Workers when it is out\n";

const daemon = new FakeDaemon({
  ...base,
  replies: {
    ...base.replies,
    git_diff_status: { type: "git_diff_status", status },
    git_diff_patch: { type: "git_diff_patch", patch: { repo_root: status.repo_root, path: "ratelimit/window.go", sections: [{ scope: "unstaged", title: "Unstaged", patch }] } },
    brain_workspace_tree: { type: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "notes", entries } },
    brain_workspace_file: { type: "brain_workspace_file", file: { name: "today.md", path: "notes/today.md", kind: "file", language: "markdown", content: note } },
  },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });

/** Opens `route` over Brain's home once the app has connected. */
export function openAfterStart(route: Route, seconds = 6): void {
  setTimeout(() => openPage(route), seconds * 1000);
}
