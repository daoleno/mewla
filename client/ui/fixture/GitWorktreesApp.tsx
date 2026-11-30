// A Session whose Worker works in a linked worktree (client/scripts/shots/git-worktrees.js, with --entry): its Git
// page reads that worktree, not the shared checkout it was launched in, and the repository title, with a chevron, lists
// the repository's worktrees by branch with their changes (owner 11-30). Invented names and counts.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const status = {
  available: true, repo_root: "/home/me/.mewla/worktrees/atlas-window", repo_name: "atlas-api", branch: "fix/rate-limit-window", has_commits: true, clean: false,
  upstream: "origin/fix/rate-limit-window", ahead: 2, behind: 0,
  file_count: 3, staged_file_count: 1, unstaged_file_count: 1, untracked_file_count: 1, additions: 31, deletions: 5,
  files: [
    { path: "ratelimit/window.go", status: "modified", staged: false, unstaged: true, untracked: false, working_additions: 9, working_deletions: 5 },
    { path: "ratelimit/clock.go", status: "added", staged: true, unstaged: false, untracked: false, staged_additions: 22 },
    { path: "ratelimit/window_test.go", status: "untracked", staged: false, unstaged: false, untracked: true, working_additions: 42 },
  ],
  worktrees: [
    { path: "/home/me/.mewla/worktrees/atlas-window", name: "fix/rate-limit-window", touched: true, changes: 3 },
    { path: "/home/me/work/atlas-api", name: "main", main: true, changes: 1 },
    { path: "/home/me/.mewla/worktrees/atlas-docs", name: "docs/limits", changes: 0 },
    { path: "/home/me/.mewla/worktrees/atlas-old", name: "atlas-old", detached: true, changes: 0 },
  ],
};
const daemon = new FakeDaemon({ ...base, replies: { ...base.replies, git_diff_status: { type: "git_diff_status", status } } });
installPlatform({ ...platform(), openSocket: () => daemon.open() });
