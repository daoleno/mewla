import { describe, expect, test } from "bun:test";
import { callStateTone, connectionStateTone, serviceLead } from "./colour";

describe("an extension's mark (SPEC §10.4)", () => {
  test("a one-colour mark of the service's own is drawn in ink", () => {
    expect(serviceLead("aws")).toEqual({ kind: "service", id: "aws" });
    expect(serviceLead("onlora")).toEqual({ kind: "service", id: "onlora" });
    expect(serviceLead("hyperliquid")).toEqual({ kind: "service", id: "hyperliquid" });
    expect(serviceLead("mail")).toEqual({ kind: "service", id: "mail" });
  });

  test("a multicolour mark is the vendor's own: Slack's, Google's G for Workspace, Google Cloud's, Xiaomi's for the band", () => {
    expect(serviceLead("slack")).toEqual({ kind: "mark", mark: "slack" });
    expect(serviceLead("gws")).toEqual({ kind: "mark", mark: "google" });
    expect(serviceLead("gcp")).toEqual({ kind: "mark", mark: "googlecloud" });
    expect(serviceLead("weread")).toEqual({ kind: "mark", mark: "weread" });
    expect(serviceLead("xiaomi-band")).toEqual({ kind: "mark", mark: "xiaomi" });
  });

  test("a custom service is its kind's glyph, and an unknown one the puzzle, on the neutral tile", () => {
    expect(serviceLead("mcp")).toEqual({ kind: "tile", glyph: "server" });
    expect(serviceLead("openapi")).toEqual({ kind: "tile", glyph: "code" });
    expect(serviceLead("acme-internal")).toEqual({ kind: "tile", glyph: "puzzle" });
  });
});

describe("an extension's state (SPEC §10.4)", () => {
  test("connected is ok, off is off, anything that needs a look is warn and never red", () => {
    expect(connectionStateTone("success")).toBe("ok");
    expect(connectionStateTone("neutral")).toBe("off");
    expect(connectionStateTone("warning")).toBe("warn");
    expect(connectionStateTone("danger")).toBe("warn");
  });

  test("a tool call", () => {
    expect(callStateTone("ok")).toBe("ok");
    expect(callStateTone("Succeeded")).toBe("ok");
    expect(callStateTone("permission denied")).toBe("warn");
    expect(callStateTone("error")).toBe("warn");
    expect(callStateTone("cancelled")).toBe("off");
  });
});
