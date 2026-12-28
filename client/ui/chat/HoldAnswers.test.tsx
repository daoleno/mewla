import { expect, open, test } from "nsh/test";
import { answering, framesOf, paired, phoneHost } from "../testing/fixtures";
const APP = "../FakeDaemonApp.tsx";
const at = (s: number) => new Date(Date.now() - 600_000 + s * 1000).toISOString();
const row = (id: string, seq: number, role: "user" | "assistant", body: string) => ({ id, seq, timestamp: at(seq), kind: `${role}_message`, role, body });
test("on a Mac one selection runs across the pieces of a reply, and Copy takes all of it", async () => {
  const app = await open(APP, { platform: "macos", width: 1280, height: 844, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, takes_emoji: true },
    conversations: { "brain-host": [row("m1", 2, "assistant", "Alpha one is the first paragraph.\n\nBravo two is the second paragraph.\n\nCharlie three is the third paragraph.")] } }) });
  await app.waitFor("text:/Charlie three/", { timeout: 10_000 });
  await app.wait(500);
  await app.drag("text:/Alpha one/", { x: 30, y: 60 });
  await app.wait(200);
  await app.keyboard.press("Meta+c");
  await app.wait(200);
  expect(await app.clipboard()).toContain("Bravo two is the second paragraph.\n\nCharlie three");
  await app.rightClick("text:/Bravo two/");
  await app.wait(500);
  await app.waitFor("id:hold-copy");
  await app.press("id:hold-copy"); await app.wait(300);
  expect(await app.clipboard()).toContain("Bravo two is the second paragraph.\n\nCharlie three");
}, 40_000);

test("a right click on another piece than the selected words is about that piece", async () => {
  const app = await open(APP, { platform: "macos", width: 1280, height: 844, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, takes_emoji: true },
    conversations: { "brain-host": [row("m1", 2, "assistant", "[Pricing page](mewla://brain/work/w-price)\n\nThe new layout is ready.\n\nIt has two columns now.\n\n[Checkout](mewla://brain/work/w-check)\n\nShall I put it live tonight?")] } }) });
  await app.waitFor("text:/live tonight/", { timeout: 10_000 });
  await app.wait(500);
  await app.drag("text:/new layout/", { x: 40, y: 34 });
  await app.wait(200);
  await app.keyboard.press("Meta+c");
  await app.wait(200);
  expect(await app.clipboard()).toContain("two columns");
  await app.rightClick("text:/live tonight/");
  await app.waitFor("id:hold-reply");
  expect(app.shows("id:hold-emoji")).toBe(true);
  await app.press("id:hold-reply");
  await app.waitFor("id:composer-quote");
  await app.type("id:composer", "Yes");
  await app.press("id:send");
  await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1);
  const [message] = framesOf(app.host.posts(), "send_input") as unknown as Record<string, any>[];
  expect(message!.work_id).toBe("w-check");
  expect(message!.reply_to.words).toBe("Shall I put it live tonight?");
}, 40_000);

// The headless Mac selects whole paragraphs, from the one after where the drag began.
test("words selected over two Works' parts are copied as they are, and a reply is about the part under the pointer", async () => {
  const app = await open(APP, { platform: "macos", width: 1280, height: 844, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, takes_emoji: true },
    conversations: { "brain-host": [row("m1", 2, "assistant", `Both moved.\n\n${TWO}`)] } }) });
  await app.waitFor("text:/live tonight/", { timeout: 10_000 });
  await app.wait(500);
  await app.drag("text:/Both moved/", { x: 40, y: 240 });
  await app.wait(200);
  await app.rightClick("text:/live tonight/");
  await app.waitFor("id:hold-copy");
  await app.press("id:hold-copy");
  await app.wait(300);
  expect(await app.clipboard()).toContain("The new layout is ready.\n\nShall I put it live tonight?");
  await app.rightClick("text:/live tonight/");
  await app.press("id:hold-reply");
  await app.waitFor("id:composer-quote");
  await app.type("id:composer", "Yes");
  await app.press("id:send");
  await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1);
  const [message] = framesOf(app.host.posts(), "send_input") as unknown as Record<string, any>[];
  expect(message!.work_id).toBe("w-check");
  expect(message!.reply_to.words).toBe("Shall I put it live tonight?");
  expect(message!.reply_to.text).toBe("Shall I put it live tonight?");
}, 40_000);

test("words selected in one part are what a reply from its own menu quotes", async () => {
  const app = await open(APP, { platform: "macos", width: 1280, height: 844, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, takes_emoji: true },
    conversations: { "brain-host": [row("m1", 2, "assistant", "[Checkout](mewla://brain/work/w-check)\n\nThe fix is written.\n\nShall I put it live tonight?\n\nIts tests pass.")] } }) });
  await app.waitFor("text:/live tonight/", { timeout: 10_000 });
  await app.wait(500);
  await app.drag("text:/fix is written/", { x: 40, y: 34 });
  await app.wait(200);
  await app.rightClick("text:/tests pass/");
  await app.waitFor("id:hold-reply");
  expect(app.shows("id:hold-emoji")).toBe(false);
  await app.press("id:hold-reply");
  await app.waitFor("id:composer-quote");
  await app.type("id:composer", "Yes");
  await app.press("id:send");
  await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1);
  const [message] = framesOf(app.host.posts(), "send_input") as unknown as Record<string, any>[];
  expect(message!.work_id).toBe("w-check");
  expect(message!.reply_to.words).toBe("Shall I put it live tonight?");
}, 40_000);

test("a right click still has the whole message", async () => {
  const app = await open(APP, { platform: "macos", width: 1280, height: 844, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, takes_emoji: true },
    conversations: { "brain-host": [row("m1", 2, "assistant", "Alpha one.\n\nBravo two."), row("u1", 3, "user", "Thanks.")] } }) });
  await app.waitFor("text:/Bravo two/", { timeout: 10_000 });
  await app.rightClick("text:/Bravo two/");
  await app.waitFor("id:hold-copy-message");
  expect(app.shows("id:hold-select")).toBe(false);
  await app.press("id:hold-copy-message");
  await app.wait(300);
  expect(await app.clipboard()).toBe("Alpha one.\n\nBravo two.");
  // A message in one piece: Copy is the whole of it.
  await app.rightClick("text:Thanks.");
  await app.waitFor("id:hold-copy");
  expect(app.shows("id:hold-copy-message")).toBe(false);
}, 40_000);

const TWO = "[Pricing page](mewla://brain/work/w-price)\n\nThe new layout is ready.\n\n[Checkout](mewla://brain/work/w-check)\n\nShall I put it live tonight?";
const phone = async (body: string, brain: Record<string, unknown>, more: Record<string, unknown> = {}, storage: Record<string, string> = paired) => {
  const app = await open(APP, { platform: "android", width: 390, height: 844, storage, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, current_work: ["w-price", "w-check"].map((id) => ({ work_id: id, revision: 1, title: id, status: "working", unread_result: false })), ...brain },
    conversations: { "brain-host": [row("m1", 2, "assistant", body)] }, ...more }) });
  await app.waitFor("id:holdable", { timeout: 10_000 });
  return app;
};
const sent = (app: Awaited<ReturnType<typeof phone>>) => framesOf(app.host.posts(), "send_input") as unknown as Record<string, any>[];

test("Ask Brain on another Work's page takes the place of a quote", async () => {
  const app = await phone(TWO, { takes_emoji: true });
  await app.longPress("id:holdable >> nth=1");
  await app.press("id:hold-reply");
  await app.waitFor("id:composer-quote");
  await app.host.send("links.open", { url: "mewla://brain/work/w-price" });
  await app.waitFor("id:work-detail");
  await app.press("id:work-ask-brain");
  await app.waitFor("id:about-work-chip");
  expect(app.shows("id:composer-quote")).toBe(false);
  await app.type("id:composer", "Make it blue");
  await app.press("id:send");
  await app.waitUntil(() => sent(app).length === 1);
  expect(sent(app)[0]!.work_id).toBe("w-price");
  expect(sent(app)[0]!.reply_to).toBe(undefined);
}, 40_000);

test("a computer from before replies gets the quoted words in the message", async () => {
  const app = await phone("Shall I delete the old backups?\n\nShall I order lunch?", {});
  await app.longPress("id:holdable >> nth=1");
  await app.press("id:hold-reply");
  await app.waitFor("id:composer-quote");
  await app.type("id:composer", "Yes");
  await app.press("id:send");
  await app.waitUntil(() => sent(app).length === 1);
  expect(sent(app)[0]!.text).toBe("> Shall I order lunch?\n\nYes");
}, 40_000);

test("a new chat drops the quote: its Brain never said those words", async () => {
  const fresh = { chat_thread_id: "t-new", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, takes_emoji: true };
  const app = await phone("Shall I order lunch?", { takes_emoji: true }, { replies: { brain_chat_new: { type: "brain_snapshot", brain: fresh } } });
  await app.longPress("id:holdable");
  await app.press("id:hold-reply");
  await app.waitFor("id:composer-quote");
  await app.press("id:brain-menu");
  await app.waitFor("id:brain-menu-new-chat");
  await app.waitUntil(() => app.enabled("id:brain-menu-new-chat"), { timeout: 10_000 });
  app.onDialog((dialog) => (dialog.buttons.includes("New chat") ? "New chat" : null));
  await answering(app, () => app.press("id:brain-menu-new-chat"));
  await app.waitUntil(() => !app.shows("id:composer-quote"), { timeout: 5_000 });
}, 40_000);

test("the quote is there with the draft after the app was closed, and gone from both once sent", async () => {
  const first = await phone("Shall I order lunch?", { takes_emoji: true });
  await first.longPress("id:holdable");
  await first.press("id:hold-reply");
  await first.waitFor("id:composer-quote");
  await first.type("id:composer", "Yes");
  await first.wait(600);
  const app = await phone("Shall I order lunch?", { takes_emoji: true }, {}, first.storage() as Record<string, string>);
  await app.waitFor("id:composer-quote");
  expect(app.value("id:composer")).toBe("Yes");
  await app.press("id:send");
  await app.waitUntil(() => sent(app).length === 1);
  expect(sent(app)[0]!.reply_to).toEqual({ message_id: "m1", from: "brain", words: "Shall I order lunch?", text: "Shall I order lunch?" });
  const last = await phone("Shall I order lunch?", { takes_emoji: true }, {}, app.storage() as Record<string, string>);
  await last.wait(300);
  expect(last.shows("id:composer-quote")).toBe(false);
}, 60_000);

test("a quote of a message that moved to its Work's page leads there", async () => {
  const answered = { ...row("u1", 3, "user", "Go on."), work_id: "w-price", reply_to: { message_id: "gone", from: "brain", words: "The layout goes well." } };
  const app = await phone("Hello.", { takes_emoji: true }, { conversations: { "brain-host": [row("m1", 2, "assistant", "Hello."), answered] } });
  await app.waitFor("id:bubble-quote");
  await app.press("id:bubble-quote");
  await app.waitFor("id:work-detail", { timeout: 5_000 });
}, 40_000);

test("after an offline start the emoji are there: the kept chat knows its computer takes them", async () => {
  const kept = { available: true, events: [row("m1", 2, "assistant", "Hello.")] };
  const daemon = { brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, takes_emoji: true }, conversations: { "brain-host": kept.events } };
  const app = await open(APP, { platform: "android", width: 390, height: 844, storage: paired, host: phoneHost(daemon) });
  await app.waitFor("id:holdable", { timeout: 10_000 });
  await app.wait(2_000);
  const away = await open(APP, { platform: "android", width: 390, height: 844, storage: app.storage() as Record<string, string>, host: { ...phoneHost(daemon), params: { daemon, refuseSockets: ["127.0.0.1:1/"] } } });
  await away.waitFor("id:holdable", { timeout: 5_000 });
  await away.longPress("id:holdable");
  await away.waitFor("id:hold-emoji");
}, 40_000);
