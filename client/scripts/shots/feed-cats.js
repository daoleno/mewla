// Every pet on Brain's message box (Labs, Feed) in each of its poses, light and dark. One run has 30 s, so one pet a run: put it in PETS.
//   client/scripts/shots.sh --entry "$PWD/ui/fixture/FeedApp.tsx" scripts/shots/feed-cats.js
// `<pet>-<pose>.<scheme>.png` each.
await app.waitFor("id:box-cat", { timeout: 20000 });
await app.host.send("feed.cat", { long: true });
const one = async (name) => {
  for (const scheme of ["light", "dark"]) { await app.setColorScheme(scheme); await app.wait(250); await app.screenshot(`${name}.${scheme}.png`); }
};
await app.setViewport(390, 420);
const PETS = ["p12"];
for (const pet of PETS) {
  await app.host.send("feed.cat", { pet });
  await app.host.send("feed.now", { rounds: [{ id: `n-${pet}`, made_at: new Date().toISOString(), cards: [{ id: "fc-20", headline: "A lamp", why: "", url: "https://example.com/fc-20", source: "light.example.com", published: "2030-03-04" }] }] });
  await app.wait(400);
  await one(`${pet}-news`);
  await app.host.send("feed.now", { rounds: [] });
  await app.wait(4200);
  await one(`${pet}-rest`);
  await app.type("id:composer", "Move dinner to eight");
  await app.wait(900);
  await one(`${pet}-type`);
  await app.clear("id:composer");
  await app.host.send("feed.cat", { works: true });
  await app.wait(1900);
  await one(`${pet}-work`);
  await app.host.send("feed.cat", { works: false, asks: true });
  await app.wait(2600);
  await one(`${pet}-ask`);
  await app.host.send("feed.cat", { asks: false });
  await app.scroll("id:brain-chat", -500);
  await app.wait(2600);
  await one(`${pet}-down`);
  await app.scroll("id:brain-chat", 3000);
  await app.wait(1500);
}
