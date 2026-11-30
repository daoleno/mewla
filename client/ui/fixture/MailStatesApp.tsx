// Agent Mail's states on its page (client/scripts/shots/mail-states.js, with --entry): off, signing in while the
// computer cannot reach Mewla, on with no addresses, an address and its mail arriving while the page is open, signed
// out, the mail service out of reach, a read that failed, an address that closed, the computer gone. The steps move it on with
// `app.host.send("fixture.mail", {...})`. Invented addresses, senders and counts; times relative to now.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { host } from "nsh";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const now = Date.now();
const DAY = 86_400_000;
const catalog = [
  { id: "mail", name: "Agent Mail", available: true, setup_url: "", description: "Email addresses of their own for your agents: sign-ups, codes and links" },
  { id: "github", name: "GitHub", available: true, setup_url: "", description: "Repositories, issues and pull requests" },
];
// The computer's account says what stands between Mail and new mail, as daemon/connections does.
const account = (enabled: boolean) => ({
  id: "mail-1", integration: "mail", name: "Agent Mail", identity: "Addresses on mewlamail.com for your agents",
  enabled, history: [], access: { read: "allowed", write: "none", allowed: 7, tools: 7 },
  ...(!enabled ? { status: "connected" } : scene.status.signed_out ? { status: "authorization_required" } : scene.status.last_error ? { status: "error", unavailable: "Agent Mail can't be reached right now" } : { status: "connected" }),
});
const box = { address: "sign-up-at-example-k7m2qa@mewlamail.com", purpose: "sign-up at example.com", owner: "worker-1", created_at_ms: now - 60_000, expires_at_ms: now + 7 * DAY, messages: 0, unread: 0 };
const arrived = { id: "m1", address: box.address, received_at_ms: now, from: "Example <no-reply@example.com>", subject: "Your sign-in code", size: 4200, codes: ["305718"], seen: false };

const scene = {
  on: false,
  signedIn: false,
  // What a sign-in poll hears until the person approves: the computer cannot reach Mewla yet.
  approved: false,
  boxes: [] as (typeof box)[],
  mail: [] as (typeof arrived)[],
  status: {} as Record<string, unknown>,
  failRead: false,
};

const daemon = new FakeDaemon({
  ...scenario(),
  connections: (request) => {
    if (request.action === "list") return { catalog, accounts: [account(scene.on)] };
    if (request.action === "add") {
      if (!scene.signedIn) return { error: "mail_signin_required: sign this computer in to your Mewla account first" };
      scene.on = true;
      return { account: account(true) };
    }
    if (request.action !== "invoke") return {};
    if (scene.failRead) return { error: "the mail store is busy" };
    switch (request.tool) {
      case "list_mailboxes": return { result: { mailboxes: scene.boxes, status: scene.status } };
      case "list_mail": return { result: { messages: scene.mail.filter((m) => m.address === (request.arguments as { address?: string })?.address) } };
    }
    return { error: "not in this scene" };
  },
});

host.on("fixture.mail", (patch) => {
  // The computer goes away: every connection closes and new ones fail.
  if ((patch as { down?: boolean }).down) return daemon.goDown();
  Object.assign(scene, patch as Partial<typeof scene>);
  daemon.push({ type: "connections_changed", connections: { catalog, accounts: [account(scene.on)] } });
  daemon.push({ type: "mail_changed" });
});

const base = platform();
installPlatform({
  ...base,
  openSocket: () => daemon.open(),
  fetch: async (input, init) => {
    if (!input.endsWith("/friends") || init?.method !== "POST") return base.fetch(input, init);
    const op = JSON.parse(String(init.body ?? "{}")) as { op: string };
    const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    if (op.op === "login_start") return json({ login_id: "L1", user_code: "K7QD-2MXP", verification_uri: "https://connect.mewla.ai/device", interval_seconds: 2, expires_at_ms: Date.now() + 900_000 });
    if (!scene.approved) return json({ status: "pending", unreachable: true });
    scene.signedIn = true;
    scene.status = {};
    daemon.push({ type: "connections_changed", connections: { catalog, accounts: [account(scene.on)] } });
    return json({ status: "done", account: "owner" });
  },
});
