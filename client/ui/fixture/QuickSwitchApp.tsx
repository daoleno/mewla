// The app on six computers, each answered by the scripted daemon as itself (`computers` is what the one dialed sees of
// the others), for scripts/shots/quick-switch.sh. Never bundled: App.tsx is the app's entry and does not import this.
import "./seedSix";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";
import { SIX } from "./sixComputers";

const daemons = SIX.map((here) => {
  const base = scenario();
  return new FakeDaemon({
    ...base,
    computers: {
      open_requests: here.open, system: { os: here.os, distro: "distro" in here ? here.distro : undefined },
      computers: SIX.filter((c) => c !== here).map((c) => ({ daemon_id: c.id, name: c.name, os: c.os, distro: "distro" in c ? c.distro : undefined, online: c.online, open_requests: c.open, ...(c.online ? {} : { last_seen: new Date(Date.now() - 5 * 3_600_000).toISOString() }) })),
    },
  });
});
installPlatform({ ...platform(), openSocket: (url: string) => (daemons[Number(new URL(url).port) - 1] ?? daemons[0]!).open() });
