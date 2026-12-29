import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { deflateRawSync, inflateRawSync } from "zlib";
import type { StoredServer } from "./storedServerContract";
import { appSubprotocol, ASKS_SUBPROTOCOL, CARDS_SUBPROTOCOL, FRAME_DEFLATE_SUBPROTOCOL, frameSubprotocols, TAILLESS_SUBPROTOCOL } from "./frames";
import type { AppBuild } from "./platform";
import { FakeSocket, installMemoryPlatform } from "./testing/memoryPlatform";
import { Transport, type Frame } from "./transport";
import { AUTH_SUBPROTOCOL_PREFIX } from "./webSocketAuth";

const server = { id: "s1", name: "Desk", url: "ws://127.0.0.1:9/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) } as StoredServer;
const wait = (ms = 5) => new Promise((resolve) => setTimeout(resolve, ms));
let sockets: FakeSocket[];

function platformWith(inflate: boolean, appVersion?: string) {
  sockets = [];
  installMemoryPlatform({
    ...(appVersion ? { appVersion } : {}),
    openSocket: (url, protocols) => {
      const socket = new FakeSocket(url, protocols);
      sockets.push(socket);
      return socket;
    },
    ...(inflate ? { inflateRaw: (data: Uint8Array) => new Uint8Array(inflateRawSync(data)) } : {}),
  });
}

async function connected(): Promise<{ transport: Transport; socket: FakeSocket; heard: Frame[] }> {
  const transport = new Transport(server);
  const heard: Frame[] = [];
  transport.on("brain_snapshot", (frame) => heard.push(frame));
  transport.connect();
  // The socket opens after the auth subprotocol is signed: a busy CI runner took longer than one short wait (main 11-27).
  for (let waited = 0; sockets.length === 0 && waited < 2_000; waited += 5) await wait();
  const socket = sockets.at(-1)!;
  socket.open();
  return { transport, socket, heard };
}

describe("compressed messages", () => {
  beforeEach(() => platformWith(true));
  afterEach(() => platformWith(false));

  test("where the platform inflates, the connection offers mewla.frames.deflate-raw, mewla.sessions.tailless, mewla.ui.cards and mewla.asks after its auth subprotocol", async () => {
    const { transport, socket } = await connected();
    expect(socket.protocols).toHaveLength(5);
    expect(socket.protocols[0].startsWith(AUTH_SUBPROTOCOL_PREFIX)).toBe(true);
    expect(socket.protocols.slice(1)).toEqual([FRAME_DEFLATE_SUBPROTOCOL, TAILLESS_SUBPROTOCOL, CARDS_SUBPROTOCOL, ASKS_SUBPROTOCOL]);
    transport.close();
  });

  test("a binary message is the JSON message inflated, as bytes or as an ArrayBuffer; text still reads as text", async () => {
    const { transport, socket, heard } = await connected();
    const big = { type: "brain_snapshot", brain: { note: "a long line\n".repeat(500) } };
    const deflated = new Uint8Array(deflateRawSync(Buffer.from(JSON.stringify(big))));
    socket.onmessage?.({ data: deflated });
    socket.onmessage?.({ data: deflated.buffer.slice(deflated.byteOffset, deflated.byteOffset + deflated.byteLength) });
    socket.onmessage?.({ data: JSON.stringify({ type: "brain_snapshot", brain: { note: "short" } }) });
    expect(heard.map((frame) => (frame.brain as { note: string }).note)).toEqual([big.brain.note, big.brain.note, "short"]);
    transport.close();
  });
});

describe("without an inflater", () => {
  beforeEach(() => platformWith(false));

  test("only mewla.sessions.tailless, mewla.ui.cards and mewla.asks are offered beyond the auth subprotocol, and a stray binary message is dropped", async () => {
    const { transport, socket, heard } = await connected();
    expect(socket.protocols.slice(1)).toEqual([TAILLESS_SUBPROTOCOL, CARDS_SUBPROTOCOL, ASKS_SUBPROTOCOL]);
    socket.onmessage?.({ data: new Uint8Array(deflateRawSync(Buffer.from(JSON.stringify({ type: "brain_snapshot", brain: {} })))) });
    socket.onmessage?.({ data: JSON.stringify({ type: "brain_snapshot", brain: { note: "text" } }) });
    expect(heard).toHaveLength(1);
    expect(transport.state).toBe("connected");
    transport.close();
  });
});

describe("which app this is", () => {
  afterEach(() => platformWith(false));

  test("the connection names the app's platform and version last, for `mewla devices list`", async () => {
    platformWith(true, "0.4.6");
    const { transport, socket } = await connected();
    expect(socket.protocols.slice(1)).toEqual([FRAME_DEFLATE_SUBPROTOCOL, TAILLESS_SUBPROTOCOL, CARDS_SUBPROTOCOL, ASKS_SUBPROTOCOL, "mewla.app.test.0.4.6"]);
    transport.close();
  });

  test("the build is said beside the version, never in it: its channel and the kinds of phone data it has", () => {
    const said = (build: AppBuild) => {
      installMemoryPlatform({ appVersion: "0.5.34", appBuild: () => build });
      return frameSubprotocols().slice(3);
    };
    expect(said({ channel: "play", phoneKinds: [] })).toEqual(["mewla.app.test.0.5.34", "mewla.channel.play", "mewla.phone-data.none"]);
    expect(said({ channel: "github", phoneKinds: ["sms", "call_log"] })).toEqual(["mewla.app.test.0.5.34", "mewla.channel.github", "mewla.phone-data.sms.call_log"]);
    expect(said({ channel: "testflight" })).toEqual(["mewla.app.test.0.5.34", "mewla.channel.testflight"]);
    expect(said({})).toEqual(["mewla.app.test.0.5.34"]);
  });

  test("a version a subprotocol cannot carry is not offered", () => {
    platformWith(false, "0.4.6 (debug)");
    expect(appSubprotocol()).toBeNull();
    platformWith(false);
    expect(appSubprotocol()).toBeNull();
  });
});
