// The Git page of a Session that works in a linked worktree (--entry ui/fixture/GitWorktreesApp.tsx; owner 11-30):
// it reads the worktree the Session works in, and the repository's title names its folder and is the switcher (a chevron); its branch is the one pill.
// It fails when the title is not the switcher, or the page does not show that worktree's files.
await app.waitFor("text:Docs refresh", { timeout: 20000 });
await app.host.send("links.open", { url: "mewla://sessions/a11y" });
await app.waitFor("id:session-git", { timeout: 20000 });
await app.press("id:session-git");
await app.waitFor("id:display-title-menu", { timeout: 15000 });
await app.wait(500);
if (!app.texts().includes("atlas-window")) throw new Error("the title does not name the worktree's folder");
if (app.texts().filter((t) => t === "fix/rate-limit-window").length !== 1) throw new Error("the branch is said twice");
if (!(await app.shows("id:git-row-changes:ratelimit/window.go"))) throw new Error("the page does not list the worktree's files");
await shot("git-worktrees");
