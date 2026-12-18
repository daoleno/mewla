// scripts/shots/google-connect.sh. Only the provider and the computer are scripted.
// The real phone Auth Tab follows a local test redirect with the nonce the app supplied.
import "./seed";
import "../App";
import { Clipboard, platform as device } from "nsh";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { openPage } from "../shell/nav";
import { phoneGoogle } from "../more/extensions/plugins";
import { scenario } from "./scenario";

const catalog = [
  { id: "gws", name: "Google Workspace", available: true, setup_url: "", description: "Gmail, Calendar and Drive" },
  { id: "aws", name: "AWS", available: true, setup_url: "", description: "Cloud accounts" },
];
const account = { id: "gws-1", integration: "gws", name: "Google Workspace", identity: "sam@example.com", enabled: true, status: "connected", history: [], access: { read: "allowed", write: "off", allowed: 3, tools: 5 } };
const testPage = "http://127.0.0.1:19456";
const open = phoneGoogle.open;
phoneGoogle.open = (session) => open({ ...session, url: testPage + "/consent?fixture=1" });
const expires = new Date(Date.now() + 3_600_000).toISOString();
const setup = { id: "one", integration: "gws", status: "waiting", expires, code_required: true, setup_required: true, authorization_url: testPage + "/create", message: "Accept the agreement and press Continue." };
const login = { id: "one", integration: "gws", status: "waiting", expires, address_required: true, authorization_url: "https://accounts.google.com/o/oauth2/auth?client_id=example&response_type=code&redirect_uri=http://localhost:42503" };
const aws = { id: "two", integration: "aws", status: "waiting", expires, code_required: true };
let flow: typeof setup | typeof login | typeof aws = setup;
let connected = false;
const state = scenario();
const daemon = new FakeDaemon({
  ...state,
  replies: {
    ...state.replies,
    skills_inventory: { type: "skills_inventory", generation: 2, inventory: { generated_at: expires, skills: [], agents: [], mutation_operations: ["delete"], projects: [], warnings: [] } },
    plugins_inventory: { type: "plugins_inventory", generation: 2, inventory: { generated_at: expires, installed: [], available: [], warnings: [] } },
  },
  calendar_items: [],
  connections: (request) => {
    if (request.action === "list") return { catalog, accounts: connected ? [account] : [] };
    if (request.action === "connect_start") {
      flow = (request.input as { integration: string }).integration === "aws" ? aws : setup;
      if (device.os === "android") void Clipboard.writeText(flow === aws ? "AWS-example-".repeat(70)
        : JSON.stringify({ installed: { client_id: "123456789012-example.apps.googleusercontent.com", client_secret: "example-only-secret" } }));
    }
    if (request.action === "connect_finish") {
      if (flow === setup) {
        const client = JSON.parse(String(request.callback)).installed;
        if (!client.client_id || !client.client_secret) return { error: "Missing client" };
        flow = login;
      } else if (request.callback === "http://localhost:42503/?code=4%2Ffixture-code") {
        connected = true;
        return { flow: { ...login, status: "connected" }, account };
      }
    }
    return { flow };
  },
});
const secure = new Map<string, string>();
installPlatform({
  ...platform(),
  secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
  openSocket: () => daemon.open(),
});
setTimeout(() => openPage({ name: "computer" }, { name: "extensions" }), 1500);
