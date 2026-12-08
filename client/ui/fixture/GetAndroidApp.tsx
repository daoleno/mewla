// The new app on a phone with no computer yet, for the pictures on mewla.ai/get/android
// (client/scripts/shots/get-android.js, with --entry): the welcome screen and "Pair this phone?".
// Never bundled: App.tsx is the app's entry and does not import this.
import { host } from "nsh";
import "../App";
import { pairingScopeCopy } from "../../core/pairFlow";
import { pairingAsk } from "../pairing";

host.on("app.showPairAsk", () =>
  pairingAsk.set({ copy: pairingScopeCopy("phone", { name: "Studio desktop", host: "https://quiet-otter-3f9a.m.mewla.ai" }), answer: () => {} }));
