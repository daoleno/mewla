// Needs you, answered in its own rows (client/scripts/shots/answer-in-place.js, with --entry; or `nsh dev --target web
// --port N fixture/AnswerInPlaceApp.tsx` for a real mouse): every kind of question at once. Brain's asks (something to do
// with a long list of links in Chinese, two with answers, one of them for a Work), a Work's own question, a Worker's
// question, a plan, a command to allow and a sign-in. All of it is made up.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { answerScene } from "./answerScene";
import { scenario } from "./scenario";

const daemon = new FakeDaemon({ ...scenario(), ...answerScene(scenario()) });
installPlatform({ ...platform(), openSocket: () => daemon.open() });
