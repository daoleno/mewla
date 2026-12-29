export type ServerTransportKind = "manual" | "link";

/** "direct" is a LAN or Tailscale address the computer published itself. */
export type TransportCandidateKind = ServerTransportKind | "direct";

export interface StoredTransportCandidate {
  name: string;
  kind: TransportCandidateKind;
  url: string;
}

export interface StoredServer {
  id: string;
  name: string;
  url: string;
  daemonId: string;
  daemonPublicKey: string;
  transportKind?: ServerTransportKind;
  transportPin?: string;
  linkRouteId?: string;
  transportCandidates?: StoredTransportCandidate[];
}

export interface StoredServerInput {
  id?: string;
  name: string;
  url: string;
  daemonId: string;
  daemonPublicKey: string;
  transportKind?: ServerTransportKind;
  transportPin?: string;
  linkRouteId?: string;
  transportCandidates?: StoredTransportCandidate[];
}

/**
 * A plain address (ws://) off this device, and what a socket to it needs; null for an encrypted one, and for loopback,
 * where nothing leaves the device. Read as text where it matters: an IPv6 host comes without its brackets.
 */
export function plainAddress(url: string): { host: string; port: number; path: string } | null {
  try {
    const parsed = new URL(url);
    const host = parsed.hostname.replace(/^\[|\]$/g, "").toLowerCase();
    if (parsed.protocol !== "ws:" || !host || host === "localhost" || host === "::1" || /^127\./.test(host)) return null;
    return { host, port: parsed.port ? Number(parsed.port) : 80, path: parsed.pathname || "/ws" };
  } catch {
    return null;
  }
}

/** The transport key a pairing at a plain address holds (core/link/addressPin.ts); empty when it holds none, or is no such pairing. */
export function addressPin(server: Partial<Pick<StoredServer, "url" | "transportKind" | "transportPin">>): string {
  if (server.transportKind === "link" || !server.transportPin || !plainAddress(server.url ?? "")) return "";
  return normalizeHex(server.transportPin, 64) ?? "";
}

export function normalizeStoredServers(value: unknown): StoredServer[] {
  if (!Array.isArray(value)) return [];

  const normalized: StoredServer[] = [];
  for (const item of value) {
    if (!item || typeof item !== "object") continue;
    const candidate = item as Record<string, unknown>;
    const id = typeof candidate.id === "string" ? candidate.id.trim() : "";
    const rawName =
      typeof candidate.name === "string" ? candidate.name.trim() : "";
    const rawURL =
      typeof candidate.url === "string"
        ? normalizeServerURL(candidate.url)
        : "";
    const daemonId = normalizeHex(candidate.daemonId, 64) || "";
    const daemonPublicKey = normalizeHex(candidate.daemonPublicKey, 64) || "";
    if (!id || !rawURL || !daemonId || !daemonPublicKey) continue;

    const transportKind =
      candidate.transportKind === "link" ? "link" : "manual";
    const transportPin =
      transportKind === "link"
        ? normalizeHex(candidate.transportPin, 64)
        : addressPin({ url: rawURL, transportPin: String(candidate.transportPin ?? "") }) || undefined;
    const linkRouteId =
      transportKind === "link"
        ? normalizeHex(candidate.linkRouteId, 32)
        : undefined;
    if (transportKind === "link" && (!transportPin || !linkRouteId)) {
      continue;
    }

    normalized.push({
      id,
      name: rawName || deriveServerName(rawURL),
      url: rawURL,
      daemonId,
      daemonPublicKey,
      transportKind,
      transportPin,
      linkRouteId,
      transportCandidates: normalizeTransportCandidates(
        candidate.transportCandidates,
        transportKind,
        rawURL,
      ),
    });
  }

  return dedupeServers(normalized);
}

export function mergeStoredServer(
  input: StoredServerInput,
  servers: StoredServer[],
  createServerID: () => string,
): { server: StoredServer; servers: StoredServer[] } {
  const normalizedURL = normalizeServerURL(input.url);
  if (!normalizedURL) {
    throw new Error(serverAddressProblem(input.url) ?? "This server address can't be used.");
  }
  const daemonId = normalizeHex(input.daemonId, 64) || "";
  const daemonPublicKey = normalizeHex(input.daemonPublicKey, 64) || "";
  if (!daemonId || !daemonPublicKey) {
    throw new Error("Missing daemon identity.");
  }

  const transportKind: ServerTransportKind =
    input.transportKind === "link" ? "link" : "manual";
  const linkRouteId =
    transportKind === "link" ? normalizeHex(input.linkRouteId, 32) : undefined;
  const existingMatch = input.id?.trim()
    ? null
    : servers.find(
        (server) =>
          server.daemonId === daemonId &&
          server.daemonPublicKey === daemonPublicKey &&
          (transportKind === "link" || server.url === normalizedURL),
      );
  // A code that names no key (an older mewla's) at an address this app reaches encrypted leaves the key it holds.
  const transportPin =
    transportKind === "link"
      ? normalizeHex(input.transportPin, 64)
      : addressPin({ url: normalizedURL, transportPin: input.transportPin }) || (existingMatch && addressPin(existingMatch)) || undefined;
  if (transportKind === "link" && (!transportPin || !linkRouteId)) {
    throw new Error("Missing Mewla Relay transport identity.");
  }
  const server: StoredServer = {
    id: input.id?.trim() || existingMatch?.id || createServerID(),
    name:
      input.name.trim() ||
      existingMatch?.name ||
      deriveServerName(normalizedURL),
    url: normalizedURL,
    daemonId,
    daemonPublicKey,
    transportKind,
    transportPin,
    linkRouteId,
    transportCandidates: normalizeTransportCandidates(
      input.transportCandidates,
      transportKind,
      normalizedURL,
    ),
  };
  return {
    server,
    servers: dedupeServers([
      server,
      ...servers.filter((candidate) => candidate.id !== server.id),
    ]),
  };
}

export function normalizeServerURL(rawValue: string): string {
  const trimmed = rawValue.trim();
  if (!trimmed) return "";

  try {
    const parsed = new URL(trimmed);
    switch (parsed.protocol) {
      case "http:":
        parsed.protocol = "ws:";
        break;
      case "https:":
        parsed.protocol = "wss:";
        break;
      case "ws:":
      case "wss:":
        break;
      default:
        return "";
    }

    if (parsed.pathname === "" || parsed.pathname === "/") {
      parsed.pathname = "/ws";
    }
    parsed.search = "";
    parsed.hash = "";
    return parsed.toString();
  } catch {
    return "";
  }
}

/**
 * The saved address as people write it: https:// for a secure connection,
 * http:// for a plain one, and no /ws when it is the default path. Saving it
 * back yields the same stored URL.
 */
export function serverAddressForDisplay(storedURL: string): string {
  try {
    const parsed = new URL(storedURL);
    const scheme =
      parsed.protocol === "wss:" ? "https:" : parsed.protocol === "ws:" ? "http:" : parsed.protocol;
    const path = parsed.pathname === "/ws" || parsed.pathname === "/" ? "" : parsed.pathname;
    return `${scheme}//${parsed.host}${path}`;
  } catch {
    return storedURL;
  }
}

/** What is wrong with an address the user typed, or null when it works. */
export function serverAddressProblem(rawValue: string): string | null {
  const trimmed = rawValue.trim();
  if (!trimmed) return "Enter the computer's address.";
  if (normalizeServerURL(trimmed)) return null;
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(trimmed)?.[1]?.toLowerCase();
  if (!scheme || !trimmed.includes("//")) {
    return "Start the address with https:// (or http:// on a private network), like https://mewla.example.com.";
  }
  if (!["http", "https", "ws", "wss"].includes(scheme)) {
    return `Mewla can't connect to a ${scheme}: address. Use https:// (or http:// on a private network).`;
  }
  return "This server address is incomplete. Check the host name, like https://mewla.example.com.";
}

function normalizeTransportCandidates(
  value: unknown,
  fallbackKind: ServerTransportKind,
  fallbackURL: string,
): StoredTransportCandidate[] {
  const normalized: StoredTransportCandidate[] = [];
  if (Array.isArray(value)) {
    for (const raw of value) {
      if (!raw || typeof raw !== "object") continue;
      const candidate = raw as Record<string, unknown>;
      const url =
        typeof candidate.url === "string"
          ? normalizeServerURL(candidate.url)
          : "";
      if (!url || normalized.some((entry) => entry.url === url)) continue;
      normalized.push({
        name:
          typeof candidate.name === "string" && candidate.name.trim()
            ? candidate.name.trim()
            : deriveServerName(url),
        kind:
          candidate.kind === "link" || candidate.kind === "direct"
            ? candidate.kind
            : fallbackKind,
        url,
      });
    }
  }
  if (!normalized.some((candidate) => candidate.url === fallbackURL)) {
    normalized.unshift({
      name: fallbackKind === "link" ? "Mewla Relay" : "Manual",
      kind: fallbackKind,
      url: fallbackURL,
    });
  }
  return normalized;
}

function normalizeHex(value: unknown, length: number): string | undefined {
  if (typeof value !== "string") return undefined;
  const normalized = value.trim().toLowerCase();
  return new RegExp(`^[0-9a-f]{${length}}$`).test(normalized)
    ? normalized
    : undefined;
}

function dedupeServers(servers: StoredServer[]): StoredServer[] {
  const seen = new Set<string>();
  const normalized: StoredServer[] = [];
  for (const server of servers) {
    if (!server.id || !server.url || seen.has(server.id)) continue;
    seen.add(server.id);
    normalized.push(server);
  }
  return normalized;
}

/** Whether `server` still goes by its address rather than a name. */
export function serverNamedByAddress(server: StoredServer): boolean {
  return server.name === deriveServerName(server.url);
}

function deriveServerName(url: string): string {
  try {
    const parsed = new URL(url);
    return parsed.hostname || url;
  } catch {
    return url;
  }
}
