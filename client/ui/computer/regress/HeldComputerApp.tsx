// Test only: the whole app on the scripted computer (FakeDaemonApp.tsx) with heldComputer.ts's hand on its answers.
// Installed by a call (a bare import of the patch would be dropped by the bundler); in place before the app's first
// request is answered.
import { installHolds } from "./heldComputer";
import "../../FakeDaemonApp";

installHolds();
