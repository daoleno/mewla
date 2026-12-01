import { describe, expect, test } from "bun:test";
import type { ConnectionRequest, ConnectionResponse } from "./connections";
import { listMailboxes, mailboxSubtitle, mailboxTerm, mailSubtitle, mailTrouble, needsSignIn, readMail, turnOnMail, unreadMail } from "./mail";

const DAY = 86_400_000;
const NOW = 1_000 * DAY;

describe("turning Mail on", () => {
  test("one tap adds the account when the computer is signed in", async () => {
    const sent: ConnectionRequest[] = [];
    const id = await turnOnMail({
      request: async (request) => {
        sent.push(request);
        return { account: { id: "mail-1" } } as ConnectionResponse;
      },
      signIn: async () => {
        throw new Error("no sign-in expected");
      },
    });
    expect(id).toBe("mail-1");
    expect(sent).toEqual([{ action: "add", input: { integration: "mail" } }]);
  });

  test("a computer not signed in signs in first, then adds", async () => {
    let signedIn = false;
    let signIns = 0;
    const id = await turnOnMail({
      request: async () => {
        if (!signedIn) throw new Error("mail_signin_required: sign this computer in to your Mewla account first");
        return { account: { id: "mail-2" } } as ConnectionResponse;
      },
      signIn: async () => {
        signIns++;
        signedIn = true;
        return true;
      },
    });
    expect(id).toBe("mail-2");
    expect(signIns).toBe(1);
  });

  test("a cancelled sign-in leaves Mail off; other failures are shown", async () => {
    const refused = async () => {
      throw new Error("mail_signin_required: …");
    };
    expect(await turnOnMail({ request: refused, signIn: async () => false })).toBeNull();
    await expect(turnOnMail({ request: async () => { throw new Error("Mail is not available on this computer"); }, signIn: async () => true })).rejects.toThrow("not available");
    expect(needsSignIn(new Error("mail_signin_required: x"))).toBe(true);
    expect(needsSignIn(new Error("plugin account is disabled"))).toBe(false);
  });
});

describe("reading mail through the Extension's tools", () => {
  test("tools are invoked on the Mail account and their JSON is read", async () => {
    const sent: ConnectionRequest[] = [];
    const request = async (r: ConnectionRequest) => {
      sent.push(r);
      if (r.tool === "list_mailboxes") return { result: { mailboxes: [{ address: "a-b@mewlamail.com", messages: 1, unread: 1, created_at_ms: 0, expires_at_ms: NOW }] } } as ConnectionResponse;
      return { result: JSON.stringify({ id: "m1", from: "x@y.test", subject: "Code", text: "123456", notice: "third party" }) } as ConnectionResponse;
    };
    const boxes = await listMailboxes(request, "acct");
    expect(boxes.mailboxes[0]!.address).toBe("a-b@mewlamail.com");
    expect(boxes.status).toEqual({});
    const message = await readMail(request, "acct", "m1");
    expect(message.subject).toBe("Code");
    expect(sent[1]).toEqual({ action: "invoke", id: "acct", tool: "read_mail", arguments: { id: "m1" } });
  });
});

describe("words on the page", () => {
  test("a mailbox's term", () => {
    expect(mailboxTerm({ expires_at_ms: NOW + 3 * DAY + 5 }, NOW)).toBe("3 days left");
    expect(mailboxTerm({ expires_at_ms: NOW + DAY + 5 }, NOW)).toBe("1 day left");
    expect(mailboxTerm({ expires_at_ms: NOW + 7 * DAY - 60_000 }, NOW)).toBe("7 days left");
    expect(mailboxTerm({ expires_at_ms: NOW + 3_600_000 }, NOW)).toBe("Closes today");
    expect(mailboxTerm({ expires_at_ms: NOW - 1 }, NOW)).toBe("Closed");
    expect(mailboxTerm({ expires_at_ms: NOW + DAY * 9, released_at_ms: NOW }, NOW)).toBe("Released");
  });

  test("rows say what a mailbox is for and what came", () => {
    const box = { address: "s@mewlamail.com", purpose: "0G sign-up", created_at_ms: 0, expires_at_ms: NOW + 7 * DAY, messages: 2, unread: 1 };
    expect(mailboxSubtitle(box, NOW)).toBe("0G sign-up · 7 days left · 1 unread of 2");
    expect(mailboxSubtitle({ ...box, purpose: "", messages: 0, unread: 0 }, NOW)).toBe("No purpose given · 7 days left");
    expect(mailSubtitle({ id: "1", address: "a", received_at_ms: 0, from: "Privy <no-reply@privy.io>", subject: "s", size: 1, codes: ["482913"], seen: false })).toBe("Privy <no-reply@privy.io> · code 482913");
  });
});

describe("what stands between Agent Mail and new mail", () => {
  test("signed out first (one action), then out of reach (it keeps trying), else nothing", () => {
    expect(mailTrouble({ signed_out: true, last_error: "not signed in" })).toBe("signed_out");
    expect(mailTrouble({ last_error: "connection refused" })).toBe("unreachable");
    expect(mailTrouble({ fetching: true, last_ok_at_ms: 1 })).toBeNull();
  });

  test("a computer the service no longer knows signs in first, then turns on again", async () => {
    const steps: string[] = [];
    const id = await turnOnMail(
      {
        request: async (r) => (steps.push(r.action), { account: { id: "acct" } }) as ConnectionResponse,
        signIn: async () => (steps.push("sign-in"), true),
      },
      true,
    );
    expect([id, steps]).toEqual(["acct", ["sign-in", "add"]]);
  });
});

describe("mail coming in", () => {
  const box = (unread: number, released?: number) => ({ address: "a@mewlamail.com", created_at_ms: 0, expires_at_ms: 1, messages: unread + 1, unread, released_at_ms: released });
  test("unread adds up across open addresses; a released one does not count", () => {
    expect(unreadMail(null)).toBe(0);
    expect(unreadMail({ mailboxes: [box(1), box(2), box(4, 10)], status: {} })).toBe(3);
  });
});
