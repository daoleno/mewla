// Bug 40b4683a5: a Mewla Relay computer that was off the relay showed "TLS handshake failed … check your certificate
// chain": the relay closes a connection to a computer it does not have, which each platform words as an SSL/TLS/EOF
// error. Property: for a computer paired through the relay, any probe error worded as a closed or reset secure
// connection (and not naming a certificate) is diagnosed as the computer not being on the relay, with the phone's
// own words kept as the raw error.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { StoredServer } from "../storedServerContract";
import { diagnoseConnectionIssue } from "./connectionIssue";

const relayComputer: StoredServer = {
  id: "s1",
  name: "DESKTOP-I57K0FC",
  url: "https://amber-lake-3845.m.mewla.ai",
  daemonId: "a".repeat(64),
  daemonPublicKey: "b".repeat(64),
  transportKind: "link",
  transportPin: "c".repeat(64),
  linkRouteId: "d".repeat(32),
};

const marker = fc.constantFrom("SSL", "ssl", "TLS", "tls", "end of file", "EOF", "secure connection", "Connection reset", "connection closed", "closed");
const filler = fc.stringMatching(/^[a-z :,.-]{0,24}$/).filter((text) => !text.includes("certificate"));

test("prop: a relay computer's closed or reset secure connection is named off the relay, never a TLS setup problem", async () => {
  await fc.assert(
    fc.asyncProperty(filler, marker, filler, fc.constantFrom("TypeError", "Error"), async (before, word, after, name) => {
      const message = `${before}${word}${after}`;
      const error = Object.assign(new Error(message), { name });
      const found = await diagnoseConnectionIssue({ server: relayComputer, socketError: "socket closed" }, { fetch: () => Promise.reject(error), authorization: async () => "Mewla test" });
      expect(found.code).toBe("relay_not_connected");
      expect(found.title).not.toMatch(/TLS|certificate/i);
      expect(found.hint).not.toMatch(/certificate chain|reverse proxy/i);
      expect(found.raw).toBe(message.trim());
    }),
  );
});
