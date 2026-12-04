// Brain Chat's live text: a Claude reply grows in the daemon's short form (body_from + body_append), the app typing
// each growth out at the reply's pace (core/timeline/reveal.ts), then its final transcript row takes over the same
// row (the typing has caught up by then: swap-before is the text all out, still streaming). Frames: live-01.. (phone 390, light) as it grows, swap-before / swap-after
// (the same text partial, then final) for a pixel diff, and one composed image, live-text (phone light | dark |
// desktop), after the swap. Reading and the desktop swap: live-text-2.js.
// client/scripts/shots.sh --entry ui/fixture/LiveTextApp.tsx scripts/shots/live-text.js
await app.waitFor("id:brain-chat", { timeout: 20000 });
await app.wait(1500);
const t0 = Date.now();
const iso = (s) => new Date(t0 + s * 1000).toISOString();
const key = "msg_live:1";
const liveId = "live:" + key;
const send = (upserts, deletes = []) => app.host.send("app.conversation", { worker: "brain-host", upserts, deletes });
const live = (s, rest) => ({ id: liveId, seq: 0, timestamp: iso(s), kind: "assistant_message", role: "assistant", partial: true, stream_key: key, ...rest });
const stages = [
  "I checked the staging deploy end to end.",
  " The pricing page builds and its tests pass.",
  "\n\n**What changed**\n\n- The plan cards read their prices from `plans.json`.",
  "\n- The yearly toggle keeps its state across reloads.",
  "\n- 代理的上游连接池已经调大，13:40 的 502 没有再出现。",
  "\n\n| Check | Before | After |\n| --- | --- | --- |\n| p95 latency | 41 ms | 39 ms |\n| 502s | 17 | 0 |",
  "\n\nThe one command I ran:\n\n```bash\nbun run build && bun test pricing\n```",
  "\n\nNothing else needs you. I will ship it tonight unless you say otherwise.",
];
await send([{ id: "live-ask", seq: 0, timestamp: iso(0), kind: "user_message", role: "user", body: "Is the pricing page ready to ship?" }]);
await app.wait(400);
let body = "";
for (let i = 0; i < stages.length; i++) {
  body += stages[i];
  await send([i === 0 ? live(1 + i, { body }) : live(1 + i, { body_from: liveId, body_append: stages[i] })]);
  await app.wait(350);
  await snap(`live-${String(i + 1).padStart(2, "0")}`);
}
// The reply is complete: the last live body is its whole text, all typed out. Before and after its final row lands.
await app.wait(2000);
await snap("swap-before");
await send([{ id: "s:rec-live:assistant", seq: 99999, timestamp: iso(stages.length + 1), kind: "assistant_message", role: "assistant", stream_key: key, body_from: liveId, body_append: "" }], [liveId]);
await app.wait(80);
await snap("swap-after-80ms");
await app.wait(600);
await snap("swap-after");
await shot("live-text");
