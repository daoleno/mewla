import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import type { StoredServer } from "../storedServerContract";
import { FakeSocket, installMemoryPlatform, memoryStore } from "../testing/memoryPlatform";
import { Transport, transportTiming } from "../transport";
import { Chat, chatTiming } from "./chat";
import { createOutbox } from "./outboxRuntime";

const server = { id: "s1", name: "Desk", url: "ws://127.0.0.1:9/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) } as StoredServer;
const target = { targetId: "brain-host", conversationScopeKey: "brain-thread:t1" };
const wait = (ms = 5) => new Promise((resolve) => setTimeout(resolve, ms));
/** Waits until `ready()` holds (a timer-driven step finished), at most 4 s (inside bun's 5 s): a fixed sleep, or a short limit, loses under load. */
const until = async (ready: () => boolean, ms = 4000) => {
  const end = Date.now() + ms;
  while (!ready() && Date.now() < end) await wait(2);
};
const saved = { ...transportTiming };
let sockets: FakeSocket[];

beforeEach(() => {
  sockets = [];
  installMemoryPlatform({
    openSocket: (url, protocols) => {
      const socket = new FakeSocket(url, protocols);
      sockets.push(socket);
      return socket;
    },
  });
  // Quick retries; the silence watchdog (transport.test's to prove) never fires here, as a busy runner's late timers would read as silence.
  Object.assign(transportTiming, { firstRetryMs: 10, maxRetryMs: 40, checkMs: 10, silentLimitMs: 60_000 });
});
afterEach(() => Object.assign(transportTiming, saved));

function sent(socket: FakeSocket, type: string) {
  return socket.sent.map((text) => JSON.parse(text)).filter((frame) => frame.type === type);
}

async function open(storage = memoryStore()) {
  const transport = new Transport(server);
  const outbox = createOutbox(storage, (id) => (id === server.id ? transport : null));
  transport.on("connected", () => outbox.onConnected(server.id));
  transport.on("disconnected", () => outbox.onDisconnected(server.id));
  transport.connect();
  const chat = new Chat({ serverId: server.id, transport, target, outbox });
  // Open every socket being tried (one may be a reconnect of another file's transport, which bun runs in the
  // same process), until the chat's subscribe goes out on one.
  const subscribed = () => sockets.find((s) => s.readyState === 1 && sent(s, "codex_conversation_subscribe").length > 0);
  await until(() => {
    for (const s of sockets) if (s.readyState === 0) s.open();
    return Boolean(subscribed());
  });
  return { transport, outbox, chat, storage, socket: subscribed()! };
}

const event = (id: string, seq: number, kind: string, body: string, extra: object = {}) => ({ id, seq, kind, body, timestamp: new Date(1_700_000_000_000 + seq * 1000).toISOString(), ...extra });

function snapshot(socket: FakeSocket, revision: number, events: object[]) {
  const request_id = sent(socket, "codex_conversation_subscribe").at(-1).request_id;
  socket.receive({ type: "codex_conversation_snapshot", request_id, conversation_id: "c1", revision, generation: "g1", conversation: { available: true, events } });
  return request_id;
}

describe("Chat", () => {
  test("follows the conversation once connected, in Brain's thread scope, and applies revisions", async () => {
    const { chat, socket, transport } = await open();
    const [subscribe] = sent(socket, "codex_conversation_subscribe");
    expect(subscribe).toMatchObject({ target_id: "brain-host", conversation_scope_key: "brain-thread:t1" });
    const request_id = snapshot(socket, 1, [event("u1", 1, "user_message", "hi", { role: "user" })]);
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(["u1"]);
    socket.receive({ type: "codex_conversation_delta", request_id, conversation_id: "c1", revision: 2, base_revision: 1, generation: "g1", upserts: [event("a1", 2, "assistant_message", "Hel", { role: "assistant", partial: true })], deletes: [] });
    socket.receive({ type: "codex_conversation_delta", request_id, conversation_id: "c1", revision: 3, base_revision: 2, generation: "g1", upserts: [event("a1", 2, "assistant_message", "Hello", { role: "assistant" })], deletes: [] });
    expect(chat.current.conversation?.events.map((e) => [e.id, e.body])).toEqual([["u1", "hi"], ["a1", "Hello"]]);
    // Another subscription's frames are not this chat's.
    socket.receive({ type: "codex_conversation_delta", request_id: "other", conversation_id: "c1", revision: 4, base_revision: 3, generation: "g1", upserts: [event("x", 3, "assistant_message", "nope", { role: "assistant" })], deletes: [] });
    expect(chat.current.conversation?.events).toHaveLength(2);
    chat.close();
    expect(sent(socket, "codex_conversation_unsubscribe")).toHaveLength(1);
    transport.close();
  });

  // 0.4.28 gate: 2 of 17 web reloads drew the Session chat ~5 s late and nothing said where the time went. A first
  // snapshot later than chatTiming.slowMs tells the computer's log: the wait to ask, the wait for the answer, how often.
  test("a first snapshot that comes late is reported once, with where the time went; a quick one is not", async () => {
    const before = chatTiming.slowMs;
    try {
      chatTiming.slowMs = 30;
      const slow = await open();
      await wait(40);
      snapshot(slow.socket, 1, [event("u1", 1, "user_message", "hi", { role: "user" })]);
      snapshot(slow.socket, 2, [event("u1", 1, "user_message", "hi", { role: "user" })]);
      const reports = sent(slow.socket, "client_diagnostic").filter((frame) => frame.name === "chat_slow");
      expect(reports).toHaveLength(1);
      expect(reports[0].request_id).toBe("chat-brain-host");
      expect(reports[0].body).toMatch(/^total=\d+ms connect=\d+ms answer=\d+ms asks=1/);
      slow.chat.close();
      slow.transport.close();

      chatTiming.slowMs = 60_000;
      const quick = await open();
      snapshot(quick.socket, 1, [event("u1", 1, "user_message", "hi", { role: "user" })]);
      expect(sent(quick.socket, "client_diagnostic")).toEqual([]);
      quick.chat.close();
      quick.transport.close();
    } finally {
      chatTiming.slowMs = before;
    }
  });

  test("a revision gap asks for the conversation again under a new subscription", async () => {
    const { chat, socket, transport } = await open();
    const first = snapshot(socket, 1, [event("u1", 1, "user_message", "hi", { role: "user" })]);
    socket.receive({ type: "codex_conversation_delta", request_id: first, conversation_id: "c1", revision: 5, base_revision: 4, generation: "g1", upserts: [], deletes: [] });
    const subscribes = sent(socket, "codex_conversation_subscribe");
    expect(subscribes).toHaveLength(2);
    expect(subscribes[1].request_id).not.toBe(first);
    expect(sent(socket, "codex_conversation_unsubscribe").map((f) => f.request_id)).toEqual([first]);
    snapshot(socket, 5, [event("u1", 1, "user_message", "hi", { role: "user" }), event("a1", 2, "assistant_message", "Hello", { role: "assistant" })]);
    expect(chat.current.conversation?.events).toHaveLength(2);
    chat.close();
    transport.close();
  });

  test("subscribes again after a reconnect", async () => {
    const { chat, socket, transport } = await open();
    snapshot(socket, 1, []);
    socket.close(1006, "gone");
    // Open whichever socket the transport is trying now (a slow runner can replace a reconnect with the next one).
    const before = sockets.length;
    const fresh = () => sockets.slice(before);
    await until(() => {
      for (const s of fresh()) if (s.readyState === 0) s.open();
      return fresh().some((s) => sent(s, "codex_conversation_subscribe").length > 0);
    });
    expect(fresh().flatMap((s) => sent(s, "codex_conversation_subscribe"))).toHaveLength(1);
    chat.close();
    transport.close();
  });

  // The owner's phone reconnected 1,201 times in 3 days, and every open chat took its whole thread again each time.
  async function reconnected(socket: FakeSocket) {
    socket.close(1006, "gone");
    const before = sockets.length;
    const fresh = () => sockets.slice(before);
    await until(() => {
      for (const s of fresh()) if (s.readyState === 0) s.open();
      return fresh().some((s) => sent(s, "codex_conversation_subscribe").length > 0);
    });
    return fresh().find((s) => sent(s, "codex_conversation_subscribe").length > 0)!;
  }

  test("back on a socket, a chat asks to go on from the revision it holds, and takes the deltas from there", async () => {
    const { chat, socket, transport } = await open();
    const first = snapshot(socket, 1, [event("u1", 1, "user_message", "hi", { role: "user" })]);
    socket.receive({ type: "codex_conversation_delta", request_id: first, conversation_id: "c1", revision: 2, base_revision: 1, generation: "g1", upserts: [event("a1", 2, "assistant_message", "Hello", { role: "assistant" })], deletes: [] });
    const next = await reconnected(socket);
    const [subscribe] = sent(next, "codex_conversation_subscribe");
    expect(subscribe).toMatchObject({ resume_generation: "g1", resume_revision: 2 });
    next.receive({ type: "codex_conversation_resumed", request_id: subscribe.request_id, revision: 2, generation: "g2" });
    expect(chat.current.awaitingSnapshot).toBe(false);
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(["u1", "a1"]);
    next.receive({ type: "codex_conversation_delta", request_id: subscribe.request_id, conversation_id: "c1", revision: 3, base_revision: 2, generation: "g2", upserts: [event("a2", 3, "assistant_message", "More", { role: "assistant" })], deletes: [] });
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(["u1", "a1", "a2"]);
    // The next reconnect resumes the new stream.
    const third = await reconnected(next);
    expect(sent(third, "codex_conversation_subscribe")[0]).toMatchObject({ resume_generation: "g2", resume_revision: 3 });
    chat.close();
    transport.close();
  });

  test("a resume the computer can't honour gets the snapshot, and what the chat shows stays until it comes", async () => {
    const { chat, socket, transport } = await open();
    snapshot(socket, 4, [event("u1", 1, "user_message", "hi", { role: "user" })]);
    const next = await reconnected(socket);
    expect(sent(next, "codex_conversation_subscribe")[0]).toMatchObject({ resume_generation: "g1", resume_revision: 4 });
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(["u1"]);
    // A delta before any answer is not applied: the chat waits for the snapshot or the resume.
    const request_id = sent(next, "codex_conversation_subscribe")[0].request_id;
    next.receive({ type: "codex_conversation_delta", request_id, conversation_id: "c1", revision: 5, base_revision: 4, generation: "g9", upserts: [event("x", 2, "assistant_message", "no", { role: "assistant" })], deletes: [] });
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(["u1"]);
    snapshot(next, 1, [event("u1", 1, "user_message", "hi", { role: "user" }), event("a1", 2, "assistant_message", "Hello", { role: "assistant" })]);
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(["u1", "a1"]);
    chat.close();
    transport.close();
  });

  test("a chat waiting for its snapshot, or after a revision gap, asks for the whole conversation", async () => {
    const { chat, socket, transport } = await open();
    // No snapshot yet: nothing to resume from.
    const next = await reconnected(socket);
    expect(sent(next, "codex_conversation_subscribe")[0].resume_generation).toBeUndefined();
    const first = snapshot(next, 1, [event("u1", 1, "user_message", "hi", { role: "user" })]);
    next.receive({ type: "codex_conversation_delta", request_id: first, conversation_id: "c1", revision: 5, base_revision: 4, generation: "g1", upserts: [], deletes: [] });
    const resync = sent(next, "codex_conversation_subscribe").at(-1);
    expect(resync.request_id).not.toBe(first);
    expect(resync.resume_generation).toBeUndefined();
    chat.close();
    transport.close();
  });

  test("a connection moved onto a new socket follows again there; a message in flight is neither sent twice nor lost", async () => {
    const { chat, socket, transport } = await open();
    const first = snapshot(socket, 1, [event("u1", 1, "user_message", "hi", { role: "user" })]);
    chat.send("Plan my week");
    await until(() => sent(socket, "send_input").length === 1);
    (transport as unknown as { receive(frame: object): void }).receive({ type: "moved" });
    const subscribes = sent(socket, "codex_conversation_subscribe");
    expect(subscribes).toHaveLength(2);
    expect(subscribes[1].request_id).not.toBe(first);
    // What it shows stays while the new socket's snapshot comes.
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(["u1"]);
    snapshot(socket, 2, [event("u1", 1, "user_message", "hi", { role: "user" })]);
    const [input] = sent(socket, "send_input");
    socket.receive({ type: "input_sent", request_id: input.request_id });
    await wait();
    expect(sent(socket, "send_input")).toHaveLength(1);
    expect(chat.current.pendingUserMessages.map((m) => m.lifecycle)).not.toContain("failed");
    chat.close();
    transport.close();
  });

  test("a send shows at once, goes out through the outbox under one id, and settles on input_sent", async () => {
    const { chat, socket, transport } = await open();
    snapshot(socket, 1, []);
    chat.send("  Plan my week  ");
    expect(chat.current.pendingUserMessages).toHaveLength(1);
    expect(chat.current.pendingUserMessages[0]).toMatchObject({ body: "Plan my week", lifecycle: "pending" });
    await wait();
    const [input] = sent(socket, "send_input");
    expect(input).toMatchObject({ worker_id: "brain-host", conversation_scope_key: "brain-thread:t1" });
    expect(input.request_id).toBe(chat.current.pendingUserMessages[0].dispatchRequestId);
    socket.receive({ type: "input_sent", request_id: input.request_id });
    await wait();
    expect(chat.current.pendingUserMessages.map((m) => m.lifecycle)).toEqual(["pending"]);
    // The provider's echo of the message replaces the row.
    socket.receive({ type: "codex_conversation_delta", request_id: sent(socket, "codex_conversation_subscribe").at(-1).request_id, conversation_id: "c1", revision: 2, base_revision: 1, generation: "g1", upserts: [event("u1", 1, "user_message", "Plan my week", { role: "user" })], deletes: [] });
    expect(chat.current.pendingUserMessages).toHaveLength(0);
    expect(chat.current.conversation?.events.map((e) => e.body)).toEqual(["Plan my week"]);
    chat.close();
    transport.close();
  });

  test("a message sent offline waits, then goes out once the computer is back", async () => {
    const { chat, socket, transport } = await open();
    snapshot(socket, 1, []);
    socket.close(1006, "gone");
    chat.send("while offline");
    await wait();
    expect(chat.current.pendingUserMessages[0]?.lifecycle).toBe("pending");
    // The computer comes back: open whichever socket the transport is trying now (under load a
    // reconnect can be replaced by the next one) until the queued message goes out on one of them.
    const before = sockets.length;
    const fresh = () => sockets.slice(before);
    await until(() => {
      for (const s of fresh()) if (s.readyState === 0) s.open();
      return fresh().some((s) => sent(s, "send_input").length > 0);
    }, 3000);
    const inputs = fresh().flatMap((s) => sent(s, "send_input"));
    expect(inputs).toHaveLength(1);
    expect(inputs[0].text).toBe("while offline");
    chat.close();
    transport.close();
  });

  // Adam 12-09: a message Brain got and answered showed "Not sent · Try again". Its delivery was uncertain (the computer
  // could not prove it), its echo came under the provider's own id and cleared the row, but the queue kept it: 120 s
  // later it turned undeliverable and the next chat over the same queue drew it as Not sent.
  test("an uncertain message whose echo came leaves the queue: the next chat never shows it as Not sent", async () => {
    const storage = memoryStore();
    const first = await open(storage);
    const request_id = snapshot(first.socket, 1, [event("u0", 1, "user_message", "earlier", { role: "user" })]);
    first.chat.send("看提醒");
    await until(() => sent(first.socket, "send_input").length === 1);
    const [input] = sent(first.socket, "send_input");
    first.socket.receive({ type: "input_pending", request_id: input.request_id, code: "input_uncertain", message: "Delivery could not be proven and was not replayed." });
    await wait();
    first.socket.receive({ type: "codex_conversation_delta", request_id, conversation_id: "c1", revision: 2, base_revision: 1, generation: "g1", upserts: [event("echo-1", 2, "user_message", "看提醒", { role: "user" })], deletes: [] });
    expect(first.chat.current.pendingUserMessages).toHaveLength(0);
    expect(first.outbox.get(input.request_id)).toBeUndefined();
    // What the queue keeps is saved after it lets go (a restart comes much later).
    let kept: string | null = "";
    await until(() => (void storage.getItem("mewla:v1:send_outbox").then((value) => (kept = value)), kept === null));
    first.chat.close();
    first.transport.close();
    const again = await open(storage);
    await wait();
    expect(again.chat.current.pendingUserMessages).toHaveLength(0);
    again.chat.close();
    again.transport.close();
  });

  test("a message still waiting keeps its row when the chat opens again on a thread with older messages", async () => {
    const storage = memoryStore({
      "mewla:v1:send_outbox": JSON.stringify([
        { id: "q-waiting", serverId: "s1", workerId: "brain-host", conversationScopeKey: "brain-thread:t1", text: "在吗", createdAt: Date.now(), state: "queued", attempts: 0 },
      ]),
    });
    const { chat, socket, transport, outbox } = await open(storage);
    snapshot(socket, 1, [event("u1", 1, "user_message", "before it", { role: "user" }), event("a1", 2, "assistant_message", "好的", { role: "assistant" })]);
    await wait(20);
    expect(chat.current.pendingUserMessages.map((m) => [m.body, m.lifecycle])).toEqual([["在吗", "pending"]]);
    expect(outbox.get("q-waiting")).toBeDefined();
    chat.close();
    transport.close();
  });

  test("a message left uncertain before this fix is matched to its echo by when it was sent, not left Not sent", async () => {
    const sentAt = 1_700_000_000_000 + 1500;
    const storage = memoryStore({
      "mewla:v1:send_outbox": JSON.stringify([
        { id: "q-uncertain", serverId: "s1", workerId: "brain-host", conversationScopeKey: "brain-thread:t1", text: "看提醒", createdAt: sentAt, state: "undeliverable", attempts: 0, failureCode: "input_uncertain" },
      ]),
    });
    const { chat, socket, transport, outbox } = await open(storage);
    // Its echo (after it was sent) and an older message (before) are both in the thread the chat opens on.
    snapshot(socket, 1, [event("u1", 1, "user_message", "before it", { role: "user" }), event("echo-2", 2, "user_message", "看提醒", { role: "user" }), event("a2", 3, "assistant_message", "好的", { role: "assistant" })]);
    await until(() => chat.current.pendingUserMessages.length === 0);
    expect(chat.current.pendingUserMessages).toHaveLength(0);
    expect(outbox.get("q-uncertain")).toBeUndefined();
    chat.close();
    transport.close();
  });

  // 12-13: Brain's lane was wedged, so the computer answered none of three messages (a long question, "?", a third);
  // the link dropped meanwhile. Each keeps its clock and its one id: the unanswered one goes again under that id on the
  // next socket, the others follow in order once it is answered, nothing is sent again after its input_sent, and
  // Brain's own rows (id = the request id) clear every clock.
  test("three messages behind an unanswered one go once each, in order, under their ids, and their echoes clear every clock", async () => {
    const { chat, socket, transport } = await open();
    snapshot(socket, 1, []);
    const texts = ["问".repeat(120) + " https://example.invalid/archives/C000/p1000000000000001", "?", "再".repeat(36)];
    for (const text of texts) chat.send(text);
    await until(() => sent(socket, "send_input").length === 1);
    await wait(20);
    // One in flight per worker: the computer has not answered the first, so nothing else goes out.
    expect(sent(socket, "send_input").map((input) => input.text)).toEqual([texts[0]]);
    const ids = chat.current.pendingUserMessages.map((m) => m.dispatchRequestId);
    expect(new Set(ids).size).toBe(3);
    expect(chat.current.pendingUserMessages.map((m) => m.lifecycle)).toEqual(["pending", "pending", "pending"]);

    // The link drops with the first unanswered; the next socket gets it again under the same id.
    socket.close(1006, "link_drop");
    const before = sockets.length;
    const fresh = () => sockets.slice(before);
    await until(() => {
      for (const s of fresh()) if (s.readyState === 0) s.open();
      return fresh().some((s) => sent(s, "send_input").length > 0);
    }, 3000);
    const next = fresh().find((s) => sent(s, "send_input").length > 0)!;
    const subscribe = () => sent(next, "codex_conversation_subscribe").at(-1);
    await until(() => Boolean(subscribe()));
    next.receive({ type: "codex_conversation_snapshot", request_id: subscribe().request_id, conversation_id: "c1", revision: 1, generation: "g1", conversation: { available: true, events: [] } });
    // The computer is back: each is answered as it comes, and the next goes out after it.
    for (let index = 0; index < 3; index++) {
      await until(() => sent(next, "send_input").length === index + 1);
      const input = sent(next, "send_input")[index];
      expect([input.request_id, input.text]).toEqual([ids[index], texts[index]]);
      next.receive({ type: "input_sent", request_id: input.request_id });
    }
    await wait(20);
    const onWire = [...sent(socket, "send_input"), ...fresh().flatMap((s) => sent(s, "send_input"))].map((input) => input.request_id);
    expect(onWire).toEqual([ids[0], ids[0], ids[1], ids[2]]);
    // Answered is not shown yet: the clock stays until Brain's own row for that id lands.
    expect(chat.current.pendingUserMessages.map((m) => m.lifecycle)).toEqual(["pending", "pending", "pending"]);
    next.receive({
      type: "codex_conversation_delta", request_id: subscribe().request_id, conversation_id: "c1", revision: 2, base_revision: 1, generation: "g1",
      upserts: ids.map((id, index) => event(id!, index + 1, "user_message", texts[index], { role: "user" })), deletes: [],
    });
    expect(chat.current.pendingUserMessages).toHaveLength(0);
    expect(chat.current.conversation?.events.map((e) => e.id)).toEqual(ids);
    await wait(20);
    expect(fresh().flatMap((s) => sent(s, "send_input"))).toHaveLength(3);
    chat.close();
    transport.close();
  });

  test("a message the computer took and the agent stopped without is not sent, and goes again as a new one", async () => {
    const { chat, socket, transport } = await open();
    snapshot(socket, 1, []);
    chat.send("And the tests?");
    await until(() => sent(socket, "send_input").length === 1);
    chat.notRead(); // Still the queue's to deliver: not its agent's to have missed.
    expect(chat.current.pendingUserMessages.map((m) => m.lifecycle)).toEqual(["pending"]);
    const [first] = sent(socket, "send_input");
    socket.receive({ type: "input_sent", request_id: first.request_id });
    await wait();
    chat.notRead();
    expect(chat.current.pendingUserMessages.map((m) => m.lifecycle)).toEqual(["failed"]);
    chat.actOnFailed(chat.current.pendingUserMessages[0].id, "retry");
    await until(() => sent(socket, "send_input").length === 2);
    const [, again] = sent(socket, "send_input");
    expect(again.text).toBe("And the tests?");
    expect(again.request_id).not.toBe(first.request_id);
    chat.close();
    transport.close();
  });

  test("messages the app queued before it closed come back as rows", async () => {
    const storage = memoryStore({
      "mewla:v1:send_outbox": JSON.stringify([
        { id: "q1", serverId: "s1", workerId: "brain-host", conversationScopeKey: "brain-thread:t1", text: "from before", createdAt: Date.now(), state: "undeliverable", attempts: 4, failureCode: "stale_receipt_invalidated" },
        { id: "q2", serverId: "s1", workerId: "brain-host", conversationScopeKey: "brain-thread:other", text: "another thread", createdAt: Date.now(), state: "undeliverable", attempts: 4 },
      ]),
    });
    const { chat, transport } = await open(storage);
    expect(chat.current.pendingUserMessages.map((m) => [m.body, m.lifecycle])).toEqual([["from before", "failed"]]);
    chat.actOnFailed(chat.current.pendingUserMessages[0].id, "discard");
    expect(chat.current.pendingUserMessages).toHaveLength(0);
    chat.close();
    transport.close();
  });

  // Owner 12-28: a reply to one piece of the thread. Written while the computer is away, each goes out in order with the
  // piece it answers, also after the app was closed; and the bubble shows it before and after the echo.
  test("replies written offline go out in order, each with its own piece and Work", async () => {
    const storage = memoryStore();
    const transport = new Transport(server);
    const offline = createOutbox(storage, () => null);
    const closed = new Chat({ serverId: server.id, transport, target, outbox: offline });
    const about = (id: string, words: string) => ({ messageId: "m1", from: "brain" as const, words, work: { id, title: id } });
    const price = about("w-price", "The new layout is ready."), check = about("w-check", "Shall I put it live tonight?");
    closed.send("Yes, tonight.", [], check.work, check);
    closed.send("Bigger, please.", [], price.work, price);
    closed.send("Which Friday?", [], undefined, { messageId: "m0", from: "brain", words: "Due on Friday" });
    await wait(10);
    closed.close();

    const { chat, socket, transport: back } = await open(storage);
    snapshot(socket, 1, []);
    for (let n = 1; n <= 3; n += 1) {
      await until(() => sent(socket, "send_input").length === n);
      socket.receive({ type: "input_sent", request_id: sent(socket, "send_input")[n - 1].request_id });
    }
    expect(sent(socket, "send_input").map(({ text, work_id, reply_to }) => ({ text, work_id, reply_to }))).toEqual([
      { text: "Yes, tonight.", work_id: "w-check", reply_to: { message_id: "m1", from: "brain", words: "Shall I put it live tonight?" } },
      { text: "Bigger, please.", work_id: "w-price", reply_to: { message_id: "m1", from: "brain", words: "The new layout is ready." } },
      { text: "Which Friday?", work_id: undefined, reply_to: { message_id: "m0", from: "brain", words: "Due on Friday" } },
    ]);
    chat.close();
    transport.close();
    back.close();
  });
});
