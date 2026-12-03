// Bug 85433ef87: a Session the daemon named after its own id ("mh-…") was titled by that id in the Sessions list.
// Property: a Session whose name is only its id is never titled by the id (nor shows it); its folder names it instead.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { sessionRowModel } from "../../core/sessions/listRow";
import { initialWorkerState, serverWorkers, workerReducer } from "../../core/sessions/workers";

const worker = (raw: Record<string, unknown>) =>
  serverWorkers(workerReducer(initialWorkerState, { type: "UPSERT_SERVER_WORKERS", serverId: "s", serverName: "Desk", serverUrl: "ws://x", workers: [{ name: "", status: "done", ...raw } as never] }), "s")[0]!;

const hex = fc.stringMatching(/^[0-9a-f]{4,24}$/);
// Folders and users from letters only, so neither can contain the id.
const word = fc.stringMatching(/^[A-Za-z][A-Za-z_]{0,11}$/);

describe("a Session named only by its id", () => {
  test("prop: its row's title never is, nor shows, the id", () => {
    fc.assert(
      fc.property(
        hex,
        word,
        word,
        fc.constantFrom("claude", "codex", "pi", "opencode"),
        fc.constantFrom("done", "idle", "running", "waiting", "error"),
        (digits, user, folder, provider, status) => {
          const id = `mh-${digits}`;
          const row = sessionRowModel(worker({ id, name: id, cwd: `/home/${user}/${folder}`, provider, status }));
          expect(row.title).not.toBe(id);
          expect(row.title.includes(id)).toBe(false);
        },
      ),
    );
  });
});
