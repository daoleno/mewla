// The files of a message being written, every state (--entry ui/fixture/AttachmentsApp.tsx): one photo going up, up and
// failed, four photos, a photo and a PDF, a video and files, and a sent message with pictures and files; phone light and dark, desktop.
await app.waitFor("id:composer", { timeout: 20000 });
for (const state of ["uploading", "ready", "failed", "four", "mixed", "files"]) {
  await app.press(`id:state-${state}`);
  await app.waitFor("id:attachment-tray");
  await app.wait(600);
  await shot(state);
}
await app.press("id:state-failed");
await app.wait(300);
await app.press(/* the tile */ "id:attachment-tray >> label:Retry upload of Photo 2026-12-24 13.32.00.jpg");
await app.waitFor("id:attachment-reason");
await snap("failed-reason");
await app.press("id:state-ready");
await app.press("id:state-sent");
await app.wait(600);
await shot("sent-beside");
await app.press("id:state-sent");
await app.press("id:state-files");
await app.press("id:state-mac");
await app.setViewport(1280, 800);
await app.wait(600);
await snap("mac-chips");
