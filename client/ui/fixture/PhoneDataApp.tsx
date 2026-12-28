// Extensions, Phone, as an Android phone shows it (client/scripts/shots/phone-data.js, with --entry): some kinds
// connected, some off. A browser has no such host, so the page's state is set here. Invented apps.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { phoneDataHere, phoneKinds, phoneLooks } from "../phone/data";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const catalog = [{ id: "phone", name: "Phone", available: true, setup_url: "", description: "Data on your phone" }];
const daemon = new FakeDaemon({ ...scenario(), connections: () => ({ catalog, accounts: [] }) });
installPlatform({ ...platform(), openSocket: () => daemon.open() });

const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
phoneDataHere.set(true);
phoneKinds.set([
  { kind: "contacts", state: "connected", allowed: ["contacts"], background: true },
  { kind: "sms", state: "connected", allowed: ["messages"], background: true },
  { kind: "call_log", state: "off", allowed: [], background: true },
  { kind: "calendar", state: "connected", allowed: ["events"], background: true },
  { kind: "location", state: "connected", allowed: ["exact"], background: false },
  { kind: "health", state: "connected", allowed: ["steps", "distance", "active_calories", "sleep", "heart_rate", "oxygen", "workouts"], background: true },
  { kind: "photos", state: "connected", allowed: ["chosen", "places"], background: true },
  { kind: "files", state: "off", allowed: [], background: true },
  { kind: "notifications", state: "connected", allowed: ["notifications"], background: true },
  { kind: "app_use", state: "off", allowed: [], background: true },
  { kind: "apps", state: "off", allowed: [], background: true },
  { kind: "microphone", state: "connected", allowed: ["microphone"], background: true },
  ...["calling", "audio", "camera", "now_playing", "alarms", "quiet", "devices", "status", "screen"].map((kind) => ({ kind, state: "off" as const, allowed: [], background: true })),
]);
phoneLooks.set({
  health: {
    sources: [
      ...["steps", "sleep", "heart_rate", "workouts"].map((kind) => ({ kind, app: "Band", package: "com.example.band", newest: ago(125) })),
      { kind: "steps", app: "This phone", package: "android", newest: ago(1) },
    ],
    apps: [{ app: "Runner", package: "com.example.runner", allowed: false }],
  },
});
