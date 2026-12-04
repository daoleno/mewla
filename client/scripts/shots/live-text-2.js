// Brain Chat's live text, part 2: reading (the person scrolled up to an earlier message while a reply streams: the
// growth must not move what they read) and the swap on the desktop, dark (a table, bold and code in the reply).
// client/scripts/shots.sh --entry ui/fixture/LiveTextApp.tsx scripts/shots/live-text-2.js
await app.waitFor("id:brain-chat", { timeout: 20000 });
await app.wait(1500);
const t0 = Date.now();
const iso = (s) => new Date(t0 + s * 1000).toISOString();
const send = (upserts, deletes = []) => app.host.send("app.conversation", { worker: "brain-host", upserts, deletes });
// Reading: the person scrolled up to an earlier message; a second reply streams and grows.
await app.scroll("id:brain-chat", -600);
await app.wait(500);
await snap("reading-before");
const key2 = "msg_live2:1";
const live2 = (s, rest) => ({ id: "live:" + key2, seq: 0, timestamp: iso(s), kind: "assistant_message", role: "assistant", partial: true, stream_key: key2, ...rest });
await send([live2(30, { body: "A second reply starts while you read." })]);
for (let i = 0; i < 4; i++) {
  await send([live2(31 + i, { body_from: "live:" + key2, body_append: ` More of it, line ${i + 1}, keeps coming in.` })]);
  await app.wait(250);
}
await app.wait(400);
await snap("reading-after");
// The same swap on the desktop, dark: back to the end, a third reply streams, then its final row lands.
await app.setViewport(1280, 800);
await app.setColorScheme("dark");
await app.scroll("id:brain-chat", 4000);
await app.wait(500);
const key3 = "msg_live3:1";
const id3 = "live:" + key3;
const body3 = "Deployed. **All checks green**:\n\n| Check | Result |\n| --- | --- |\n| build | ok |\n| tests | 212 passed |\n\nRollback is `bun run rollback` if anything looks off.";
await send([{ id: id3, seq: 0, timestamp: iso(40), kind: "assistant_message", role: "assistant", partial: true, stream_key: key3, body: body3 }]);
// Typed out first (a row first seen with this much types it all, within about a second).
await app.wait(2000);
await snap("desktop-swap-before");
await send([{ id: "s:rec-live3:assistant", seq: 99999, timestamp: iso(41), kind: "assistant_message", role: "assistant", stream_key: key3, body_from: id3, body_append: "" }], [id3]);
await app.wait(700);
await snap("desktop-swap-after");
