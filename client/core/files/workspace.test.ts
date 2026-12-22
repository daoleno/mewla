import { describe, expect, test } from "bun:test";
import {
  brainWorkspaceEntryAccessibilityLabel,
  brainWorkspaceEntryIconName,
  appendWorkspacePage,
  normalizeBrainWorkspaceTree,
  workspaceFolderKey,
  workspaceLinkPath,
  workspaceListing,
  workspaceRows,
} from "./workspace";

describe("Brain workspace", () => {
  test("rows say what tapping opens, and show folders, media and notes apart", () => {
    expect(brainWorkspaceEntryAccessibilityLabel("directory", "notes")).toBe("Open folder notes");
    expect(brainWorkspaceEntryAccessibilityLabel("file", "plan.md")).toBe("Open file plan.md");
    expect(brainWorkspaceEntryIconName("directory", "notes")).toBe("folder");
    expect(brainWorkspaceEntryIconName("file", "clips/demo.mp4")).toBe("play");
    expect(brainWorkspaceEntryIconName("file", "song.flac")).toBe("play");
    expect(brainWorkspaceEntryIconName("file", "plan.md")).toBe("document-text");
    expect(brainWorkspaceEntryIconName("file", "data.csv")).toBe("document");
    expect(brainWorkspaceEntryIconName("file", "shots/login.jpeg")).toBe("image");
  });

  test("a daemon from before paging: its whole folder, folders first, nameless entries dropped, no children", () => {
    // What an older daemon sends for `brain_workspace_tree {path: ""}`: one level, no counts, `children` never filled.
    const root = normalizeBrainWorkspaceTree({
      workspace: "/home/me/brain",
      entries: [
        { name: "b.md", path: "b.md", kind: "file" },
        { name: "", path: "ghost", kind: "file" },
        { name: "notes", path: "notes", kind: "directory" },
        { name: "a.md", path: "a.md", kind: "file" },
      ],
    });
    const listing = workspaceListing(root);
    expect(listing.entries.map((entry) => entry.name)).toEqual(["notes", "a.md", "b.md"]);
    expect(listing).toMatchObject({ total: 3, folders: 1, next: "" });
    expect(root.entries.find((entry) => entry.name === "notes")?.children).toEqual([]);
    expect(workspaceFolderKey("s1", "notes")).not.toBe(workspaceFolderKey("s2", "notes"));
    expect(workspaceFolderKey("s1", "")).not.toBe(workspaceFolderKey("s1", "notes"));
  });

  test("a big folder comes a page at a time in the daemon's order; pages append, never twice, and the groups round where they end", () => {
    const entry = (name: string, kind = "file") => ({ name, path: `worklog/${name}`, kind });
    const first = normalizeBrainWorkspaceTree({ path: "worklog", total: 4037, folders: 2112, next: "d:b", entries: [entry("a", "directory"), entry("B", "directory"), entry("b", "directory")] });
    let listing = workspaceListing(first);
    // The daemon's order stands (a page is never re-sorted: that would break the order across pages).
    expect(listing.entries.map((e) => e.name)).toEqual(["a", "B", "b"]);
    let rows = workspaceRows(listing);
    expect(rows[0]).toEqual({ kind: "heading", key: "#folders", title: "Folders", count: 2112 });
    expect(rows.filter((row) => row.kind === "entry").map((row) => row.kind === "entry" && [row.first, row.last])).toEqual([[true, false], [false, false], [false, false]]);

    // The folder changed between pages: an entry already shown comes again, and is not shown twice.
    listing = appendWorkspacePage(listing, normalizeBrainWorkspaceTree({ total: 4038, folders: 2112, next: "", entries: [entry("b", "directory"), entry("c", "directory"), entry("x.md")] }));
    expect(listing.entries.map((e) => e.name)).toEqual(["a", "B", "b", "c", "x.md"]);
    expect(listing).toMatchObject({ total: 4038, next: "" });
    rows = workspaceRows(listing);
    expect(rows.map((row) => row.key)).toEqual(["#folders", "worklog/a", "worklog/B", "worklog/b", "worklog/c", "#files", "worklog/x.md"]);
    expect(rows.find((row) => row.key === "#files")).toMatchObject({ title: "Files", count: 1926 });
    expect(rows.find((row) => row.key === "worklog/c")).toMatchObject({ last: true });
    expect(rows.find((row) => row.key === "worklog/x.md")).toMatchObject({ first: true, last: true });
    expect(workspaceRows(workspaceListing(normalizeBrainWorkspaceTree({ total: 0, folders: 0, entries: [] })))).toEqual([]);
  });

  test("a link in a note opens another workspace file, never one outside it", () => {
    expect(workspaceLinkPath("notes/plan.md", "./ideas.md")).toBe("notes/ideas.md");
    expect(workspaceLinkPath("notes/plan.md", "../todo.md#today")).toBe("todo.md");
    expect(workspaceLinkPath("notes/plan.md", "my%20file.md")).toBe("notes/my file.md");
    expect(workspaceLinkPath("plan.md", "../../etc/passwd")).toBeNull();
    expect(workspaceLinkPath("plan.md", "/etc/passwd")).toBeNull();
    expect(workspaceLinkPath("plan.md", "~/secrets.md")).toBeNull();
    expect(workspaceLinkPath("plan.md", "https://example.com/a.md")).toBeNull();
  });
});
