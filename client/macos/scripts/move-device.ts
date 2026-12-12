// A paired device that outlives one process, for proofs across an update (the Mac's move to ai.mewla,
// .github/workflows/macos-move-proof.yml): it pairs the way the app does and keeps its key in a 0600 file, so a later
// run proves the same device still authenticates (a signed /auth-check) against the daemon after the update.
//   bun client/macos/scripts/move-device.ts pair 'mewla://settings?p=…' <file>
//   bun client/macos/scripts/move-device.ts confirm <file>
import { readFileSync, writeFileSync } from "node:fs";
import { confirmPairedDevice } from "../../core/pairing";
import { pairWith, readPairingLink } from "../../core/pairFlow";
import type { KeyValueStore } from "../../core/platform";
import { installMemoryPlatform } from "../../core/testing/memoryPlatform";

const [verb, ...rest] = process.argv.slice(2);
const file = verb === "pair" ? rest[1] : rest[0];
if (!file || (verb !== "pair" && verb !== "confirm")) throw new Error("usage: pair <link> <file> | confirm <file>");

type Saved = { server: { serverUrl: string; daemonId: string; daemonPublicKey: string }; secure: Record<string, string> };
const saved: Saved | null = verb === "confirm" ? JSON.parse(readFileSync(file, "utf8")) : null;
const secrets = new Map(Object.entries(saved?.secure ?? {}));
const secure: KeyValueStore = {
  getItem: async (key) => secrets.get(key) ?? null,
  setItem: async (key, value) => void secrets.set(key, value),
  removeItem: async (key) => void secrets.delete(key),
};
installMemoryPlatform({ deviceName: () => "Move proof", secure, fetch: (input, init) => fetch(input, init) });

if (verb === "pair") {
  const payload = readPairingLink(rest[0] ?? "");
  if (!payload) throw new Error("not a pairing link");
  const paired = await pairWith(payload);
  const server = { serverUrl: paired.url, daemonId: paired.daemonId, daemonPublicKey: paired.daemonPublicKey };
  if (!(await confirmPairedDevice(server))) throw new Error("the daemon did not recognize the paired device");
  writeFileSync(file, JSON.stringify({ server, secure: Object.fromEntries(secrets) } satisfies Saved), { mode: 0o600 });
  console.log(`paired and authenticated with daemon ${server.daemonId}`);
} else {
  if (!(await confirmPairedDevice(saved!.server))) throw new Error("the paired device no longer authenticates");
  console.log(`the device paired before still authenticates with daemon ${saved!.server.daemonId}`);
}
