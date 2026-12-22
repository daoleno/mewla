// A comic in Brain's thread (--entry ui/fixture/ComicsApp.tsx) that was not made, and one whose drawing did not come.
await app.waitFor("id:composer", { timeout: 20000 });
const row = async (comic) => { await app.host.send("comics.row", comic); await app.wait(600); };
await row({ state: "refused", say: "这句我想原样留着，不画了。" });
await shot("comic-refused");
await row({ state: "ready", takes: [{ state: "broke", say: "The drawing didn’t come." }], more: true });
await shot("comic-broke");
const first = { state: "ready", title: "自己站出来", captions: ["谁吃了我的布丁？", "自己站出来。", "很好吃。", "下次买两个。"], picture: "/state/comics/1.jpg", marked: "/state/comics/1-cat.jpg", note: "The change didn’t come.", again: true };
await row({ state: "ready", takes: [first], more: true });
await shot("comic-change-lost");
await row({ state: "broke", say: "I couldn’t write this one." });
await shot("comic-not-written");
