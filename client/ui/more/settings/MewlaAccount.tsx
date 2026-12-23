import { cleanup, effect, signal, untracked, View } from "nsh";
import { deleteMewlaAccount, getMewlaAccount, pollComputerSignIn, removeAccountMethod, startAddMethod, type AccountMethod, type LoginStart, type MewlaAccount } from "../../../core/friends/requests";
import { signInComputer } from "../../../core/friends/signIn";
import { METHOD_NAMES } from "../../../core/friends/signInMethods";
import type { StoredServer } from "../../../core/storedServerContract";
import { confirmDestructive, Notice, PillButton, Row, Section } from "../../kit/kit";
import { tile, type Lead } from "../../kit/RowTile";
import { SignInPanel } from "../friends/SignInPanel";
import { refreshFriends } from "../friends/state";

function lead(method: string): Lead {
  if (method === "google" || method === "github" || method === "apple") return { kind: "mark", mark: method };
  return tile(method === "email" ? "at" : "person");
}

function detail(method: AccountMethod): string {
  if (method.method === "github" || method.method === "dev") return method.name || method.subject || "";
  return method.email || method.name || "";
}

/** What the account is called where the person must not mistake it for another: an email of it, else its login. */
function accountName(account: MewlaAccount): string {
  return account.methods.map((method) => method.email).find(Boolean) ?? account.login;
}

function message(reason: unknown): string {
  return reason instanceof Error && reason.message ? reason.message : "Try again";
}

/**
 * The current computer's Mewla account: each way it signs in (Google, Apple, GitHub, email), Remove on each while
 * there are two or more, Add a way to sign in, which signs in once more with the new way, and Delete Mewla account. Shown only for a
 * signed-in computer that can tell (an older one cannot: the section stays away).
 */
export function MewlaAccountSection(props: { server: StoredServer }) {
  const account = signal<MewlaAccount | null>(null);
  const adding = signal<LoginStart | null>(null);
  const working = signal("");
  const problem = signal("");
  const deleted = signal(false);
  let alive = true;
  let turn = 0;
  cleanup(() => {
    alive = false;
    turn++;
  });

  const load = async () => {
    try {
      const next = await getMewlaAccount(props.server);
      if (alive) account.set(next);
    } catch {
      if (alive) account.set(null);
    }
  };
  effect(() => {
    void props.server.id;
    untracked(() => void load());
  });

  const add = async () => {
    if (untracked(working)) return;
    const mine = ++turn;
    const live = () => alive && turn === mine;
    working.set("add");
    problem.set("");
    try {
      const done = await signInComputer({
        start: () => startAddMethod(props.server),
        poll: (id) => pollComputerSignIn(props.server, id),
        now: () => Date.now(),
        wait: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
        show: (start) => live() && adding.set(start),
        current: live,
      });
      if (done && live()) await load();
    } catch (reason) {
      if (live()) problem.set(message(reason));
    } finally {
      if (live()) working.set("");
    }
  };
  const cancel = () => {
    turn++;
    adding.set(null);
    working.set("");
  };
  const remove = async (method: AccountMethod) => {
    const name = METHOD_NAMES[method.method] ?? method.method;
    if (!(await confirmDestructive(`Remove ${name}?`, `You won't be able to sign in to this Mewla account with ${detail(method) || name}.`, "Remove"))) return;
    working.set(`remove:${method.method}:${method.subject ?? ""}`);
    problem.set("");
    try {
      const next = await removeAccountMethod(props.server, method);
      if (alive) account.set(next);
    } catch (reason) {
      if (alive) problem.set(message(reason));
    } finally {
      if (alive) working.set("");
    }
  };

  const destroy = async () => {
    const current = untracked(account);
    if (!current) return;
    if (!(await confirmDestructive("Delete Mewla account?", `${accountName(current)}: its ways of signing in, its Friends posts and its computers’ Mewla addresses are deleted. This can’t be undone.`, "Delete account"))) return;
    cancel();
    working.set("delete");
    problem.set("");
    try {
      await deleteMewlaAccount(props.server);
      if (!alive) return;
      deleted.set(true);
      account.set(null);
      void refreshFriends();
    } catch {
      // A later step can fail after an earlier one deleted something (Friends first): never say nothing happened.
      if (alive) problem.set("Not finished. Try again.");
      void refreshFriends();
    } finally {
      if (alive) working.set("");
    }
  };

  return (
    <>
    <If when={deleted()}><Section title="Mewla account"><Row testID="mewla-account-deleted" title="Account deleted" /></Section></If>
    <If when={account()}>{(a) => (
      <Section title="Mewla account" testID="mewla-account">
        <Each of={a().methods} key={(m: AccountMethod) => `${m.method}:${m.subject ?? m.email ?? ""}`}>{(m: () => AccountMethod) => (
          <Row
            testID={`mewla-account-${m().method}`}
            lead={lead(m().method)}
            title={METHOD_NAMES[m().method] ?? m().method}
            subtitle={detail(m()) || undefined}
            trailing={<If when={a().methods.length > 1}>
              <PillButton small title="Remove" testID={`mewla-account-remove-${m().method}`} busy={working() === `remove:${m().method}:${m().subject ?? ""}`} disabled={Boolean(working())} onPress={() => void remove(m())} />
            </If>}
          />
        )}</Each>
        <If when={adding()} else={<Row testID="mewla-account-add" lead={tile("add")} title="Add a way to sign in" disabled={Boolean(working())} onPress={() => void add()} />}>
          {(start) => <SignInPanel start={start()} onCancel={cancel} testID="mewla-account-sign-in" />}
        </If>
        <If when={a().can_delete}><Row testID="mewla-account-delete" title="Delete Mewla account" destructive disabled={Boolean(working())} onPress={() => void destroy()} /></If>
        <If when={problem()}>{(text) => <View class="px-4 pb-3"><Notice testID="mewla-account-problem" tone="failed" title={text()} /></View>}</If>
      </Section>
    )}</If>
    </>
  );
}
