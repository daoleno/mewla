// The app with a Session's terminal said to be on screen, for `nsh test` (the native view renders nothing there): how
// often it was given the keyboard is in storage as `fake:terminalKeys`.
import "../FakeDaemonApp";
import { Storage } from "nsh";
import { registerTerminal, terminalShowing } from "../shell/desktop/keys";

let given = 0;
terminalShowing.set(true);
registerTerminal({ active: () => true, focus: () => void Storage.setItem("fake:terminalKeys", String(++given)) });
