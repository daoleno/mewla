// Google Workspace with more than one account (client/scripts/shots/google-accounts.js, with --entry): adding one asks
// which account, its client is made as that account, Google's sign-in goes to it; a copied "Access blocked" page says
// whose client it is; an account whose grant leaves something out says so in one line with Grant. Invented addresses.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const catalog = [{ id: "gws", name: "Google Workspace", available: true, setup_url: "", description: "Gmail, Calendar and Drive" }];
const expires = new Date(Date.now() + 3_600_000).toISOString();
const adding = "sam@work.example";
const accounts = [
  { id: "gws-cli-default", integration: "gws", name: "sam@example.com", identity: "sam@example.com", profile: "default", profile_status: "valid", enabled: true, status: "connected", history: [], access: { read: "allowed", write: "allowed", allowed: 3, tools: 3 } },
  { id: "gws-cli-g-1", integration: "gws", name: "sam@studio.example", identity: "sam@studio.example", profile: "g-1", profile_status: "valid", enabled: true, status: "connected", history: [], access: { read: "allowed", write: "allowed", grant_gap: "Google didn't allow Calendar changes", allowed: 3, tools: 3 } },
];
const ask = { id: "add", integration: "gws", status: "waiting", expires, setup_required: true, account_required: true };
const client = { ...ask, account_required: false, code_required: true, identity: adding, authorization_url: "https://console.cloud.google.com/auth/overview/personal?apis=ws&clientType=desktop&isAgent=true&authuser=" + encodeURIComponent(adding), message: `Each Google account needs its own client. On a computer, open Google's page as ${adding}, tick the agreement and press Continue. Then paste the client ID and secret here.` };
const signIn = { ...client, setup_required: false, code_required: false, address_required: true, authorization_url: "https://accounts.google.com/o/oauth2/auth?client_id=1-x.apps.googleusercontent.com&response_type=code&redirect_uri=http%3A%2F%2Flocalhost%3A42503&prompt=consent&login_hint=" + encodeURIComponent(adding) };
let flow: Record<string, unknown> = ask;

const daemon = new FakeDaemon({
  ...scenario(),
  connections: (request) => {
    if (request.action === "list") return { catalog, accounts };
    if (request.action === "connect_start") flow = ask;
    else if (request.action === "connect_finish") flow = flow === ask ? client : signIn;
    return { flow };
  },
});
installPlatform({ ...platform(), openSocket: () => daemon.open(), openUrl: async () => true });
