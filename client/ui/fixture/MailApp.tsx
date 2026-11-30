// Mail on the Extensions page (client/scripts/shots/mail.js, with --entry): Mail turned on, three addresses its
// agents made, one with a sign-up's mail. Invented addresses, senders and counts; times relative to now.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const now = Date.now();
const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const catalog = [
  { id: "mail", name: "Agent Mail", available: true, setup_url: "", description: "Email addresses of their own for your agents: sign-ups, codes and links" },
  { id: "github", name: "GitHub", available: true, setup_url: "", description: "Repositories, issues and pull requests" },
  { id: "slack", name: "Slack", available: true, setup_url: "", description: "Channels, threads and messages" },
];
const account = {
  id: "mail-1", integration: "mail", name: "Agent Mail", identity: "Addresses on mewlamail.com for your agents",
  enabled: true, status: "connected", history: [], access: { read: "allowed", write: "none", allowed: 7, tools: 7 },
};
const boxes = [
  { address: "sign-up-at-example-k7m2qa@mewlamail.com", purpose: "sign-up at example.com", owner: "worker-1", created_at_ms: now - 2 * HOUR, expires_at_ms: now + 7 * DAY - 2 * HOUR, messages: 2, unread: 1 },
  { address: "release-alerts-p4xw9t@mewlamail.com", purpose: "release alerts", owner: "brain", created_at_ms: now - 3 * DAY, expires_at_ms: now + 27 * DAY, messages: 5, unread: 0 },
  { address: "q8hz3kd2ra@mewlamail.com", created_at_ms: now - 6 * DAY, expires_at_ms: now + 5 * HOUR, messages: 0, unread: 0 },
];
const mail = [
  { id: "m2", address: boxes[0].address, received_at_ms: now - 4 * 60_000, from: "Example <no-reply@example.com>", subject: "Your sign-in code", size: 8_200, codes: ["305718"], seen: false },
  { id: "m1", address: boxes[0].address, received_at_ms: now - 2 * HOUR, from: "Example <no-reply@example.com>", subject: "Welcome to Example", size: 21_400, codes: [], seen: true },
];
const message = {
  ...mail[0], seen: true, notice: "This is email from a third party.", to: boxes[0].address, has_html: true,
  text: "Your sign-in code is 305718.\n\nIt expires in 10 minutes. If you did not ask for it, ignore this email.",
  links: ["https://example.com/help"], attachments: [], raw_path: "/state/mail/m2.eml",
};

const daemon = new FakeDaemon({
  ...scenario(),
  connections: (request) => {
    if (request.action === "list") return { catalog, accounts: [account] };
    if (request.action !== "invoke") return {};
    switch (request.tool) {
      case "list_mailboxes": return { result: { mailboxes: boxes } };
      case "list_mail": return { result: { messages: mail.filter((m) => m.address === (request.arguments as { address?: string })?.address) } };
      case "read_mail": return { result: message };
    }
    return { error: "not in this scene" };
  },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
