// The Phone page with every kind it is meant to hold (client/scripts/shots/phone-data.js, with --entry): the ones
// below have no reader yet and are only drawn here, to see that the page holds them.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./PhoneDataApp";
import { KINDS, type KindWords } from "../../core/phone/data";
import type { IconName } from "../kit/Icon";
import { phoneKinds } from "../phone/data";

const planned: [kind: string, name: string, group: KindWords["group"], icon: IconName][] = [
  ["calling", "Calls", "people", "call"],
  ["files", "Files", "media", "folder"],
  ["audio", "Audio", "media", "music"],
  ["camera", "Camera", "media", "camera"],
  ["microphone", "Microphone", "media", "mic"],
  ["notifications", "Notifications", "phone", "bell"],
  ["app_use", "App use", "phone", "time"],
  ["apps", "Installed apps", "phone", "apps"],
  ["now_playing", "Now playing", "phone", "play"],
  ["alarms", "Alarms", "phone", "alarm"],
  ["quiet", "Do Not Disturb", "phone", "moon"],
  ["devices", "Nearby devices", "phone", "bluetooth"],
  ["status", "Phone status", "phone", "pulse"],
  ["settings", "Screen settings", "phone", "sun"],
];
for (const [kind, name, group, icon] of planned) {
  KINDS[kind] = { name, group, icon: icon as KindWords["icon"], parts: { all: "all" }, stays: "" };
}
phoneKinds.set([...phoneKinds()!, ...planned.map(([kind]) => ({ kind, state: "off" as const, allowed: [], background: true }))]);
