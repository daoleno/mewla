import { effect, keymap, signal, Storage, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { GlobalShortcut, Window } from "nsh/desktop";
import { heldBy, knownHolder, normalise, shortcutOf, takeShortcut, type HeardKey } from "../../core/mac/shortcut";
import { zoomedFrame } from "../../core/mac/zoom";
import { underItem } from "./Perch";
import { windowZoom } from "./zoom";

/**
 * The quick chat's shortcut (DESIGN-MAC.md §2.2, §2.4): ⌥Space until the person records another, ⇧⌘Space while another
 * app holds ⌥Space (the first to register a keystroke keeps it), and the recorder says which ⌥Space it passed over. A
 * shortcut another app holds shows as taken and is never set silently; the one that works stays until a new one is taken.
 */
const SHORTCUT_KEY = "mewla:mac:quick_chat_shortcut";
const OFFERED_KEY = "mewla:mac:shortcut_offered";
export const SHORTCUT_OFFER = "shortcut-offer";

/** The perch's shortcut as the system gave it (mac.ts registers it), or null while another app holds it. */
export const macShortcut = signal<string | null>(null);
const OFFER = { width: 280, height: 134 };

/** What the perch's shortcut does (mac.ts: toggles the perch). */
let onPress: () => void = () => {};
/** The keystroke registered now, held by Mewla. */
let registered: string | null = null;
/** The one asked for, also while another app holds it (the offer names it as taken). */
export const wantedShortcut = signal<string>("");

/** The default another app held at start, so the one after it is in use (the recorder names it); null otherwise. */
export const passedOver = signal<string | null>(null);

/** Registers the shortcut once at start (core/mac/shortcut.ts `takeShortcut`). */
export async function startQuickChatShortcut(defaults: readonly string[], press: () => void): Promise<void> {
  onPress = press;
  const recorded = await Storage.getItem(SHORTCUT_KEY).catch(() => null);
  // Shown from the start, while the system is asked.
  wantedShortcut.set(recorded || defaults[0] || "");
  const took = await takeShortcut(recorded || null, defaults, async (shortcut) => {
    const ok = await GlobalShortcut.register(shortcut, () => onPress());
    console.log(ok ? `perch: ${shortcut} registered` : `perch: ${shortcut} is held by another app`);
    return ok;
  });
  registered = took.registered;
  passedOver.set(took.passedOver);
  wantedShortcut.set(took.wanted);
  macShortcut.set(took.registered);
}

/** Takes `next` for the quick chat: Mewla's once the system gives it, else why not (and the old one stays). */
export async function changeQuickChatShortcut(next: string): Promise<{ ok: true } | { ok: false; heldBy: string }> {
  if (registered && normalise(registered) === normalise(next)) return { ok: true };
  // The system does not refuse ⌘C or ⌘Q: a global shortcut would take them from every app.
  const known = knownHolder(next);
  if (known) return { ok: false, heldBy: known };
  const taken = await GlobalShortcut.register(next, () => onPress());
  if (!taken) return { ok: false, heldBy: heldBy(next) };
  if (registered) GlobalShortcut.unregister(registered);
  registered = next;
  passedOver.set(null);
  macShortcut.set(next);
  wantedShortcut.set(next);
  await Storage.setItem(SHORTCUT_KEY, next).catch(() => {});
  return { ok: true };
}

/**
 * The recorder (30 tall, radius 10, a 1.5 pt ink ring, 15/600): the shortcut as key caps; while recording it reads
 * "Type a shortcut" and takes the next keystroke with ⌘, ⌃ or ⌥ (Esc stops). `compact`: Settings' key cap.
 */
export function ShortcutRecorder(props: { recording: () => boolean; onRecording: (on: boolean) => void; compact?: boolean; testID?: string }) {
  const problem = signal("");
  const shown = () => macShortcut() ?? wantedShortcut();
  const heard = (event: HeardKey) => {
    if (!untracked(props.recording)) return;
    if (event.key === "Escape" || event.code === "Escape") return props.onRecording(false);
    const next = shortcutOf(event);
    if (!next) return;
    void changeQuickChatShortcut(next).then((result) => {
      problem.set(result.ok ? "" : `${keymap.label(next)} is held by ${result.heldBy}`);
      if (result.ok) props.onRecording(false);
    });
  };
  // The keystroke another app holds: the one asked for, or the default passed over for the one in use.
  const taken = () => {
    const held = macShortcut() ? passedOver() : wantedShortcut();
    return held ? `${keymap.label(held)} is held by ${heldBy(held)}` : "";
  };
  const words = () => (props.recording() ? "Type a shortcut" : shown() ? keymap.label(shown()) : "None");
  return (
    <View class="gap-1.5" onKeyDown={heard} captureKeys={props.recording() ? "all" : "none"}>
      <Button testID={props.testID} accessibilityLabel={`Quick chat shortcut, ${words()}`} onPress={() => props.onRecording(!untracked(props.recording))}
        class={props.compact ? `items-center justify-center rounded-md px-2 ${props.recording() ? "border border-foreground" : "bg-muted"}` : "items-center justify-center border-foreground"}
        style={props.compact ? { height: 24 } : { height: 30, borderRadius: 10, borderWidth: 1.5 }}>
        <Text class={props.compact ? "text-sub text-muted-foreground" : "text-sub font-semibold text-foreground"}>{words()}</Text>
      </Button>
      <If when={problem() || (!macShortcut() && wantedShortcut()) || passedOver()}>
        <Text testID={props.testID ? `${props.testID}-taken` : undefined} class="text-caption text-muted-foreground">{problem() || taken()}</Text>
      </If>
    </View>
  );
}

/** The offer's content: "Quick chat", the recorder, Change and Done. */
function ShortcutOffer() {
  const recording = signal(false);
  const close = () => untracked(() => Window.get(SHORTCUT_OFFER))?.close();
  effect(() => {
    const size = zoomedFrame(OFFER, windowZoom());
    untracked(() => Window.get(SHORTCUT_OFFER)?.setBounds({ size }));
  });
  return (
    <View testID="shortcut-offer" class="flex-1 overflow-hidden text-foreground" style={{ borderRadius: 16, padding: 16, gap: 0 }}
      macos={{ backdrop: { material: "popover", blending: "behindWindow" } }}>
      <Text role="header" class="text-body font-bold" style={{ marginBottom: 6 }}>Quick chat</Text>
      <ShortcutRecorder testID="shortcut-recorder" recording={recording} onRecording={(on) => recording.set(on)} />
      <View class="flex-1" />
      <View class="flex-row justify-end" style={{ gap: 8 }}>
        <Button testID="shortcut-change" onPress={() => recording.set(true)} class="items-center justify-center bg-muted px-3.5 hover:opacity-80" style={{ height: 32, borderRadius: 10 }}>
          <Text class="text-mac-body font-semibold">Change</Text>
        </Button>
        <Button testID="shortcut-done" onPress={close} class="items-center justify-center bg-primary px-3.5 hover:opacity-90" style={{ height: 32, borderRadius: 10 }}>
          <Text class="text-mac-body font-semibold text-primary-foreground">Done</Text>
        </Button>
      </View>
    </View>
  );
}

export function openShortcutOffer(): void {
  const size = untracked(() => zoomedFrame(OFFER, windowZoom()));
  Window.open(ShortcutOffer, {
    id: SHORTCUT_OFFER,
    kind: "popup",
    title: "Quick chat",
    defaultSize: size,
    defaultPosition: underItem(size.width),
    resizable: false,
    workspaces: "all",
    level: "floating",
    closeOnBlur: true,
    closeOnEscape: false,
    transparent: true,
    shadow: true,
  }).focus();
}

/** The first time the window closes, the offer hangs from the cat (once ever). */
export function offerShortcutOnce(): void {
  void Storage.getItem(OFFERED_KEY).then((done) => {
    if (done) return;
    void Storage.setItem(OFFERED_KEY, "1").catch(() => {});
    openShortcutOffer();
  }).catch(() => {});
}
