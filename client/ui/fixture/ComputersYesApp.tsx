// Two computers that wait for the person's yes, for client/scripts/shots/computers-yes.js (with --entry): the
// computer page's row says so, and the computer's details ask the one question. Never bundled: App.tsx is the
// app's entry and does not import this.
import "./seed";
import "../App";
import type { StoredServer } from "../../core/servers";
import { reviewComputers } from "../../core/settings/computerTeam";
import { storage } from "./scenario";

// What the phone found when it last looked: every two of the mock's computers are paired, none said yes yet.
const stored = JSON.parse(storage["mewla:v3:servers"]) as StoredServer[];
void reviewComputers(stored, {
  list: async () => [],
  connect: async () => undefined,
  allow: async () => undefined,
  now: () => Date.now(),
});
