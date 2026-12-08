import { describe, expect, test } from "bun:test";
import { sessionSkillsPage } from "./agentExtensionsModel";
import { normalizePluginsInventory } from "./pluginsManagement";
import { normalizeSkillsInventory } from "./skillsManagement";
import {
  projectFolderName,
  skillIsFromProject,
  skillsProjectChoices,
  skillsProjectView,
} from "./skillsScreenModel";

describe("the project a Skills read is for is chosen, never guessed", () => {
  test("no project chosen is Global, whatever the computer answered", () => {
    expect(skillsProjectView("", undefined)).toEqual({ kind: "global" });
    expect(skillsProjectView("  ", { cwd: "/srv/app" })).toEqual({ kind: "global" });
  });

  test("a chosen project is named while it is read and once the computer read it", () => {
    expect(skillsProjectView("/srv/app", undefined)).toEqual({ kind: "project", path: "/srv/app", name: "app" });
    expect(skillsProjectView("/srv/app", { cwd: "/srv/app" })).toEqual({ kind: "project", path: "/srv/app", name: "app" });
  });

  test("a chosen project the computer answered without is gone, not Global", () => {
    expect(skillsProjectView("/srv/deleted-worktree", { cwd: undefined })).toEqual({ kind: "gone", path: "/srv/deleted-worktree", name: "deleted-worktree" });
  });

  test("folder names, POSIX and Windows", () => {
    expect(projectFolderName("/srv/app/")).toBe("app");
    expect(projectFolderName("C:\\work\\app")).toBe("app");
    expect(projectFolderName("/")).toBe("/");
  });
});

describe("the projects the picker offers", () => {
  test("the computer's projects in its order; the chosen one first when it is not among them", () => {
    expect(skillsProjectChoices(["/w/alpha", "/w/beta"], "")).toEqual([
      { path: "/w/alpha", name: "alpha" },
      { path: "/w/beta", name: "beta" },
    ]);
    expect(skillsProjectChoices(["/w/alpha", "/w/beta"], "/w/beta").map((choice) => choice.path)).toEqual(["/w/alpha", "/w/beta"]);
    expect(skillsProjectChoices(["/w/alpha"], "/w/gone").map((choice) => choice.path)).toEqual(["/w/gone", "/w/alpha"]);
  });

  test("the inventory carries the computer's projects; a daemon without them offers none", () => {
    const base = { generated_at: "2026-12-08T00:00:00Z", skills: [], agents: [], mutation_operations: ["delete"] };
    expect(normalizeSkillsInventory({ ...base, projects: ["/w/alpha", "/w/alpha", "", 7, "/w/beta"] }).projects).toEqual(["/w/alpha", "/w/beta"]);
    expect(normalizeSkillsInventory(base).projects).toEqual([]);
  });

  test("a Plugins read names its project", () => {
    const inventory = normalizePluginsInventory({ generated_at: "2026-12-08T00:00:00Z", cwd: "/w/alpha", installed: [], available: [] });
    expect(inventory.cwd).toBe("/w/alpha");
    expect(normalizePluginsInventory({ generated_at: "2026-12-08T00:00:00Z", installed: [], available: [] }).cwd).toBeUndefined();
  });

  test("a Skill is from the project when one of its copies is", () => {
    expect(skillIsFromProject({ copies: [{ scope: "global" }, { scope: "project" }] })).toBe(true);
    expect(skillIsFromProject({ copies: [{ scope: "global" }] })).toBe(false);
  });
});

describe("a Session's Skills", () => {
  test("its agent's page, read for its folder", () => {
    expect(sessionSkillsPage("claude", "/w/alpha")).toEqual({ scope: "claude-code", project: "/w/alpha" });
    expect(sessionSkillsPage("pi", "/w/alpha")).toEqual({ scope: "pi", project: "/w/alpha" });
    // Codex reads a project's Skills from the shared .agents/skills.
    expect(sessionSkillsPage("codex", "/w/alpha")).toEqual({ scope: "shared", project: "/w/alpha" });
    // A running Session whose folder was deleted: Linux appends " (deleted)"; the page names the folder, gone.
    expect(sessionSkillsPage("claude", "/w/wt (deleted)")).toEqual({ scope: "claude-code", project: "/w/wt" });
  });

  test("a shell or a Session without a folder has none", () => {
    expect(sessionSkillsPage("terminal", "/w/alpha")).toBeNull();
    expect(sessionSkillsPage("dsh", "/w/alpha")).toBeNull();
    expect(sessionSkillsPage("claude", undefined)).toBeNull();
    expect(sessionSkillsPage("claude", " ")).toBeNull();
  });
});
