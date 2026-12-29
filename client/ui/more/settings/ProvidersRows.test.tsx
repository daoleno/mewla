import { describe, expect, open, test } from "nsh/test";

/**
 * Model Providers on a phone (owner 12-29): the Claude Code row put its chip on a second line under the name while the
 * Codex row did not, and "19 models" was cut to "19…". Every agent row is one line, the name whole at the left and the
 * chip at the right with a long Provider name cut inside it; a Provider's address gives way before its model count.
 * Invented names and hosts as long as the ones that showed it, at that phone's 363 points, at large text and on a
 * narrow phone.
 */
const SIZES: ReadonlyArray<{ width: number; fontScale: number }> = [{ width: 363, fontScale: 1 }, { width: 363, fontScale: 1.3 }, { width: 320, fontScale: 1.15 }];
const LONG = "the gateway of the whole team in the other office";

const models = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `model-${i}`, available: true, source: "upstream" }));
const connection = (id: string, name: string, client: string, url: string, more: Record<string, unknown> = {}) => ({ id, name, clients: [client], credential_ready: true, advanced: true, base_url: url, models_fetched_at: new Date().toISOString(), ...more });
const snapshot = (claudeName: string, official = false) => ({
  revision: 3,
  connections: [
    connection("p1", "studio north", "codex", "https://llm.example-studio.io/v1"),
    connection("p2", claudeName, "claude", "http://127.0.0.1:8000"),
    connection("p3", "relay spare", "claude", "https://llm.example-studio.io"),
    connection("p4", "relay", "codex", "https://llm.example-studio.io/v1", { fallback_connection_id: "p1" }),
  ],
  defaults: official ? {} : { codex: { connection_id: "p4" }, claude: { connection_id: "p2" } },
  presets: [],
  models: { p1: models(19), p2: models(23), p3: models(8), p4: models(19) },
  gateway: { running: true },
});

async function page(route: unknown, size: { width: number; fontScale: number }, claudeName = "team box claude", official = false) {
  return open("../testing/Harness.tsx", {
    platform: "android",
    width: size.width,
    height: 1400,
    fontScale: size.fontScale,
    host: {
      params: { page: route },
      handlers: {
        "secure.get": () => null, "secure.set": () => undefined, "secure.remove": () => undefined,
        "app.daemon": ({ type }: { type: string }) => (type === "list_providers" ? snapshot(claudeName, official) : { error: "unexpected" }),
      },
    },
  });
}

type App = Awaited<ReturnType<typeof open>>;

/** A one-line row: the title on one line and whole, the control beside it, level with it and inside the row. */
function oneLine(app: App, row: string, title: string, control: string): void {
  const frame = app.layout(`id:${row}`)!;
  const name = app.layout(`text:${title}`)!;
  const chip = app.layout(`id:${control}`)!;
  const size = app.spanStyle(`text:${title}`).fontSize;
  expect(name.height).toBeLessThan(size * 2);
  // Whole: at least 0.45 of the size per letter, a little under what the words measure.
  expect(name.width).toBeGreaterThan(title.length * size * 0.45);
  expect(chip.x).toBeGreaterThanOrEqual(name.x + name.width);
  expect(Math.abs(chip.y + chip.height / 2 - (name.y + name.height / 2))).toBeLessThan(2);
  // The row's own side padding (16) after it.
  expect(Math.abs(frame.x + frame.width - 16 - (chip.x + chip.width))).toBeLessThan(1);
}

describe("Model Providers rows on a phone", () => {
  for (const size of SIZES) {
    for (const claudeName of ["team box claude", LONG]) {
      test(`each agent is one line with "${claudeName}" at ${size.width} points, text ${size.fontScale}`, async () => {
        const app = await page({ name: "settings-providers" }, size, claudeName);
        await app.waitFor("id:provider-pick-claude");
        await app.wait(300);
        oneLine(app, "provider-agent-codex", "Codex", "provider-pick-codex");
        oneLine(app, "provider-agent-claude", "Claude Code", "provider-pick-claude");
        // The same height, but for the pixel a row's edge snaps to.
        expect(Math.abs(app.layout("id:provider-agent-claude")!.height - app.layout("id:provider-agent-codex")!.height)).toBeLessThanOrEqual(1);
      });
    }

    test(`a Provider keeps its model count whole at ${size.width} points, text ${size.fontScale}`, async () => {
      const app = await page({ name: "settings-providers" }, size);
      await app.waitFor("id:provider-p1-tail");
      await app.wait(300);
      for (const [id, tail] of [["p1", " · 19 models"], ["p2", " · 23 models"], ["p3", " · 8 models"], ["p4", " · 19 models"]] as const) {
        const count = app.layout(`id:provider-${id}-tail`)!;
        const style = app.spanStyle("text:127.0.0.1");
        expect(count.width).toBeGreaterThan(tail.length * style.fontSize * 0.4);
        expect(count.height).toBeLessThan(style.fontSize * 2);
        expect(count.x + count.width).toBeLessThanOrEqual(app.layout(`id:provider-${id}-chevron`)!.x);
      }
    });

    test(`Fallback is one line at ${size.width} points, text ${size.fontScale}`, async () => {
      // The Provider's page from the list, which has read the Providers.
      const app = await page({ name: "settings-providers" }, size);
      await app.waitFor("id:provider-p4");
      await app.press("id:provider-p4");
      await app.waitFor("id:provider-fallback-pick");
      await app.wait(300);
      oneLine(app, "provider-fallback", "Fallback", "provider-fallback-pick");
    });
  }

  // The agents on their own login, as a new computer has them: the chip's word is whole beside "Claude Code".
  for (const width of [390, 363, 360]) {
    test(`each agent on its official login is one line at ${width} points`, async () => {
      const app = await page({ name: "settings-providers" }, { width, fontScale: 1 }, "team box claude", true);
      await app.waitFor("id:provider-pick-claude");
      await app.wait(300);
      oneLine(app, "provider-agent-codex", "Codex", "provider-pick-codex");
      oneLine(app, "provider-agent-claude", "Claude Code", "provider-pick-claude");
      for (const i of [0, 1]) expect(app.layout(`text:Official >> nth=${i}`)!.width).toBeGreaterThanOrEqual(8 * app.spanStyle(`text:Official >> nth=${i}`).fontSize * 0.44);
    });
  }

  // Text so large that the name leaves the chip no room beside it: the chip goes under, inside the row, still pressable.
  test("at twice the text size the chip stays on the card", async () => {
    const app = await page({ name: "settings-providers" }, { width: 360, fontScale: 2 });
    await app.waitFor("id:provider-pick-claude");
    await app.wait(300);
    const row = app.layout("id:provider-agent-claude")!;
    const chip = app.layout("id:provider-pick-claude")!;
    expect(chip.x).toBeGreaterThanOrEqual(row.x + 16);
    expect(chip.x + chip.width).toBeLessThanOrEqual(row.x + row.width - 15);
    expect(chip.width).toBeGreaterThan(120);
  });
});
