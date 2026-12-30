import { describe, expect, open, test } from "nsh/test";
import { comicLabel, menuIcon, messageMenu, selectionMenu } from "../chat/Timeline";
import comicIcon from "../icons/menu/comic.png";
import copyIcon from "../icons/menu/copy.png";
import { answering, phoneHost } from "../testing/fixtures";

// The comics scene (ComicsApp.tsx) as a person uses it: what the app asks the computer for, and never asks by itself.
const MOMENT = "室友群里：\nA：谁吃了我的布丁？自己站出来\nB：不是我\nA：盘子还是热的\nB：很好吃";
const first = { state: "ready", title: "自己站出来", captions: ["谁吃了我的布丁？", "自己站出来。", "很好吃。", "下次买两个。"], picture: "/state/comics/1.jpg", marked: "/state/comics/1-cat.jpg" };
const second = { ...first, title: "陪葬", picture: "/state/comics/2.jpg", marked: "/state/comics/2-cat.jpg" };
const done = { state: "ready", more: true, left: ["林小满", "栖木公寓"], takes: [first] };

async function scene(params: Record<string, unknown> = {}, onDialog: () => string = () => "Cancel", files: Parameters<typeof phoneHost>[1] = {}) {
  const app = await open("./ComicsApp.tsx", { platform: "android", width: 390, height: 844, host: { ...phoneHost({}, { "app.comicsAsked": () => null, ...files }), params } });
  app.onDialog(onDialog);
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.waitFor("id:reply", { timeout: 10_000 });
  await app.wait(300);
  return app;
}
type Scene = Awaited<ReturnType<typeof scene>>;
const asked = (app: Scene) => app.host.posts().filter((post) => post.name === "app.comicsAsked").map((post) => post.data as Record<string, unknown>);
const row = async (app: Scene, comic: Record<string, unknown>) => {
  await app.host.send("comics.row", comic);
  await app.wait(300);
};

describe("comics", () => {
  test("a held message offers one while comics are on: all its words, and its picture when that is a file on the computer", () => {
    const made: unknown[] = [];
    const menu = (path?: string) => messageMenu(() => MOMENT, { onComic: (source: unknown) => made.push(source) } as never, () => path) as { label: string; onSelect: () => void }[];
    expect(menu().map((item) => item.label)).toEqual([comicLabel(), "Copy message"]);
    // An iPhone's menu has room for a short word only (Timeline's comicLabel).
    expect([comicLabel("ios"), comicLabel("android")]).toEqual(["Comic", "Make a comic"]);
    menu("/state/uploads/a.jpg")[0]!.onSelect();
    menu("https://example.com/a.jpg")[0]!.onSelect();
    expect(made).toEqual([{ text: MOMENT, picture: "/state/uploads/a.jpg" }, { text: MOMENT, picture: undefined }]);
    expect((messageMenu(() => MOMENT, {} as never) as { label: string }[]).map((item) => item.label)).toEqual(["Copy message"]);
  });

  test("a right click on a Mac offers one of the whole message", async () => {
    const app = await open("./ComicsApp.tsx", { platform: "macos", width: 1280, height: 844, host: { ...phoneHost({}, { "app.comicsAsked": () => null }), params: {} } });
    await app.waitFor("id:holdable", { timeout: 10_000 });
    await app.wait(500);
    await app.rightClick("id:holdable >> nth=0");
    await app.waitFor("id:hold-comic");
    await app.press("id:hold-comic");
    await app.waitUntil(() => asked(app).some((body) => body.action === "make" || typeof body.text === "string"));
  }, 40_000);

  test("each of the app's items in a message's menu has an icon on Android, and words alone elsewhere", () => {
    const menu = messageMenu(() => MOMENT, { onComic: () => {} } as never) as ReturnType<typeof menuIcon>[];
    expect(menu.map((item) => item.icon)).toEqual([menuIcon("comic").icon, menuIcon("copy").icon]);
    // Full-colour pictures (core/menuIcons.test.ts looks at them): NSH would draw an SVG in the menu's one ink.
    expect([menuIcon("comic", "android"), menuIcon("copy", "android")]).toEqual([{ icon: comicIcon }, { icon: copyIcon }]);
    expect([comicIcon, copyIcon].map((icon) => icon.url)).toEqual(["asset:/icons/menu/comic.png", "asset:/icons/menu/copy.png"]);
    expect([menuIcon("copy", "ios"), menuIcon("copy", "macos")]).toEqual([{}, {}]);
  });

  test("the menu on a message's words begins with the system's Copy and Select all; a Mac keeps the system's own whole once words are selected", () => {
    const names = (menu: ReturnType<typeof selectionMenu>) => menu.items()?.map((item) => ("role" in item && item.role) || ("label" in item && item.label));
    const items = () => messageMenu(() => MOMENT, {} as never);
    const phone = selectionMenu(items, false);
    expect(names(phone)).toEqual(["copy", "selectAll", "Copy message"]);
    expect(phone.selected).toBeUndefined();
    const mac = selectionMenu(items, true);
    expect(names(mac)).toEqual(["copy", "selectAll", "Copy message"]);
    mac.selected!({ text: "the pudding" });
    expect(mac.items()).toBeUndefined();
    mac.selected!({ text: "" });
    expect(names(mac)).toEqual(["copy", "selectAll", "Copy message"]);
  });

  test("going to the empty sheet asks for one more ending, once; the row changing or the window growing asks for nothing", async () => {
    const app = await scene();
    await row(app, { state: "ready", takes: [{ state: "drawing" }] });
    expect(app.shows("id:comic-doing")).toBe(true);
    await row(app, done);
    await app.waitFor("id:comic-picture", { timeout: 5_000 });
    await app.setViewport(1280, 800);
    await app.wait(500);
    await app.setViewport(390, 844);
    await app.wait(500);
    // The dots only step: the empty sheet waits there to be tapped.
    await app.press("id:comic-dots");
    await app.wait(700);
    await app.press("id:comic-dots");
    await app.wait(700);
    expect(asked(app)).toEqual([]);
    await app.drag("id:comic-picture", { x: -260, y: 0 }, { hold: 0 });
    await app.waitUntil(() => asked(app).length > 0);
    await app.wait(500);
    expect(asked(app)).toEqual([{ action: "next", id: "mc-1" }]);
    // The second comes: the first is a swipe back, and neither way asks for a third (that is the sheet after it).
    await row(app, { ...done, takes: [first, second] });
    await app.drag("id:comic-page-1", { x: 260, y: 0 }, { hold: 0 });
    await app.wait(500);
    expect(asked(app)).toHaveLength(1);
  }, 20_000);

  test("Change takes the next words for the comic, not for Brain; a refusal gives them back", async () => {
    const app = await scene();
    await row(app, done);
    await app.waitFor("id:comic-change");
    await app.press("id:comic-change");
    await app.waitFor("id:comic-change-chip");
    await app.host.send("comics.refuse", "This comic is still being drawn.");
    await app.type("id:composer", "最后一句冷一点");
    await app.press("label:Send");
    await app.waitFor("text:This comic is still being drawn.");
    expect(app.shows("id:comic-change-chip")).toBe(true);
    await app.host.send("comics.refuse", "");
    await app.press("id:brain-toast");
    await app.press("label:Send");
    await app.waitUntil(() => asked(app).length === 2);
    expect(asked(app)[1]).toEqual({ action: "change", id: "mc-1", take: 0, text: "最后一句冷一点" });
    await app.waitUntil(() => !app.shows("id:comic-change-chip"));
    expect(app.count("id:user-message")).toBe(1);
    await row(app, { ...done, takes: [{ ...first, asked: "最后一句冷一点" }] });
    expect(app.shows("id:comic-asked")).toBe(true);
    expect(app.shows("id:comic-share")).toBe(false);
    await row(app, { ...done, takes: [{ ...second, undo: true }] });
    await app.press("id:comic-undo");
    await app.waitUntil(() => asked(app).length === 3);
    expect(asked(app)[2]).toEqual({ action: "undo", id: "mc-1", take: 0 });
  }, 20_000);

  test("what Brain's agent suggests as the next prompt is not offered while the words go to the comic", async () => {
    const app = await scene({ suggests: "put the lid back on" });
    await row(app, done);
    await app.waitFor("id:composer-suggestion");
    await app.press("id:comic-change");
    await app.waitFor("id:comic-change-chip");
    await app.waitUntil(() => !app.shows("id:composer-suggestion"));
    await app.press("id:comic-change-cancel");
    await app.waitFor("id:composer-suggestion");
  }, 20_000);

  test("the sheet stays under the system's share sheet, and closes after a Save", async () => {
    const shared: unknown[] = [];
    const app = await scene({}, undefined, { "files.canSaveImage": () => true, "files.shareImage": (data: unknown) => (shared.push(data), true), "files.saveImage": () => ({ name: "comic.jpg", where: "Photos" }) });
    await row(app, done);
    await app.waitFor("id:comic-share");
    await app.press("id:comic-share");
    await app.waitFor("id:comic-share-share");
    await app.press("id:comic-share-share");
    await app.waitUntil(() => shared.length === 1);
    await app.wait(500);
    expect(app.shows("id:comic-share-sheet")).toBe(true);
    await app.press("id:comic-share-save");
    await app.waitUntil(() => !app.shows("id:comic-share-sheet"));
  }, 20_000);

  test("a Save that failed says so in the sheet it was asked in", async () => {
    const app = await scene({}, undefined, { "files.canSaveImage": () => true, "files.saveImage": () => { throw new Error("The gallery did not take the picture."); } });
    await row(app, done);
    await app.waitFor("id:comic-share");
    await app.press("id:comic-share");
    await app.waitFor("id:comic-share-save");
    await app.press("id:comic-share-save");
    await app.waitFor("id:comic-share-note");
    expect(app.shows("id:comic-share-sheet")).toBe(true);
  }, 20_000);

  test("a change that did not come is tried again as it was asked", async () => {
    const app = await scene();
    await row(app, { ...done, takes: [{ ...first, note: "I can change the words under one panel." }] });
    await app.waitFor("id:comic-note");
    expect(app.shows("id:comic-change-again")).toBe(false);
    await row(app, { ...done, takes: [{ ...first, note: "The change didn’t come.", again: true }] });
    await app.press("id:comic-change-again");
    await app.waitUntil(() => asked(app).length === 1);
    expect(asked(app)[0]).toEqual({ action: "again", id: "mc-1", take: 0 });
  }, 20_000);

  test("a comic is deleted after asking, drawn or not, and with comics off too", async () => {
    let answer = "Cancel";
    const app = await scene({ comics: false }, () => answer);
    await row(app, { state: "broke", say: "I couldn’t write this one." });
    await answering(app, () => app.press("id:comic-delete"));
    await app.wait(300);
    // Beside a second ending that did not come it would read as dropping that page: Share has it for the whole comic.
    await row(app, { ...done, takes: [first, { state: "broke", say: "The drawing didn’t come." }] });
    await app.waitFor("text:The drawing didn’t come.");
    expect(app.shows("id:comic-delete")).toBe(false);
    answer = "Delete";
    expect(asked(app)).toEqual([]);
    await row(app, done);
    await app.waitFor("id:comic-share");
    await app.press("id:comic-share");
    await app.waitFor("id:comic-sheet-delete");
    await answering(app, () => app.press("id:comic-sheet-delete"));
    await app.waitUntil(() => asked(app).length === 1);
    expect(asked(app)).toEqual([{ action: "delete", id: "mc-1" }]);
    await app.waitUntil(() => !app.shows("id:comic-share-sheet"));
  }, 20_000);

  test("Share shows what was left out; the mark comes off", async () => {
    const app = await scene();
    await row(app, done);
    await app.waitFor("id:comic-share");
    await app.press("id:comic-share");
    await app.waitFor("id:comic-share-sheet");
    await app.press("id:comic-left");
    await app.waitFor("text:林小满");
    await app.press("id:comic-mark");
    expect(asked(app)).toEqual([]);
  }, 20_000);

  test("a moment that is not for laughing is only words; one that did not come is asked again; off, a comic is only looked at", async () => {
    const app = await scene();
    await row(app, { state: "refused", say: "这句我想原样留着，不画了。" });
    await app.waitFor("text:这句我想原样留着，不画了。");
    expect(app.shows("id:comic-page-0")).toBe(false);
    await row(app, { state: "ready", more: true, takes: [{ state: "broke", say: "The drawing didn’t come." }] });
    await app.press("id:comic-again");
    await app.waitUntil(() => asked(app).length === 1);
    expect(asked(app)[0]).toEqual({ action: "again", id: "mc-1", take: 0 });
    const off = await scene({ comics: false });
    await row(off, done);
    await off.waitFor("id:comic-share");
    expect(off.shows("id:comic-change")).toBe(false);
    // An empty sheet would wait for an ending nobody can ask for.
    expect(off.shows("id:comic-page-1")).toBe(false);
  }, 20_000);
});
