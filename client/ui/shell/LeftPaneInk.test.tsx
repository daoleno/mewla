import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";
import theme from "../theme.json";

const APP = "../FakeDaemonApp.tsx";
const thisMac = { expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64) };
const ink = (scheme: "light" | "dark", token: "foreground" | "muted-foreground") => `${theme.cssVars[scheme][token].toLowerCase()}ff`;

// Owner 11-30: on the Mac in light mode the sidebar's computer name, "Search or run" and its ⌘K hint were sometimes
// invisible until the OS appearance was toggled. The engine side is proven here (the colours follow the scheme on first
// paint and on every change); the drawing side is the Mac host's.
describe("the Mac sidebar's ink follows the appearance", () => {
  for (const [start, then] of [["light", null], ["dark", "light"], ["light", "dark"]] as const) {
    test(`starts ${start}${then ? `, becomes ${then}` : ""}`, async () => {
      const app = await open(APP, { host: phoneHost({ brain: {} }, { "app.pairing": () => thisMac }), storage: paired, platform: "macos", width: 1280, height: 800, colorScheme: start });
      await app.waitFor("text:Search or run", { timeout: 10_000 });
      const inks = () => ({
        name: app.spanStyle("text:Desk").color,
        search: app.spanStyle("text:Search or run").color,
        key: app.spanStyle("text:⌘K").color,
      });
      expect(inks()).toEqual({ name: ink(start, "foreground"), search: ink(start, "muted-foreground"), key: ink(start, "muted-foreground") });
      if (!then) return;
      await app.setColorScheme(then);
      await app.waitUntil(() => app.spanStyle("text:Search or run").color === ink(then, "muted-foreground"), { timeout: 5_000 });
      expect(inks()).toEqual({ name: ink(then, "foreground"), search: ink(then, "muted-foreground"), key: ink(then, "muted-foreground") });
    }, 25_000);
  }
});
