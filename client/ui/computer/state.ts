import { computed, effect, signal, untracked } from "nsh";
import { needsFixing, catNeedsYouOf, optionalUpdate, type FixRow } from "../../core/computer/needsFixing";
import { getAgentUse, getDaemonUpdate, MIN_COMPUTER_VERSION, type AgentUseStatus, type DaemonUpdateStatus } from "../../core/settings/computer";
import { effectiveMinComputerVersion } from "../../core/update/version";
import manifest from "../nsh.json";
import { checks, currentConnectionIssue } from "../more/settings/computers";
import { brain, connection, current, problem, servers, switches } from "../session";
import { sameComputerSince } from "../../core/computer/onComputer";
import { isThisMac } from "../mac/local";
import { currentRelayDiagnosis, otherState, switchName } from "./computers";
import { triedFor } from "./restartTries";

/**
 * What the computer page and home's cat know about the current computer beyond its connection:
 * its Mewla version and update, and what agents need there. Read once each time the phone
 * connects to it (so the cat's dot is right before the page is ever opened); the page reads
 * again while what it shows can change.
 */
export const computerUpdate = signal<DaemonUpdateStatus | null>(null);
export const computerAgentUse = signal<AgentUseStatus | null>(null);

export const minComputerVersion = () => effectiveMinComputerVersion(MIN_COMPUTER_VERSION, manifest.version);

/** Asks the current computer for its update and agent use; a miss keeps what was known. */
export function readComputer(): void {
  const server = untracked(current);
  if (!server) return;
  // Applied only on that computer with no switch since: a read out while the person went away and back (A→B→A) is
  // older than what the page reads now (REVIEW-919a184d9).
  const at = { id: server.id, switches: untracked(switches) };
  const still = () => sameComputerSince(at, untracked(current) ? { id: untracked(current)!.id, switches: untracked(switches) } : null);
  void getDaemonUpdate(server).then((next) => still() && computerUpdate.set(next)).catch(() => {});
  void getAgentUse(server).then((next) => still() && computerAgentUse.set(next)).catch(() => {});
}

let readId = "";
let readUp = false;
let following = false;

function followComputer(): void {
  if (following) return;
  following = true;
  effect(() => {
    const id = current()?.id ?? "";
    const up = connection() === "connected";
    untracked(() => {
      if (id !== readId) {
        // Another computer (or none): nothing of the last one stays.
        computerUpdate.set(null);
        computerAgentUse.set(null);
      }
      const read = id && up && (id !== readId || !readUp);
      readId = id;
      readUp = up;
      if (read) readComputer();
    });
  });
}

followComputer();

/**
 * While connected, the update is read again every few minutes: an update that waits on a busy
 * computer shows in Brain's Chat (update/ChatUpdateRow) without the page being opened.
 */
const UPDATE_REREAD_MS = 5 * 60_000;
setInterval(() => {
  if (untracked(connection) === "connected") readComputerUpdate();
}, UPDATE_REREAD_MS);

/** Re-reads the current computer's update, e.g. after it refused a tap on a row that was out of date. */
export function readComputerUpdate(): void {
  const server = untracked(current);
  if (!server) return;
  void getDaemonUpdate(server).then((next) => current()?.id === server.id && computerUpdate.set(next)).catch(() => {});
}

/** The current computer's Needs fixing rows (SPEC §3.6). */
export const fixRows = computed<FixRow[]>(() => {
  const server = current();
  if (!server) return [];
  const host = brain()?.host_problem;
  return needsFixing({
    connection: connection(),
    problem: problem(),
    issue: currentConnectionIssue(),
    check: checks()[server.id],
    relay: server.transportKind === "link",
    relayDiagnosis: currentRelayDiagnosis(),
    hostProblem: host ? { code: host.code, executor: host.executor } : undefined,
    agentUse: computerAgentUse(),
    update: computerUpdate(),
    minVersion: minComputerVersion(),
    restart: { tried: triedFor(server, computerAgentUse()?.computer?.permission, computerAgentUse()), thisMac: isThisMac(server), where: server.name ? switchName(server) : "this computer" },
  });
});

/** A newer Mewla the current computer can install when nothing requires it (its quiet row), while connected. */
export const computerOptionalUpdate = computed(() => (connection() === "connected" ? optionalUpdate(computerUpdate(), minComputerVersion()) : null));

/**
 * The red dot on home's cat (SPEC §1.3): this computer must be paired again or updated to work
 * with this app, another computer must be paired again, or another has requests open (as the
 * current computer reports it; offline is unknown, no dot).
 */
export const catNeedsYou = computed(() => {
  const id = current()?.id;
  return catNeedsYouOf({ rows: fixRows(), others: servers().filter((s) => s.id !== id).map(otherState) });
});
