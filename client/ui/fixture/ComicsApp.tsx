// Brain's thread with a comic in it (scripts/shots/comics.js with --entry, and Comics.test.tsx): an invented moment, a
// computer that takes what the app asks of comics, and rows a test moves on with the host's `comics.row`.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { DEFAULT_PET_ID } from "../../core/pets/manifest";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { OTHER, PUDDING } from "./comicPictures";
import { scenario } from "./scenario";

const base = scenario();
const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const thread = [
  { id: "m1", seq: 1, timestamp: at(9), kind: "user_message", role: "user", body: "室友群里：\nA：谁吃了我的布丁？自己站出来\nB：不是我\nA：盘子还是热的\nB：很好吃" },
  { id: "m2", seq: 2, timestamp: at(8), kind: "assistant_message", role: "assistant", body: "破案了：盘子还热，人还在。" },
];
const daemon = new FakeDaemon({
  ...base,
  calendar_items: [],
  worker_sessions: (base.worker_sessions ?? []).map((session) => ({ ...(session as Record<string, unknown>), prompt: undefined, approvals: undefined })) as never,
  brain: { ...(base.brain as object), host_worker: { ...((base.brain as { host_worker: object }).host_worker), process_id: 4242 } },
  conversations: { ...base.conversations, "brain-host": thread },
  assets: { "/state/comics/1.jpg": PUDDING, "/state/comics/1-cat.jpg": PUDDING, "/state/comics/2.jpg": OTHER, "/state/comics/2-cat.jpg": OTHER },
});
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const real = platform();
const params = host.params as { comics?: boolean; comicsPet?: string };
let enabled = params.comics !== false;
let refuse = "";
host.on<string>("comics.refuse", (words) => void (refuse = words));
installPlatform({
  ...real,
  openSocket: () => daemon.open(),
  fetch: async (input, init) => {
    if (!/\/comics(\?|$)/.test(String(input))) return real.fetch(input, init);
    if ((init?.method ?? "GET") === "GET") return json({ enabled, pet: params.comicsPet ?? DEFAULT_PET_ID, say: "" });
    const asked = JSON.parse(String(init?.body ?? "{}")) as { action: string; enabled?: boolean };
    host.post("app.comicsAsked", asked);
    if (asked.action === "set" || asked.action === "check") {
      if (asked.action === "set") enabled = asked.enabled === true;
      return json({ ok: true, enabled, say: "" });
    }
    return json(refuse ? { ok: false, error: refuse } : { ok: true, id: "mc-1" });
  },
});
/** The comic's row as the computer has it now. */
host.on<Record<string, unknown>>("comics.row", (comic) =>
  daemon.conversation({ worker: "brain-host", upserts: [{ id: "comic:mc-1", seq: 3, timestamp: at(1), kind: "status", role: "assistant", title: "Comic", body: "A comic", source: "comic", comic_json: JSON.stringify({ id: "mc-1", pet: "p13", ...comic }) }] }));
