import { expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../../testing/fixtures";

// The browser reopens Mewla for Mac via UrlScheme. Slack belongs to Desk, the selected remote computer.
for (const cold of [false, true]) {
  test(`Slack's return reaches the remote computer when it ${cold ? "launches" : "reopens"} the Mac app`, async () => {
    const flow = {
      id: "lab-flow", integration: "slack", status: "waiting", expires: new Date(Date.now() + 600_000).toISOString(),
      authorization_url: "https://slack.com/oauth/v2/authorize?state=lab-state",
    };
    const callback = "mewla://plugins?state=lab-state&" + (cold ? "error=access_denied" : "code=approved");
    const host = phoneHost({ brain: {} }, {
      "app.pairing": () => ({ daemon_id: "c".repeat(64), daemon_public_key: "d".repeat(64), expires_at: "2099-01-01T00:00:00Z" }),
    });
    host.handlers["secure.set"]({ key: "mewla.plugin.authorization.s1", value: JSON.stringify({ serverId: "s1", flow }) });
    const app = await open("../../FakeDaemonApp.tsx", {
      host, storage: paired, platform: "macos", ...(cold ? { urlScheme: callback } : {}),
    });
    const requests = () => framesOf(app.host.posts(), "connections");
    const find = (action: string) => requests().find((f) => (f.connection_request as { action: string }).action === action);
    await app.waitUntil(() => Boolean(find("connect_status") || find("connect_finish")), { timeout: 10_000 });
    if (find("connect_status")) await app.host.send("app.daemonPush", { type: "connections_result", request_id: find("connect_status")!.request_id, connections: { flow } });
    if (!cold) await app.openWithUrl(callback);
    await app.waitUntil(() => Boolean(find("connect_finish")), { timeout: 10_000 });
    expect(find("connect_finish")!.connection_request).toEqual({ action: "connect_finish", flow_id: flow.id, callback });
    const catalog = [{ id: "slack", name: "Slack", available: true, description: "Channels" }];
    await app.host.send("app.daemonPush", {
      type: "connections_result", request_id: find("list")!.request_id, connections: { catalog, accounts: [] },
    });
    const result = cold
      ? { flow: { ...flow, status: "failed", message: "Access was not granted." } }
      : { flow: { ...flow, status: "connected" }, account: { id: "workspace", integration: "slack", name: "Workspace", status: "connected", enabled: true, history: [] } };
    await app.host.send("app.daemonPush", { type: "connections_result", request_id: find("connect_finish")!.request_id, connections: result });
    await app.waitFor(cold ? "text:Access was not granted." : "text:Slack connected");
  }, 20_000);
}
