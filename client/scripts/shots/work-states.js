// A running, a needs-you and a closed-with-unmet Work page (--entry ui/fixture/WorkStateApp.tsx): the state line and the
// outcomes list say it all, no sentence between the head and the next block.
await app.waitFor("id:composer", { timeout: 20000 });
for (const [name, id] of [["running", "w-run"], ["needs", "w-q"], ["closed", "w-old"]]) {
  await app.host.send("links.open", { url: `mewla://brain/work/${id}` });
  await app.waitFor("id:work-detail", { timeout: 10000 });
  await app.wait(800);
  await shot(`work-${name}`);
  await app.press("id:nav-back").catch(() => {});
  await app.wait(300);
}
