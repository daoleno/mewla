// The Phone page with nine kinds connected (client/scripts/shots/phone-data.js, with --entry): the seven after
// Health and Photos are invented here, with no reader anywhere, to see that the page holds them.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./PhoneDataApp";
import { KINDS, type KindWords } from "../../core/phone/data";
import type { IconName } from "../kit/Icon";
import { phoneKinds } from "../phone/data";

/** Name, glyph, and the words of what Mewla may read; `chosen` parts read as "2 of 3". */
const later: [kind: string, name: string, icon: IconName, parts: string[], allowed: number][] = [
  ["notifications", "Notifications", "bell", ["today's"], 1],
  ["calendar", "Calendar", "calendar-blank", ["events", "reminders"], 1],
  ["contacts", "Contacts", "person", ["contacts"], 1],
  ["location", "Location", "navigate", ["the exact place", "an approximate place"], 2],
  ["app_use", "App use", "time", ["use"], 1],
  ["files", "Files", "folder", ["Documents", "Downloads", "Recordings", "Pictures"], 2],
  ["recordings", "Recordings", "mic", ["recordings"], 1],
];
for (const [kind, name, icon, parts] of later) {
  KINDS[kind] = { name, icon: icon as KindWords["icon"], parts: Object.fromEntries(parts.map((part) => [part, part])), keptAtMost: "7 days", stays: "Answers already in your chats stay." };
}
phoneKinds.set([...phoneKinds()!, ...later.map(([kind, , , parts, allowed]) => ({ kind, state: "connected" as const, allowed: parts.slice(0, allowed), background: true }))]);
