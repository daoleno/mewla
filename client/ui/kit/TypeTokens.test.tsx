import { describe, expect, open, test } from "nsh/test";
import { TYPE_TOKENS } from "../testing/typeTokens";

// The craft gate's type check (plan 12-06): each token draws at its line height, so a page that moved onto the
// scale (core/uiTokens.test.ts holds them there) keeps the rhythm SPEC §10.2 and DESIGN-MAC give it.
describe("the type tokens", () => {
  test("every token in nsh.json draws at its line height", async () => {
    const app = await open("../testing/TypeTokensApp.tsx", { platform: "android", width: 390, height: 844 });
    await app.waitFor("id:type-display");
    // Within a point: the platform snaps a line to whole pixels.
    const off = TYPE_TOKENS.filter(([name, line]) => Math.abs((app.layout(`id:type-${name}`)?.height ?? 0) - line) > 1).map(([name]) => name);
    expect(off).toEqual([]);
  });
});
