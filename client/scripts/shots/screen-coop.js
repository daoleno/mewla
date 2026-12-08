// The person and the agent share its screen (--entry ui/fixture/ScreenCoopApp.tsx): the floating window over Brain's
// thread comes with its controls (title, Stop, Hide, Open), then fades to the picture alone; hidden, the Computer page's Screen row has
// the monitor icon, Screen's stage on the agent's browser window has Stop and no Take over, and an agent on a Mac's own screen offers Watch
// (the monitor icon) and Stop.
await app.waitFor("id:screen-float", { timeout: 20000 });
await app.wait(600);
await snap("1-float-controls");
await app.waitFor("id:screen-float-controls", { state: "gone", timeout: 10000 });
await app.wait(300);
await shot("2-float");
await app.drag("id:screen-float-picture", { x: 0, y: 0 }); // no button on the picture: a touch that does not move is the tap
await app.waitFor("id:screen-float-controls");
await app.press("id:screen-float-hide");
await app.press("id:home-cat");
await app.waitFor("text:Screen", { timeout: 10000 });
await app.wait(400);
await shot("3-computer-screen-row");
await app.press("text:Screen");
await app.waitFor("id:display-flaky", { timeout: 10000 });
await app.host.send("app.socketPush", { message: { type: "reflow", on: true, host: "accounts.example.com" } });
await app.wait(600);
await shot("4-stage");
await app.host.send("fixture.mac", {});
await app.back();
await app.press("text:Screen");
await app.waitFor("id:screen-agents", { timeout: 10000 });
await app.wait(400);
await shot("5-agent-card");
