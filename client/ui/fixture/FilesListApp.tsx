// A Workspace folder of long names that share their start, as a folder of screenshots has them: folders, pictures,
// notes and a short name (client/scripts/shots/files-list.js, with --entry). Invented names. Never bundled.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { openPage } from "../shell/nav";
import { scenario } from "./scenario";

const base = scenario();
const folder = "worklog/followup";
const entry = (kind: "directory" | "file", name: string, size?: number) => ({ kind, name, path: `${folder}/${name}`, size });
const entries = [
  entry("directory", "captures"),
  entry("directory", "release-candidate-proof-windows"),
  entry("file", "RESULT.md", 4_312),
  entry("file", "preview-gift-friend-renew-after.png", 75_160),
  entry("file", "preview-gift-friend-renew-checkout.png", 51_710),
  entry("file", "preview-gift-friend-upgrade-after.png", 62_260),
  entry("file", "preview-gift-friend-upgrade-checkout.png", 65_540),
  entry("file", "preview-gift-invite-second-round-rules.png", 178_180),
  entry("file", "quarterly review notes and next steps (2).md", 18_944),
  entry("file", "季度复盘与下一步计划讨论记录-最终版.md", 9_216),
  entry("file", "walkthrough-recording-second-take.mp4", 8_912_896),
  entry("file", "package.json", 1_024),
  entry("file", "build.log", 58_982),
];
const daemon = new FakeDaemon({
  ...base,
  replies: { ...base.replies, brain_workspace_tree: { type: "brain_workspace_tree", workspace_tree: { workspace: "/home/me/brain", path: folder, entries } } },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
setTimeout(() => openPage({ name: "files-workspace", trail: [folder] }), 6_000);
