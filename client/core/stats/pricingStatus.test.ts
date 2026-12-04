import { describe, expect, test } from "bun:test";
import { normalizeStatsPayload } from "./statsPayload";

describe("pricing reference status", () => {
  test("a current-server replacement does not retain the previous pricing status", () => {
    const first = normalizeStatsPayload({ ranges: {}, pricing: {
      basis: "estimate", source: "models.dev", stale: true, lastError: "offline",
    } });
    const next = normalizeStatsPayload({ ranges: {}, pricing: {
      basis: "estimate", source: "built-in", stale: false,
    } });
    expect(first?.pricing?.lastError).toBe("offline");
    expect(next?.pricing?.lastError).toBeUndefined();
    expect(next?.pricing?.source).toBe("built-in");
  });
});
