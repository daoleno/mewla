// What a Session on the computer did, shown where the person looks: an outside agent a Session approved and one it
// removed, and a computer a Session said yes to, for client/scripts/shots/agent-trail.js (with --entry). Never bundled:
// App.tsx is the app's entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import type { StoredServer } from "../../core/servers";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario, storage } from "./scenario";

const stored = JSON.parse(storage["mewla:v3:servers"]) as StoredServer[];
const studio = stored.find((server) => server.name === "studio")!;
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const by = { session: "mh-3f9a", name: "Mac screenshots" };

const daemon = new FakeDaemon(scenario());
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const fetchBase = platform().fetch;
installPlatform({
  ...platform(),
  openSocket: () => daemon.open(),
  fetch: (input: string, init?: RequestInit) => {
    const path = new URL(input).pathname;
    if (path === "/computers") return Promise.resolve(json({ computers: [{ name: "studio", daemon_id: studio.daemonId, direction: "outbound", online: true, allowed: true, allowed_by: by, allowed_at: ago(6) }] }));
    if (path === "/agents") {
      return Promise.resolve(json({
        pending: [],
        agents: [
          { id: "a1", name: "claude-code", approved_at: ago(7), last_used_at: ago(1), by },
          { id: "a2", name: "codex-mcp-client", approved_at: ago(60 * 24 * 9), last_used_at: ago(90) },
        ],
        revoked: [{ id: "a3", name: "claude-code", revoked_at: ago(3), by }],
      }));
    }
    return fetchBase(input, init);
  },
});
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
