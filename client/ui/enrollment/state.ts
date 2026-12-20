import { signal } from "nsh";

/**
 * Whether "Add a browser" is open on this device (the sheet, AddBrowser.tsx). Nothing else on a paired device asks
 * about new browsers: a browser can ask only while this sheet holds the current computer's window open.
 */
export const addBrowserOpen = signal(false);

export function openAddBrowser(): void {
  addBrowserOpen.set(true);
}
