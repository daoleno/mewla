import { describe, expect, test } from "bun:test";
import { compareVersions, effectiveMinComputerVersion, parseVersion, versionOfCode } from "./version";

describe("parseVersion", () => {
  test("returns null for non-string or missing inputs instead of throwing", () => {
    expect(parseVersion(undefined as unknown as string)).toBeNull();
    expect(parseVersion(null as unknown as string)).toBeNull();
    expect(compareVersions(undefined as unknown as string, "0.2.88")).toBeNull();
  });
});

describe("effectiveMinComputerVersion", () => {
  test("an app never asks for a computer newer than itself", () => {
    expect(effectiveMinComputerVersion("0.2.88", "0.2.87")).toBe("0.2.87");
    expect(effectiveMinComputerVersion("0.2.88", "0.2.88-beta.2")).toBe("0.2.88-beta.2");
  });

  test("an unreadable app version (a dev build) keeps the minimum", () => {
    expect(effectiveMinComputerVersion("0.2.88", "dev")).toBe("0.2.88");
  });
});

describe("versionOfCode", () => {
  // The same rule as scripts/lib/release_identity.py: X·1 000 000 + Y·10 000 + Z·100 + (N for -beta.N, 99 for a release).
  test("a Play versionCode names its release", () => {
    expect(versionOfCode(46199)).toBe("0.4.61");
    expect(versionOfCode(46003)).toBe("0.4.60-beta.3");
    expect(versionOfCode(30299)).toBe("0.3.2");
    expect(versionOfCode(1_020_399)).toBe("1.2.3");
    expect(versionOfCode(41099)).toBe("0.4.10");
  });

  test("a number the rule never makes is nothing", () => {
    expect(versionOfCode(142)).toBeNull();
    expect(versionOfCode(46100)).toBeNull();
    expect(versionOfCode(1.5)).toBeNull();
    expect(versionOfCode(Number.NaN)).toBeNull();
  });
});
