// Preloaded by every `bun test` run from client/ (bunfig.toml). The test files share one process, and a Transport a test
// leaves connected keeps redialing: its dial lands in whatever fake platform a later file installed, whose test then
// opens a socket that is not its own (CI 12-22: "Daemon is not connected" in session/dshInteractions.test.ts, from
// sessions/store.test.ts). So such a run fails here, naming where each was connected.
import { afterAll } from "bun:test";
import { Transport } from "../transport";

const connected = new Map<Transport, string>();
const { connect, close } = Transport.prototype;

Transport.prototype.connect = function (this: Transport) {
  if (!connected.has(this)) connected.set(this, new Error().stack?.split("\n").filter((line) => line.includes(".test.")).at(-1)?.trim() ?? "?");
  connect.call(this);
};

Transport.prototype.close = function (this: Transport) {
  connected.delete(this);
  close.call(this);
};

afterAll(() => {
  if (!connected.size) return;
  throw new Error(`${connected.size} Transport(s) left connected, close them after their test:\n  ${[...new Set(connected.values())].join("\n  ")}`);
});
