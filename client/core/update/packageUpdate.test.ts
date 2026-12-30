import { describe, expect, test } from "bun:test";
import { PACKAGE_CHECK_EVERY_MS, PACKAGE_MEMORY_KEY, AWAY_BEFORE_RESTART_MS, EARLY_CHECK_EVERY_MS, newestOffer, NEWER_COMPUTER_CHECK_MS, PackageUpdates, mayRestartOnReturn, buildDetails, type PackageUpdater } from "./packageUpdate";

type Offer = { version: string; build: number };

/** A phone's storage, kept from one start to the next. */
function phone() {
  const kept = new Map<string, string>();
  return { getItem: async (key: string) => kept.get(key) ?? null, setItem: async (key: string, value: string) => void kept.set(key, value) };
}

function fake(offer: Offer | null | Error, run: Partial<PackageUpdater> = {}) {
  const calls = { check: 0, download: 0, restart: 0, logs: [] as string[] };
  let now = 1_000;
  const updater: PackageUpdater = {
    running: { version: "0.4.90", build: 49099 },
    trialFailed: false,
    storage: phone(),
    check: async () => {
      calls.check++;
      if (offer instanceof Error) throw offer;
      return offer;
    },
    download: async () => void calls.download++,
    restart: async () => void calls.restart++,
    sleep: async (ms) => void (now += ms),
    now: () => now,
    log: (message) => calls.logs.push(message),
    ...run,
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

  test("the foreground looks again only after ten minutes", async () => {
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

describe("a build that did not run here", () => {
  const offer: Offer = { version: "0.4.91", build: 49199 };
  /** One start of the app on `storage`; how many packages it fetched. */
  const start = async (storage: PackageUpdater["storage"], run: Partial<PackageUpdater> = {}, offered = offer) => {
    const { calls, updater, advance } = fake(offered, { storage, ...run });
    const updates = new PackageUpdates(updater);
    await updates.start();
    advance(PACKAGE_CHECK_EVERY_MS);
    await updates.foreground();
    return calls;
  };

  test("one that failed to load is not fetched again, at this start or a later one", async () => {
    const storage = phone();
    expect((await start(storage)).download).toBe(1);
    // The next start runs it, it throws, and the host starts the old code in the same run.
    const back = await start(storage, { trialFailed: true });
    expect(back).toMatchObject({ check: 2, download: 0, logs: ["[ota] build 49199 did not run here; it is not fetched again"] });
    expect((await start(storage)).download).toBe(0);
    expect((await start(storage)).download).toBe(0);
  });

  test("the release after it is fetched", async () => {
    const storage = phone();
    await start(storage);
    await start(storage, { trialFailed: true });
    expect((await start(storage, {}, { version: "0.4.92", build: 49299 })).download).toBe(1);
  });

  test("a trial cut short (the app closed, or it crashed) gets one more, then no more", async () => {
    const storage = phone();
    await start(storage);
    expect((await start(storage)).download).toBe(1);
    expect((await start(storage)).download).toBe(0);
    expect((await start(storage)).download).toBe(0);
  });

  test("a start that fetched nothing counts no trial", async () => {
    const storage = phone();
    await start(storage);
    const offline = { check: async () => { throw new Error("offline"); } };
    await start(storage, offline);
    await start(storage, offline);
    expect((await start(storage)).download).toBe(1);
  });

  test("a trial cut short after the package's own code ran is still counted at the next start", async () => {
    const storage = phone();
    await start(storage);
    // The package runs: the feed has nothing newer. Closed within the trial, twice.
    await start(storage, { running: { version: "0.4.91", build: 49199 }, check: async () => null });
    expect((await start(storage)).download).toBe(1);
    await start(storage, { running: { version: "0.4.91", build: 49199 }, check: async () => null });
    expect((await start(storage)).download).toBe(0);
  });

  test("storage that cannot be read or written does not stop updates", async () => {
    const refuse = async () => { throw new Error("no storage"); };
    const calls = await start({ getItem: refuse, setItem: refuse });
    expect(calls.download).toBe(1);
    const garbled = phone();
    await garbled.setItem(PACKAGE_MEMORY_KEY, "{not json");
    expect((await start(garbled)).download).toBe(1);
  });
});

describe("buildDetails", () => {
  test("what runs, with the installed app only when it is another version", () => {
    expect(buildDetails("0.4.90", { version: "0.4.90", build: 49099 }, null, "ios 19.2")).toBe("Mewla 0.4.90 (49099), ios 19.2");
    expect(buildDetails("0.4.91", { version: "0.4.90", build: 49099 }, { version: "0.4.91", build: 49199 }, "android 16")).toBe("Mewla 0.4.91 (49199), app 0.4.90, android 16");
    expect(buildDetails("0.4.91", {}, null, "web")).toBe("Mewla 0.4.91, web");
  });
});
