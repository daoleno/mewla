import { expect, test } from "bun:test";
import fc from "fast-check";
import type { ConnectFlow } from "./connections";
import { ConnectionsFlow } from "./connectionsFlow";
import { pendingConnectionKey } from "./pluginOnboarding";

// Bug 9c4ba8dea: a sign-in's return checked its expiry against the wall
// clock, not the flow's own clock, so a fixed expiry failed once real time
// passed it. Property: whatever the wall clock reads, the return link is
// finished exactly when the flow's clock is before the sign-in's expiry.
test("prop: a sign-in's return expires by the flow's clock, never the wall clock", async () => {
  const base = Date.UTC(2026, 0, 1);
  const day = 86_400_000;
  await fc.assert(
    fc.asyncProperty(
      fc.integer({ min: 0, max: 365 * day }),
      fc.integer({ min: -3 * day, max: 3 * day }),
      fc.integer({ min: -400 * day, max: 400 * day }),
      async (flowAt, untilExpiry, wallOffset) => {
        const now = base + flowAt;
        const flow: ConnectFlow = {
          id: "f1",
          integration: "notion",
          status: "waiting",
          authorization_url: "https://notion.example/authorize?state=abc123",
          expires: new Date(now + untilExpiry).toISOString(),
        };
        const stored = new Map([[pendingConnectionKey("server"), JSON.stringify({ serverId: "server", flow })]]);
        const finished: string[] = [];
        const realNow = Date.now;
        Date.now = () => now + wallOffset;
        try {
          const subject = new ConnectionsFlow({
            serverId: "server",
            request: async (request) => {
              if (request.action === "connect_finish") finished.push(request.flow_id);
              return { flow: { ...flow, status: "connected" } };
            },
            store: {
              get: async (key) => stored.get(key) ?? null,
              set: async (key, value) => void stored.set(key, value),
              remove: async (key) => void stored.delete(key),
            },
            openUrl: () => {},
            copy: () => {},
            now: () => now,
            every: () => () => {},
            active: () => true,
          });
          await subject.restore("mewla://plugins?state=abc123&code=good");
          await Bun.sleep(0);
        } finally {
          Date.now = realNow;
        }
        expect(finished.length).toBe(untilExpiry > 0 ? 1 : 0);
      },
    ),
  );
});
