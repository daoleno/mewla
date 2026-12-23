// The app with a Session's terminal said to be on screen on the first computer, for `nsh test` (the native view renders
// nothing there): how often it was given the keyboard is in storage as `fake:terminalKeys`.
import "../FakeDaemonApp";
import { Storage, untracked } from "nsh";
import { current } from "../session";
import { registerTerminal, terminalShowing } from "../shell/desktop/keys";

let given = 0;
terminalShowing.set(true);
registerTerminal({ active: () => untracked(current)?.id === "s1", focus: () => void Storage.setItem("fake:terminalKeys", String(++given)) });
