import { Image, signal, Text, untracked, View } from "nsh";
import { PRESS, PRESSED } from "./press";
import type { ImageAsset } from "nsh";
import { Button } from "nsh/base";
import { Icon, type IconName } from "../icons/Icon";
import { indicatorStops } from "../../core/shell/tabPager";
import { color } from "./colors";
import { density } from "./density";
import type { TabPager } from "./TabPager";

/** A small exclusive choice (SPEC §11): a surface track, the chosen segment canvas with ink text; taller in a sheet. */
export function Segmented<K extends string>(props: {
  /** `mark`: a logo before the label (an agent's). `icon`: the segment is that icon alone, its label read out. */
  options: ReadonlyArray<{ key: K; label: string; mark?: ImageAsset; icon?: IconName }>;
  value: K;
  onChange: (key: K) => void;
  accessibilityLabel?: string;
  testID?: string;
  /** In a sheet: 40 high, 15 pt labels. */
  inSheet?: boolean;
  /** Each segment as wide as its label (12 at the sides, 44 at least), not a share of the row: in a header. */
  fit?: boolean;
  /**
   * The tabs of a row of pages (`kit/TabPager.tsx`): the chosen segment's canvas is one shape that follows the
   * pages under the finger, and the labels turn ink as it reaches them. Its keys are the options' keys, in order.
   */
  pager?: TabPager<K>;
  /**
   * In a capsule header (SPEC §11): no track of its own, so no box inside the capsule; the chosen segment is a soft
   * pill of the capsule's own material that slides with the pages. Phone only (the Mac's header keeps its well).
   */
  inCapsule?: boolean;
}) {
  // Mewla for Mac: a 32 track in the well, radius 12, the chosen segment the surface with a shadow, 12.5/600
  // (RESULT-DESIGN-PAIRS #8); the phone's surface track with the canvas segment.
  const mac = density() !== "phone";
  const capsule = Boolean(props.inCapsule) && !mac;
  const height = () => (mac ? "h-[26px]" : capsule ? "h-[36px]" : props.inSheet ? "h-[40px]" : "h-[34px]");
  const label = () => (mac ? "text-mac-sub font-semibold" : capsule ? "text-sub font-semibold" : props.inSheet ? "text-sub font-semibold" : "text-caption font-semibold");
  const chosen = mac ? "bg-card shadow-[0_1px_2px_rgba(0,0,0,0.08)]" : capsule ? "bg-accent" : "bg-background";
  const pager = untracked(() => props.pager);
  // The segments as laid out in the track, for the moving shape.
  const frames = signal<Array<{ x: number; width: number } | undefined>>([]);
  const measured = () => {
    const f = frames();
    // Every segment, not `every` (which skips the holes of segments not laid out yet).
    const all = Array.from({ length: props.options.length }, (_, i) => f[i]);
    return all.every((frame) => frame !== undefined && frame.width > 0) ? (all as Array<{ x: number; width: number }>) : null;
  };
  // The moving shape stands in for the chosen segment's own fill once the pages and the segments are measured.
  const tracking = () => Boolean(pager && pager.progress() && measured());
  const marker = () => {
    const progress = pager?.progress();
    const segments = measured();
    if (!progress || !segments) return null;
    const base = segments[0]!.width;
    const stops = indicatorStops(segments, base);
    const input = segments.map((_, i) => i);
    return {
      base,
      transform: [
        { translateX: progress.interpolate({ inputRange: input, outputRange: stops.translate }) },
        { scaleX: progress.interpolate({ inputRange: input, outputRange: stops.scale }) },
      ],
    };
  };
  // A label turns ink as the shape reaches it.
  const labelColor = (i: number) => {
    const progress = pager?.progress();
    if (!progress || !tracking()) return undefined;
    return progress.interpolate({ inputRange: [i - 1, i, i + 1], outputRange: [color(capsule ? "soft" : "faint"), color("ink"), color(capsule ? "soft" : "faint")] });
  };
  // Sized to its word in fit mode: one line, clipped, never wrapped or ended in "…".
  const fitStyle = { numberOfLines: 1, textOverflow: "clip" } as const;
  const labelStyle = (i: number) => (pager ? { ...(props.fit ? fitStyle : {}), color: labelColor(i) } : props.fit ? fitStyle : undefined);
  return (
    <View testID={props.testID} role="tablist" accessibilityLabel={props.accessibilityLabel} class={capsule ? "flex-row rounded-full" : `flex-row rounded-xl ${mac ? "bg-accent" : "bg-card"} p-[3px]`}>
      <If when={tracking()}><View testID={props.testID ? `${props.testID}-marker` : undefined} class={`absolute left-0 ${capsule ? "top-0 rounded-full" : "top-[3px] rounded-lg"} ${chosen} ${height()}`}
          style={{ width: marker()?.base ?? 0, transform: marker()?.transform ?? [] }} /></If>
      {props.options.map((option, i) => (
        <Button
          testID={props.testID ? `${props.testID}-${option.key}` : undefined}
          role="tab"
          accessibilityLabel={option.icon ? option.label : undefined}
          selected={props.value === option.key}
          // 34 high on a phone, 26 on the Mac: the press reaches 44 (SPEC §10.3 touch minimum).
          hitSlop={mac ? { top: 9, bottom: 9 } : props.inSheet ? { top: 2, bottom: 2 } : { top: 5, bottom: 5 }}
          style={PRESS}
          activeStyle={PRESSED}
          onPress={() => (pager ? pager.choose(option.key) : props.onChange(option.key))}
          onLayout={pager ? (e) => {
            const next = [...untracked(frames)];
            next.length = props.options.length;
            next[i] = { x: e.bounds.origin.x, width: e.bounds.size.width };
            frames.set(next);
          } : undefined}
          class={`${option.icon || props.fit ? "min-w-[44px] px-3" : "flex-1"} flex-row items-center justify-center gap-1.5 ${capsule ? "rounded-full" : "rounded-lg"} ${height()} ${props.value === option.key && !tracking() ? chosen : "active:opacity-70"} hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}
        >
          {/* An agent's logo, 16 pt, at half strength while its segment is not chosen (SPEC §10.4). */}
          <If when={option.mark}>{(mark) => <Image src={mark()} style={{ width: 16, height: 16, opacity: props.value === option.key ? 1 : 0.5 }} />}</If>
          <If when={option.icon} else={<Text class={`${label()} ${props.value === option.key ? "text-foreground" : mac || capsule ? "text-muted-foreground" : "text-faint"}`} style={labelStyle(i)}>{option.label}</Text>}>{(icon) => <Icon name={icon()} size={18} color={props.value === option.key ? "foreground" : "faint"} />}</If>
        </Button>
      ))}
    </View>
  );
}
