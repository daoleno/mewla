import { computed, signal, untracked } from "nsh";
import type { ComposerAttachment } from "../../core/conversation/thread";
import { changeQuickScreen, decodeQuickScreenPush, getQuickScreen, readQuickScreen, type QuickScreenRun, type QuickScreenState } from "../../core/settings/computer";
import { connection, current, onTransport } from "../session";
import { isThisMac } from "./local";

/**
 * Screen in Quick Chat (Settings › Labs, DIRECTIONS A · Glance): each time Quick Chat comes up it reads, once, the
 * window the person opened it over; a chip above its composer names it ("Safari · Page title"), × drops it, and it
 * goes with the next message only, as a file Brain reads. Brain may also act on the screen; while it does, a card
 * at the top right carries Stop.
 */
export type GlanceChip = {
  app: string;
  bundleId?: string;
  title: string;
  attachments: ComposerAttachment[];
};

/** The window read for the next message from Quick Chat, null when none (off, dropped, sent, nothing to read). */
export const glance = signal<GlanceChip | null>(null);

/** This Mac's switch and Brain on its screen, as last read; null where there is none. */
export const quickScreen = signal<QuickScreenState | null>(null);

/** Brain on This Mac's screen now (a run), null when it isn't: the run card, the outline and the cat's dot show it. */
export const quickRun = computed<QuickScreenRun | null>(() => (isThisMac(current()) ? quickScreen()?.acting ?? null : null));

// The daemon tells each change as it happens (`quick_screen`): the card comes and goes with the run, and the outline
// follows what Brain acts on. Read once on connecting, for what was there before.
onTransport((transport) => {
  const stops = [
    transport.on("quick_screen", (frame) => {
      const state = decodeQuickScreenPush(frame as Record<string, unknown>);
      if (state && isThisMac(untracked(current))) quickScreen.set(state);
    }),
    transport.on("connected", () => void readQuickScreenState()),
  ];
  return () => stops.forEach((stop) => stop());
});

/** The read in flight: a newer one replaces what an older one answers. */
let reading = 0;

/** Reads the window in front of the person now, when the switch is on: Quick Chat came up (opened, or refocused). */
export function glanceNow(): void {
  const server = untracked(current);
  dropGlance();
  const asked = reading;
  if (!server || !isThisMac(server) || untracked(connection) !== "connected") return;
  // During a run the window in front is the one Brain works in: nothing is read (Quick Chat shows Stop instead).
  if (untracked(quickRun)) return;
  // The switch as last read; read first when it never was (Quick Chat opened before it came).
  const known = untracked(quickScreen);
  void (known ? Promise.resolve() : readQuickScreenState())
    .then(() => (asked === reading && untracked(quickScreen)?.enabled ? readQuickScreen(server) : null))
    .then((read) => {
      if (!read || asked !== reading || read.nothing || read.attachments.length === 0) return;
      glance.set({
        app: read.app,
        bundleId: read.bundle_id,
        title: read.window || read.url || "",
        attachments: read.attachments.map((file) => ({ name: file.name, path: file.path, mimeType: file.content_type })),
      });
    })
    .catch((error) => console.warn("glance:", error instanceof Error ? error.message : error));
}

/** Drops the chip (×, a send, Quick Chat closing). Unsent, its files go too: what was read is not kept. */
export function dropGlance(sent = false): void {
  reading++;
  const chip = untracked(glance);
  glance.set(null);
  const server = untracked(current);
  if (sent || !chip || !server) return;
  const drop = chip.attachments.map((file) => ({ name: file.name, path: file.path }));
  void changeQuickScreen(server, { drop }).catch(() => {});
}

/** The switch and whether Brain is on the screen, read again. */
export async function readQuickScreenState(): Promise<void> {
  const server = untracked(current);
  if (!server || !isThisMac(server)) return quickScreen.set(null);
  try {
    quickScreen.set(await getQuickScreen(server));
  } catch {
    // Keep the last answer through a blip.
  }
}

/** Settings › Labs › Screen in Quick Chat. */
export async function setQuickScreen(on: boolean): Promise<void> {
  const server = untracked(current);
  if (!server) return;
  quickScreen.set({ ...(untracked(quickScreen) ?? {}), enabled: on });
  quickScreen.set(await changeQuickScreen(server, { enabled: on }));
}

/** The person's Stop (the run card, Quick Chat during a run, the cat's menu): Brain lets go of the screen and is told
 * the person stopped it; it holds until they ask Brain again. */
export async function stopBrainOnScreen(): Promise<void> {
  const server = untracked(current);
  if (!server) return;
  quickScreen.set(await changeQuickScreen(server, { stop: true }));
}
