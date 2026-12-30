import { describe, expect, test } from "bun:test";

// The viewer page's video runtime (client/ui/more/screen/runtime/video.js), driven with a fake
// RTCPeerConnection: what the person types before the input channel opens is sent, in order,
// once it does.

class FakeChannel {
  readyState = "connecting";
  binaryType = "blob";
  onopen: (() => void) | null = null;
  sent: Uint8Array[] = [];
  constructor(readonly label: string) {}
  send(data: Uint8Array) {
    if (this.readyState !== "open") throw new Error("not open");
    this.sent.push(data);
  }
  open() {
    this.readyState = "open";
    this.onopen?.();
  }
}

class FakePeer {
  static last: FakePeer;
  ondatachannel: ((event: { channel: FakeChannel }) => void) | null = null;
  ontrack = null;
  onicecandidate = null;
  onconnectionstatechange = null;
  constructor() {
    FakePeer.last = this;
  }
  close() {}
}

const fakeDoc = {
  createElement: () => ({ setAttribute() {}, remove() {}, play: () => Promise.resolve(), addEventListener() {} }),
};

describe("video runtime", () => {
  test("keys and a paste from before the input channel opened are sent, in order, when it does", async () => {
    (globalThis as Record<string, unknown>).RTCPeerConnection = class extends FakePeer {
      setRemoteDescription() { return new Promise(() => {}); }
    };
    const { createVideoPicture } = await import("../../ui/more/screen/runtime/video.js");
    const picture = createVideoPicture(fakeDoc, { signal() {}, failed() {} });
    // A computer that takes no clipboard (an older one): the caller types the text instead.
    expect(picture.clipboard({ text: "hi" })).toBe(false);
    void picture.signal({ type: "rtc", sdp_type: "offer", sdp: "", clipboard: true });
    picture.key(0x61, true);
    picture.key(0x61, false);
    expect(picture.clipboard({ text: "hi" })).toBe(true);
    const input = new FakeChannel("input");
    FakePeer.last.ondatachannel?.({ channel: input });
    expect(input.sent).toHaveLength(0);
    input.open();
    const kinds = input.sent.map((m) => m[4]);
    const seqs = input.sent.map((m) => new DataView(m.buffer).getUint32(0));
    // The first 248 says this device reads the clipboard messages.
    expect(kinds).toEqual([248, 4, 4, 248]);
    expect(seqs).toEqual([1, 2, 3, 4]);
    picture.key(0x62, true);
    expect(input.sent).toHaveLength(5);
    picture.close();
  });
});

describe("press stamps", () => {
  test("a press carries this device's time where the offer says stamps, never otherwise", async () => {
    (globalThis as Record<string, unknown>).RTCPeerConnection = class extends FakePeer {
      setRemoteDescription() { return Promise.resolve(); }
      createAnswer() { return Promise.resolve({ type: "answer", sdp: "" }); }
      setLocalDescription() { return Promise.resolve(); }
      getConfiguration() { return {}; }
      setConfiguration() {}
      addIceCandidate() { return Promise.resolve(); }
      get localDescription() { return { type: "answer", sdp: "" }; }
    };
    const { createVideoPicture } = await import("../../ui/more/screen/runtime/video.js");
    const run = async (offer: Record<string, unknown>) => {
      const picture = createVideoPicture(fakeDoc, { signal() {}, failed() {} });
      await picture.signal({ type: "rtc", sdp_type: "offer", sdp: "", ...offer });
      const input = new FakeChannel("input");
      FakePeer.last.ondatachannel?.({ channel: input });
      input.open();
      picture.sendPointer(10, 20, 1);
      picture.sendPointer(10, 20, 0);
      picture.close();
      return input.sent.map((m) => m[4]);
    };
    expect(await run({ stamps: true })).toEqual([249, 5, 5]);
    expect(await run({})).toEqual([5, 5]);
  });
});

test("a queued primary press starts timing at send, ignoring repeats and frames already received", async () => {
  (globalThis as Record<string, unknown>).RTCPeerConnection = FakePeer;
  const { createVideoPicture } = await import("../../ui/more/screen/runtime/video.js");
  let frame!: (now: number, metadata?: { receiveTime: number }) => void;
  let changed = 0;
  let reads = 0;
  const video = {
    ...fakeDoc.createElement(), readyState: 2,
    requestVideoFrameCallback(callback: typeof frame) { frame = callback; },
  };
  const canvas = { getContext: () => ({
    drawImage() {},
    getImageData() {
      reads++;
      return { data: new Uint8ClampedArray(48 * 32 * 4).fill(100, 0, changed * 4) };
    },
  }) };
  const times: [string, number][] = [];
  const picture = createVideoPicture({ createElement: (tag: string) => tag === "video" ? video : canvas }, {
    frame() {}, timing: (key: string, ms: number) => times.push([key, ms]),
  });
  const input = new FakeChannel("input");
  FakePeer.last.ondatachannel?.({ channel: input });
  picture.sendPointer(12, 36, 8); // wheel
  picture.sendPointer(12, 36, 0);
  picture.sendPointer(12, 36, 1);
  picture.sendPointer(12, 36, 0);
  expect(times).toEqual([]);
  input.open();
  await Promise.resolve();
  const sent = performance.now();
  expect(times.map(([key]) => key)).toEqual(["tap"]);
  frame(sent + 5); // unchanged
  changed = 5;
  frame(sent + 10, { receiveTime: 0 }); // in flight before the press
  expect(times).toHaveLength(1);
  frame(sent + 40);
  frame(sent + 55);
  changed = 600;
  frame(sent + 220);
  const done = reads;
  picture.sendPointer(12, 36, 1);
  await Promise.resolve();
  frame(sent + 300);
  expect(reads).toBe(done);
  expect(times.map(([key]) => key)).toEqual(["tap", "change", "redraw"]);
  expect(times[2]![1] - times[1]![1]).toBeCloseTo(180, 3);
  picture.close();
});
