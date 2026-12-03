// Brain's question on a Work (--entry ui/fixture/QuestionCardApp.tsx): the card at rest on the phone and the desktop.
// The owner's 12-03 complaint was a desktop card whose rows gave no sign they were buttons; the pointer, keys and the
// pressed and taken states are in ui/chat/Requests.test.tsx, a real mouse is `nsh dev --target web --port N` on the entry.
await app.waitFor("id:work-asks", { timeout: 20000 });
await app.wait(500);
await shot("question-card");
