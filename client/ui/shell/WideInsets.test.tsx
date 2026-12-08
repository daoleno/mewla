import { describe, expect, open, test } from "nsh/test";

const HARNESS = "../more/testing/Harness.tsx";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const connection = (id: string, name: string) => ({ id, name, clients: ["codex"], credential_ready: true, advanced: true, base_url: `https://${id}.example.com/v1` });
const catalog = { revision: 3, connections: [connection("a", "Alpha"), connection("b", "Bravo")], defaults: { codex: { connection_id: "a" } }, presets: [], models: {} };

function providers(size: { width: number; height: number }) {
  return {
    platform: "android" as const,
    ...size,
    safeArea: { top: 24, right: 0, bottom: 16, left: 0 },
    network: { "GET http://desk.test:9877/auth-check": json({}) },
    host: {
      params: { page: { name: "settings-providers" } },
      handlers: {
        "secure.get": () => null,
        "secure.set": () => null,
        "secure.remove": () => null,
        "app.daemon": ({ type }: { type: string }) => (type === "list_providers" ? catalog : null),
      },
    },
  };
}

// A phone held wide (a 1280 dp window with a short side under 600: an open foldable, a phone-class panel on its side) keeps the
// capsule page, and its detail beside the list is under the status bar unless it starts where the list's content does.
describe("a detail beside a list on a phone held wide", () => {
  test("Model Providers: the shown Provider's title starts level with the page's own title, below the status bar", async () => {
    const app = await open(HARNESS, providers({ width: 1280, height: 576 }));
    await app.waitFor("id:provider-shown-title");
    const list = app.layout("id:display-title")!;
    const shown = app.layout("id:provider-shown-title")!;
    expect(shown.y).toBeGreaterThanOrEqual(24);
    expect(Math.abs(shown.y - list.y)).toBeLessThanOrEqual(2);
  });
});

describe("the file reader and the Git diff reader beside their lists on a phone held wide", () => {
  const phoneWide = { platform: "android" as const, width: 1280, height: 576, safeArea: { top: 24, right: 0, bottom: 16, left: 0 } };

  test("Workspace: a chosen file's title starts below the status bar", async () => {
    const app = await open(HARNESS, {
      ...phoneWide,
      network: { "GET http://desk.test:9877/auth-check": json({}) },
      host: {
        params: { page: { name: "files-workspace", trail: ["notes"] } },
        handlers: {
          "secure.get": () => null, "secure.set": () => null, "secure.remove": () => null,
          "app.daemon": ({ type, body }: { type: string; body: Record<string, unknown> }) => {
            if (type === "brain_workspace_tree") return { reply: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: "notes", entries: [{ name: "today.txt", path: "notes/today.txt", kind: "file" }] } };
            if (type === "brain_workspace_file") return { reply: "brain_workspace_file", file: { name: "today.txt", path: String(body.path), kind: "file", language: "text", content: "ship it" } };
            return { error: `unexpected ${type}` };
          },
        },
      },
    });
    await app.waitFor("id:workspace-no-file");
    await app.press("id:workspace-notes/today.txt");
    await app.waitFor("id:workspace-file-title");
    // Below the status bar within its own column (the reader's top is where its column starts), as the list's content is.
    expect(app.layout("id:workspace-file-title")!.y - app.layout("id:workspace-reader")!.y).toBeGreaterThanOrEqual(24);
  });

  test("Git: the opened diff's file name starts below the status bar", async () => {
    const patch = ["diff --git a/app.ts b/app.ts", "--- a/app.ts", "+++ b/app.ts", "@@ -1,1 +1,1 @@", "-const b = 2;", "+const b = 3;"].join("\n");
    const file = { path: "app.ts", status: "modified", staged: false, unstaged: true, untracked: false, working_additions: 1, working_deletions: 1 };
    const app = await open(HARNESS, {
      ...phoneWide,
      host: {
        params: { page: { name: "git", targetId: "w1", cwd: "/repo" }, workers: [] },
        handlers: {
          "secure.get": () => null, "secure.set": () => null, "secure.remove": () => null,
          "app.daemon": ({ type, body }: { type: string; body: Record<string, unknown> }) => {
            if (type === "git_diff_status") return { reply: "git_diff_status", status: { available: true, repo_root: "/repo", repo_name: "repo", branch: "main", has_commits: true, clean: false, file_count: 1, staged_file_count: 0, unstaged_file_count: 1, untracked_file_count: 0, additions: 0, deletions: 0, files: [file] } };
            if (type === "git_diff_patch") return { reply: "git_diff_patch", patch: { repo_root: "/repo", path: body.path, sections: [{ scope: "unstaged", title: "Unstaged", patch }] } };
            return { reply: "git_action", action: type, result: {} };
          },
        },
      },
    });
    await app.waitFor("id:git-no-file");
    await app.press("id:git-row-changes:app.ts");
    await app.waitFor("id:git-diff-name");
    expect(app.layout("id:git-diff-name")!.y - app.layout("id:git-reader")!.y).toBeGreaterThanOrEqual(24);
  });
});
