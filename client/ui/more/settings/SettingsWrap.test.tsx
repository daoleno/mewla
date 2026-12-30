import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../../testing/fixtures";

const HARNESS = "../testing/Harness.tsx";
const PROBE = "../../testing/WordProbeApp.tsx";

/**
 * No label of Settings breaks inside a word (owner 12-17: "Appeara / nce"). Each text on a page is measured as laid out, and
 * its longest word against the width that word needs on a line of its own, at the sizes of the owner's phone (1272 px at 3.5
 * density: 363 points wide, text scale 1.0 from the 24-point line of a 17-point title) and at large text.
 */
const OWNER_WIDTH = 363;
const SIZES: ReadonlyArray<{ width: number; fontScale: number }> = [
  { width: OWNER_WIDTH, fontScale: 1 },
  { width: OWNER_WIDTH, fontScale: 1.3 },
  { width: 320, fontScale: 1.15 },
];

const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

const providers = {
  revision: 3,
  connections: [
    { id: "c1", name: "Work gateway", clients: ["codex"], credential_ready: true, advanced: true, base_url: "https://gw.example.com/v1", models_fetched_at: new Date().toISOString() },
    { id: "c2", name: "Spare", clients: ["codex"], credential_ready: false, advanced: true, base_url: "https://spare.example.com/v1" },
  ],
  defaults: { codex: { connection_id: "" } },
  presets: [],
  models: { c1: [{ id: "gpt-6", display_name: "GPT 6", available: true, source: "upstream" }] },
  gateway: { running: true },
};

const PAGES: ReadonlyArray<{ name: string; page: unknown; answer?: (type: string) => unknown }> = [
  { name: "Settings", page: { name: "settings" } },
  { name: "Model Providers", page: { name: "settings-providers" }, answer: (type) => (type === "list_providers" ? providers : null) },
  { name: "Computer", page: { name: "settings-computer", id: "s1" } },
  { name: "Friends", page: { name: "settings-friends" } },
  { name: "Feed", page: { name: "settings-feed" } },
  { name: "Pet", page: { name: "settings-pet" } },
  { name: "Open-source Licenses", page: { name: "settings-licenses" } },
  { name: "iPhone use", page: { name: "settings-iphone" } },
  { name: "Outside agents", page: { name: "settings-agents" } },
];

function options(page: unknown, size: { width: number; fontScale: number }, scheme: "light" | "dark" = "light", answer?: (type: string) => unknown) {
  return {
    platform: "android" as const,
    width: size.width,
    height: 844,
    fontScale: size.fontScale,
    colorScheme: scheme,
    network: {
      "GET http://desk.test:9877/auth-check": { status: 503 },
      "GET http://desk.test:9877/usage": json({ enabled: true, locked: "" }),
      "GET http://desk.test:9877/feed": json({
        enabled: true, rounds: [],
        cost: { last_usd: 1.2, days7_usd: 1284.37, days30_usd: 4120.75, more: true, by_day: [{ day: "2030-03-05", usd: 210.1 }, { day: "2030-03-06", usd: 1074.27 }] },
        hours: [{ hour: "morning", at: "07:30", on: true, usd: 112.5 }, { hour: "noon", at: "12:00", on: false, usd: 48.25 }, { hour: "evening", at: "18:00", on: true, usd: 48.25 }],
      }),
    },
    host: {
      params: { page },
      handlers: {
        "secure.get": () => null, "secure.set": () => undefined, "secure.remove": () => undefined,
        "app.daemon": ({ type }: { type: string }) => answer?.(type) ?? { error: "unexpected" },
      },
    },
  };
}

type Seen = { text: string; width: number; styles: Array<{ size: number; weight: number; spacing: number }> };

/** Every text on screen with the frames it was given and the types it may be set in. */
async function textsOf(app: Awaited<ReturnType<typeof open>>): Promise<Seen[]> {
  const seen: Seen[] = [];
  const each = <T,>(read: (selector: string) => T | null): T[] => {
    const found: T[] = [];
    for (let i = 0; i < 40; i += 1) {
      try {
        const one = read(`${i}`);
        if (one === null) break;
        found.push(one);
      } catch { break; }
    }
    return found;
  };
  for (const text of new Set(app.texts())) {
    // A word is on a page more than once (a title and a button): the views that show it and the spans that read it are
    // listed apart, so a frame is held to the narrowest word of the types the text may have (never a false break).
    const frames = each((n) => { const frame = app.layout(`text:${text} >> nth=${n}`); return frame && !frame.hidden ? frame : null; });
    const styles = each((n) => { const style = app.spanStyle(`text:${text} >> nth=${n}`); return { size: style.fontSize, weight: style.fontWeight, spacing: style.letterSpacing }; });
    for (const frame of frames) seen.push({ text, width: frame.width, styles });
  }
  return seen;
}

/** Words of the texts that are given less width than they need alone (a span's size is the size shown: the text scale is in it already). */
async function brokenWords(seen: Seen[]): Promise<string[]> {
  const key = (word: string, style: Seen["styles"][number]) => `${word}|${style.size}|${style.weight}|${style.spacing}`;
  // The words of a label. An address or a file name (it has a dot inside) is data the person's computer gave, cut by "…" where it
  // is long, never a label.
  const wordsOf = (text: string) => text.split(/\s+/).filter((word) => /^[\p{L}\p{N}'’,:()/&-]{2,}$/u.test(word) && !/\p{Script=Han}/u.test(word));
  const words = new Map<string, { text: string; size: number; weight: number; spacing: number }>();
  for (const item of seen) for (const word of wordsOf(item.text)) for (const style of item.styles) words.set(key(word, style), { text: word, ...style });
  const wanted = [...words.entries()];
  if (wanted.length === 0) return [];
  const probe = await open(PROBE, { platform: "android", width: 1200, height: 4000, fontScale: 1, host: { params: { words: wanted.map(([, word]) => word) } } });
  await probe.waitFor("id:word-0");
  const need = new Map<string, number>();
  wanted.forEach(([id], i) => need.set(id, probe.layout(`id:word-${i}`)?.width ?? 0));
  const broken: string[] = [];
  for (const item of seen) {
    for (const word of wordsOf(item.text)) {
      const least = Math.min(...item.styles.map((style) => need.get(key(word, style)) ?? 0));
      // A frame is the text's own box: narrower than its longest word is a word cut in two (or in "…").
      if (item.styles.length > 0 && item.width + 0.5 < least) broken.push(`${item.text} ("${word}" needs ${least.toFixed(1)}, has ${item.width.toFixed(1)})`);
    }
  }
  return broken;
}

async function pageTexts(entry: (typeof PAGES)[number], size: { width: number; fontScale: number }, scheme: "light" | "dark" = "light") {
  const app = await open(HARNESS, options(entry.page, size, scheme, entry.answer));
  await app.waitUntil(() => app.texts().length > 0);
  await app.wait(500);
  return textsOf(app);
}

describe("Settings never breaks a label inside a word", () => {
  for (const size of SIZES) {
    for (const entry of PAGES) {
      test(`${entry.name} at ${size.width} points, text ${size.fontScale}`, async () => {
        const seen = await pageTexts(entry, size);
        expect(seen.length).toBeGreaterThan(0);
        expect(await brokenWords(seen)).toEqual([]);
      });
    }
  }

  test("dark follows light: the same pages at the owner's size in dark", async () => {
    for (const entry of PAGES) {
      const seen = await pageTexts(entry, SIZES[0]!, "dark");
      expect(await brokenWords(seen)).toEqual([]);
    }
  });

  test("the Appearance choice, open, at every size", async () => {
    for (const size of SIZES) {
      const app = await open(HARNESS, options({ name: "settings" }, size));
      await app.waitFor("id:settings-appearance");
      await app.press("id:settings-appearance");
      await app.waitFor("id:appearance-dark");
      expect(await brokenWords(await textsOf(app))).toEqual([]);
    }
  });

  // Desk's Mac with its grants off: the rows with their own Allow, Add extension and state words (permissions/Permissions.test.tsx).
  test("Permissions, with a Mac's grants off, at every size", async () => {
    const reply = (body: unknown) => json(body);
    const network = {
      "GET http://127.0.0.1:1/agent-use": () => reply({
        enabled: true,
        browser: { state: "no_extension", summary: "", fix: "install_extension" },
        computer: { state: "permission", summary: "", fix: "open_settings", permission: "screen_recording",
          permissions: [{ id: "screen_recording", name: "Screen recording", state: "off" }, { id: "accessibility", name: "Accessibility", state: "missing" }], started: "p1" },
      }),
      "GET http://127.0.0.1:1/computers": () => reply({ computers: [] }),
      "GET http://127.0.0.1:2/computers": () => reply({ computers: [{ name: "Desk", daemon_id: "a".repeat(64), direction: "outbound", online: true }] }),
      "GET http://127.0.0.1:2/agent-use": () => reply({ enabled: true, browser: { state: "ready", summary: "" } }),
    };
    for (const size of SIZES) {
      const app = await open("../../FakeDaemonApp.tsx", { platform: "android", width: size.width, height: 844, fontScale: size.fontScale, storage: pairedTwo, host: phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }), network: network as never });
      await app.waitFor("id:home-cat", { timeout: 15_000 });
      await app.press("id:home-cat");
      await app.waitFor("id:computer-settings", { timeout: 10_000 });
      await app.press("id:computer-settings");
      await app.waitFor("id:settings-permissions", { timeout: 10_000 });
      await app.press("id:settings-permissions");
      await app.waitFor("id:permissions-screen_recording-allow", { timeout: 10_000 });
      await app.wait(300);
      expect(await brokenWords(await textsOf(app))).toEqual([]);
    }
  }, 60_000);
});
