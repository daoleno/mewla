import { describe, expect, test } from "bun:test";
import { googleClientMismatch, googleMismatchLine } from "./googleSignIn";
import { accessControl } from "./pluginConnectionsModel";
import type { PluginAccount } from "./connections";

// Google's "Access blocked" page: authError is Google's own encoding of the error code, its text, then the request.
const page = (code: string, host = "accounts.google.com") =>
  `https://${host}/signin/oauth/error?authError=${btoa(`\n${String.fromCharCode(code.length)}${code}\x12/This client is restricted to personal use only.`).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_")}&flowName=GeneralOAuthFlow`;

describe("a Google client used by another account", () => {
  test("Google's client_user_mismatch page is told apart from its other refusals and look-alikes", () => {
    expect(googleClientMismatch(page("client_user_mismatch"))).toBe(true);
    expect(googleClientMismatch(` ${page("client_user_mismatch")}\n`)).toBe(true);
    expect(googleClientMismatch(page("access_denied"))).toBe(false);
    expect(googleClientMismatch(page("client_user_mismatch", "accounts.google.com.evil.test"))).toBe(false);
    expect(googleClientMismatch("http://localhost:42503/?code=4%2Fx")).toBe(false);
    expect(googleClientMismatch("not a link")).toBe(false);
  });
  test("the one line names whose client it is", () => {
    expect(googleMismatchLine("me@example.com")).toBe("Only me@example.com can sign in with this client. Sign in as me@example.com, or add the account you used as another Google account.");
    expect(googleMismatchLine(undefined)).toBe("That Google account can’t use this client. Add it as another Google account.");
  });
});

describe("Google Workspace asks for changes in its one sign-in", () => {
  const account = (access: PluginAccount["access"], integration = "gws") => ({ id: "a", integration, name: "a", status: "connected", enabled: true, access }) as PluginAccount;
  test("a grant without changes has no second Allow step: its Grant line says it", () => {
    expect(accessControl(account({ read: "allowed", write: "off", write_consent: true, grant_gap: "Google didn't allow changes", allowed: 3, tools: 5 }), "write")).toEqual({ kind: "none" });
    expect(accessControl(account({ read: "allowed", write: "off", write_consent: true, allowed: 3, tools: 5 }, "slack"), "write")).toEqual({ kind: "consent" });
    expect(accessControl(account({ read: "allowed", write: "allowed", allowed: 5, tools: 5 }), "write")).toEqual({ kind: "switch", on: true, note: undefined });
  });
});
