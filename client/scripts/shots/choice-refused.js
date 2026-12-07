// A Submit the computer refuses while the question is still open (--entry ui/fixture/ChoiceRefusedApp.tsx; owner
// 12-08, the card that stayed on its spinner's error with nowhere to go). Shot: the review step after the refusal, with
// the daemon's words and the button that opens the Session. It fails when that button is missing.
await app.waitFor("id:request-card", { timeout: 20000 });
await app.wait(500);
await app.press("id:choice-option-1");
await app.waitFor("id:choice-submit");
await app.press("id:choice-submit");
await app.waitFor("id:choice-open-terminal", { timeout: 10000 });
await app.wait(400);
if (!app.texts().includes("The Terminal doesn't show this question; answer it there.")) throw new Error("the refusal's words are missing");
await shot("choice-refused");
