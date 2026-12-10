// Computers that wait for the person's yes, and one that uses another one way, for
// client/scripts/shots/computers-yes.js (with --entry): the computer page's rows say so, and the computer's
// details offer the other way round and ask the one question, naming one direction. Never bundled: App.tsx is the
// app's entry and does not import this.
import "./seed";
import "../App";
import type { StoredServer } from "../../core/servers";
import { reviewComputers, type ComputerPeer } from "../../core/settings/computerTeam";
import { storage } from "./scenario";

// What the phone found when it last looked: workbench uses studio (studio said yes, workbench did not let studio
// use it back); laptop is paired with both and no yes was said either way.
const stored = JSON.parse(storage["mewla:v3:servers"]) as StoredServer[];
const id = (name: string) => stored.find((server) => server.name === name)!.daemonId;
const peers: Record<string, ComputerPeer[]> = {
  workbench: [{ name: "studio", daemon_id: id("studio"), direction: "outbound", online: true, allowed: false }],
  studio: [{ name: "workbench", device_id: `computer-${id("workbench").slice(0, 16)}`, direction: "inbound", online: true, allowed: true }],
};
void reviewComputers(stored, {
  list: async (server) => peers[server.name] ?? [],
  connect: async () => undefined,
  allow: async () => undefined,
  now: () => Date.now(),
});
