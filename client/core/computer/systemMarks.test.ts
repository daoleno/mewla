import { describe, expect, test } from "bun:test";
import { decodeComputers } from "./computers";
import { SYSTEM_MARKS, systemMark } from "./systemMarks";

describe("a computer's mark (owner 12-17)", () => {
  test("a Mac is Apple's, a Linux distribution its own (Tux without one), Windows its panes; unsaid keeps the glyph", () => {
    expect(systemMark("darwin")).toBe("apple");
    expect(systemMark("linux", "manjaro")).toBe("manjaro");
    expect(systemMark("linux", "Ubuntu")).toBe("ubuntu");
    expect(systemMark("linux", "pop")).toBe("pop");
    expect(systemMark("linux", "manjaro-arm")).toBe("manjaro");
    expect(systemMark("linux", "slackware")).toBe("linux");
    expect(systemMark("linux")).toBe("linux");
    expect(systemMark("windows")).toBe("windows");
    expect(systemMark(undefined)).toBeNull();
    expect(systemMark("plan9")).toBeNull();
    for (const key of ["apple", "manjaro", "ubuntu", "arch", "debian", "fedora", "linux", "windows"]) expect(SYSTEM_MARKS[key]?.d.length).toBeGreaterThan(20);
  });
  test("the computers frame carries each computer's system and the current one's", () => {
    const view = decodeComputers({
      type: "computers",
      computers: [{ daemon_id: "AB", name: "manjaro", online: true, os: "linux", distro: "Manjaro" }, { daemon_id: "cd", name: "old", online: false }],
      system: { os: "darwin" },
    })!;
    expect(view.computers.map((c) => [c.os, c.distro])).toEqual([["linux", "manjaro"], [undefined, undefined]]);
    expect(view.system).toEqual({ os: "darwin" });
    expect(decodeComputers({ type: "computers", computers: [] })!.system).toBeUndefined();
  });
});
