import { context, Text, View, untracked } from "nsh";
import { OneLine } from "../kit/OneLine";
import { oneLine } from "../../core/timeline/oneLine";
import type { TrayRow, TrayTile } from "../../core/tray/model";
import { AgentIcon } from "../icons/AgentIcon";
import { Icon } from "../kit/Icon";
import { ProgressHalo } from "../kit/ProgressHalo";
import type { ProgressMark } from "../../core/work/judgedProgress";

/**
 * The tray in Mewla for Mac's left pane (RESULT-DESIGN-PAIRS #6): rows 40 tall on the material, no card, title 13/17
 * and line 11.5/15. TrayBody provides it for its pane on the Mac; everywhere else the phone's rows.
 */
export const MacPane = context(false);

/** The tiles that are an icon: what waits for the person and what came back in ink, the rest soft. */
const TILE_ICON = {
  calendar: { name: "calendar", ink: false }, trigger: { name: "eye", ink: false }, waiting: { name: "waiting", ink: false },
  result: { name: "check-circle", ink: true }, todo: { name: "hand", ink: true },
} as const;

/**
 * The parts of a tray row (SPEC §11 Tray row), shared by the tray, its left pane and All Sessions.
 * Each reads its row through an accessor inside JSX: a component runs once, and a List cell is recycled.
 */

/**
 * The 28 pt tile: the agent's logo; Brain's mark in ink for a Work with several Workers or none; or an icon. A Work
 * with a judged progress (§11 Progress) has its ring around the tile, 32 pt over the same slot, and a 20 pt logo.
 */
export function RowTile(props: { tile: () => TrayTile; mark?: () => ProgressMark | undefined }) {
  const ringed = () => Boolean(props.mark?.());
  const agentLogo = () => { const tile = props.tile(); return tile.kind === "agent" ? { ...tile, ringed: ringed() } : undefined; };
  const icon = () => { const { kind } = props.tile(); return kind === "agent" || kind === "brain" ? undefined : TILE_ICON[kind]; };
  // The Mac's pane (win.css `.lp .rows .trow .agent`): a 16 pt mark in a 16 pt slot, its ring 22 around it.
  const mac = MacPane();
  const t = mac ? { slot: 16, halo: 22, icon: 16, brain: 16, brainRinged: 11, logo: 16, logoRinged: 11, framed: 13, framedRinged: 9 } : { slot: 28, halo: 32, icon: 24, brain: 26, brainRinged: 18, logo: 26, logoRinged: 20, framed: 18, framedRinged: 14 };
  return (
    <View class="items-center justify-center" style={{ width: t.slot, height: t.slot }}>
      <If when={props.mark?.()}>{(mark) => <View class="absolute" style={{ left: (t.slot - t.halo) / 2, top: (t.slot - t.halo) / 2 }}><ProgressHalo mark={() => mark()!} size={t.halo} /></View>}</If>
      <If when={props.tile().kind === "agent"} else={<If when={icon()} else={<Icon name="brain" size={ringed() ? t.brainRinged : t.brain} tone="ink" />}>{(glyph) => <Icon name={glyph().name} size={t.icon} tone={glyph().ink ? "ink" : "soft"} />}</If>}>
        {/* Kept by agent, flavor and ring: the row's tile is a new object each time the tray is made again (every second). */}
        <Each of={agentLogo() ? [agentLogo()!] : []} key={(logo) => `${logo.agent}|${logo.flavor}|${logo.ringed}`}>{(logo) => {
          // Read once: the key is agent, flavor and ring, so they cannot change here, and a read inside JSX would make
          // the logo again each time the row object is new.
          const { agent, flavor, ringed: inRing } = untracked(logo);
          // Grok and a plain terminal draw their own frame around the mark (AgentIcon), so their mark is smaller.
          const framed = agent === "terminal" || agent === "grok";
          return <AgentIcon kind={agent} flavor={flavor} size={inRing ? (framed ? t.framedRinged : t.logoRinged) : framed ? t.framed : t.logo} slot={t.slot} />;
        }}</Each>
      </If>
    </View>
  );
}

/** The title 17/600 (400 when done), with how many Works it is after it, and the line 15/20 soft: each one line with an ellipsis. */
/**
 * `unselectable`: inside selectable text (a reply's Work header), a press on its words is the row's, never a selection.
 * `whole`: the Work page's row of a sentence: the line takes a second row rather than a cut, over the row's whole width,
 * and the end sits on the title's row.
 */
export function RowText(props: { row: () => TrayRow; unselectable?: boolean; whole?: boolean }) {
  const row = props.row;
  const mac = MacPane();
  const none = props.unselectable ? " select-none" : "";
  const title = () => `${mac ? "text-mac-row" : "text-body"} ${row().done ? "" : "font-semibold"}${none}`;
  return (
    <View class="min-w-0 flex-1">
      <View class={props.whole ? `flex-row items-center ${mac ? "gap-[9px]" : "gap-3.5"}` : ""}>
      <View class={props.whole ? "min-w-0 flex-1" : ""}>
      {/* OneLine takes its width from the row, so a title with a count after it is cut by the platform instead. */}
      <If when={row().count} else={<OneLine testID="row-title" size={mac ? "sub" : "body"} class={title()} text={() => row().title} />}>
        <View class="min-w-0 flex-row items-center">
          <Text testID="row-title" class={`min-w-0 shrink line-clamp-1 ${title()}`}>{row().title}</Text>
          <Text testID="row-count" class={`shrink-0 ${mac ? "ml-[5px] text-mac-small" : "ml-[7px] text-sub"} text-muted-foreground${none}`} style={{ fontVariant: ["tabular-nums"] }}>{String(row().count)}</Text>
        </View>
      </If>
      </View>
      <If when={props.whole}><RowEnd row={row} /></If>
      </View>
      {/* A Work whose Worker runs on another computer: that computer first, its mark and name; red "offline" when it is not heard from. */}
      <If when={row().where} else={<If when={row().line}>
        <If when={props.whole} else={<OneLine testID="row-line" size={mac ? "small" : "sub"} class={`${mac ? "text-mac-small" : "text-sub"} text-muted-foreground${none}`} text={() => oneLine(row().line ?? "")} />}>
          <Text testID="row-line" class={`${mac ? "text-mac-small" : "text-sub"} text-muted-foreground line-clamp-2${none}`}>{oneLine(row().line ?? "")}</Text>
        </If>
      </If>}>
        {(where) => <View testID="row-where" class="min-w-0 flex-row items-center gap-1" accessible accessibilityLabel={[where().away ? `${where().name}, offline` : where().name, row().line].filter(Boolean).join(", ")}>
          <Icon name="desktop" size={mac ? 12 : 14} {...(where().away ? { color: "seal" as const } : { tone: "soft" as const })} />
          <Text testID="row-where-name" class={`${mac ? "text-mac-small" : "text-sub"} shrink-0 max-w-[60%] line-clamp-1${where().away ? " text-seal" : " text-muted-foreground"}${none}`}>{where().away ? `${where().name} offline` : where().name}</Text>
          <If when={row().line}><Text testID="row-line" class={`min-w-0 flex-1 ${mac ? "text-mac-small" : "text-sub"} text-muted-foreground line-clamp-1${none}`}>{` · ${oneLine(row().line ?? "")}`}</Text></If>
        </View>}
      </If>
    </View>
  );
}

function Dot(props: { tone: "ink" | "seal"; testID: string }) {
  // 8 pt; 6 in the Mac's pane (mac.css `.trow .age::before`).
  return <View testID={props.testID} class={`${MacPane() ? "size-1.5" : "size-2"} rounded-full ${props.tone === "seal" ? "bg-seal" : "bg-foreground"}`} />;
}

/**
 * The end, 15 soft: "● 12m" while it runs (a live 8 pt ink dot and how long); a red dot when it waits for
 * you; an unread result's ink dot, then its time and a faint check when done; else when it last changed.
 */
export function RowEnd(props: { row: () => TrayRow; unselectable?: boolean }) {
  const row = props.row;
  const mac = MacPane();
  return (
    <View testID="row-end" class={`flex-row items-center ${mac ? "gap-1.5" : "gap-2"}`}>
      <If when={row().needs} else={<If when={row().live} else={<If when={row().unread}><Dot tone="ink" testID="tray-unread" /></If>}><Dot tone="ink" testID="row-live" /></If>}><Dot tone="seal" testID="row-needs" /></If>
      <If when={row().end}><Text class={`${mac ? "text-mac-small" : "text-sub"} text-muted-foreground${props.unselectable ? " select-none" : ""}`} style={{ fontVariant: ["tabular-nums"] }}>{row().end}</Text></If>
      <If when={row().done}><Icon name="check" size={mac ? 14 : 18} tone="faint" /></If>
    </View>
  );
}

/** The hair under a row, from 58 pt in (from `left` while a check circle leads the row); the last row has none. */
export function RowHair(props: { left?: () => number }) {
  return <View class="absolute bottom-0 right-0 h-px bg-border" style={{ left: props.left?.() ?? 58 }} />;
}
