import { platform } from "./platform";
import { motion } from "./motion/tokens";
import { bounded } from "./motion/wait";
import {
  buildAuthorizationHeader,
  getOrCreateLocalDeviceIdentity,
  normalizeDaemonId,
  normalizePairingToken,
  normalizePublicKeyHex,
} from "./auth";
import { answerIsTheComputers, daemonAnswer, newChallenge, olderMewlaLine, PAIR_CHALLENGE_PURPOSE, PROBE_CHALLENGE_PURPOSE } from "./daemonProof";

export interface PairingInput {
  serverUrl: string;
  /** The computer's own address, for a failure to name, when `serverUrl` is a tunnel to it. */
  address?: string;
  daemonId?: string;
  daemonPublicKey: string;
  enrollmentToken: string;
  // "link" requests run through the app's own pinned Mewla Relay tunnel, so
  // their failures never describe loopback ports or cleartext HTTP.
  transport?: "link" | "direct";
  /** What the person calls the computer, for a line that names it. */
  computerName?: string;
}

// The pairing request never got an HTTP answer. Over Mewla Relay the daemon
// may still have trusted this phone, so callers confirm before giving up.
export class PairingUnreachableError extends Error {}

// The daemon answered and refused the one-time code (used or expired).
export class PairingCodeRejectedError extends Error {}

export async function enrollWithDaemon(input: PairingInput): Promise<{
  daemonId: string;
  daemonPublicKey: string;
}> {
  const daemonId = normalizeDaemonId(input.daemonId);
  const daemonPublicKey = normalizePublicKeyHex(input.daemonPublicKey);
  const enrollmentToken = normalizePairingToken(input.enrollmentToken);
  const pairURL = buildHTTPURL(input.serverUrl, "/pair");

  if (!daemonPublicKey || !enrollmentToken || !pairURL) {
    throw new Error("Invalid pairing link.");
  }

  const identity = await getOrCreateLocalDeviceIdentity();
  // The computer signs this app's own challenge: an answer recorded from an earlier pairing proves nothing here.
  const challengeHex = newChallenge();
  let response: Response;
  try {
    // No endless "Pairing…" (SPEC §16.4 Pair): no answer by `wait.fail` is the unreachable failure, with Try
    // again; through Mewla Relay the tunnel takes its own time first, so twice that.
    response = await bounded(platform().fetch(pairURL, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        enrollment_token: enrollmentToken,
        expected_daemon_id: daemonId || undefined,
        expected_daemon_public_key: daemonPublicKey,
        device_id: identity.deviceId,
        device_name: identity.deviceName,
        device_public_key: identity.publicKeyHex,
        challenge: challengeHex,
        // For the computer's anonymous pair_ok count: a phone or browser apart from the Mac app pairing itself.
        platform: platform().os,
      }),
    }), input.transport === "link" ? 2 * motion.wait.fail : motion.wait.fail);
  } catch (error) {
    throw input.transport === "link"
      ? new PairingUnreachableError(LINK_UNREACHABLE_MESSAGE)
      : pairingNetworkError(input.address ?? input.serverUrl, error);
  }
  if (!response.ok) {
    const detail = (await response.text()).trim();
    if (response.status === 401) {
      throw new PairingCodeRejectedError(
        input.transport === "link"
          ? PAIRING_CODE_USED_MESSAGE
          : detail || PAIRING_CODE_USED_MESSAGE,
      );
    }
    throw new Error(detail || `Pairing failed (${response.status})`);
  }

  const payload = (await response.json()) as {
    daemon_id?: string;
    daemon_public_key?: string;
    proof?: unknown;
    assertion_timestamp?: string;
    assertion_nonce?: string;
    assertion_signature?: string;
  };
  const pairedDaemonId = normalizeDaemonId(payload.daemon_id);
  const pairedDaemonPublicKey = normalizePublicKeyHex(
    payload.daemon_public_key,
  );
  if (!pairedDaemonId || !pairedDaemonPublicKey) {
    throw new Error("Daemon returned an invalid identity.");
  }
  if (
    pairedDaemonPublicKey !== daemonPublicKey ||
    (daemonId && pairedDaemonId !== daemonId)
  ) {
    throw new Error("Pairing target identity did not match the scanned link.");
  }
  const answer = await daemonAnswer({
    purpose: PAIR_CHALLENGE_PURPOSE,
    oldPurpose: "mewla-pair",
    challengeHex,
    daemonId: pairedDaemonId,
    daemonPublicKey: pairedDaemonPublicKey,
    body: payload,
  });
  // A computer that proved before answering the old way, now, with its own key: it runs an older Mewla.
  if (answer === "older") throw new Error(olderMewlaLine(input.computerName ?? ""));
  if (answer !== "proved" && answer !== "old") {
    throw new Error("Pairing target failed daemon identity proof.");
  }
  return {
    daemonId: pairedDaemonId,
    daemonPublicKey: pairedDaemonPublicKey,
  };
}

function describeFailure(error: unknown): string {
  if (error instanceof Error) return `${error.name}: ${error.message}`.slice(0, 200);
  return String(error).slice(0, 200);
}

export const LINK_UNREACHABLE_MESSAGE =
  "Mewla couldn't reach this computer. Make sure it's awake and mewla is running there with remote access connected (mewla doctor shows it), then try again. If it is, this phone's network may be blocking Mewla; try Wi-Fi or mobile data instead.";
export const PAIRING_CODE_USED_MESSAGE =
  "This pairing code was already used or has expired. Run mewla pair on the computer and scan the new code.";

// confirmPairedDevice asks the daemon, with this phone's device key, whether
// it already trusts this phone. A /pair response lost on the way back leaves
// the daemon paired while the app saw only a network error; the signed probe
// tells the two apart without spending another one-time code.
async function daemonIdFromPublicKey(publicKeyHex: string): Promise<string> {
  const key = Uint8Array.from(
    publicKeyHex.match(/../g) ?? [],
    (byte) => parseInt(byte, 16),
  );
  const digest = await platform().sha256(key);
  return Array.from(digest, (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
}

export async function confirmPairedDevice(input: {
  serverUrl: string;
  daemonId: string;
  daemonPublicKey: string;
}): Promise<{ daemonId: string; daemonPublicKey: string } | null> {
  const daemonPublicKey = normalizePublicKeyHex(input.daemonPublicKey);
  // The Link pairing link leaves the daemon ID out: it is the SHA-256 of the
  // daemon's public key.
  const daemonId =
    normalizeDaemonId(input.daemonId) ||
    (daemonPublicKey ? await daemonIdFromPublicKey(daemonPublicKey) : "");
  const authCheckURL = buildHTTPURL(input.serverUrl, "/auth-check");
  if (!daemonId || !daemonPublicKey || !authCheckURL) {
    return null;
  }

  const identity = await getOrCreateLocalDeviceIdentity();
  // The request's nonce is this app's challenge: the computer's answer signs it.
  const challengeHex = newChallenge();
  let response: Response;
  try {
    response = await platform().fetch(authCheckURL, {
      method: "GET",
      headers: {
        Authorization: await buildAuthorizationHeader({
          daemonId,
          purpose: "mewla-probe",
          nonceHex: challengeHex,
        }),
      },
    });
  } catch {
    throw new PairingUnreachableError(LINK_UNREACHABLE_MESSAGE);
  }
  if (response.status === 401) {
    return null;
  }
  if (!response.ok) {
    throw new PairingUnreachableError(LINK_UNREACHABLE_MESSAGE);
  }
  const payload = (await response.json().catch(() => null)) as {
    device_id?: string;
    daemon_id?: string;
    daemon_public_key?: string;
    proof?: unknown;
    assertion_timestamp?: string;
    assertion_nonce?: string;
    assertion_signature?: string;
  } | null;
  if (
    !payload ||
    payload.device_id !== identity.deviceId ||
    normalizeDaemonId(payload.daemon_id) !== daemonId ||
    normalizePublicKeyHex(payload.daemon_public_key) !== daemonPublicKey ||
    !(await answerIsTheComputers({
      purpose: PROBE_CHALLENGE_PURPOSE,
      oldPurpose: "mewla-probe",
      challengeHex,
      daemonId,
      daemonPublicKey,
      body: payload,
    }))
  ) {
    throw new Error("Pairing target failed daemon identity proof.");
  }
  return { daemonId, daemonPublicKey };
}

export function buildHTTPURL(
  serverUrl: string,
  pathname: string,
): string | null {
  const trimmed = serverUrl.trim();
  if (!trimmed) return null;

  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === "ws:") {
      parsed.protocol = "http:";
    } else if (parsed.protocol === "wss:") {
      parsed.protocol = "https:";
    } else if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return null;
    }
    parsed.pathname = pathname;
    parsed.search = "";
    parsed.hash = "";
    return parsed.toString();
  } catch {
    return null;
  }
}

export const LOOPBACK_PAIRING_MESSAGE =
  "This pairing code points at 127.0.0.1, which on a phone is the phone itself, not your computer. Run mewla pair on the computer again; with remote access connected it shows a code that works from anywhere.";

// The pairing request never got an answer over a direct address: name the address and what to check.
export function pairingNetworkError(serverURL: string, error: unknown): Error {
  const pairURL = buildHTTPURL(serverURL, "/pair") ?? serverURL;
  const rawMessage = error instanceof Error ? error.message.trim() : "";
  const healthURL = buildHTTPURL(pairURL, "/health");
  let where = pairURL;
  try {
    const parsed = new URL(pairURL);
    // A loopback code reaches a phone only through a developer port forward
    // (adb reverse); when that fails, the code itself is the problem.
    if (["127.0.0.1", "localhost", "[::1]"].includes(parsed.hostname)) {
      return new PairingUnreachableError(LOOPBACK_PAIRING_MESSAGE);
    }
    where = parsed.host;
  } catch {
    // Name the URL as it came.
  }
  const check = healthURL ? ` and that ${healthURL} opens in this phone's browser` : "";
  return new PairingUnreachableError(
    `This phone couldn't reach your computer at ${where}${rawMessage ? ` (${rawMessage})` : ""}. Check that mewla is running there, that this phone is on a network that reaches it (the same Wi-Fi, or Tailscale)${check}.`,
  );
}
