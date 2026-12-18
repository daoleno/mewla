import { describe, expect, test } from "bun:test";
import { accountStatus, type PluginAccount, type PluginIntegration } from "./connections";
import {
  accessControl,
  accountRecovery,
  accountTone,
  awsAccountSummary,
  signInAddressFromText,
  accountSignInInput,
  bulkToolNames,
  canDisconnect,
  connectLabel,
  connectsWithForm,
  enabledRequest,
  isConnecting,
  needsReconnect,
  networkLabel,
  pluginCatalogRows,
  reconnectInput,
  reconnectsWithWrites,
  toolPolicyRequest,
  toolSections,
  toolsSwitch,
  toolUpdates,
  toolUpdatesRequest,
  withToolsAllowed,
} from "./pluginConnectionsModel";

const plugin = (id: string, name: string): PluginIntegration => ({ id, name, available: true, setup_url: "", description: `${name} service` });
const account = (patch: Partial<PluginAccount>): PluginAccount => ({
  id: "a1", integration: "github", name: "octo", identity: "octo", enabled: true, status: "connected", history: [], ...patch,
});

describe("Plugins list rows", () => {
  const catalog = [plugin("github", "GitHub"), plugin("slack", "Slack"), plugin("linear", "Linear"), plugin("mcp", "MCP server")];
  const reviewed = { github: {}, slack: {}, linear: {} };

  test("one row per service, carrying its active accounts; unreviewed services are custom", () => {
    const rows = pluginCatalogRows(catalog, [
      account({ id: "a2", name: "zed" }),
      account({ id: "a1", name: "amy" }),
      account({ id: "a3", name: "gone", status: "disconnected" }),
      account({ id: "a4", name: "stray", integration: "unknown" }),
    ], reviewed);
    expect(rows.services.map((row) => row.plugin.id)).toEqual(["github", "slack", "linear"]);
    expect(rows.services[0]!.accounts.map((item) => item.id)).toEqual(["a1", "a2"]);
    expect(rows.custom.map((row) => row.plugin.id)).toEqual(["mcp"]);
  });

  test("the row offers Connect, Reconnect on the account that needs it, or the worst status", () => {
    const rows = pluginCatalogRows([...catalog, { ...plugin("pending-service", "Pending service"), available: false }], [
      account({ id: "l1", integration: "linear", status: "authorization_required" }),
      account({ id: "g1" }),
      account({ id: "g2", status: "error" }),
    ], { ...reviewed, "pending-service": {} });
    const state = (id: string) => rows.services.find((row) => row.plugin.id === id)!.state;
    expect(state("slack")).toEqual({ kind: "connect" });
    expect(state("pending-service").kind).toBe("unavailable");
    expect(state("linear")).toMatchObject({ kind: "reconnect", account: { id: "l1" } });
    expect(state("github")).toMatchObject({ kind: "status", label: "Last call failed", tone: "danger" });
  });

  test("a service reads Off, muted, only when every account is off", () => {
    const rows = pluginCatalogRows(catalog, [
      account({ id: "g1", enabled: false }),
      account({ id: "g2" }),
      account({ id: "l1", integration: "linear", enabled: false, status: "error" }),
    ], reviewed);
    const row = (id: string) => rows.services.find((item) => item.plugin.id === id)!;
    expect(row("github").state).toMatchObject({ kind: "status", label: "Connected", tone: "success" });
    expect(row("linear").state).toEqual({ kind: "status", label: "Off", tone: "neutral" });
  });
});

describe("plugin on/off switch", () => {
  test("the switch asks the server to enable or disable that one account", () => {
    expect(enabledRequest(account({ id: "a9" }), false)).toEqual({ action: "disable", id: "a9" });
    expect(enabledRequest(account({ id: "a9", enabled: false }), true)).toEqual({ action: "enable", id: "a9" });
  });
});

describe("account status and capability boundaries", () => {
  test("access shows a switch, a sign-in that asks again, or nothing", () => {
    const access = { read: "partial" as const, write: "off" as const, allowed: 1, tools: 3 };
    expect(accessControl(account({ access }), "read")).toMatchObject({ kind: "switch", on: true });
    expect((accessControl(account({ access }), "read") as { note?: string }).note).toMatch(/Newer tools/);
    expect(accessControl(account({ access }), "write")).toEqual({ kind: "switch", on: false, note: undefined });
    expect(accessControl(account({ access: { ...access, write_consent: true } }), "write")).toEqual({ kind: "consent" });
    expect(accessControl(account({ access: { ...access, write: "none" } }), "write")).toEqual({ kind: "none" });
    expect(accessControl(account({}), "read")).toEqual({ kind: "none" });
  });

  test("reconnecting keeps changes an account allowed", () => {
    const access = { read: "allowed" as const, write: "allowed" as const, allowed: 2, tools: 2 };
    expect(reconnectsWithWrites(account({ access }))).toBe(true);
    expect(reconnectsWithWrites(account({ access: { ...access, write: "partial" } }))).toBe(true);
    expect(reconnectsWithWrites(account({ access: { ...access, write: "off" } }))).toBe(false);
    expect(reconnectsWithWrites(account({}))).toBe(false);
  });

  test("recovery names one action, credential removal first", () => {
    expect(accountRecovery(account({}), "GitHub")).toBeNull();
    expect(accountRecovery(account({ credential_removal_pending: true, enabled: false }), "GitHub")?.action).toBe("disconnect");
    // Off is the switch's state, never a fault to fix.
    expect(accountRecovery(account({ enabled: false, status: "error" }), "GitHub")).toBeNull();
    // An outage names its real reason and says Mewla recovers by itself.
    const down = accountRecovery(account({ status: "error", unavailable: "connection timed out" }), "GitHub");
    expect(down).toMatchObject({ title: "Unavailable", action: "refresh", tone: "warning" });
    expect(down?.detail).toContain("connection timed out");
    expect(accountStatus(account({ status: "error", unavailable: "connection timed out" }))).toBe("Unavailable");
    expect(accountStatus(account({ status: "error" }))).toBe("Last call failed");
    expect(accountRecovery(account({ enabled: false, status: "authorization_required" }), "GitHub")).toBeNull();
    expect(accountRecovery(account({ status: "authorization_required" }), "GitHub")?.action).toBe("reconnect");
    expect(accountRecovery(account({ status: "error" }), "GitHub")?.action).toBe("refresh");
    // A card in error says why: the failure's own words, not a generic line.
    expect(accountRecovery(account({ status: "error", status_reason: "Slack refused the call (missing_scope)" }), "Slack")).toMatchObject({ title: "Last call failed", detail: "Slack refused the call (missing_scope)" });
    // Agent Mail's page says signed out or out of reach itself, with its own Sign in.
    expect(accountRecovery(account({ integration: "mail", status: "authorization_required" }), "Agent Mail")).toBeNull();
    expect(accountRecovery(account({ integration: "mail", status: "error", unavailable: "Agent Mail can't be reached right now" }), "Agent Mail")).toBeNull();
  });

  test("a sign-in that predates sending files offers one Reconnect when changes are allowed, and keeps its status", () => {
    const access = { read: "allowed" as const, write: "allowed" as const, allowed: 7, tools: 8, write_upgrade: true };
    const old = account({ integration: "slack", name: "FreeRide AI · paul", access });
    expect(accountRecovery(old, "Slack")).toMatchObject({ title: "Reconnect to send files", action: "reconnect", actionLabel: "Reconnect" });
    expect(accountStatus(old)).toBe("Connected");
    expect(reconnectsWithWrites(old)).toBe(true);
    // Changes off: nothing to fix yet. A full grant: nothing either.
    expect(accountRecovery(account({ integration: "slack", access: { ...access, write: "off" } }), "Slack")).toBeNull();
    expect(accountRecovery(account({ integration: "slack", access: { ...access, write_upgrade: false } }), "Slack")).toBeNull();
    // Reconnect names the card and asks for changes again, so the sign-in asks for the newer change scope.
    expect(reconnectInput(old)).toEqual({ integration: "slack", account_id: old.id, allow_writes: true });
    // Asked and not granted (11-27): the card says Slack declined it, not that the sign-in is old.
    const declined = accountRecovery({ ...old, declined_scopes: ["files:write"] }, "Slack");
    expect(declined).toMatchObject({ title: "Slack didn't allow sending files", action: "reconnect" });
    expect(declined?.detail).not.toContain("predates");
  });

  test("a sign-in that predates names offers one Reconnect, keeps its status, and says when Slack declined", () => {
    const access = { read: "allowed" as const, write: "off" as const, allowed: 6, tools: 8, read_upgrade: true };
    const old = account({ integration: "slack", name: "FreeRide AI · paul", access });
    expect(accountRecovery(old, "Slack")).toMatchObject({ title: "Reconnect to show names", action: "reconnect", actionLabel: "Reconnect", tone: "warning" });
    expect(accountStatus(old)).toBe("Connected");
    expect(needsReconnect(old)).toBe(false);
    expect(accountRecovery(account({ integration: "slack", access: { ...access, read_upgrade: false } }), "Slack")).toBeNull();
    const declined = accountRecovery({ ...old, declined_scopes: ["users:read"] }, "Slack");
    expect(declined).toMatchObject({ title: "Slack didn't allow reading names", action: "reconnect" });
    // Files and DMs come first when the sign-in needs them too.
    expect(accountRecovery({ ...old, access: { ...access, read_consent: true } }, "Slack")?.title).toBe("Reconnect to read files and DMs");
  });

  test("a sign-in that predates file and DM reading offers one Reconnect, on the card and the list row", () => {
    const access = { read: "allowed" as const, write: "allowed" as const, allowed: 6, tools: 6, read_consent: true };
    const old = account({ integration: "slack", name: "FreeRide AI · paul", access });
    expect(accountRecovery(old, "Slack")).toMatchObject({ action: "reconnect", actionLabel: "Reconnect", tone: "warning" });
    // Its row says so, not Connected.
    expect(accountStatus(old)).toBe("Needs Reconnect");
    expect(accountTone(old)).toBe("warning");
    expect(pluginCatalogRows([plugin("slack", "Slack")], [old], { slack: {} }).services[0]!.state).toEqual({ kind: "reconnect", account: old });
    // Off stays off; a full grant has nothing to fix.
    expect(accountRecovery({ ...old, enabled: false }, "Slack")).toBeNull();
    expect(accountRecovery(account({ integration: "slack", access: { ...access, read_consent: false } }), "Slack")).toBeNull();
    // Reconnect keeps changes the account allowed.
    expect(reconnectsWithWrites(old)).toBe(true);
  });
});

describe("authorization progress", () => {
  test("waiting is connecting; a failure is not", () => {
    expect(isConnecting("waiting")).toBe(true);
    expect(isConnecting("failed")).toBe(false);
  });
});

describe("tool switches", () => {
  const tool = (name: string, group: "read" | "write" | undefined, allowed: boolean) => ({ name, description: `${name} does a thing`, group, allowed });
  const tools = [tool("search", "read", true), tool("fetch", "read", false), tool("create", "write", false), tool("update", "write", true), tool("export", undefined, false), tool("archive", undefined, false)];
  const access = { read: "partial" as const, write: "partial" as const, allowed: 2, tools: 6 };

  test("tools group into Read and search, Make changes and unreviewed, each with its own count", () => {
    const sections = toolSections(account({ integration: "notion", tools, access }));
    expect(sections.map((section) => [section.key, section.tools.map((item) => item.name), section.allowed])).toEqual([
      ["read", ["search", "fetch"], 1],
      ["write", ["create", "update"], 1],
      ["other", ["export", "archive"], 0],
    ]);
    expect(toolSections(account({ integration: "notion", tools: tools.slice(0, 2), access })).map((section) => section.key)).toEqual(["read"]);
  });

  test("a custom service's tools are one list; no tools, no sections", () => {
    const custom = toolSections(account({ integration: "mcp", tools: [tool("a", undefined, true), tool("b", undefined, false)] }));
    expect(custom.map((section) => [section.key, section.title, section.allowed])).toEqual([["all", "Tools", 1]]);
    expect(toolSections(account({ tools: [] }))).toEqual([]);
  });

  test("allowing all leaves changes the service must approve to its sign-in", () => {
    const target = account({ tools, access: { ...access, write_consent: true } });
    expect(bulkToolNames(target, tools, true)).toEqual(["fetch", "export", "archive"]);
    // Turning off never needs approval.
    expect(bulkToolNames(target, tools, false)).toEqual(["search", "update"]);
    expect(toolSections(target).find((section) => section.key === "write")?.consent).toBe(true);
  });

  test("a master switch allows the rest when partly on, and turns all off when on", () => {
    const partial = account({ tools, access });
    expect(toolsSwitch(partial, tools)).toEqual({ on: false, tap: "set", names: ["fetch", "create", "export", "archive"] });
    const full = withToolsAllowed(partial, tools.map((item) => item.name), true);
    expect(toolsSwitch(full, full.tools!)).toEqual({ on: true, tap: "set", names: tools.map((item) => item.name) });
    const none = withToolsAllowed(partial, tools.map((item) => item.name), false);
    expect(toolsSwitch(none, none.tools!)).toEqual({ on: false, tap: "set", names: tools.map((item) => item.name) });
    expect(toolsSwitch(partial, [])).toEqual({ on: false, tap: "none" });
  });

  test("changes awaiting approval: All tools reads on without them, Make changes asks the service", () => {
    const pending = { ...access, write_consent: true };
    // Everything but the changes is allowed; update was allowed before.
    const target = withToolsAllowed(account({ tools, access: pending }), ["fetch", "export", "archive"], true);
    expect(toolsSwitch(target, target.tools!)).toEqual({ on: true, tap: "set", names: ["search", "fetch", "update", "export", "archive"] });
    const writes = toolSections(target).find((section) => section.key === "write")!;
    expect(toolsSwitch(target, writes.tools, writes.consent)).toEqual({ on: false, tap: "consent" });
    const approved = withToolsAllowed(target, ["create"], true);
    expect(toolsSwitch(approved, approved.tools!.filter((item) => item.group === "write"), true)).toEqual({ on: true, tap: "set", names: ["create", "update"] });
    // Nothing it may allow and nothing on: the switch has no tap.
    const only = account({ tools: [tool("create", "write", false)], access: pending });
    expect(toolsSwitch(only, only.tools!)).toEqual({ on: false, tap: "none" });
  });

  test("one tool or many is one request, and the page shows it at once", () => {
    const target = account({ tools, access });
    expect(toolPolicyRequest(target, ["fetch"], true)).toEqual({ action: "policy", id: "a1", tool: "fetch", allowed: true });
    expect(toolPolicyRequest(target, ["fetch", "export"], false)).toEqual({ action: "policy", id: "a1", tools: ["fetch", "export"], allowed: false });
    const next = withToolsAllowed(target, ["fetch", "export"], true);
    expect(next.tools?.filter((item) => item.allowed).map((item) => item.name)).toEqual(["search", "fetch", "update", "export"]);
    expect(target.tools?.[1].allowed).toBe(false);
  });
});

describe("tool updates from a service", () => {
  test("one notice names what changed and confirms exactly those tools", () => {
    const target = account({ integration: "onlora", updates: ["edit_image", "generate_image"] });
    const notice = toolUpdates(target, "Onlora");
    expect(notice?.title).toBe("Onlora updated 2 tools");
    expect(notice?.detail).toContain("edit_image, generate_image");
    expect(notice?.detail).not.toMatch(/authori/i);
    expect(toolUpdatesRequest(target, notice!.names, true)).toEqual({ action: "confirm_updates", id: "a1", tools: ["edit_image", "generate_image"] });
    expect(toolUpdatesRequest(target, ["edit_image"], false)).toEqual({ action: "dismiss_updates", id: "a1", tools: ["edit_image"] });
  });
  test("a single tool and long lists read naturally", () => {
    expect(toolUpdates(account({ updates: ["a"] }), "Linear")?.title).toBe("Linear updated 1 tool");
    expect(toolUpdates(account({ updates: ["a", "b", "c", "d", "e", "f"] }), "Linear")?.detail).toContain("a, b, c, d and 2 more");
  });
  test("nothing to confirm, or an account that is off, asks nothing", () => {
    expect(toolUpdates(account({}), "Onlora")).toBeNull();
    expect(toolUpdates(account({ updates: ["a"], enabled: false }), "Onlora")).toBeNull();
    expect(toolUpdates(account({ updates: ["a"], status: "disconnected" }), "Onlora")).toBeNull();
  });
});

describe("hyperliquid accounts", () => {
  test("Hyperliquid has a form, for its trading key", () => {
    expect(connectsWithForm("hyperliquid")).toBe(true);
    expect(connectsWithForm("github")).toBe(false);
  });
  test("reading stays: the mainnet account is switched off or loses its key, never disconnected", () => {
    expect(canDisconnect(account({ integration: "hyperliquid", network: "mainnet" }))).toBe(false);
    expect(canDisconnect(account({ integration: "hyperliquid", network: "testnet" }))).toBe(true);
    expect(canDisconnect(account({ integration: "github" }))).toBe(true);
  });
  test("every account names its network", () => {
    expect(networkLabel("mainnet")).toBe("Mainnet");
    expect(networkLabel("testnet")).toBe("Testnet");
    expect(networkLabel(undefined)).toBeNull();
  });
});

describe("AWS", () => {
  const aws = (patch: Partial<PluginAccount>) => account({ integration: "aws", name: "AWS 123456789012", identity: "arn:aws:iam::123456789012:user/audit", ...patch });

  test("an expired session offers the same Sign in to AWS button, naming its own card", () => {
    const expired = aws({ id: "aws-3", status: "authorization_required", history: [{ at: "2026-10-28T00:00:00Z", tool: "read", status: "error", message: "AWS session expired. Sign in again." }] });
    expect(accountRecovery(expired, "AWS")).toEqual({ title: "Needs sign-in again", detail: "AWS stopped accepting this session.", action: "reconnect", actionLabel: "Sign in to AWS", tone: "warning" });
    expect(accountSignInInput(expired)).toEqual({ integration: "aws", account_id: "aws-3" });
    expect(accountSignInInput(account({ integration: "gws", id: "gws-cli-default" }))).toEqual({ integration: "gws", account_id: "gws-cli-default" });
    expect(accountSignInInput(account({ integration: "github" }))).toBeNull();
    expect(connectLabel({ id: "aws", name: "AWS" })).toBe("Sign in to AWS");
    expect(connectLabel({ id: "github", name: "GitHub" })).toBe("Connect GitHub");
    // No terminal command anywhere.
    expect(JSON.stringify(accountRecovery(aws({ status: "authorization_required" }), "AWS"))).not.toContain("aws login");
  });

  test("only the address a sign-in ended on fills the address field", () => {
    const address = "http://127.0.0.1:9877/plugins/oauth/callback?code=abc&state=def";
    expect(signInAddressFromText(`  ${address}\n`)).toBe(address);
    expect(signInAddressFromText("127.0.0.1:9877/plugins/oauth/callback?code=abc&state=def")).toBe("127.0.0.1:9877/plugins/oauth/callback?code=abc&state=def");
    expect(signInAddressFromText("http://localhost:9877/plugins/oauth/callback?error=access_denied&state=def")).not.toBe("");
    // gws's loopback listener: the root, a code and no state.
    const gws = "http://localhost:33719/?iss=https://accounts.google.com&code=4/0AUn6Hd-abc&scope=email%20openid&authuser=0&prompt=consent";
    expect(signInAddressFromText(gws)).toBe(gws);
    expect(signInAddressFromText("http://localhost:33719/?scope=email&authuser=0")).toBe("");
    const relay = "https://connect.mewla.ai/plugins/return?code=abc&state=web.def";
    expect(signInAddressFromText(relay)).toBe(relay);
    expect(signInAddressFromText("https://connect.mewla.ai.evil.example/plugins/return?code=abc&state=web.def")).toBe("");
    for (const stray of ["", null, undefined, "short", "two words here", "https://example.com/?state=x&code=y-and-more", "http://127.0.0.1:9877/plugins/oauth/callback?code=abc", "http://127.0.0.1:9877/x\nnext?state=1", "a".repeat(9000)]) {
      expect(signInAddressFromText(stray)).toBe("");
    }
  });

});

describe("awsAccountSummary", () => {
  const arn = "arn:aws:sts::113732353381:assumed-role/AccountFullAccessRole/sess";
  const base = { integration: "aws", region: "us-east-1", identity: arn };
  test("names who is connected and keeps the ARN out of the headline", () => {
    const summary = awsAccountSummary({ ...base, aws: { account_id: "113732353381", account_name: "Blank Canvas", who: "AccountFullAccessRole", session: "sess" } });
    expect(summary?.subtitle).toBe("AccountFullAccessRole · us-east-1");
    expect(summary?.subtitle).not.toContain("arn:");
    expect(summary?.details).toEqual([
      { label: "Session name", value: "sess" },
      { label: "Account ID", value: "113732353381", copy: true },
      { label: "Identity", value: arn, copy: true },
    ]);
  });
  test("drops a missing region and an empty identity", () => {
    const open = awsAccountSummary({ integration: "aws", identity: "", aws: { account_id: "1", who: "Root user" } });
    expect(open?.subtitle).toBe("Root user");
    expect(open?.details.find((row) => row.label === "Identity")).toBeUndefined();
  });
  test("is absent before the server has said, and for other services", () => {
    expect(awsAccountSummary({ ...base })).toBeNull();
    expect(awsAccountSummary({ integration: "github", identity: "x", aws: { account_id: "1", who: "x" } })).toBeNull();
  });
});

// Google uses the same cross-device return and preserves the existing account.
test("Google Cloud reconnect keeps its account identity", () => {
  expect(accountSignInInput({ id: "gcp-account", integration: "gcp" })).toEqual({ integration: "gcp", account_id: "gcp-account" });
  expect(accountSignInInput({ id: "other", integration: "github" })).toBeNull();
});
