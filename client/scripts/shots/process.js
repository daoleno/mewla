// A Work's Process (12-17), with --entry ui/fixture/ProcessApp.tsx: 1 a Work judged before steps with its Worker
// running; 2 judged rounds (a note, pull requests) with the Worker running; 3 a finished Work, no Worker running.
await app.waitFor("id:composer", { timeout: 20000 });
for (const [id, name] of [["w-lines", "1-lines-running"], ["w-steps", "2-rounds-running"], ["w-ended", "3-lines-ended"]]) {
  await app.host.send("links.open", { url: `mewla://brain/work/${id}` });
  await app.waitFor("id:work-process", { timeout: 10000 });
  await app.wait(600);
  if (!app.count("id:work-process-body")) await app.press("id:work-process");
  await app.waitFor("id:work-process-body", { timeout: 10000 });
  if (app.count("id:work-process-earlier")) await app.press("id:work-process-earlier");
  await app.scroll("id:work-process", 600);
  await app.wait(500);
  await shot(name);
}
