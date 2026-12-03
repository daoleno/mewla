// Bug 5f70626a3: a failed Test connection said "Providers are not available on this daemon." instead of why it failed
// ("connection refused", "HTTP 404"). Property: for a credential write whose connection test failed, the error says the
// computer's reason word for word, with the submitted key never in it (taken out wherever it appears).
import { expect, test } from "bun:test";
import fc from "fast-check";
import { providerErrorFromPayload } from "./errors";

const reasonWord = fc.stringMatching(/^[a-z0-9]{1,10}$/).filter((word) => !/profile|route/.test(word));
const secret = fc.stringMatching(/^[A-Za-z0-9]{12,40}$/).map((key) => `key${key}`);

test("prop: a failed connection test says the computer's reason, never the submitted key", () => {
  fc.assert(
    fc.property(fc.array(reasonWord, { minLength: 1, maxLength: 6 }), secret, fc.nat(6), fc.boolean(), (words, key, at, withKey) => {
      const parts = [...words];
      if (withKey) parts.splice(Math.min(at, parts.length), 0, key);
      const message = parts.join(" ");
      const error = providerErrorFromPayload({ code: "provider_connection_test_failed", message }, { credentialWrite: true, secret: key });
      expect(error.message).not.toContain(key);
      expect(error.message).toBe(message.split(key).join("[redacted]"));
    }),
  );
});
