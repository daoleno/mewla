// The real app against a real computer, for the App Store review video (scripts/shots/appstore-video.sh): App.tsx as it
// ships, with only the device key kept in memory, because NSH's iOS development host has no Mewla Keychain bridge (as
// FixtureApp.tsx). Pairing, the connection and everything shown come from the throwaway daemon the lane starts.
// `video.pair` ({ url }) reads that daemon's pairing link from the lane's loopback server and pairs with it as a tapped
// link does (the simulator's clipboard does not reach NSH's); `video.open` ({ url }) reads a Session's link there and
// opens it as a tapped notification does. Never bundled: App.tsx is the app's entry and does not import this.
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { pairFromText } from "../pairing";
import { openNotificationLink } from "../push/push";

const secure = new Map<string, string>();
installPlatform({
  ...platform(),
  secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
});
host.on<{ url?: string }>("video.pair", async (payload) => {
  if (!payload?.url) return;
  const link = (await (await fetch(payload.url)).text()).trim();
  if (link) await pairFromText(link);
});
host.on<{ url?: string }>("video.open", async (payload) => {
  if (!payload?.url) return;
  const link = (await (await fetch(payload.url)).text()).trim();
  if (link) openNotificationLink(link);
});
