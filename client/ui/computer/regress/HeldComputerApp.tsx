// Test only: the whole app on the scripted computer (FakeDaemonApp.tsx) with heldComputer.ts's hand on its answers.
// Installed by a call (a bare import of the patch would be dropped by the bundler); in place before the app's first
// request is answered.
//
// `host: { params: { receiver: { at, daemon } } }`: a second scripted computer of its own state, answering sockets to an
// address containing `at` (a paired computer the app switches to), so what that computer lists and serves is its own,
// never the first one's. Each frame it gets is also posted as `app.testFrame` `{type: "held:receiver", of}`.
import { host } from "nsh";
import { installHolds } from "./heldComputer";
import "../../FakeDaemonApp";
import { installPlatform, platform } from "../../../core/platform";
import { FakeDaemon, type FakeDaemonState } from "../../testing/fakeDaemon";

installHolds();

const receiverParam = (host.params as { receiver?: { at: string; daemon: FakeDaemonState } }).receiver;
if (receiverParam) {
  const receiver = new FakeDaemon(receiverParam.daemon);
  const own = receiver as unknown as { receive(socket: unknown, frame: { type: string }): void };
  const receive = own.receive.bind(receiver);
  own.receive = (socket, frame) => {
    host.post("app.testFrame", { type: "held:receiver", of: frame.type });
    receive(socket, frame);
  };
  const first = platform();
  installPlatform({ ...first, openSocket: (url, protocols) => (url.includes(receiverParam.at) ? receiver.open() : first.openSocket(url, protocols)) });
}
