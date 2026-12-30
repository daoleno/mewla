import type { ImageAsset } from "nsh";
import { announce, cleanup, fontScale, Image, platform, signal, Text, untracked, View } from "nsh";
import { aboutUpdate } from "../../core/update/appUpdate";
import { writeClipboard } from "../kit/clipboard";
import { dense } from "../kit/density";
import { Meter, RowButton, Spinner } from "../kit/kit";
import { PRESS, PRESSED } from "../kit/press";
import manifest from "../nsh.json";
import { runningDetails } from "./packageUpdate";
import { appUpdateOwner, type AppUpdate } from "./update";

/** How long the row says that it copied. */
const COPIED_MS = 1_600;

/**
 * Settings › About begins with this app: its mark, its name, its version ("0.5.46 → 0.5.47" while a newer one comes), and
 * at the right the one state of its update: "Up to date" (a press on the row looks again, and the ring turns while it
 * does), how far it is, or the button that takes it. Held down, or right-clicked, the row copies what runs for support
 * (the build, and the installed app under an update that came over the air), which nobody else needs to see. The same
 * row on every device; a build that cannot update itself has only the version.
 */
export function AboutRow(props: { /** The app's seal (assets/brand/mark.webp): it comes in, as a test harness cannot bundle a picture. */ mark?: ImageAsset; update?: AppUpdate }) {
  const update = () => props.update ?? appUpdateOwner();
  const now = () => aboutUpdate(update().state(), platform.os === "macos");
  const press = () => update().press();
  const copied = signal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(timer));
  const copy = async () => {
    try {
      await writeClipboard(runningDetails());
    } catch {
      return; // A refused copy is not worth a message.
    }
    announce("Copied");
    copied.set(true);
    clearTimeout(timer);
    timer = setTimeout(() => copied.set(false), COPIED_MS);
  };
  const size = dense({
    phone: { row: "min-h-[76px] px-4 py-3", mark: 44, name: "text-body", sub: "text-sub", inset: 72 },
    window: { row: "min-h-[60px] px-[14px] py-2", mark: 36, name: "text-mac-body", sub: "text-mac-sub", inset: 62 },
  });
  // A build of this same version (a bundle for one just installed) comes without an arrow.
  const next = () => (now()?.next === manifest.version ? undefined : now()?.next);
  const version = () => (next() ? `${manifest.version} → ${next()}` : manifest.version);
  const again = () => Boolean(now()?.again);
  return (
    // The state goes under the version, at the right, where both do not fit on a line (large text).
    <View testID="settings-version" class={`${size.row} flex-row flex-wrap items-center gap-x-3 gap-y-2 ${again() ? "hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring" : ""}`} style={PRESS} activeStyle={again() ? PRESSED : undefined}
      role={again() ? "button" : undefined} accessible={again()} accessibilityLabel={again() ? `Mewla ${manifest.version}, up to date` : undefined} accessibilityHint={again() ? "Checks for updates" : undefined}
      accessibilityActions={[{ name: "copy", label: "Copy version details" }]} onAccessibilityAction={() => void copy()}
      onPress={() => { if (untracked(again)) press(); }} onLongPress={() => void copy()} onContextMenu={() => void copy()}>
      <View class="min-w-0 flex-row items-center gap-3.5" style={{ flexGrow: 1, flexShrink: 1, flexBasis: size.mark + 14 + 110 * fontScale() }}>
        <If when={props.mark}>{(mark) => <Image src={mark()} style={{ width: size.mark, height: size.mark }} accessibilityElementsHidden />}</If>
        <View class="min-w-0 flex-1">
          <Text class={`${size.name} font-semibold line-clamp-1`}>Mewla</Text>
          <Text testID="settings-version-number" class={`mt-0.5 ${size.sub} text-muted-foreground line-clamp-1`} style={{ fontVariant: ["tabular-nums"] }}>{copied() ? "Copied" : version()}</Text>
          <If when={now()?.problem}>{(problem) => <Text testID="app-update-problem" class={`mt-0.5 ${size.sub} text-warning line-clamp-3`}>{problem()}</Text>}</If>
        </View>
      </View>
      <If when={now()}>
        <View testID="app-update" class="ml-auto flex-row items-center gap-2" accessibilityLiveRegion="polite">
          <If when={now()?.value}>{(value) => <Text class={`${size.sub} text-muted-foreground`} style={{ fontVariant: ["tabular-nums"] }}>{value()}</Text>}</If>
          <If when={now()?.progress !== undefined}><View style={{ width: 56 }}><Meter share={now()?.progress ?? 0} tone="meter" /></View></If>
          <If when={now()?.busy}><Spinner size={16} label={now()?.next ? "Updating" : "Checking"} /></If>
          <If when={now()?.action}>{(label) => <RowButton testID="app-update-action" primary label={label()} onPress={press} />}</If>
        </View>
      </If>
      <View class="absolute bottom-0 right-0 h-px bg-border" style={{ left: size.inset }} />
    </View>
  );
}
