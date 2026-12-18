import { describe, expect, test } from "bun:test";
import { methodPage, signInChoices } from "./signInMethods";

describe("sign-in methods", () => {
  test("Google, Apple, GitHub, email, in that order, whatever order the service sends", () => {
    expect(signInChoices(["email", "github", "apple", "google"], true).map((c) => c.method)).toEqual(["google", "apple", "github", "email"]);
  });
  test("Apple only on Apple's devices", () => {
    expect(signInChoices(["google", "apple", "github", "email"], false).map((c) => c.method)).toEqual(["google", "github", "email"]);
  });
  test("an older service names none: no buttons", () => {
    expect(signInChoices(undefined, true)).toEqual([]);
  });
  test("unknown methods are left out", () => {
    expect(signInChoices(["dev", "email"], false).map((c) => c.label)).toEqual(["Continue with email"]);
  });
  test("the page opens on the method the service offers", () => {
    const start = { verification_uri: "https://c.example/device", verification_uri_complete: "https://c.example/device?user_code=AB-CD", methods: ["google", "email"] };
    expect(methodPage(start, "google")).toBe("https://c.example/device?user_code=AB-CD&method=google");
    expect(methodPage(start, "apple")).toBe("https://c.example/device?user_code=AB-CD");
    expect(methodPage({ verification_uri: "https://c.example/device" })).toBe("https://c.example/device");
  });
});
