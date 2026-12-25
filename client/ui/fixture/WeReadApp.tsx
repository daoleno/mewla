// WeRead on the Extensions page (client/scripts/shots/weread.js, with --entry): the service not yet connected, its one
// field, and the account once the key is in. An invented nickname and a made-up key.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const catalog = [
  { id: "notion", name: "Notion", available: true, setup_url: "", description: "Pages, search and workspace content" },
  { id: "weread", name: "WeRead", available: true, setup_url: "https://weread.qq.com/r/weread-skills", description: "Your bookshelf, highlights, notes and reading time" },
  { id: "linear", name: "Linear", available: true, setup_url: "", description: "Issues, projects and team activity" },
  { id: "github", name: "GitHub", available: true, setup_url: "", description: "Repositories, issues and pull requests" },
];
const account = {
  id: "weread-1", integration: "weread", name: "Lin", identity: "Lin", enabled: true, status: "connected", history: [],
  access: { read: "allowed", write: "off", allowed: 17, tools: 18 },
};
let accounts: (typeof account)[] = [];

const daemon = new FakeDaemon({
  ...scenario(),
  connections: (request) => {
    if (request.action === "add") {
      accounts = [account];
      return { account };
    }
    return { catalog, accounts };
  },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
