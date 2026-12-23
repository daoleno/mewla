import { describe, expect, open, test } from "nsh/test";
import { answering } from "../../testing/fixtures";

const HARNESS = "./testing/Harness.tsx";
const DOOR = "POST http://desk.test:9877/friends";

type Op = Record<string, unknown> & { op: string };

function secureStore() {
  const secure = new Map<string, string>();
  return {
    "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
    "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
    "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
  };
}

const methods = {
  github: { method: "github", subject: "octo", name: "octo", added_at_ms: 1 },
  google: { method: "google", name: "Octo Cat", email: "octo@example.com", added_at_ms: 2 },
};

function computer(answer: (op: Op) => unknown) {
  const ops: Op[] = [];
  return {
    ops,
    options: {
      host: { params: { page: { name: "mewla-account" } }, handlers: { ...secureStore(), "app.daemon": () => ({ error: "not used" }) } },
      network: {
        "GET http://desk.test:9877/friends": () => ({ body: { signed_in: true, enabled: false, drafts: [], max_drafts: 5 } }),
        [DOOR]: (request: { body?: string | null }) => {
          const op = JSON.parse(request.body ?? "{}") as Op;
          ops.push(op);
          const reply = answer(op);
          return reply === undefined ? { status: 409, body: { error: "signed_out" } } : { body: reply };
        },
        "GET http://desk.test:9877/auth-check": { status: 503 },
      },
    },
  };
}

describe("Mewla account", () => {
  test("lists the ways to sign in, adds Google through the page and removes it again", async () => {
    let list: Record<string, unknown>[] = [methods.github];
    let polls = 0;
    const c = computer((op) => {
      if (op.op === "account") return { account_id: "a1", login: "octo", methods: list, available: ["google", "github", "email"] };
      if (op.op === "login_start") return { login_id: "L2", user_code: "PQRS-TUVW", verification_uri: "https://mewla.test/device", verification_uri_complete: "https://mewla.test/device?user_code=PQRS-TUVW", interval_seconds: 1, expires_at_ms: Date.now() + 600_000, methods: ["google", "github", "email"] };
      if (op.op === "login_poll") {
        if (++polls < 2) return { status: "pending" };
        list = [methods.github, methods.google];
        return { status: "done", account: "octo" };
      }
      if (op.op === "account_method_remove") {
        list = list.filter((m) => m.method !== op.sign_in_method);
        return { account_id: "a1", login: "octo", methods: list, available: [] };
      }
      return undefined;
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:mewla-account-github");
    expect(app.texts()).toContain("GitHub");
    // The last way has no Remove.
    expect(app.count("id:mewla-account-remove-github")).toBe(0);

    await app.press("id:mewla-account-add");
    await app.waitFor("id:mewla-account-sign-in-code");
    expect(c.ops.find((op) => op.op === "login_start")?.link).toBe(true);
    await app.press("id:mewla-account-sign-in-google");
    expect(app.openedUrls()).toContain("https://mewla.test/device?user_code=PQRS-TUVW&method=google");
    await app.waitFor("id:mewla-account-google", { timeout: 8000 });
    expect(app.texts()).toContain("octo@example.com");

    app.onDialog(() => "Remove");
    await answering(app, () => app.press("id:mewla-account-remove-google"));
    expect(app.dialogs()[0].title).toBe("Remove Google?");
    await app.waitFor("id:mewla-account-add");
    expect(c.ops.find((op) => op.op === "account_method_remove")?.sign_in_method).toBe("google");
    expect(app.count("id:mewla-account-google")).toBe(0);
  });

  test("deletes the account after asking, and keeps it when the computer says no", async () => {
    let refuse = true;
    const c = computer((op) => {
      if (op.op === "account") return { account_id: "a1", login: "octo", methods: [methods.google], available: [], can_delete: true };
      if (op.op === "mewla_account_delete") return refuse ? undefined : { signed_in: false, enabled: false, drafts: [], max_drafts: 5 };
      return undefined;
    });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:mewla-account-delete");
    const asked = () => c.ops.filter((op) => op.op === "mewla_account_delete").length;

    app.onDialog(() => "Cancel");
    await answering(app, () => app.press("id:mewla-account-delete"));
    expect(app.dialogs()[0].title).toBe("Delete Mewla account?");
    // It names the account, by an email of it (its login when it has none), so another computer's is not mistaken for it.
    expect(JSON.stringify(app.dialogs()[0])).toContain("octo@example.com: its ways of signing in");
    expect(asked()).toBe(0);

    app.onDialog(() => "Delete account");
    await answering(app, () => app.press("id:mewla-account-delete"));
    await app.waitFor("id:mewla-account-problem");
    expect(app.texts()).toContain("Not finished. Try again.");
    expect(app.count("id:mewla-account-google")).toBe(1);

    refuse = false;
    await answering(app, () => app.press("id:mewla-account-delete"));
    await app.waitFor("id:mewla-account-deleted");
    expect(asked()).toBe(2);
    expect(app.count("id:mewla-account-google")).toBe(0);
  });

  test("a computer that is not signed in, or too old to say, shows no account", async () => {
    const c = computer(() => undefined);
    const app = await open(HARNESS, c.options);
    await new Promise((resolve) => setTimeout(resolve, 500));
    expect(c.ops.some((op) => op.op === "account")).toBe(true);
    expect(app.count("id:mewla-account")).toBe(0);
  });
});
