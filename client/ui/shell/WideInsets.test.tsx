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
