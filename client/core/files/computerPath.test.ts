import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { linkableComputers, resolveComputerPath, splitComputerPath } from "./computerPath";

const table = JSON.parse(readFileSync(new URL("../../../daemon/computers/testdata/computer_paths.json", import.meta.url), "utf8")) as {
  known: string[];
  cases: { value: string; computer?: string; path?: string; fallback?: boolean }[];
};

describe("<computer>:<path>", () => {
  test("agrees with the daemon on every case of the shared table", () => {
    expect(table.cases.length).toBeGreaterThan(10);
    for (const c of table.cases) {
      const got = splitComputerPath(c.value, table.known);
      // The daemon alone splits a name no known computer has (a unique prefix or an id).
      if (!c.computer || c.fallback) expect([c.value, got]).toEqual([c.value, null]);
      else expect([c.value, got]).toEqual([c.value, { computer: c.computer, path: c.path }]);
    }
  });

  test("resolves to the computer's daemon id, and a name two computers share is not linked", () => {
    const a = "a".repeat(64);
    const b = "b".repeat(64);
    const computers = [
      { name: "daoleno的MacBook Pro", daemonId: a },
      { name: "Twin", daemonId: b },
      { name: "twin", daemonId: "c".repeat(64) },
      { name: "no id" },
    ];
    expect(resolveComputerPath("daoleno的MacBook Pro:/Users/daoleno/tmp/x/RESULT.md", computers)).toEqual({ daemonId: a, name: "daoleno的MacBook Pro", path: "/Users/daoleno/tmp/x/RESULT.md" });
    expect(resolveComputerPath("Twin:/x", computers)).toBeNull();
    expect(resolveComputerPath("no id:/x", computers)).toBeNull();
    expect(resolveComputerPath("/Users/me/x", computers)).toBeNull();
    expect(linkableComputers(computers).map((c) => c.name)).toEqual(["daoleno的MacBook Pro"]);
  });
});
