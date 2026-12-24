import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

// Owner 12-05: a message with a long-named file drew past its row, over the tool row under it and under the next
// message's picture; the List had sized the row for the text laid out beside the name's full width (fewer lines).
// The sweep: every shape of a sent message, each followed by a tool row, and nothing of the message crosses into it.
const APP = "../FakeDaemonApp.tsx";
// A portrait screenshot of a chat, invented (dark, a few bars): the shape a phone's screenshot has.
const SCREENSHOT = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAALQAAAGGCAIAAABdajx3AAAEW0lEQVR42u3cQW7iQBBA0abFGmVlcZ9IJEdOkHIf5FNkm9EAbjsmpqrfWzML7D/VIWWyOxxeClxTXQLEgTgQB+JAHIiDWPbtLx2Go+uVwzheWl62a/klmCz6TKQqo1uTd/be5JBF5yPED6TMP1aMDedLVQa37rhjhTnHirFheJgcLP2BFMSBOBAH4mCjOBr3uSTz/303OZh5rBgexsa9yaGPzstwrHDP9GOCVi0dzozWyeF86bOM0viAsRHSWxaz48BHWRAH4kAciANxIA7EgTgQB+JAHC4Bt0z8TbDz+cs1yu10ejU5cKwgDsSBOHhKHhPE5EAciANxIA7EQTAWb/ndWa2ZHDhWEAfiQBw8MYs3TA7EgTgQB+JAHARj8cY/fm7pTA4cK4gDcSAONmXxhsmBOBAH4kAciINgLN6exeLvpZkciANxIA7EQVIWb5gciANxIA7EgTgIxuKtX5OrPpMDcSAOxIE42JTFGyYH4kAciANxIA6CsXjL4EHfljM5EAfiQByIg01ZvGFyIA7EgTgQB+IgGIu3eZ7wD0KaHIgDcSAOxEFSFm+YHIgDcSAOxIE4EAfiQByIA8SBOBAH4kAciIMg9mneyTAc3c4W43hpfGWGJ8Fk8aBEqjL61HLdqjL0kTAOZTz6GlZl6MNHWWaryWJnxetpcpD3oyyPs8/3lj4+Pt3Xn97f30wOHCuIA3EgDgIKubL3S7DVXd3gmxw4VhAH4kAciANxIA6ysLLPz8oexwriQByIg5is7CnFyh7HCuJAHIgDcSAOxEFyVvb5WdnjWEEciANxEJOVPaVY2eNYQRyIA3EgDsSBOEjOyv7vLF6dmxyIA3EgDsRBl6zsKcXKHscK4kAciANxIA7EgTgQB2SI4+rveln9epocpDtWDI8/uJI15btilWtYE783fnn1avp3yOLrFvJhn6s8AbT6f6c8ceDTCuJAHIgDcSAOxIE4QByIA3EgDjY08Qfjzucv1yi60+nV5MCxgjgQB+IgII8JYnIgDsSBOBAH4iAYizdKubGcMzlwrCAOxIE42JTFGyYH4kAciANxIA6CsXiLYfG31kwOxIE4EAfiICyLN0wOxIE4EAfiQBwEY/G2pk3WYyYH4kAciANxkJTFGyYH4kAciANxIA7EgTgQB+IAcSAOxIE4EAfiQByIA3EgDhAH4kAciANxIA7EgTgQB+IAcSAOxIE4EAfiQByIA3EgDsQB4kAciANxIA7EgTgQB+JAHCAOxIE4EAfiQByIA3EgDsQB4kAciANxIA7EgTgQB+JAHIgDxIE4EAfiQBw8m/3cfzAMR1ctrnG8tL94dzi8yEIivzpWlJFJ492cnhyy6HaE+IGUpXEYGz2fL1UZ+nCssN6xYmwYHiYHPq0gDsSBOBAHweKYtdsltFv32uRg0bFiePQ8NqYnhz66LcOxwj2tjwlatXQ1M+ZNDudLb2WUWQ8YGyH9ZLEwDnyUBXEgDsSBOBAH2/oGXxq2EL9u5UgAAAAASUVORK5CYII=";
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const brain = { chat_thread_id: "t-now", host_worker };
const at = (s: number) => `2026-11-12T07:${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}.000Z`;

const BODIES = {
  none: "",
  short: "Look at this",
  cjk: "周末想把阳台上的花重新整理一下，先把枯掉的叶子剪掉，再换一批新的土。茉莉放到东边晒得到早上太阳的地方，薄荷单独种一盆，免得它长满整个花槽，最后在栏杆上挂两盆吊兰。",
  folds: "The tide tables for the bay list two highs and two lows each day, and the walk across the sand to the island is only safe for about three hours around the lowest one. ".repeat(4).trim(),
};
const file = (name: string) => ({ name, path: `/state/uploads/${name}`, content_type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" });
const shot = (name: string) => ({ name, path: `/state/uploads/${name}`, content_type: "image/png" });
const LONG = "Quarterly-ChannelReport-Export-2026-12-05-4f9e21ab-final-final.xlsx";
const CARRIES = {
  nothing: [],
  shortFile: [file("a.xlsx")],
  longFile: [file(LONG)],
  twoFiles: [file("a.xlsx"), file(LONG)],
  picture: [shot("Screenshot_1.png")],
  pictureAndFile: [shot("Screenshot_2.png"), file(LONG)],
  threePictures: [shot("p1.png"), shot("p2.png"), shot("p3.png")],
};

type Box = { y: number; bottom: number };
const boxes = (app: any, selector: string): Box[] =>
  Array.from({ length: app.count(selector) }, (_, i) => app.layout(`${selector} >> nth=${i}`)).filter(Boolean).map((l: any) => ({ y: l.y, bottom: l.y + l.height }));

/** Each part of a sent message that ends past the top of a row below it: none, when the thread is laid out right. */
function crossings(app: any): string[] {
  const parts = ["id:user-message", "id:user-message-file", "id:sent-pictures"].flatMap((s) => boxes(app, s).map((b) => ({ ...b, s })));
  const rows = boxes(app, "id:activity");
  return parts.flatMap((part) => rows.filter((row) => part.y < row.y && part.bottom > row.y + 0.5).map((row) => `${part.s} y=${part.y} to ${part.bottom} crosses the row at ${row.y}`));
}

async function threadOf(body: string, opened = false) {
  let seq = 0;
  const events = Object.values(CARRIES).flatMap((attachments, i) => [
    { id: `u${i}`, seq: ++seq, timestamp: at(seq), kind: "user_message", role: "user", body, attachments },
    { id: `t${i}`, seq: ++seq, timestamp: at(seq), kind: "tool_call", role: "assistant", call_id: `c${i}`, tool_name: "Bash", title: `Ran step ${i}`, input: JSON.stringify({ command: "ls" }), status: "completed" },
  ]).filter((event) => event.kind !== "user_message" || event.body || (event.attachments as unknown[]).length);
  const app = await open(APP, { platform: "android", width: 390, height: 9000, storage: paired,
    host: phoneHost({ brain, conversations: { "brain-host": events }, replies: { codex_asset: { type: "codex_asset", data_url: SCREENSHOT } } }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.waitUntil(() => app.count("id:activity") === Object.keys(CARRIES).length, { timeout: 10_000 });
  await app.wait(600);
  if (opened) {
    for (let i = app.count("id:user-message-fold") - 1; i >= 0; i--) await app.press(`id:user-message-fold >> nth=${i}`);
    await app.wait(600);
  }
  return app;
}

describe("a sent message never draws into the row under it", () => {
  for (const [name, body] of Object.entries(BODIES)) {
    test(`${name} text, with nothing, a short or long file, two files, a picture, a picture and a file, three pictures`, async () => {
      const app = await threadOf(body);
      expect(crossings(app)).toEqual([]);
    }, 30_000);
  }

  test("a folded message opened, with every kind of attachment", async () => {
    const app = await threadOf(BODIES.folds, true);
    expect(app.count("label:Fold the message")).toBeGreaterThan(0);
    expect(crossings(app)).toEqual([]);
  }, 30_000);

  test("scrolled far up and back down through recycled rows, each still in its own", async () => {
    let seq = 0;
    const events = Array.from({ length: 24 }, (_, i) => [
      { id: `u${i}`, seq: ++seq, timestamp: at(seq), kind: "user_message", role: "user", body: i % 2 ? BODIES.cjk : BODIES.folds, attachments: i % 3 ? [file(LONG)] : [shot(`s${i}.png`), file(LONG)] },
      { id: `t${i}`, seq: ++seq, timestamp: at(seq), kind: "tool_call", role: "assistant", call_id: `c${i}`, tool_name: "Bash", title: `Ran step ${i}`, input: JSON.stringify({ command: "ls" }), status: "completed" },
    ]).flat();
    const app = await open(APP, { platform: "android", width: 390, height: 844, storage: paired,
      host: phoneHost({ brain, conversations: { "brain-host": events }, replies: { codex_asset: { type: "codex_asset", data_url: SCREENSHOT } } }) });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.waitFor("id:activity", { timeout: 10_000 });
    await app.wait(600);
    expect(crossings(app)).toEqual([]);
    // A drag at a time, as a person scrolls, to the top (the list stops a drag past its end).
    const drag = async (by: number) => app.scroll("id:activity", by).then(() => true, () => false);
    for (let i = 0; i < 20 && (await drag(-700)); i++);
    await app.wait(400);
    expect(app.count("id:activity")).toBeGreaterThan(0);
    expect(crossings(app)).toEqual([]);
    for (let i = 0; i < 20 && (await drag(700)); i++);
    await app.wait(400);
    expect(app.count("id:activity")).toBeGreaterThan(0);
    expect(crossings(app)).toEqual([]);
  }, 60_000);
});

describe("what a sent message carries", () => {
  async function sent(attachments: unknown[], body = "看一下这份") {
    const events = [{ id: "u1", seq: 1, timestamp: at(1), kind: "user_message", role: "user", body, attachments },
      { id: "a1", seq: 2, timestamp: at(2), kind: "assistant_message", role: "assistant", body: "On it." }];
    const app = await open(APP, { platform: "android", storage: paired,
      host: phoneHost({ brain, conversations: { "brain-host": events }, replies: { codex_asset: { type: "codex_asset", data_url: SCREENSHOT } } }) });
    await app.waitFor("text:On it.", { timeout: 10_000 });
    await app.wait(300);
    return app;
  }

  test("a file is a tile of its own above the words: its glyph and its name, no second line; a tap opens it in Mewla, not an edit", async () => {
    const app = await sent([file(LONG)]);
    expect(app.count("id:user-message >> id:user-message-file")).toBe(0);
    expect(app.texts()).not.toContain("Spreadsheet");
    expect(app.layout("id:user-message-file")!.height).toBe(64);
    expect(app.count(`label:Open ${LONG}`)).toBe(1);
    expect(app.layout("id:user-message-file")!.y).toBeLessThan(app.layout("id:user-message")!.y);
    await app.press("id:user-message-file");
    await app.waitFor("id:file-preview", { timeout: 10_000 });
    expect(app.shows("id:edit-chip")).toBe(false);
  }, 20_000);

  test("several pictures sit in rows of two, each a framed square (one alone keeps its shape: sentPictureBox)", async () => {
    const app = await sent([shot("p1.png"), shot("p2.png"), shot("p3.png")]);
    await app.waitUntil(() => app.count("id:chat-image") === 3, { timeout: 10_000 });
    const boxes = Array.from({ length: 3 }, (_, i) => app.layout(`id:chat-image >> nth=${i}`)!);
    expect(new Set(boxes.map((box) => box.y)).size).toBe(2);
    expect(boxes.every((box) => box.width === 120 && box.height === 120)).toBe(true);
  }, 20_000);
});
