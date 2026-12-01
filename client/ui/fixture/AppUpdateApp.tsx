// The app on the fixture's computer with a newer release of itself waiting, for the update-hint shots
// (client/scripts/shots/app-update-hint.js, with --entry): the cat's ink dot, and the Settings it opens.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { host, signal } from "nsh";
import "../App";
import type { AppUpdateState } from "../../core/update/appUpdate";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { bindAppUpdate } from "../update/update";
import { scenario } from "./scenario";

const daemon = new FakeDaemon({ ...scenario(), admitsInput: { reply: "On it." } });
installPlatform({ ...platform(), openSocket: () => daemon.open() });
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));

const update = { version: "0.4.41", versionCode: 41099, fileName: "mewla-android-arm64-v0.4.41.apk", url: "https://example.invalid/x.apk", sha256: "c".repeat(64), size: 1 };
const state = signal<AppUpdateState>({ kind: "available", update });
bindAppUpdate({ state, pending: () => "update" in state(), start: () => {}, press: () => {} });
