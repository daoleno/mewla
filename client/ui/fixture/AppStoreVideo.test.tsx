import { open, test } from "nsh/test";

// The App Store review video's walk (scripts/shots/appstore-video.sh, on a Mac): the real app pairs with the lane's
// throwaway computer as a tapped pairing link does, asks Brain what is running, shows the Sessions tray, and opens the
// Session as a tapped notification does. The lane records the simulator between the video-*.ready.png markers this
// writes. Headless (nothing is drawn, no computer) it only opens the first screen.
const LANE = "http://127.0.0.1:19894";
test("the review video: pair, Brain, the tray, a Session", async () => {
  const app = await open("./AppStoreVideoApp.tsx", { network: "live" });
  await app.waitFor("id:scan-now", { timeout: 120_000 });
  const drawn = await app.screenshot("video-1-start.ready.png").then(() => true, () => false);
  if (!drawn) return;
  await app.wait(3_000);
  await app.host.send("video.pair", { url: `${LANE}/video-link` });
  await app.waitFor("id:pair-confirm-yes", { timeout: 30_000 });
  await app.wait(2_000);
  await app.press("id:pair-confirm-yes");
  await app.waitFor("id:open-brain", { timeout: 90_000 });
  await app.wait(2_500);
  await app.press("id:open-brain");
  await app.waitFor("id:composer", { timeout: 60_000 });
  await app.wait(3_000);
  // A letter at a time: the simulator takes a whole line at once, and the video would show the question already sent.
  for (const letter of "What is running on this computer?") {
    await app.type("id:composer", letter);
    await app.wait(60);
  }
  await app.wait(1_500);
  await app.press("id:send");
  // Brain's answer, not the Work's card: its first message can take several seconds.
  await app.waitUntil(() => app.texts().some((text) => text.includes("One Session is running")), { timeout: 90_000 });
  await app.wait(5_000);
  await app.press("id:state-control");
  await app.wait(3_500);
  await app.host.send("video.open", { url: `${LANE}/video-session` });
  await app.wait(9_000);
  await app.screenshot("video-2-end.ready.png");
  await app.wait(2_000);
}, 600_000);
