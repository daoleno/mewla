// A Work's decision whose words name a file of Brain's workspace (--entry ui/fixture/WorkLinksApp.tsx): the path in the
// question and in an outcome is a link; one tap opens the file, and Back returns to the Work.
await app.waitFor("id:composer", { timeout: 20000 });
await app.host.send("links.open", { url: "mewla://brain/work/w-links" });
await app.waitFor("id:work-ask", { timeout: 10000 });
await app.wait(1500);
await shot("work-links");
await app.press("id:work-ask >> text:worklog/pay-plan-1218/FEEDBACK-review.md");
await app.waitFor("id:file-preview", { timeout: 10000 });
await app.wait(800);
await shot("work-links-opened");
