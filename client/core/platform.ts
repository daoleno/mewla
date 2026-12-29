/**
 * What core needs from the device. The app installs the NSH implementation at
 * start (`ui/platform.ts`); tests install `testing/memoryPlatform.ts`. Core
 * never imports `nsh`, so it runs under `bun test` as plain TypeScript.
 */
export interface KeyValueStore {
  getItem(key: string): Promise<string | null>;
  setItem(key: string, value: string): Promise<void>;
  removeItem(key: string): Promise<void>;
}

/** The browser-shaped WebSocket every target provides (NSH's global, the browser's, a test fake). */
export interface SocketLike {
  readonly readyState: number;
  onopen: ((event: unknown) => void) | null;
  onmessage: ((event: { data: unknown }) => void) | null;
  onclose: ((event: { code: number; reason: string }) => void) | null;
  onerror: ((event: unknown) => void) | null;
  send(data: string): void;
  close(code?: number, reason?: string): void;
}

/**
 * Mewla Relay's pinned tunnels, which the hosts open (`link.*`): a loopback port whose every
 * connection is carried over TLS to host:port, trusting only the computer's pinned transport key.
 * `measure` dials once first and reports the handshake time; `on-demand` only listens.
 */
export interface LinkTunnels {
  start(key: string, host: string, port: number, pin: string, mode: "measure" | "on-demand"): Promise<{ port: number; rttMs: number }>;
  stop(key: string): Promise<void>;
  /**
   * The pin of whoever answers TLS 1.3 at host:port, empty when what answers takes none; rejects when nothing answers.
   * Proves nothing by itself (core/link/addressPin.ts). Absent where the host has no such call.
   */
  peek?(host: string, port: number): Promise<string>;
  /** What a tunnel saw, for a pairing that did not finish; empty where there is nothing to say. */
  events(key: string): Promise<string[]>;
}

/** Where a build of the app came from. */
export type AppChannel = "github" | "play" | "app-store" | "testflight";

export interface AppBuild {
  channel?: AppChannel;
  /** The kinds of phone data this build can connect (`core/phone/data.ts`); empty: none. Absent: not known. */
  phoneKinds?: readonly string[];
}

export interface Platform {
  os: "ios" | "android" | "web" | "desktop" | "test";
  /** The app's version (`nsh.json` `version`), which the connection tells the computer (`core/frames.ts`). */
  appVersion?: string;
  /** Which build of the app this is, once its host has said (`ui/appBuild.ts`); absent where there is one build only. */
  appBuild?: () => AppBuild;
  /** The name a computer lists this device under. */
  deviceName(): string;
  randomBytes(length: number): Uint8Array;
  randomUUID(): string;
  sha256(data: Uint8Array): Promise<Uint8Array>;
  /** App data that may be read by anyone with the device's backups: servers, drafts, preferences. */
  storage: KeyValueStore;
  /** The device key: the Keychain on iOS, the Keystore on Android. */
  secure: KeyValueStore;
  /**
   * Raw DEFLATE (RFC 1951) undone natively. Where it is, the connection offers the daemon
   * `mewla.frames.deflate-raw` and takes its large messages compressed (`core/frames.ts`).
   */
  inflateRaw?(data: Uint8Array): Uint8Array;
  openSocket(url: string, protocols: string[]): SocketLike;
  fetch(input: string, init?: RequestInit): Promise<Response>;
  /** Absent where no host carries them (a browser, an old build). */
  linkTunnels?: LinkTunnels;
  /**
   * The page's origin, on the web: its policy lets it reach only the computer that serves it (the daemon's
   * `connect-src`), so a browser pairs only with that one.
   */
  pageOrigin?: () => Promise<string | null>;
}

let current: Platform | null = null;

export function platform(): Platform {
  if (!current) throw new Error("core: no platform installed");
  return current;
}

export function installPlatform(next: Platform): void {
  current = next;
}
