// The Workspace page's file reader beside its folder (a wide window), opened at start. See readers.ts.
import { openAfterStart } from "./readers";

openAfterStart({ name: "files-workspace", trail: ["notes"] });
