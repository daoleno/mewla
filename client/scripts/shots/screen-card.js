// An agent's screen in Brain's chat (--entry ui/fixture/ScreenCardApp.tsx): the card under its Work's name, one press to
// the full view, closed again; done, the card is the last picture. Phone light and dark, then a wide window.
await app.waitFor("id:agent-screen", { timeout: 20000 });
await app.waitFor("text:/Reading lakesiderail/", { timeout: 10000 });
await app.wait(900);
await shot("1-card");
await app.setViewport(390, 844);
await app.setColorScheme("light");
await app.wait(300);
await app.press("id:agent-screen");
await app.waitFor("id:agent-view-title");
await app.wait(700);
await snap("2-view");
await app.setColorScheme("dark");
await app.wait(300);
await snap("2-view-dark");
await app.setColorScheme("light");
await app.press("label:Back");
await app.waitFor("id:agent-view", { state: "gone", timeout: 5000 });
await app.setViewport(1280, 800);
await app.wait(300);
await app.press("id:agent-screen");
await app.waitFor("id:agent-view-title");
await app.wait(700);
await snap("3-view-wide");
await app.press("label:Back");
await app.waitFor("id:agent-view", { state: "gone", timeout: 5000 });
// Large text: the card's two lines and the view's header give way, nothing is cut off.
await app.setViewport(390, 844);
await app.host.send("fixture.text", 1.6);
await app.wait(500);
await snap("4-large-card");
await app.press("id:agent-screen");
await app.waitFor("id:agent-view-title");
await app.wait(700);
await snap("4-large-view");
