/**
 * Enrollment: a new browser is let in by its person's word (security report 12-20). A paired device opens "Add a
 * browser" for a few minutes; only then may a browser ask, and only when its person presses "Pair this browser". The
 * browser shows a six-digit code that is sent nowhere else; typed on the paired device (or `mewla devices approve
 * CODE` on the computer), it is the approval.
 */
import { getOrCreateLocalDeviceIdentity } from "./auth";
import { signedFetch } from "./more/daemon";
import { platform } from "./platform";
import { normalizeServerURL, type StoredServer, type StoredServerInput } from "./storedServerContract";

export interface BrowserEnrollmentPrompt {
  requestId: string;
  secret: string;
  /** The six digits this browser shows; the computer sends them to no other device. */
  code: string;
  expiresAt: string;
}
export interface BrowserEnrollmentStatus {
  status: "pending" | "approved" | "denied" | "expired";
  daemonId?: string;
  daemonPublicKey?: string;
  deviceId?: string;
  /** What the computer calls itself (approved only; an older computer gives none). */
  name?: string;
}

/** The page's origin as the computer's address: https, or http on this computer only. */
export function enrollmentOrigin(value: string): string {
  const parsed = new URL(value.trim());
  if (parsed.protocol !== "https:" && !(parsed.protocol === "http:" && (parsed.hostname === "127.0.0.1" || parsed.hostname === "localhost"))) {
    throw new Error("Mewla enrollment requires HTTPS.");
  }
  return `${parsed.protocol}//${parsed.host}`;
}

/** No paired device holds "Add a browser" open: the computer took no request. */
export class EnrollmentClosedError extends Error {
  constructor() {
    super("Add a browser isn't open.");
  }
}

/** Asks the computer at `origin` to let this browser in: only after its person pressed "Pair this browser". */
export async function requestBrowserEnrollment(origin: string): Promise<BrowserEnrollmentPrompt> {
  const identity = await getOrCreateLocalDeviceIdentity();
  const base = enrollmentOrigin(origin);
  const response = await platform().fetch(`${base}/enrollment/request`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ device_id: identity.deviceId, device_name: identity.deviceName, platform: "web", origin: base, device_public_key: identity.publicKeyHex }),
  });
  if (response.status === 403) throw new EnrollmentClosedError();
  if (response.status === 429) throw new Error("Too many tries. Wait a minute.");
  if (!response.ok) throw new Error("Could not ask the computer.");
  const raw = (await response.json()) as Record<string, unknown>;
  const code = String(raw.code ?? "");
  if (typeof raw.request_id !== "string" || typeof raw.secret !== "string" || !/^\d{6}$/.test(code) || !Number.isFinite(Date.parse(String(raw.expires_at)))) {
    throw new Error("Invalid enrollment response.");
  }
  return { requestId: raw.request_id, secret: raw.secret, code, expiresAt: String(raw.expires_at) };
}

export async function readBrowserEnrollmentStatus(origin: string, prompt: BrowserEnrollmentPrompt): Promise<BrowserEnrollmentStatus> {
  const url = `${enrollmentOrigin(origin)}/enrollment/status?id=${encodeURIComponent(prompt.requestId)}&secret=${encodeURIComponent(prompt.secret)}`;
  const response = await platform().fetch(url);
  if (!response.ok) throw new Error("The enrollment request is no longer available.");
  const raw = (await response.json()) as Record<string, unknown>;
  const status = raw.status === "approved" || raw.status === "denied" || raw.status === "expired" ? raw.status : "pending";
  return {
    status,
    daemonId: typeof raw.daemon_id === "string" ? raw.daemon_id : undefined,
    daemonPublicKey: typeof raw.daemon_public_key === "string" ? raw.daemon_public_key : undefined,
    deviceId: typeof raw.device_id === "string" ? raw.device_id : undefined,
    name: typeof raw.name === "string" ? raw.name : undefined,
  };
}

/**
 * The computer to save once approved, under the name it gives itself (as a pairing link names it; owner 12-12: Mewla web
 * showed "127.0.0.1"), else after its address. Never the browser's.
 */
export function browserEnrollmentServer(origin: string, status: BrowserEnrollmentStatus): StoredServerInput | null {
  if (status.status !== "approved" || !status.daemonId || !status.daemonPublicKey) return null;
  const normalized = normalizeServerURL(origin);
  if (!normalized) return null;
  return { name: computerName(status.name) || new URL(enrollmentOrigin(origin)).hostname, url: normalized, daemonId: status.daemonId, daemonPublicKey: status.daemonPublicKey, transportKind: "manual" };
}

/** The computer's name as one short line: format and control characters out (they could turn the line around). */
function computerName(name: string | undefined): string {
  const line = (name ?? "").replace(/\p{Cf}+/gu, "").replace(/\p{Cc}+/gu, " ").replace(/\s+/g, " ").trim();
  return line.length > 40 ? `${line.slice(0, 39)}…` : line;
}

/** "123 456": a code as the browser shows it and the person reads it. */
export function formatCode(code: string): string {
  const digits = code.replace(/\D/g, "");
  return digits.length === 6 ? `${digits.slice(0, 3)} ${digits.slice(3)}` : digits;
}

/** A browser waiting in the open window, as the paired device sees it: never its code. */
export interface PendingEnrollment {
  id: string;
  /** "Chrome on macOS": from its User-Agent, its own word. */
  deviceName: string;
  platform: string;
  origin: string;
  createdAt: string;
  /** The address it asked from and how it reached the computer ("remote access", "local network", …). */
  ip: string;
  via: string;
}

/** "Add a browser" on the current computer: open until when, and who waits. */
export interface EnrollmentWindow {
  open: boolean;
  expiresAt?: string;
  requests: PendingEnrollment[];
}

const PURPOSE = "mewla-enrollment:v2";

function decodeWindow(raw: Record<string, unknown>): EnrollmentWindow {
  const requests = Array.isArray(raw.requests) ? (raw.requests as Record<string, unknown>[]) : [];
  return {
    open: raw.open === true,
    expiresAt: typeof raw.expires_at === "string" ? raw.expires_at : undefined,
    requests: requests
      .filter((r) => typeof r.id === "string" && r.status === "pending")
      .map((r) => ({ id: String(r.id), deviceName: String(r.device_name || "A browser"), platform: String(r.platform || ""), origin: String(r.origin || ""), createdAt: String(r.created_at || ""), ip: String(r.ip || ""), via: String(r.via || "") })),
  };
}

/** Whether "Add a browser" is open on `server`, and who waits. */
export async function readEnrollmentWindow(server: StoredServer): Promise<EnrollmentWindow> {
  const response = await signedFetch(server, "GET", "/enrollment/pending", PURPOSE);
  if (!response.ok) throw new Error("Could not read the computer.");
  return decodeWindow((await response.json()) as Record<string, unknown>);
}

/** Opens "Add a browser" for a few minutes, or closes it: whoever waits is refused. */
export async function setEnrollmentWindow(server: StoredServer, open: boolean): Promise<EnrollmentWindow> {
  const response = await signedFetch(server, "POST", "/enrollment/window", PURPOSE, { body: { open } });
  if (!response.ok) throw new Error(open ? "Could not open Add a browser." : "Could not close Add a browser.");
  return decodeWindow((await response.json()) as Record<string, unknown>);
}

/** Lets in the browser that shows `code`: the name it gave. */
export async function approveEnrollment(server: StoredServer, code: string): Promise<{ deviceId: string; deviceName: string }> {
  const response = await signedFetch(server, "POST", "/enrollment/approve", PURPOSE, { body: { code: code.replace(/\D/g, "") } });
  if (response.ok) {
    const raw = (await response.json()) as Record<string, unknown>;
    return { deviceId: String(raw.device_id || ""), deviceName: String(raw.device_name || "The browser") };
  }
  if (response.status === 409) throw new Error("That code doesn't match.");
  if (response.status === 410) throw new Error("Add a browser closed. Open it again.");
  throw new Error("Could not reach the computer.");
}
