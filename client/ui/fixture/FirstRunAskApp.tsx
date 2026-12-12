// The app on a phone with no computer yet, asked "Pair this phone?" by a made-up computer, as mewla.ai/get/android shows it
// (scripts/shots/product-shots.sh). Never bundled: App.tsx is the app's entry.
import "./firstRunSeed";
import "../App";
import { pairingScopeCopy } from "../../core/pairFlow";
import { pairingAsk } from "../pairing";

setTimeout(() => pairingAsk.set({ copy: pairingScopeCopy("phone", { name: "Studio desktop", host: "https://quiet-otter-3f9a.m.mewla.ai" }), answer: () => {} }), 1500);
