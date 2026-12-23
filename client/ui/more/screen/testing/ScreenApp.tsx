import "../../../FakeDaemonApp";
import { installViewerSockets } from "./fakeViewerSockets";

/** The whole app on the scripted daemon, with the computers' viewer sockets played by the test (fakeViewerSockets.ts). */
installViewerSockets((url) => url.includes("/viewer"));
