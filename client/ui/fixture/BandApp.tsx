// Xiaomi Band on the Extensions page (client/scripts/shots/band.js, with --entry): its row among other services' marks,
// and its own page. A browser has no such phone, so the band's state is set here. Invented names.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { band } from "../more/extensions/bandState";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const service = (id: string, name: string) => ({ id, name, available: true, setup_url: "", description: name });
const catalog = [service("github", "GitHub"), service("gws", "Google Workspace"), service("slack", "Slack"), service("weread", "WeRead"), service("notion", "Notion")];
const accounts = ["github", "gws", "slack"].map((id) => ({
  id: `${id}-1`, integration: id, name: "Lin", identity: "Lin", enabled: true, status: "connected", history: [],
  access: { read: "allowed", write: "allowed", allowed: 3, tools: 3 },
}));
const daemon = new FakeDaemon({ ...scenario(), connections: () => ({ catalog, accounts }) });
installPlatform({ ...platform(), openSocket: () => daemon.open() });

band.set({ there: true, added: true, on: true, error: "", sentAt: Date.now(), busy: null });
