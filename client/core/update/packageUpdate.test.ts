import { describe, expect, test } from "bun:test";
import { PACKAGE_CHECK_EVERY_MS, PackageUpdates, runningBuildLine, type PackageUpdater } from "./packageUpdate";

function fake(offer: { version: string; build: number } | null | Error) {
  const calls = { check: 0, download: 0, logs: [] as string[] };
  let now = 1_000;
  const updater: PackageUpdater = {
    check: async () => {
      calls.check++;
      if (offer instanceof Error) throw offer;
      return offer;
    },
    download: async () => void calls.download++,
    now: () => now,
    log: (message) => calls.logs.push(message),
  };
  return { calls, updater, advance: (ms: number) => (now += ms) };
}

describe("PackageUpdates", () => {
  test("downloads what the feed offers at start, once per build", async () => {
    const { calls, updater, advance } = fake({ version: "0.4.91", build: 49199 });
    const updates = new PackageUpdates(updater);
    await updates.start();
    expect(calls).toMatchObject({ check: 1, download: 1 });
    advance(PACKAGE_CHECK_EVERY_MS);
    await updates.foreground();
    expect(calls).toMatchObject({ check: 2, download: 1 });
  });

  test("the foreground looks again only after six hours", async () => {
    const { calls, updater, advance } = fake(null);
    const updates = new PackageUpdates(updater);
    await updates.start();
    advance(PACKAGE_CHECK_EVERY_MS - 1);
    await updates.foreground();
    expect(calls.check).toBe(1);
    advance(1);
    await updates.foreground();
    expect(calls.check).toBe(2);
    expect(calls.download).toBe(0);
  });

  test("a failed check is logged and does not throw", async () => {
    const { calls, updater } = fake(new Error("package refused: the signature does not verify"));
    await new PackageUpdates(updater).start();
    expect(calls.download).toBe(0);
    expect(calls.logs).toEqual(["[ota] check failed: package refused: the signature does not verify"]);
  });

  test("overlapping looks share one check", async () => {
    const { calls, updater } = fake(null);
    const updates = new PackageUpdates(updater);
    await Promise.all([updates.start(), updates.start()]);
    expect(calls.check).toBe(1);
  });
});

describe("runningBuildLine", () => {
  test("the bundled code shows the app's build", () => {
    expect(runningBuildLine({ version: "0.4.90", build: 49099 }, null)).toBe("Build 49099");
  });
  test("a package shows its build and the installed app", () => {
    expect(runningBuildLine({ version: "0.4.90", build: 49099 }, { version: "0.4.91", build: 49199 })).toBe("Build 49199, over the air on app 0.4.90");
  });
  test("nothing where no shell reports a build (web, development)", () => {
    expect(runningBuildLine({ version: null, build: null }, null)).toBeUndefined();
  });
});
