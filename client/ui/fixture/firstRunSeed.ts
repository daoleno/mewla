// A phone with no computer yet (imported first by FirstRunApp.tsx): whatever the app kept is gone before it reads it.
import { Storage } from "nsh";

void Storage.clear();
