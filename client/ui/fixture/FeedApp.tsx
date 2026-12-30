// Brain's chat and the Feed on the cat over its message box (scripts/shots/feed.js with --entry, Feed.test.tsx, and a phone's
// browser): invented cards, and a computer that keeps what the app does with them and makes rounds when asked. `params`:
// `feed` "off" | "old" (a Mewla without a feed: its web app answers any path) | "404" | "away" (not reached), `rounds` "none", `seen` (nothing new), `digest` (a scheduled action whose result is on top, unread), `ask` (Brain asks), `takes` (ms from one card of a round to the next), `finds` "nothing" | "trouble" (what a look comes to), `read` (ids of cards read before), `film` (where the video of the second card is). Never bundled:
// App.tsx is the app's entry and does not import this.
import "./seed";
import { host } from "nsh";
import { setLocale } from "nsh/i18n";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { SKETCH, TALL, WIDE } from "./pictures";
import { replyTo } from "../chat/hold/quote";
import { brainAboutWork } from "../work/AboutWork";
import { choosePet } from "../pets/pets";
import { scenario } from "./scenario";

const params = host.params as { feed?: string; rounds?: string; seen?: boolean; digest?: boolean; ask?: boolean; takes?: number; finds?: string; read?: string[]; film?: string };
const base = scenario();
const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const day = (days: number) => new Date(Date.now() - days * 86_400_000).toISOString().slice(0, 10);
const thread = [
  { id: "m1", seq: 1, timestamp: at(60 * 30), kind: "user_message", role: "user", body: "Good night" },
  { id: "m2", seq: 2, timestamp: at(60 * 30 - 1), kind: "assistant_message", role: "assistant", body: "Good night." },
];
const seen = (shape: number, x = 0.5, y = 0.5) => ({ x, y, shape, ground: "#e8e2d6" });
const WIDE_ONE = { path: "/state/feed/1.jpg", width: 320, height: 200, look: seen(1.16) };
const SKETCH_ONE = { path: "/state/feed/2.jpg", width: 240, height: 180, look: { ...seen(1.333), kind: "whole" } };
const TALL_ONE = { path: "/state/feed/3.jpg", width: 180, height: 320, look: seen(0.75, 0.5, 0.4) };
const card = (id: string, headline: string, why: string, source: string, published: string, pictures: object[] = [], film?: object, cover?: object) => ({ id, headline, why, url: `https://example.com/${id}`, source, published, pictures, ...(film ? { film } : {}), ...(cover ? { cover } : {}), read: params.read?.includes(id) ?? params.seen === true });
const TODAY = [
  card("fc-1", "Kettle 4 rests at any degree you set", "You asked last week for a kettle that stops at 80 °C. This one holds the temperature for an hour, and the maker gives a price for the first time.", "kitchen.example.com", day(1), [WIDE_ONE, SKETCH_ONE, TALL_ONE]),
  card("fc-2", "The night train to the coast runs again in spring", "For the trip you are planning in April: seats open on 12 January, and the old route by the lake is back.", "rail.example.org", day(3), [], { kind: "file", url: params.film ?? "https://example.com/train.mp4", seconds: 83, width: 1280, height: 720, still: { ...WIDE_ONE, path: "/state/feed/4.jpg" } }),
  card("fc-3", "A sketchbook made of one folded sheet", "Close to the zine you drew in autumn. The page has the folding plan, free to print.", "paper.example.net", day(6), [SKETCH_ONE]),
  card("fc-4", "A free map of public ovens for bread", "", "loaf.example.org", day(4), [WIDE_ONE]),
  card("fc-5", "How to read a lens by its reflections", "You compared two old lenses on Sunday. Five photographs show what each coating does to a candle.", "glass.example.net", day(8), [], undefined, { lines: ["Read a lens", "by its", "reflections"], stress: "reflections", emoji: "🕯️", subject: "science" }),
];
const FRESH = [
  card("fc-9", "A pocket star map", "For the clear nights you asked about: it folds to the size of a card.", "sky.example.com", day(0), [SKETCH_ONE]),
  card("fc-8", "A lamp that follows the moon", "It dims as the moon wanes. The maker shows how the ring of glass is cut.", "light.example.com", day(1), [], undefined, { lines: ["A lamp that", "follows", "the moon"], stress: "the moon", emoji: "🌙", subject: "life" }),
];
const EARLIER = [card("fc-0", "Three ways to keep basil through winter", "Yours died twice. The second way needs only a glass of water and a window.", "garden.example.net", day(9), [SKETCH_ONE])].map((one) => ({ ...one, read: true }));
const MORNING = [
  card("fc-10", "The harbour museum opens its map room at night", "Near where you are in April: four evenings, with the globes out of their cases.", "harbour.example.org", day(20), [TALL_ONE, WIDE_ONE]),
  card("fc-11", "A loaf that rises in the fridge while you sleep", "Your last two were flat. This one needs no kneading, and the page shows the dough hour by hour.", "loaf.example.org", day(2)),
  card("fc-12", "A chair from one plank, with the drawings", "", "wood.example.net", day(1), [SKETCH_ONE]),
];
const BEFORE = [
  card("fc-13", "The lake ferry keeps its winter hours until March", "The one you took in the autumn: three crossings a day instead of eight.", "ferry.example.org", day(3), [WIDE_ONE]),
  card("fc-14", "A typeface drawn from old tram signs", "It is free for your zine. The maker walked every line of the city to draw it.", "type.example.com", day(4), [SKETCH_ONE, WIDE_ONE]),
];
type Round = { id: string; made_at: string; from?: object; seen?: boolean; cards: Record<string, unknown>[] };
const readOf = (cards: typeof TODAY, ids: string[]) => cards.map((one) => ({ ...one, read: ids.includes(one.id) }));
const DAYS: Round[] = [
  // As the computer sends them: the one of this morning stands under yesterday's, which it was made after.
  { id: "r2", made_at: at(90), cards: readOf(TODAY, ["fc-2", "fc-4"]) },
  { id: "r0", made_at: at(60 * 26), cards: readOf(BEFORE, ["fc-13", "fc-14"]) },
  { id: "r6", made_at: at(60 * 7), cards: readOf(MORNING, ["fc-10"]) },
  { id: "r1", made_at: at(60 * 24 * 3), cards: EARLIER },
];
const DIGEST = [
  card("fc-d1", "A tiny clock that runs a year on one cell", "The maker shows the whole board. The discussion doubts the year: most cells leak before that.", "clock.example.com", day(1), [SKETCH_ONE]),
  card("fc-d2", "Why old maps put the south on top", "", "maps.example.org", day(2)),
];
const planned = { id: "digest", title: "Makers’ digest", kind: "scheduled_action", status: "scheduled", timezone: "UTC", recurrence: "daily", summary: "The day’s best from a site for makers", action_instruction: "Read the front page and choose.", source_thread_id: "t", results: "feed", due_at: at(-600), next_at: at(-600), skipped_at: at(840), created_at: at(9000), updated_at: at(840), revision: 3, runs: [{ id: "run-1", status: "completed", results: "feed", scheduled_for: at(60 * 38), started_at: at(60 * 38), finished_at: at(60 * 38 - 5), result_preview: "Two things from the front page" }] };
let feed = {
  enabled: params.feed !== "off",
  making: false,
  empty: false,
  trouble: "",
  rounds: (params.rounds === "none" ? [] : [
    ...(params.digest ? [{ id: "r-d", made_at: at(60), seen: false, from: { item: "digest", run: "run-1", title: planned.title }, more: 4, cards: DIGEST }] : []),
    { id: "r2", made_at: at(90), seen: params.seen, cards: TODAY },
    { id: "r1", made_at: at(60 * 31), seen: true, cards: EARLIER },
  ]) as Round[],
  cost: { last_usd: 0.47, days7_usd: 4.35, days30_usd: 12.3 },
  said: [
    { at: at(60 * 90), text: "The best of a site for makers" },
    { at: at(60 * 50), text: "More about trains, less about phones" },
  ],
};
/** The computer looks: its cards come one by one, or it finds nothing, or it fails. */
function look(step = params.takes ?? 1000): void {
  const tell = (now: Partial<typeof feed>) => {
    feed = { ...feed, ...now };
    daemon.push({ type: "feed_changed" });
  };
  tell({ making: true, empty: false, trouble: "" });
  if (params.finds) {
    setTimeout(() => tell({ making: false, ...(params.finds === "nothing" ? { empty: true } : { trouble: "The feed’s agent did not answer." }) }), step);
    return;
  }
  const before = feed.rounds;
  const made_at = new Date().toISOString();
  FRESH.forEach((_, i) => setTimeout(() => tell({ making: i + 1 < FRESH.length, rounds: [{ id: "r3", made_at, seen: false, cards: FRESH.slice(0, i + 1) }, ...before] }), step * (i + 1)));
}
const daemon = new FakeDaemon({
  ...base,
  calendar_items: params.digest ? [planned] : [],
  // A quiet computer, its cat asleep, unless Brain asks something.
  worker_sessions: (params.ask ? base.worker_sessions ?? [] : []) as never,
  brain: { ...(base.brain as object), ...(params.ask ? {} : { current_work: [], open_work: [], recent_work: [] }), host_worker: { ...((base.brain as { host_worker: object }).host_worker), process_id: 4242 } },
  conversations: { ...base.conversations, "brain-host": thread },
  assets: { "/state/feed/1.jpg": WIDE, "/state/feed/2.jpg": SKETCH, "/state/feed/3.jpg": TALL, "/state/feed/4.jpg": WIDE },
  feed_cards: { "fc-1": TODAY[0]!.headline },
  admitsInput: { reply: "It is sold here from March." },
});
/** What the cat on the box lives through: `pet`, Brain at work, Brain asking, a thread long enough to read back in, what lies on the box, a suggested message in it. */
host.on<{ pet?: string; works?: boolean; asks?: boolean; long?: boolean; lies?: "quote" | "work" | "nothing"; suggests?: string }>("feed.cat", (now) => {
  if (now.pet) choosePet(now.pet);
  if (now.works !== undefined) daemon.conversation({ worker: "brain-host", activity: now.works ? { id: "turn-1", status: "running", started_at: new Date().toISOString() } : null });
  if (now.asks !== undefined) daemon.push({ type: "brain_snapshot", brain: { ...(base.brain as object), ...(now.asks ? {} : { current_work: [], open_work: [], recent_work: [] }), host_worker: { ...((base.brain as { host_worker: object }).host_worker), process_id: 4242 } } });
  if (now.asks !== undefined) daemon.push({ type: "worker_session_list", worker_sessions: now.asks ? base.worker_sessions ?? [] : [] });
  if (now.lies) {
    replyTo(now.lies === "quote" ? { item: "m2", part: 0, text: "The night train leaves at 21:40 and is there at seven, with one change on the way." } as never : null);
    brainAboutWork.set(now.lies === "work" ? { id: "w1", title: "The tide tables for the harbour, with the four winter months" } : null);
  }
  if (now.suggests !== undefined) daemon.suggest("brain-host", now.suggests);
  if (now.long) daemon.conversation({ worker: "brain-host", upserts: Array.from({ length: 16 }, (_, i) => ({ id: `long-${i}`, seq: 10 + i, timestamp: at(60 * 20 - i), kind: i % 2 ? "assistant_message" : "user_message", role: i % 2 ? "assistant" : "user", body: i % 2 ? "The night train leaves at 21:40 and is there at seven. One change, and the ticket is good for the bus too." : "And the one after that?" })) });
});
const view = () => (feed.enabled ? feed : { enabled: false, rounds: [] });
const real = platform();
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
let refuse = "";
/** The computer looks by itself, a card each so many ms. */
host.on<number>("feed.look", (step) => look(step));
host.on<string>("feed.refuse", (words) => void (refuse = words));
/** Rounds of several days, read and unread among one another. */
host.on("feed.days", () => {
  feed = { ...feed, rounds: DAYS };
  daemon.push({ type: "feed_changed" });
});
/** The app in a language read from the right, or from the left again. */
host.on<string>("feed.language", (tag) => setLocale(tag));
/** The first card has a good wide picture. */
host.on("feed.wide", () => {
  feed = { ...feed, rounds: feed.rounds.map((round) => ({ ...round, cards: round.cards.map((one) => (one.id === "fc-1" ? { ...one, pictures: [{ ...WIDE_ONE, width: 1200, height: 675 }] } : one)) })) };
  daemon.push({ type: "feed_changed" });
});
/** A stream as long as a month's, in the shapes pages give: `count` cards, one in five without a picture, one with a drawing shown whole. */
host.on<number>("feed.long", (count) => {
  const shapes = [[1200, 630], [1000, 562], [800, 800], [600, 1100], [1280, 380], [900, 1200]] as const;
  const cards = Array.from({ length: count }, (_, i) => ({
    ...card(`fc-l${i}`, ["A kettle that rests at any degree you set", "The night train to the coast runs again", "Three ways to keep basil through a long winter", "A loaf that rises while you sleep"][i % 4]!, "The maker gives a price for the first time, and shows the whole of it.", "kitchen.example.com", day(1),
      i % 5 === 4 ? [] : [{ path: ["/state/feed/1.jpg", "/state/feed/2.jpg", "/state/feed/3.jpg"][i % 3], width: shapes[(i * 5) % 6]![0], height: shapes[(i * 5) % 6]![1], look: { ...seen([1, 1.16, 1.333, 0.75][i % 4]!, (i % 7) / 6), ...(i % 5 === 1 ? { kind: "whole" } : {}) } }],
      undefined, i % 10 === 4 ? { lines: ["The night train", "runs again"], stress: "runs again", emoji: "🚆", subject: ["place", "tech", "money", "film"][i % 4]! } : undefined),
  }));
  feed = { ...feed, rounds: Array.from({ length: Math.ceil(count / 30) }, (_, r) => ({ id: `l${r}`, made_at: at(60 * 24 * r + 5), seen: true, cards: cards.slice(r * 30, r * 30 + 30) })) };
  daemon.push({ type: "feed_changed" });
});
/** The computer made another day's cards, or changed them. */
host.on<typeof feed>("feed.now", (now) => {
  feed = { ...feed, ...now };
  daemon.push({ type: "feed_changed" });
});
installPlatform({
  ...real,
  openSocket: () => daemon.open(),
  fetch: async (input, init) => {
    if (!/\/feed(\?|$)/.test(String(input))) return real.fetch(input, init);
    if (params.feed === "old") return new Response("<!doctype html>", { status: 200, headers: { "content-type": "text/html" } });
    if (params.feed === "404") return json({}, 404);
    if (params.feed === "away") throw new Error("Network request failed");
    if ((init?.method ?? "GET") === "GET") return json(view());
    const asked = JSON.parse(String(init?.body ?? "{}")) as { action: string; enabled?: boolean; round?: string; card?: string; cards?: string[]; did?: string; text?: string; at?: string };
    host.post("app.feedAsked", asked);
    if (refuse) return json({ ok: false, error: refuse, ...view() });
    if (asked.action === "set") feed = { ...feed, enabled: asked.enabled === true };
    if (asked.action === "seen") feed = { ...feed, rounds: feed.rounds.map((round) => (round.id === asked.round ? { ...round, seen: true } : round)) };
    if (asked.action === "again" && !feed.making && !feed.rounds.some((round) => round.id === "r3")) look();
    if (asked.action === "say") feed = { ...feed, said: [...feed.said.filter((said) => said.at !== asked.at), { at: new Date().toISOString(), text: asked.text! }] };
    if (asked.action === "unsay") feed = { ...feed, said: feed.said.filter((said) => said.at !== asked.at) };
    const had = asked.action === "read" ? asked.cards ?? [] : asked.action === "card" ? [asked.card] : [];
    if (had.length) feed = { ...feed, rounds: feed.rounds.map((round) => ({ ...round, cards: round.cards.map((one) => (had.includes(one.id as string) ? { ...one, read: true } : one)) })) };
    const change = { save: { saved: true }, unsave: { saved: false }, less: { less: true }, more: { less: false } }[asked.did ?? ""];
    if (asked.action === "card" && change) feed = { ...feed, rounds: feed.rounds.map((round) => ({ ...round, cards: round.cards.map((one) => (one.id === asked.card ? { ...one, ...change } : one)) })) };
    // As the daemon: what the app shows already is not sent again.
    return json(["seen", "card", "read"].includes(asked.action) ? { ok: true } : { ok: true, ...view() });
  },
});
