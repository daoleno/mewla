import { describe, expect, open, test } from "nsh/test";
import { cardActionMessage, cardId } from "../../../core/genui/card";
import { paired, phoneHost } from "../../testing/fixtures";
import { sentContext } from "./CardBlock";

// Round 3 of mewla-genui-1219: an agent's ```mewla-ui block is a card the computer builds and the phone runs in an
// engine of its own (the headless run keeps its props in place of the platform's view).
const APP = "../../FakeDaemonApp.tsx";
const BASE = "http://127.0.0.1:1";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-12-20T07:00:00.000Z" } };
const at = (s: number) => `2026-12-20T07:00:${String(s).padStart(2, "0")}.000Z`;
const reply = (id: string, seq: number, body: string, extra: Record<string, unknown> = {}) => ({ id, seq, timestamp: at(seq), kind: "assistant_message", role: "assistant", body, ...extra });
const said = (id: string, seq: number, body: string) => ({ id, seq, timestamp: at(seq), kind: "user_message", role: "user", body });
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

const SOURCE = '// Split the bill\nimport { Text } from "nsh";\nimport { send, Action } from "mewla/card";\nexport default function Card() {\n  return <Action label="Split 3 ways" onPress={() => send("Split 3 ways", { people: 3 })} />;\n}';
const CARD = cardId(SOURCE);
const withCard = `Here is the split:\n\n\`\`\`mewla-ui\n${SOURCE}\n\`\`\`\n\nTap to choose.`;

function computer(enabled: boolean, build: (source: string) => unknown = () => ({ ok: true, bundle: "/* bundle */", digest: "d1", title: "Split the bill" })) {
  const builds: string[] = [];
  const sets: boolean[] = [];
  const network = {
    [`GET ${BASE}/genui`]: () => json({ enabled }),
    [`POST ${BASE}/genui`]: (request: { body?: string | null }) => {
      const body = JSON.parse(request.body ?? "{}") as { action: string; source?: string; enabled?: boolean };
      if (body.action === "set") {
        sets.push(body.enabled === true);
        enabled = body.enabled === true;
        return json({ enabled });
      }
      builds.push(body.source ?? "");
      return json(build(body.source ?? ""));
    },
  };
  return { builds, sets, network };
}

async function brainWith(events: Record<string, unknown>[], daemon: ReturnType<typeof computer>) {
  const host = phoneHost({ brain, conversations: { "brain-host": events } });
  const app = await open(APP, { platform: "android", width: 390, height: 844, storage: paired, host, network: daemon.network as never });
  await app.waitFor("id:composer", { timeout: 10_000 });
  return app;
}

const sentBodies = (posts: Array<{ name: string; data: unknown }>) =>
  posts.flatMap((post) => JSON.stringify(post.data ?? "")).filter((text) => text.includes("mewla-ui-"));

describe("an agent's card in a reply", () => {
  test("what a press sends back is a few choices: a context past 4 KB (the card's code can post past the shell's cap) is dropped", () => {
    expect(sentContext({ people: 3 })).toEqual({ people: 3 });
    expect(sentContext({ blob: "x".repeat(5000) })).toEqual({});
    expect(sentContext([1, 2])).toEqual({});
    expect(sentContext("text")).toEqual({});
  });

  test("built by the computer and run in its own engine, never shown as code; a press is the person's message, its label in the bubble", async () => {
    const daemon = computer(true);
    const app = await brainWith([reply("a1", 1, withCard)], daemon);
    await app.waitUntil(() => app.count("id:genui-card-view") === 1, { timeout: 10_000 });
    expect(daemon.builds).toEqual([SOURCE]);
    expect(app.texts().some((text) => text.includes("export default"))).toBe(false);
    const view = app.nativeProps("id:genui-card-view")!;
    expect(view.name).toBe("mewla.genuiCard");
    // A group a screen reader enters, reading the card's own texts and buttons. No label of its own: on iOS a labelled
    // View without a container role is one element (only its label read), and on Android a label is all TalkBack
    // reads of a group it focuses.
    const card = app.accessibility("id:genui-card");
    expect(card?.role).toBe("group");
    expect(card?.label ?? "").toBe("");
    expect(view.props).toMatchObject({ source: "/* bundle */", scheme: "light", params: { state: {}, answered: null }, answered: null });
    // Until it says its size, the card is its title shimmering where it will be.
    expect(app.shows("id:genui-card-waiting")).toBe(true);
    await app.nativeEvent("id:genui-card-view", "size", { height: 180 });
    await app.waitUntil(() => !app.shows("id:genui-card-waiting"));
    // State the card keeps is kept for it on this device.
    await app.nativeEvent("id:genui-card-view", "state", { state: { people: 2 } });
    await app.waitUntil(() => app.storage()[`mewla:card-state:${CARD}`] === JSON.stringify({ people: 2 }), { timeout: 3_000 });
    await app.nativeEvent("id:genui-card-view", "send", { label: "Split 3 ways", context: { people: 3 } });
    const message = cardActionMessage({ card: CARD, label: "Split 3 ways", context: { people: 3 } });
    await app.waitUntil(() => sentBodies(app.host.posts()).some((text) => text.includes(JSON.stringify(message).slice(1, -1))), { timeout: 5_000 });
    // Its code sending again at once (a loop, no touch) is not the person's message.
    await app.nativeEvent("id:genui-card-view", "send", { label: "Again", context: {} });
    await app.wait(500);
    expect(sentBodies(app.host.posts()).some((text) => text.includes("Again"))).toBe(false);
  }, 25_000);

  async function inBrowser(runsHere: boolean, daemon: ReturnType<typeof computer>) {
    const phone = phoneHost({ brain, conversations: { "brain-host": [reply("a1", 1, withCard)] } });
    const host = { ...phone, handlers: { ...(phone as { handlers?: Record<string, unknown> }).handlers, "app.origin": BASE, "links.initial": null, "web.initialPath": { path: "/", state: null }, "web.setLocation": null, "web.visible": true, "web.cardsRun": runsHere } };
    const app = await open(APP, { platform: "web", width: 390, height: 844, storage: paired, host, network: daemon.network as never });
    await app.waitFor("id:composer", { timeout: 10_000 });
    return app;
  }

  test("in a browser whose page host runs cards (none does for now: web/host.js WEB_CARDS), in its sandboxed frame", async () => {
    const daemon = computer(true);
    const app = await inBrowser(true, daemon);
    await app.waitUntil(() => app.count("id:genui-card-view") === 1, { timeout: 10_000 });
    expect(app.nativeProps("id:genui-card-view")?.props).toMatchObject({ source: "/* bundle */", scheme: "light" });
    await app.nativeEvent("id:genui-card-view", "size", { height: 180 });
    await app.waitUntil(() => !app.shows("id:genui-card-waiting"));
  }, 25_000);

  test("in a browser (none runs cards for now), a card is its title and the app's to run: nothing built, nothing sent", async () => {
    const daemon = computer(true);
    const app = await inBrowser(false, daemon);
    await app.waitFor("id:genui-card-elsewhere", { timeout: 10_000 });
    expect(app.texts()).toContain("Split the bill");
    expect(app.texts()).toContain("Open in the Mewla app to use");
    expect(app.count("id:genui-card-view")).toBe(0);
    await app.wait(300);
    expect(daemon.builds).toEqual([]);
    expect(sentBodies(app.host.posts())).toEqual([]);
  }, 25_000);

  test("a card the browser had to stop is not run again on this device: its title and that it couldn't show, the agent told once", async () => {
    const daemon = computer(true);
    const app = await inBrowser(true, daemon);
    await app.waitUntil(() => app.count("id:genui-card-view") === 1, { timeout: 10_000 });
    await app.nativeEvent("id:genui-card-view", "size", { height: 180 });
    await app.nativeEvent("id:genui-card-view", "error", { message: "the card stopped responding for 8 s", stopped: true });
    await app.waitFor("id:genui-card-failed", { timeout: 5_000 });
    await app.waitUntil(() => app.storage()[`mewla:card-stopped:${CARD}`] === "1", { timeout: 3_000 });
    await app.waitUntil(() => sentBodies(app.host.posts()).some((text) => text.includes("stopped responding")), { timeout: 5_000 });
    // The page opens again (a reload frees what the card held): the card does not start.
    const phone = phoneHost({ brain, conversations: { "brain-host": [reply("a1", 1, withCard)] } });
    const host = { ...phone, handlers: { ...(phone as { handlers?: Record<string, unknown> }).handlers, "app.origin": BASE, "links.initial": null, "web.initialPath": { path: "/", state: null }, "web.setLocation": null, "web.visible": true, "web.cardsRun": true } };
    const again = await open(APP, { platform: "web", width: 390, height: 844, storage: app.storage(), host, network: computer(true).network as never });
    await again.waitFor("id:genui-card-failed", { timeout: 10_000 });
    await again.wait(500);
    expect(again.count("id:genui-card-view")).toBe(0);
  }, 30_000);

  test("when the browser's engine itself would not start, the card says so and the agent is not told: the card was fine", async () => {
    const daemon = computer(true);
    const app = await inBrowser(true, daemon);
    await app.waitUntil(() => app.count("id:genui-card-view") === 1, { timeout: 10_000 });
    await app.nativeEvent("id:genui-card-view", "error", { message: "the card runtime could not be loaded (HTTP 404)", host: true });
    await app.waitFor("id:genui-card-failed", { timeout: 5_000 });
    expect(app.texts()).toContain("Couldn't show this card");
    await app.wait(500);
    expect(sentBodies(app.host.posts())).toEqual([]);
    // Nor is it kept from running another time: a slow first load is not the card's.
    expect(app.storage()[`mewla:card-stopped:${CARD}`]).toBeUndefined();
  }, 25_000);

  test("what a card kept comes back to it when the app opens again", async () => {
    const daemon = computer(true);
    const app = await brainWith([reply("a1", 1, withCard)], daemon);
    await app.waitUntil(() => app.count("id:genui-card-view") === 1, { timeout: 10_000 });
    await app.nativeEvent("id:genui-card-view", "state", { state: { people: 2 } });
    await app.waitUntil(() => app.storage()[`mewla:card-state:${CARD}`] !== undefined, { timeout: 3_000 });
    const host = phoneHost({ brain, conversations: { "brain-host": [reply("a1", 1, withCard)] } });
    const again = await open(APP, { platform: "android", width: 390, height: 844, storage: app.storage(), host, network: computer(true).network as never });
    await again.waitUntil(() => again.count("id:genui-card-view") === 1, { timeout: 10_000 });
    expect(again.nativeProps("id:genui-card-view")!.props).toMatchObject({ params: { state: { people: 2 }, answered: null } });
  }, 25_000);

  test("a pressed card is answered: the thread's press reaches the card, and the bubble says the label, not the block", async () => {
    const daemon = computer(true);
    const pressed = cardActionMessage({ card: CARD, label: "Split 3 ways", context: { people: 3 } });
    const app = await brainWith([reply("a1", 1, withCard), said("u1", 2, pressed)], daemon);
    await app.waitUntil(() => app.count("id:genui-card-view") === 1, { timeout: 10_000 });
    expect(app.nativeProps("id:genui-card-view")!.props).toMatchObject({ answered: { label: "Split 3 ways", context: { people: 3 } } });
    expect(app.texts()).toContain("Split 3 ways");
    expect(app.texts().some((text) => text.includes("mewla-ui-action"))).toBe(false);
  }, 20_000);

  test("a card that does not compile shows its title and reports its error once to the agent, never its code", async () => {
    const daemon = computer(true, () => ({ ok: false, kind: "compile", error: "Expected `}` at 4:3", title: "Split the bill" }));
    const app = await brainWith([reply("a1", 1, withCard)], daemon);
    await app.waitFor("id:genui-card-failed", { timeout: 10_000 });
    expect(app.texts()).toContain("Split the bill");
    expect(app.texts()).toContain("Couldn't show this card · its error went to the agent");
    await app.waitUntil(() => sentBodies(app.host.posts()).some((text) => text.includes("mewla-ui-error") && text.includes("Expected `}` at 4:3")), { timeout: 5_000 });
    await app.wait(500);
    expect(sentBodies(app.host.posts()).filter((text) => text.includes("mewla-ui-error"))).toHaveLength(1);
    expect(app.shows("id:code-block")).toBe(false);
  }, 20_000);

  test("with cards off on the computer the block is code, and nothing is built", async () => {
    const daemon = computer(false);
    const app = await brainWith([reply("a1", 1, withCard)], daemon);
    await app.waitFor("id:code-block", { timeout: 10_000 });
    expect(app.shows("id:genui-card")).toBe(false);
    expect(daemon.builds).toEqual([]);
  }, 20_000);

  test("while the reply streams, an open block is not built; it is once its fence closes", async () => {
    const daemon = computer(true);
    const open_ = `Here is the split:\n\n\`\`\`mewla-ui\n${SOURCE.slice(0, 60)}`;
    const app = await brainWith([reply("a1", 1, open_, { partial: true })], daemon);
    await app.waitFor("id:genui-card-waiting", { timeout: 10_000 });
    await app.wait(300);
    expect(daemon.builds).toEqual([]);
  }, 20_000);

  test("an answer is drawn while it is written, a version of what came so far; what the person set on one carries into the next", async () => {
    const builds: { source: string; partial: boolean; head?: string }[] = [];
    const network = {
      [`GET ${BASE}/genui`]: () => json({ enabled: true }),
      [`POST ${BASE}/genui`]: (request: { body?: string | null }) => {
        const body = JSON.parse(request.body ?? "{}") as { source: string; partial?: boolean; head?: string };
        builds.push({ source: body.source, partial: body.partial === true, head: body.head });
        // The head (theme and frame) is sent once; each version after it is only its code.
        return json({ ok: true, code: `/*v${builds.length}*/`, head_digest: "h1", ...(body.head === "h1" ? {} : { head: "HEAD" }), digest: `d${builds.length}`, title: "Plan", answer: true });
      },
    };
    const start = "# Plan\nSome words.\n<Slider label=\"Amount\" value={amount} />";
    const text = (code: string, done: boolean) => `Here it is:\n\n\`\`\`mewla-ui\n${code}${done ? "\n\`\`\`\n\nThat's all." : ""}`;
    const row = (code: string, done: boolean) => reply("a1", 1, text(code, done), { partial: !done, stream_key: "s1" });
    const host = phoneHost({ brain, conversations: { "brain-host": [row(start, false)] } });
    const app = await open(APP, { platform: "android", width: 390, height: 844, storage: paired, host, network: network as never });
    await app.waitUntil(() => app.count("id:genui-card-view") === 1, { timeout: 10_000 });
    expect(builds[0]).toMatchObject({ source: start, partial: true });
    expect(app.nativeProps("id:genui-card-view")!.props).toMatchObject({ source: "HEAD/*v1*/", params: { state: {} } });
    // Drawn in the reply's flow: no card of its own around it.
    expect(app.layout("id:genui-card")).toBeTruthy();
    await app.nativeEvent("id:genui-card-view", "size", { height: 120 });
    await app.nativeEvent("id:genui-card-view", "state", { state: { amount: 70 } });
    const more = `${start}\nMore words, and a chart:\n<Chart data={[{ x: 1, y: 2 }]} />`;
    await app.host.send("app.conversation", { worker: "brain-host", upserts: [row(more, false)] });
    await app.waitUntil(() => (app.nativeProps("id:genui-card-view")?.props as { source?: string } | undefined)?.source === "HEAD/*v2*/", { timeout: 10_000 });
    expect(builds[1]).toMatchObject({ source: more, partial: true, head: "h1" });
    // The next version starts from what the person set; it is the same card in the same place.
    expect(app.nativeProps("id:genui-card-view")!.props).toMatchObject({ params: { state: { amount: 70 } } });
    expect(String((app.nativeProps("id:genui-card-view")!.props as { slot?: string }).slot).endsWith("#0")).toBe(true);
    expect(app.count("id:genui-card-view")).toBe(1);
    await app.host.send("app.conversation", { worker: "brain-host", upserts: [row(more, true)] });
    await app.waitUntil(() => builds.some((b) => !b.partial), { timeout: 10_000 });
    expect(builds.filter((b) => !b.partial).map((b) => b.source)).toEqual([more]);
    // Finished: what the person set is the card's own on this device.
    await app.waitUntil(() => app.storage()[`mewla:card-state:${cardId(more)}`] === JSON.stringify({ amount: 70 }), { timeout: 3_000 });
    // The view drawn for the finished text keeps the card's height until its engine reports: no collapse, no jump.
    expect(JSON.stringify(app.layout("id:genui-card-view"))).toContain('"height":120');
  }, 30_000);
});
