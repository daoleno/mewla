// A person writing to a delegated Worker (Adam 12-04), with --entry ui/fixture/PersonFollowUpApp.tsx:
// 1 the Worker's Session with a long background typed and not sent; 2 the Session ended under it: its name, chat and
// the text stay, the header says Ended; 3 a closed Work's Worker that ended, opened from Work detail: its conversation,
// read only.
const background = "Background for this task: staging needs the new build too, and keep the old preview up until Friday; QA tests there first.";
await app.waitFor("id:composer", { timeout: 20000 });
await app.host.send("links.open", { url: "mewla://sessions/mh-deploy" });
await app.waitFor("text:Deployed the preview build: https://preview.atlas-api.dev (build 412, all checks green).", { timeout: 10000 });
await app.type("id:composer", background);
await app.wait(500);
await shot("1-typing-in-a-worker");
await app.host.send("app.daemonPush", { type: "worker_session_archived", worker_session: { id: "mh-deploy" } });
await app.wait(1200);
await shot("2-session-ended-under-the-text");
await app.host.send("links.open", { url: "mewla://brain/work/w-rename" });
await app.waitFor("id:work-workers-row", { timeout: 10000 });
await app.press("id:work-workers-row");
await app.wait(500);
await shot("3-closed-work");
await app.press("id:work-worker");
await app.waitFor("text:Added a /billing → /invoices redirect, dated to expire on 12-18, with a test.", { timeout: 10000 });
await app.wait(500);
await shot("4-ended-worker-conversation");
