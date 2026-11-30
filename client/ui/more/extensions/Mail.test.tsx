import { describe, expect, open, test } from "nsh/test";

const HARNESS = "../testing/Harness.tsx";

type Request = { action: string; tool?: string; arguments?: Record<string, unknown>; [key: string]: unknown };

const catalog = [{ id: "mail", name: "Agent Mail", available: true, setup_url: "", description: "Email addresses of their own for your agents" }];

const mailAccount = {
  id: "mail-1",
  integration: "mail",
  name: "Agent Mail",
  identity: "Addresses on mewlamail.com for your agents",
  enabled: true,
  status: "connected",
  history: [],
  access: { read: "allowed", write: "none", allowed: 7, tools: 7 },
};

const DAY = 86_400_000;

function computer(answer: (request: Request) => Record<string, unknown> | { error: string; code?: string }) {
  const asked: Request[] = [];
  return {
    asked,
    options: {
      host: {
        params: { page: { name: "extensions-service", id: "mail" } },
        handlers: {
          "secure.get": () => null,
          "secure.set": () => undefined,
          "secure.remove": () => undefined,
          "app.daemon": ({ type, body }: { type: string; body: Record<string, unknown> }) => {
            if (type === "skills_inventory" || type === "plugins_inventory") return { error: "not in this test" };
            if (type !== "connections") return { error: `unexpected ${type}` };
            const request = body.connection_request as Request;
            asked.push(request);
            const reply = answer(request);
            return "error" in reply ? reply : { reply: "connections_result", connections: reply };
          },
        },
      },
    },
  };
}

describe("Mail", () => {
  test("one tap turns it on: nothing to fill in", async () => {
    let accounts: unknown[] = [];
    const c = computer((request) => {
      if (request.action === "list") return { catalog, accounts };
      if (request.action === "add") {
        accounts = [mailAccount];
        return { account: mailAccount };
      }
      if (request.action === "invoke" && request.tool === "list_mailboxes") return { result: { mailboxes: [] } };
      return {};
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:mail-turn-on");
    await app.press("id:mail-turn-on");
    await app.waitFor("id:mail-none");
    expect(c.asked.find((r) => r.action === "add")).toEqual({ action: "add", input: { integration: "mail" } });
  });

  test("the Extensions row's Turn on, on a computer not signed in, opens Mail's page with its sign-in code already showing", async () => {
    let signedIn = false;
    let accounts: unknown[] = [];
    const ops: string[] = [];
    const c = computer((request) => {
      if (request.action === "list") return { catalog, accounts };
      if (request.action === "add") {
        if (!signedIn) return { error: "mail_signin_required: sign this computer in to your Mewla account first" };
        accounts = [mailAccount];
        return { account: mailAccount };
      }
      if (request.action === "invoke" && request.tool === "list_mailboxes") return { result: { mailboxes: [] } };
      return {};
    });
    const options = {
      ...c.options,
      host: { ...c.options.host, params: { page: { name: "extensions" } } },
      network: {
        "POST http://desk.test:9877/friends": (request: { body?: string | null }) => {
          const op = JSON.parse(request.body ?? "{}") as { op: string };
          ops.push(op.op);
          if (op.op === "login_start") return { body: { login_id: "L1", user_code: "WXYZ", verification_uri: "https://mewla.test/device", interval_seconds: 1, expires_at_ms: Date.now() + 600_000 } };
          signedIn = true;
          return { body: { status: "done" } };
        },
      },
    };
    const app = await open(HARNESS, options);
    await app.waitFor("id:connect-mail");
    expect(app.texts()).toContain("Turn on");
    await app.press("id:connect-mail");
    await app.waitFor("id:mail-sign-in-code");
    expect(app.texts()).toContain("WXYZ");
    await app.waitFor("id:mail-none", { timeout: 5000 });
    expect(ops).toContain("login_start");
    expect(c.asked.filter((r) => r.action === "add").length).toBe(3); // the row's, the page's, then the one after sign-in
  });

  test("shows the computer's addresses, their mail and one message marked as from a third party; Release asks first", async () => {
    const now = Date.now();
    let released = false;
    const box = { address: "0g-sign-up-ab3k9q@mewlamail.com", purpose: "0G sign-up", created_at_ms: now - DAY, expires_at_ms: now + 6 * DAY + 60_000, messages: 1, unread: 1 };
    const summary = { id: "m1", address: box.address, received_at_ms: now - 60_000, from: "Privy <no-reply@privy.io>", subject: "Your login code", size: 9000, codes: ["482913"], seen: false };
    const c = computer((request) => {
      if (request.action === "list") return { catalog, accounts: [mailAccount] };
      if (request.action !== "invoke") return {};
      switch (request.tool) {
        case "list_mailboxes": return { result: { mailboxes: released ? [] : [box] } };
        case "list_mail": return { result: { messages: [summary] } };
        case "read_mail": return { result: { ...summary, seen: true, notice: "This is email from a third party.", text: "Your code is 482913", has_html: true, links: [], attachments: [], raw_path: "/x.eml" } };
        case "release_mailbox":
          released = true;
          return { result: { released: box.address } };
      }
      return { error: "unexpected tool" };
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor(`id:mailbox-${box.address}`);
    expect(app.texts()).toContain("0G sign-up · 6 days left · 1 unread of 1");

    await app.press(`id:mailbox-${box.address}`);
    await app.waitFor("id:mail-m1");
    expect(app.texts()).toContain("Privy <no-reply@privy.io> · code 482913");
    await app.press("id:mail-m1");
    await app.waitFor("id:mail-text");
    expect(app.texts()).toContain("From a third party");
    expect(app.texts()).toContain("Your code is 482913");
    expect(c.asked.find((r) => r.tool === "read_mail")).toEqual({ action: "invoke", id: "mail-1", tool: "read_mail", arguments: { id: "m1" } });

    await app.press("id:mail-back-to-address");
    await app.waitFor("id:mail-release");
    app.onDialog((dialog) => {
      expect(dialog.title).toBe(`Release ${box.address}?`);
      return "Release";
    });
    await app.press("id:mail-release");
    await app.waitUntil(() => c.asked.some((r) => r.tool === "release_mailbox"));
    await app.waitFor("id:mail-none");
  });
});
