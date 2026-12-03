// Bug 08aa4be48: Agent Mail, signed out, offered the OAuth "Reconnect" recovery (and read as connected elsewhere) instead
// of its own Sign in. Property: whatever an Agent Mail account's status, scopes and access, its recovery is never an
// OAuth reconnect (the Mail page's own Sign in is the way back); only an unfinished removal may still ask for a retry.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { accountRecovery } from "../../../core/extensions/pluginConnectionsModel";
import type { PluginAccount } from "../../../core/extensions/connections";

const access = fc.option(
  fc.record({
    read: fc.constantFrom("allowed", "partial", "off", "none"), write: fc.constantFrom("allowed", "partial", "off", "none"),
    read_consent: fc.boolean(), write_consent: fc.boolean(), write_upgrade: fc.boolean(), allowed: fc.nat(20),
  }),
  { nil: undefined },
);

const mailAccount: fc.Arbitrary<PluginAccount> = fc.record({
  id: fc.string({ minLength: 1, maxLength: 8 }),
  integration: fc.constant("mail"),
  name: fc.constantFrom("Agent Mail", "Mail"),
  identity: fc.emailAddress(),
  enabled: fc.constant(true),
  credential_removal_pending: fc.boolean(),
  status: fc.constantFrom("connected", "configured", "error", "authorization_required", "disconnected"),
  declined_scopes: fc.option(fc.array(fc.constantFrom("mail.read", "mail.send"), { maxLength: 2 }), { nil: undefined }),
  unavailable: fc.option(fc.constantFrom("offline", "service unreachable"), { nil: undefined }),
  access,
  history: fc.constant([]),
}) as fc.Arbitrary<PluginAccount>;

describe("Agent Mail's recovery", () => {
  test("prop: never an OAuth reconnect", () => {
    fc.assert(fc.property(mailAccount, (account) => {
      const recovery = accountRecovery(account, "Agent Mail");
      expect(recovery?.action === "reconnect").toBe(false);
      if (!account.credential_removal_pending) expect(recovery).toBeNull();
    }));
  });
});
