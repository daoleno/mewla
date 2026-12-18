// Slack's page on Extensions for a card that predates names (client/scripts/shots/slack-names.js, with --entry):
// connected, every read works, one Reconnect asks Slack for names. Invented account name.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { openPage } from "../shell/nav";
import { scenario } from "./scenario";

const catalog = [{ id: "slack", name: "Slack", available: true, setup_url: "", description: "Channels, conversations and messages" }];
const account = {
  id: "slack-1", integration: "slack", name: "Acme · sam", identity: "Acme · sam", enabled: true, status: "connected", history: [],
  access: { read: "allowed", write: "off", read_upgrade: true, allowed: 6, tools: 8 },
};

const daemon = new FakeDaemon({
  ...scenario(),
  connections: (request) => {
    if (request.action === "list" || request.action === "get") return { catalog, accounts: [account], account };
    return {};
  },
});
// The made-up phone's device key stays in memory, as in FixtureApp.
const secure = new Map<string, string>();
installPlatform({
  ...platform(),
  secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
  openSocket: () => daemon.open(),
});
// The scene starts on Slack's page, where the card's row is.
setTimeout(() => openPage({ name: "computer" }, { name: "extensions" }, { name: "extensions-service", id: "slack" }), 1500);
