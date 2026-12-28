import type { ConnectPhase } from "./pluginOnboarding";
import { accountStatus, type AccessState, type ConnectionRequest, type ConnectionTool, type PluginAccount, type PluginIntegration } from "./connections";

export type ConnectionTone = "success" | "warning" | "danger" | "neutral" | "accent";

/** One service on the Plugins list, with the accounts connected to it. */
export interface ServiceRow {
  plugin: PluginIntegration;
  /** Accounts on this server that are not disconnected. */
  accounts: PluginAccount[];
  state: ServiceState;
}

/**
 * What the list row offers: Connect when nothing is connected, Reconnect on
 * the account that needs it, otherwise the services' combined status.
 */
export type ServiceState =
  | { kind: "unavailable"; label: string }
  | { kind: "connect" }
  | { kind: "reconnect"; account: PluginAccount }
  | { kind: "status"; label: string; tone: ConnectionTone };

export interface PluginCatalogRows {
  services: ServiceRow[];
  custom: ServiceRow[];
}

/**
 * One row per service on the current server. A built-in service is one with
 * a reviewed capability description; everything else is a custom service.
 */
export function pluginCatalogRows(
  catalog: readonly PluginIntegration[],
  accounts: readonly PluginAccount[],
  reviewed: Readonly<Record<string, unknown>>,
): PluginCatalogRows {
  const active = accounts.filter((account) => account.status !== "disconnected");
  const rows = catalog.map((plugin) => {
    const own = active.filter((account) => account.integration === plugin.id).sort((a, b) => a.name.localeCompare(b.name));
    return { plugin, accounts: own, state: serviceState(plugin, own) };
  });
  return { services: rows.filter((row) => Boolean(reviewed[row.plugin.id])), custom: rows.filter((row) => !reviewed[row.plugin.id]) };
}

/** Services connected on their own page: a custom service's address, WeRead's key, Hyperliquid's optional trading key, or the phone's own data. */
export function connectsWithForm(serviceId: string): boolean {
  return serviceId === "mcp" || serviceId === "openapi" || serviceId === "hyperliquid" || serviceId === "weread" || serviceId === "phone";
}

/** The primary button on a service with nothing connected: AWS opens its own sign-in, others connect. */
export function connectLabel(plugin: Pick<PluginIntegration, "id" | "name">): string {
  if (plugin.id === "mail") return "Turn on";
  return plugin.id === "aws" ? "Sign in to AWS" : `Connect ${plugin.name}`;
}

/**
 * The sign-in that renews an account using its provider flow, as when
 * connecting, naming the card it came from so that card is renewed in place.
 */
export function accountSignInInput(account: Pick<PluginAccount, "id" | "integration">): { integration: string; account_id: string } | null {
  return ["aws", "gcp", "gws"].includes(account.integration) ? { integration: account.integration, account_id: account.id } : null;
}

/**
 * Reconnect on a card signed in through a browser: the same sign-in as
 * connecting, naming the card so the computer renews it in place (same ID,
 * name and tool choices) when the same account signs in.
 */
export function reconnectInput(account: PluginAccount): { integration: string; account_id: string; allow_writes: boolean } {
  return { integration: account.integration, account_id: account.id, allow_writes: reconnectsWithWrites(account) };
}

/**
 * The address a sign-in ended on, if text from the clipboard could be one: the
 * server's own http address with the sign-in's state in it. Anything else
 * returns "", so a stray clipboard never fills the field.
 */
export function signInAddressFromText(text: string | null | undefined): string {
  const address = (text ?? "").trim();
  if (address.length < 20 || address.length > 8192 || /\s/.test(address)) return "";
  const bare = /^(?:(?:https?:\/\/)?(?:127\.0\.0\.1|localhost)(?::\d{1,5})?\/[^?#]*|https:\/\/connect\.mewla\.ai\/plugins\/return)\?/i.test(address);
  // A CLI's own loopback listener (gws) ends at the root with a code and no
  // state; the daemon checks it names that listener's port.
  const cliLoopback = /^(?:https?:\/\/)?(?:127\.0\.0\.1|localhost):\d{1,5}\/?\?/i.test(address) && /[?&]code=/.test(address);
  return bare && (/[?&]state=/.test(address) || cliLoopback) ? address : "";
}

/** An AWS-hosted page means sign-in has not returned its result to Mewla. */


/**
 * Whether an account can be disconnected. Hyperliquid's mainnet account is how
 * Brain reads the exchange, with or without a key: it is turned off, or loses its key.
 */
export function canDisconnect(account: Pick<PluginAccount, "integration" | "network">): boolean {
  return !(account.integration === "hyperliquid" && account.network !== "testnet");
}

/** The network a Hyperliquid account trades on, as people read it. */
export function networkLabel(network: PluginAccount["network"]): string | null {
  return network === "testnet" ? "Testnet" : network === "mainnet" ? "Mainnet" : null;
}

/**
 * An account that only signing in again fixes: its sign-in expired, or it was
 * made before Mewla read more of the service (Slack's files and DMs).
 */
export function needsReconnect(account: PluginAccount): boolean {
  return account.enabled && (account.status === "authorization_required" || (account.status === "connected" && !!account.access?.read_consent));
}

export function serviceState(plugin: PluginIntegration, accounts: readonly PluginAccount[]): ServiceState {
  if (!accounts.length) return plugin.available ? { kind: "connect" } : { kind: "unavailable", label: "Not yet available" };
  const expired = accounts.find((account) => account.enabled && account.status === "authorization_required") ?? accounts.find(needsReconnect);
  if (expired && plugin.available) return { kind: "reconnect", account: expired };
  // An account that is off reads Off only when every account is off.
  const on = accounts.filter((account) => account.enabled);
  const rank = (account: PluginAccount) => ({ danger: 0, warning: 1, neutral: 2, accent: 3, success: 4 })[accountTone(account)];
  const worst = [...(on.length ? on : accounts)].sort((a, b) => rank(a) - rank(b))[0]!;
  return { kind: "status", label: accountStatus(worst), tone: accountTone(worst) };
}

/** The plugin-level switch: off hides every tool from Brain and Workers and keeps the sign-in and tool choices. */
export function enabledRequest(account: PluginAccount, on: boolean): ConnectionRequest {
  return { action: on ? "enable" : "disable", id: account.id };
}

export function accountTone(account: PluginAccount): ConnectionTone {
  if (account.status === "disconnected" || !account.enabled) return "neutral";
  if (account.status === "connected" && account.access?.read_consent) return "warning";
  if (account.status === "connected") return "success";
  if (account.status === "configured") return "neutral";
  if (account.status === "authorization_required") return "warning";
  return "danger";
}

/** How one permission group is shown: a switch, a sign-in that asks again, or nothing. */
export type AccessControl =
  | { kind: "switch"; on: boolean; note?: string }
  | { kind: "consent" }
  | { kind: "none" };

/**
 * The control for Read and search or Make changes. A partly allowed group
 * reads as on, and points to the newer tools still waiting for review.
 */
export function accessControl(account: PluginAccount, group: "read" | "write"): AccessControl {
  const access = account.access;
  if (!access) return { kind: "none" };
  // Google Workspace's one sign-in asks for changes too: one it left out is its Grant line (grant_gap), not a second step.
  if (group === "write" && access.write_consent) return account.integration === "gws" ? { kind: "none" } : { kind: "consent" };
  const state: AccessState = access[group];
  if (state === "none") return { kind: "none" };
  return { kind: "switch", on: state !== "off", note: state === "partial" ? "Newer tools wait for your review in Tools & activity" : undefined };
}

/**
 * Reconnecting replaces the account's grant, so it asks for changes again
 * when the account allowed them; otherwise a one-tap Reconnect would drop them.
 */
export function reconnectsWithWrites(account: PluginAccount): boolean {
  return account.access?.write === "allowed" || account.access?.write === "partial";
}

export function allowedToolCount(account: PluginAccount): { allowed: number; total: number } {
  if (account.access) return { allowed: account.access.allowed, total: account.access.tools };
  const tools = account.tools ?? [];
  return { allowed: tools.filter((tool) => tool.allowed).length, total: tools.length };
}

/** One group of an account's tools on its Tools page, with its own master switch. */
export interface ToolSection {
  key: "read" | "write" | "other" | "all";
  title: string;
  tools: ConnectionTool[];
  allowed: number;
  /** Allowing these needs the service to ask again (its sign-in lacks write access). */
  consent: boolean;
}

/**
 * The Tools page's groups: Read and search, Make changes, then tools Mewla
 * has not reviewed. A custom service has no reviewed tools, so one list.
 */
export function toolSections(account: PluginAccount): ToolSection[] {
  const tools = account.tools ?? [];
  const section = (key: ToolSection["key"], title: string, list: ConnectionTool[]): ToolSection => ({
    key, title, tools: list, allowed: list.filter((tool) => tool.allowed).length,
    consent: key === "write" && !!account.access?.write_consent,
  });
  if (!tools.some((tool) => tool.group)) return tools.length ? [section("all", "Tools", tools)] : [];
  return [
    section("read", "Read and search", tools.filter((tool) => tool.group === "read")),
    section("write", "Make changes", tools.filter((tool) => tool.group === "write")),
    section("other", "Other tools", tools.filter((tool) => !tool.group)),
  ].filter((entry) => entry.tools.length);
}

/**
 * The tools a bulk switch changes: those not already in the wanted state.
 * Allowing all leaves out changes the service still has to approve; those
 * go through its sign-in instead.
 */
export function bulkToolNames(account: PluginAccount, tools: readonly ConnectionTool[], allowed: boolean): string[] {
  const consent = allowed && !!account.access?.write_consent;
  return tools.filter((tool) => tool.allowed !== allowed && !(consent && tool.group === "write")).map((tool) => tool.name);
}

/** What a master switch over some tools shows, and what one tap does. */
export type ToolsSwitch =
  | { on: boolean; tap: "set"; names: string[] }
  | { on: false; tap: "consent" }
  | { on: false; tap: "none" };

/**
 * One switch for many tools. Off reads as partly allowed too, so a tap allows
 * the rest; on, a tap turns every tool off. Changes the service still has to
 * approve are left to its sign-in: a section of only those (`consent`) taps
 * into it, and a wider switch reads on once everything else is allowed, since
 * it could never allow more.
 */
export function toolsSwitch(account: PluginAccount, tools: readonly ConnectionTool[], consent = false): ToolsSwitch {
  const off = bulkToolNames(account, tools, false);
  if (consent) return tools.every((tool) => tool.allowed) && off.length ? { on: true, tap: "set", names: off } : { on: false, tap: "consent" };
  const allow = bulkToolNames(account, tools, true);
  if (allow.length) return { on: false, tap: "set", names: allow };
  return off.length ? { on: true, tap: "set", names: off } : { on: false, tap: "none" };
}

/** One policy request for one tool or many: the server applies all of them or none. */
export function toolPolicyRequest(account: PluginAccount, names: readonly string[], allowed: boolean): ConnectionRequest {
  return names.length === 1
    ? { action: "policy", id: account.id, tool: names[0], allowed }
    : { action: "policy", id: account.id, tools: [...names], allowed };
}

/** The account as the page shows it right away, before the server answers. */
export function withToolsAllowed(account: PluginAccount, names: readonly string[], allowed: boolean): PluginAccount {
  const changed = new Set(names);
  return { ...account, tools: account.tools?.map((tool) => (changed.has(tool.name) ? { ...tool, allowed } : tool)) };
}

/** A service's tool update waiting for the person: one notice, one tap. */
export interface ToolUpdates {
  title: string;
  detail: string;
  names: string[];
}

/**
 * When a service adds or changes tools, the unchanged ones keep working and
 * the rest wait here. Confirming allows exactly the tools named, the way the
 * server recorded them. An account that is off or disconnected asks nothing.
 */
export function toolUpdates(account: PluginAccount, serviceName: string): ToolUpdates | null {
  const names = account.updates ?? [];
  if (!names.length || !account.enabled || account.status === "disconnected") return null;
  const count = names.length === 1 ? "1 tool" : `${names.length} tools`;
  const shown = names.length > 4 ? `${names.slice(0, 4).join(", ")} and ${names.length - 4} more` : names.join(", ");
  return {
    title: `${serviceName} updated ${count}`,
    detail: `${shown}. Brain can use ${names.length === 1 ? "it" : "them"} once you confirm.`,
    names: [...names],
  };
}

export function toolUpdatesRequest(account: PluginAccount, names: readonly string[], confirm: boolean): ConnectionRequest {
  return { action: confirm ? "confirm_updates" : "dismiss_updates", id: account.id, tools: [...names] };
}

export type AccountRecoveryAction = "refresh" | "reconnect" | "disconnect";

export interface AccountRecovery {
  title: string;
  detail: string;
  action: AccountRecoveryAction;
  actionLabel: string;
  tone: "warning" | "danger" | "neutral";
}

/**
 * The single most useful recovery for an account that is not working.
 * Returns null when the account is connected, or turned off.
 */
export function accountRecovery(account: PluginAccount, serviceName: string): AccountRecovery | null {
  if (account.credential_removal_pending) {
    return { title: "Removal didn't finish", detail: "Brain can't use this account. Mewla still has to remove its saved sign-in.", action: "disconnect", actionLabel: "Retry", tone: "danger" };
  }
  // Off is a choice, not a fault: the account's own switch turns it back on.
  if (!account.enabled) return null;
  // Agent Mail's page says what stands between it and new mail, with its own Sign in; no OAuth Reconnect.
  if (account.integration === "mail") return null;
  // A WeRead key that stopped working is replaced in the field at the top of its page.
  if (account.integration === "weread" && account.status === "authorization_required") return null;
  if (account.status === "authorization_required" && account.integration === "aws") {
    // AWS ends a sign-in after 12 hours; signing in again renews this account.
    return { title: "Needs sign-in again", detail: "AWS stopped accepting this session.", action: "reconnect", actionLabel: "Sign in to AWS", tone: "warning" };
  }
  if (account.status === "authorization_required") {
    return { title: "Needs sign-in again", detail: `${serviceName} stopped accepting Mewla's sign-in.`, action: "reconnect", actionLabel: "Reconnect", tone: "warning" };
  }
  // The last sign-in asked and the service left it out (a workspace's app rules): Reconnect again only after that changes.
  const declined = (account.declined_scopes?.length ?? 0) > 0;
  if (account.access?.read_consent && account.status === "connected") {
    // Signed in before Mewla read files and private conversations: one Reconnect asks for them.
    if (declined) return { title: `${serviceName} didn't allow reading files and DMs`, detail: "Asked at the last sign-in, not granted.", action: "reconnect", actionLabel: "Reconnect", tone: "warning" };
    return { title: "Reconnect to read files and DMs", detail: `${serviceName}'s sign-in predates reading files and private conversations.`, action: "reconnect", actionLabel: "Reconnect", tone: "warning" };
  }
  if (account.access?.write_upgrade && account.access.write !== "off" && account.status === "connected") {
    // Signed in before Mewla sent files: the messages it already sends keep working; one Reconnect adds files.
    if (declined) return { title: `${serviceName} didn't allow sending files`, detail: "Asked at the last sign-in, not granted. Messages still work.", action: "reconnect", actionLabel: "Reconnect", tone: "warning" };
    return { title: "Reconnect to send files", detail: `${serviceName}'s sign-in predates sending files. Messages still work.`, action: "reconnect", actionLabel: "Reconnect", tone: "warning" };
  }
  if (account.access?.read_upgrade && account.status === "connected") {
    // Signed in before Mewla named people: every read still works and shows ids; one Reconnect asks Slack for names.
    if (account.declined_scopes?.includes("users:read")) return { title: `${serviceName} didn't allow reading names`, detail: "Asked at the last sign-in, not granted. People show as ids.", action: "reconnect", actionLabel: "Reconnect", tone: "warning" };
    return { title: "Reconnect to show names", detail: `${serviceName}'s sign-in predates names. Everything works; people show as ids until you reconnect.`, action: "reconnect", actionLabel: "Reconnect", tone: "warning" };
  }
  if (account.status === "error" && account.unavailable) {
    return { title: "Unavailable", detail: `${serviceName} can't be reached: ${account.unavailable}. Mewla keeps trying and reconnects by itself.`, action: "refresh", actionLabel: "Check now", tone: "warning" };
  }
  if (account.status === "error") {
    return { title: "Last call failed", detail: account.status_reason || `Check that ${serviceName} and its tools still answer.`, action: "refresh", actionLabel: "Check again", tone: "danger" };
  }
  return null;
}

export function isConnecting(phase: ConnectPhase): boolean {
  return phase === "opening" || phase === "waiting" || phase === "verifying";
}

export interface AccountDetailRow {
  label: string;
  value: string;
  /** Tapping the row copies this. */
  copy?: boolean;
}

export interface AwsAccountSummary {
  /** Under the account name: who is signed in, then the region. */
  subtitle: string;
  /** The ID and the ARN, for a details area. */
  details: AccountDetailRow[];
}

/** What a card for an AWS account says about who is connected; null before the server has said. */
export function awsAccountSummary(account: Pick<PluginAccount, "integration" | "aws" | "region" | "identity">): AwsAccountSummary | null {
  const aws = account.aws;
  if (account.integration !== "aws" || !aws) return null;
  const details: AccountDetailRow[] = [];
  if (aws.session) details.push({ label: "Session name", value: aws.session });
  if (aws.account_id) details.push({ label: "Account ID", value: aws.account_id, copy: true });
  if (account.identity) details.push({ label: "Identity", value: account.identity, copy: true });
  return { subtitle: [aws.who, account.region].filter(Boolean).join(" · "), details };
}
