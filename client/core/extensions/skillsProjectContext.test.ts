import { describe, expect, test } from "bun:test";
import {
  selectStableSkillsProjectCwd,
  skillsProjectWasRead,
} from "./skillsScreenModel";

describe("stable Skills project context", () => {
  test("alternating Agent activity keeps the selected project", () => {
    let selected = "";
    for (const [alphaUpdatedAt, betaUpdatedAt] of [
      [20, 10],
      [20, 30],
      [40, 30],
      [40, 50],
    ]) {
      selected = selectStableSkillsProjectCwd(
        [
          {
            serverId: "local",
            cwd: "/repo/alpha",
            updated_at: alphaUpdatedAt,
          },
          {
            serverId: "local",
            cwd: "/repo/beta",
            updated_at: betaUpdatedAt,
          },
        ],
        "local",
        selected,
      );
    }

    expect(selected).toBe("/repo/alpha");
  });

  test("chooses a fallback only after the selected cwd disappears", () => {
    expect(
      selectStableSkillsProjectCwd(
        [
          { serverId: "local", cwd: "/repo/beta", updated_at: 30 },
          { serverId: "remote", cwd: "/repo/alpha", updated_at: 40 },
        ],
        "local",
        "/repo/alpha",
      ),
    ).toBe("/repo/beta");
  });

  test("clears a previous cwd when the current server is unavailable", () => {
    expect(selectStableSkillsProjectCwd([], null, "/repo/alpha")).toBe("");
  });
});

describe("Skills project belongs to the computer asked", () => {
  test("a cwd kept from another computer is never retained or offered", () => {
    expect(
      selectStableSkillsProjectCwd(
        [{ serverId: "cloud", cwd: "/home/me/laptop-only", updated_at: 90 }],
        "laptop",
        "/home/me/laptop-only",
      ),
    ).toBe("");
    expect(
      selectStableSkillsProjectCwd(
        [
          { serverId: "laptop", cwd: "/Users/me/app", updated_at: 90 },
          { serverId: "cloud", cwd: "/srv/app", updated_at: 10 },
        ],
        "cloud",
        "/Users/me/app",
      ),
    ).toBe("/srv/app");
  });

  test("a project the daemon dropped is not shown as read", () => {
    expect(skillsProjectWasRead({ cwd: undefined }, "/gone")).toBe(false);
    expect(skillsProjectWasRead({ cwd: "/srv/app" }, "/srv/app/")).toBe(true);
    expect(skillsProjectWasRead(undefined, "/srv/app")).toBe(true);
    expect(skillsProjectWasRead(undefined, "")).toBe(false);
  });
});
