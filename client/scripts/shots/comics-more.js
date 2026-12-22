// A comic in Brain's thread (--entry ui/fixture/ComicsApp.tsx): another ending, shared.
await app.waitFor("id:composer", { timeout: 20000 });
const row = async (comic) => { await app.host.send("comics.row", comic); await app.wait(500); };
const crossed = ["猫板着脸当侦探，给室友的嘴边抹上焦糖", "室友打开冰箱找新布丁，盘子里端坐着猫", "猫一爪按住一个，再把空盘子推给她"];
const first = { state: "ready", title: "自己站出来", captions: ["谁吃了我的布丁？", "自己站出来。", "很好吃。", "下次买两个。"], picture: "/state/comics/1.jpg", marked: "/state/comics/1-cat.jpg" };
const second = { state: "ready", title: "陪葬", captions: ["一", "二", "三", "四"], picture: "/state/comics/2.jpg", marked: "/state/comics/2-cat.jpg" };
const done = { state: "ready", crossed, left: ["林小满", "栖木公寓"], more: true, takes: [first] };
await row({ ...done, takes: [{ ...first, undo: true }, second] });
await app.wait(600);
await shot("comic-two");
await app.waitFor("id:comic-share");
await app.press("id:comic-share");
await app.waitFor("id:comic-share-sheet");
await app.wait(600);
await app.waitFor("id:comic-left");
await app.press("id:comic-left");
await app.wait(200);
await shot("comic-share");
