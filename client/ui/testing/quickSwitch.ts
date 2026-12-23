import type { open } from "nsh/test";
import { expoTokenService, pairedTwo, phoneHost, settle } from "./fixtures";

/** Three computers paired, Desk in use: what the quick switch's tests open on. */
export const ID = (letter: string) => letter.repeat(64);
export const three = {
  ...pairedTwo,
  "mewla:v3:servers": JSON.stringify([
    { id: "s1", name: "Desk", url: "ws://127.0.0.1:1/ws", daemonId: ID("a"), daemonPublicKey: ID("b") },
    { id: "s2", name: "Lab", url: "ws://127.0.0.1:2/ws", daemonId: ID("c"), daemonPublicKey: ID("d") },
    { id: "s3", name: "Mini", url: "ws://127.0.0.1:3/ws", daemonId: ID("e"), daemonPublicKey: ID("f") },
  ]),
};
export const view = { computers: [{ daemon_id: ID("c"), name: "Lab", online: true, open_requests: 1 }, { daemon_id: ID("e"), name: "Mini", online: true, open_requests: 0 }], open_requests: 0 };
export const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
export const session = { id: "w1", name: "api", status: "idle", cwd: "/home/me/api", command: "claude", provider: "claude", started_at: 1, updated_at: Date.now() };
export const phone = (daemon: Record<string, unknown> = {}, storage: Record<string, string> = three) => ({
  platform: "android" as const, storage, network: expoTokenService, host: phoneHost({ brain: {}, computers: view, ...daemon }),
});
export type App = Awaited<ReturnType<typeof open>>;
export const ready = async (app: App) => { await app.waitFor("id:home-cat", { timeout: 10_000 }); await settle(app); };
/** The computer in use, as the app keeps it. */
export const here = (app: App) => ({ s1: "Desk", s2: "Lab", s3: "Mini" })[app.storage()["mewla:v1:current_server_id"] as "s1"];
export const on = (app: App, name: string) => app.waitUntil(() => here(app) === name, { timeout: 5_000 });
export const ROW = 52;
