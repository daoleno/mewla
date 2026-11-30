// The Git page of a Session that works in a linked worktree (--entry ui/fixture/GitWorktreesApp.tsx; owner 11-30):
// it reads the worktree the Session works in, and the pill under the repository's title names it with its changes.
// It fails when the pill is not there, or the page does not show that worktree's files.
await app.waitFor("text:Docs refresh", { timeout: 20000 });
await app.host.send("links.open", { url: "mewla://sessions/a11y" });
await app.waitFor("id:session-git", { timeout: 20000 });
await app.press("id:session-git");
await app.waitFor("id:git-worktree", { timeout: 15000 });
await app.wait(500);
if (!app.texts().includes("fix/rate-limit-window · 3")) throw new Error("the pill does not name the worktree with its changes");
if (!(await app.shows("id:git-row-changes:ratelimit/window.go"))) throw new Error("the page does not list the worktree's files");
await shot("git-worktrees");
