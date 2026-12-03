// Bug b0082bff7 (review M1): every visit to the computers introduced each two paired computers to each other, so they
// could start Workers, read files and run commands on one another, without the person ever saying yes.
// Property: the automatic look over the paired computers (run on every probe) never connects two computers nor allows
// a pair, whatever each one lists, answers or fails; only the person's yes (allowPair) does.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { resetComputerTeamForTests, reviewComputers, type ComputerPeer, type TeamDeps } from "../../../core/settings/computerTeam";
import type { StoredServer } from "../../../core/storedServerContract";

const entry = fc.option(
  fc.record({ direction: fc.constantFrom("outbound" as const, "inbound" as const), online: fc.boolean(), allowed: fc.option(fc.boolean(), { nil: undefined }) }),
  { nil: undefined },
);

const world = fc.integer({ min: 2, max: 4 }).chain((count) =>
  fc.record({
    servers: fc.constant(count),
    // What each computer lists of each other one (an entry, or nothing), whether it answers, and whether a connect works.
    lists: fc.array(fc.array(entry, { minLength: count, maxLength: count }), { minLength: count, maxLength: count }),
    answers: fc.array(fc.boolean(), { minLength: count, maxLength: count }),
    reachable: fc.array(fc.boolean(), { minLength: count, maxLength: count }),
    connectWorks: fc.boolean(),
  }),
);

describe("the computers working as one", () => {
  test("prop: the automatic look never joins nor allows a pair", async () => {
    await fc.assert(
      fc.asyncProperty(world, async (w) => {
        resetComputerTeamForTests();
        const servers: StoredServer[] = Array.from({ length: w.servers }, (_, i) => ({
          id: `s${i}`, name: `Computer ${i}`, daemonId: String(i + 1).repeat(64).slice(0, 64), daemonPublicKey: `k${i}`,
          url: w.reachable[i] ? `ws://10.0.0.${i + 1}:9876/ws` : "",
        }));
        const grants: string[] = [];
        const deps = {
          list: async (server: StoredServer): Promise<ComputerPeer[]> => {
            const i = servers.indexOf(server);
            if (!w.answers[i]) throw new Error("offline");
            return servers.flatMap((other, j) => {
              const e = w.lists[i]![j];
              return j === i || !e ? [] : [{ name: other.name, daemon_id: other.daemonId, ...e }];
            });
          },
          connect: async (from: StoredServer, to: StoredServer) => {
            grants.push(`connect ${from.id}->${to.id}`);
            if (!w.connectWorks) throw new Error("refused");
          },
          allow: async (server: StoredServer, other: string) => {
            grants.push(`allow ${server.id}:${other.slice(0, 4)}`);
          },
          now: () => Date.UTC(2026, 11, 1, 19, 0, 0),
        } as TeamDeps;
        await reviewComputers(servers, deps).catch(() => {});
        expect(grants).toEqual([]);
      }),
    );
  });
});
