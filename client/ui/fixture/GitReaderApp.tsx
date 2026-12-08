// The Git review's diff reader beside its list (a wide window), opened at start. See readers.ts.
import { openAfterStart } from "./readers";

openAfterStart({ name: "git", targetId: "w-atlas", cwd: "/home/me/work/atlas-api" });
