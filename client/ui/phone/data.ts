import { effect, host, lifecycle, platform, signal, untracked } from "nsh";
import { normalizeDaemonId } from "../../core/deviceAuthContract";
import { addressSettled } from "../../core/link/addressPin";
import { serverURLNow } from "../../core/link/pinnedTransport";
import { KINDS, parsePhoneAssistant, parsePhoneKinds, parsePhoneLook, PHONE_DATA_PATH, type PhoneAssistant, type PhoneKind, type PhoneLook } from "../../core/phone/data";
import { phoneLinkTarget } from "../../core/phone/link";
import { addressesAsked, current, ready, servers, transportPath } from "../session";

/**
 * The phone's data for the current computer. Android only: the host's `phoneData.*`
 * (client/android/phonedata behind PhoneDataHost, each build with the kinds it may have) asks the system, keeps what is connected and answers
 * the computer, also with the app closed. The app says which computer is current and shows the state.
 */

/** What this phone has connected to the current computer; null until read. */
export const phoneKinds = signal<PhoneKind[] | null>(null);
/** Whether Mewla is the phone's default assistant, and who is; null where it cannot be. */
export const phoneAssistant = signal<PhoneAssistant | null>(null);
/** This build can connect the phone's data; null until the host answered. */
export const phoneDataHere = signal<boolean | null>(null);

/** The kinds this build has, whatever the current computer; null until the host said. */
const kindsHere = signal<readonly string[] | null>(null);

/** Whether this phone can connect that kind: a build has all of them, some or none. */
export const phoneKindHere = (kind: string): boolean => phoneDataHere() === true && (kindsHere()?.includes(kind) ?? true);

/** On Android a build without phone data does not offer it. An iPhone and a browser say where it is. */
export const phoneDataOffered = (): boolean => platform.os !== "android" || phoneDataHere() !== false;

/** Who shares each kind that other apps fill, as last read; `failed` when the system did not let it be read. */
export const phoneLooks = signal<Record<string, PhoneLook | "failed">>({});

const hosted = () => platform.os === "android" && host.available();

function apply(value: unknown): void {
  const kinds = parsePhoneKinds(value);
  const assistant = parsePhoneAssistant(value);
  if (kinds && JSON.stringify(assistant) !== JSON.stringify(phoneAssistant())) phoneAssistant.set(assistant);
  if (kinds) kindsHere.set(kinds.map((k) => k.kind));
  if (kinds && JSON.stringify(kinds) !== JSON.stringify(phoneKinds())) phoneKinds.set(kinds);
}

export async function readPhoneData(): Promise<void> {
  if (!hosted()) return;
  try {
    apply(await host.call("phoneData.status"));
    phoneDataHere.set(true);
  } catch {
    // A Play build from before 12-29 has no such call.
    if (phoneDataHere() === null) phoneDataHere.set(false);
  }
}

let started = false;

/** Follows the current computer, once for the app's life. */
export function startPhoneData(): void {
  if (started) return;
  started = true;
  if (!hosted()) {
    phoneDataHere.set(false);
    return;
  }
  try {
    host.on("phoneData.changed", () => void readPhoneData());
  } catch {
    phoneDataHere.set(false);
    return;
  }
  void readPhoneData();
  // Back in front: a permission may have been taken back in the system's settings.
  effect(() => {
    if (lifecycle() === "active") untracked(() => void readPhoneData());
  });
  let told = "";
  let shownFor: string | undefined;
  effect(() => {
    if (!phoneDataHere() || !ready()) return;
    transportPath();
    const server = current();
    // At a plain address whose key is still asked for, what the link follows stays as it is: it never starts in plain first.
    addressesAsked();
    if (server && !addressSettled(server)) return;
    const follow = {
      target: server ? phoneLinkTarget(server, serverURLNow(server), PHONE_DATA_PATH) : null,
      paired: servers().map((s) => normalizeDaemonId(s.daemonId)).filter((id) => id !== ""),
    };
    untracked(() => {
      const key = JSON.stringify(follow);
      if (key === told) return;
      told = key;
      // Another computer has its own connections; the same one on another path keeps what is shown.
      if (follow.target?.daemonId !== shownFor) phoneKinds.set(null);
      shownFor = follow.target?.daemonId;
      void host.call("phoneData.follow", follow).then(readPhoneData, (error) => console.warn("phoneData.follow:", error instanceof Error ? error.message : error));
    });
  });
}
startPhoneData();

/** The kind the Phone page shows next: Brain's button or a link asked for it. The person connects it there, or not. */
export const wantedKind = signal<string | null>(null);

let openPage: (() => void) | null = null;
/** The shell knows the way to Extensions, Phone. */
export function setOpenPhoneData(open: () => void): void {
  openPage = open;
}

/** Opens a kind's sheet on this phone; a name that is no kind, or a kind this build does not have, opens nothing. */
export function openPhoneKind(kind: string): void {
  if (!Object.hasOwn(KINDS, kind) || !phoneDataOffered() || (phoneDataHere() && !phoneKindHere(kind))) return;
  wantedKind.set(kind);
  openPage?.();
}

/** The system's own sheet; resolves when it closed, whatever the person chose. */
export async function connectPhoneKind(kind: string): Promise<void> {
  apply(await host.call("phoneData.connect", { kind }, { timeout: 0 }));
}

export async function disconnectPhoneKind(kind: string): Promise<void> {
  apply(await host.call("phoneData.disconnect", { kind }));
}

/** The system's page where the person chooses the default assistant, and takes that back. What they chose is read when they return. */
export const openPhoneAssistant = (): Promise<unknown> => host.call("phoneData.assistant");

export async function lookAtPhoneKind(kind: string): Promise<void> {
  if (!hosted()) return;
  const look = await host.call("phoneData.look", { kind }).then(parsePhoneLook, () => null);
  // A read that failed keeps what the last one said.
  if (look || !phoneLooks()[kind]) phoneLooks.set({ ...phoneLooks(), [kind]: look ?? "failed" });
}

/** A system page (`background`: the one that lets Mewla read it while closed), or another app's own page for sharing (`app` its package). */
export function openPhoneData(kind: string, page: "permissions" | "background" | "share" | "update", app?: string): Promise<unknown> {
  return host.call("phoneData.open", { kind, page, app });
}
