import type { AccessibilityRole, JSX, ScrollRef, ViewRef } from "nsh";
import { PRESS, PRESSED } from "./press";
import { announce, effect, fontScale, platform, safeArea, Scroll, signal, Text, untracked, View } from "nsh";
import { CAPSULE, capsulePageInset, capsuleRailPageInset } from "../../core/shell/capsule";
import { Button, Input, Switch } from "nsh/base";
import { pageColumnWidth } from "../../core/web/places";
import { dense, density } from "./density";
import { onPhoneLayout, rail, wide } from "../shell/layout";
import type { RailAction } from "../shell/railPages";
import { NavPage } from "../shell/NavPage";
import { color, type ColorName } from "./colors";
import { Icon, type IconName } from "./Icon";
import type { StateTone } from "../../core/more/colour";
import { LEAD_SLOT, RowTile, stateTextColor, type Lead } from "./RowTile";
import { FileName } from "./FileName";
import { spinnerRadius } from "../../core/more/spinner";
import { motion, RING } from "../../core/motion/tokens";
import { BusyPlace, Delayed, delayed, Spinner } from "./wait";

export { Spinner };
import { showAlert } from "../shell/alert";
import { bottomBarInset } from "../shell/below";
import { writeClipboard } from "./clipboard";
import { keptScroll } from "./keptScroll";
import { holdsText } from "../shell/held";

/**
 * The building blocks of the pages: a page with the system header, groups of rows
 * under a section label, buttons, and the few states a page has (busy, empty,
 * failed). The Soft look of soft-final SPEC §10–§11: canvas, surface groups, ink.
 */

export function Page(props: {
  title: string;
  /**
   * The pattern pages' top block (SPEC §15): the title at display size in the content, with an optional
   * eyebrow over it (a range, a project, a path). The nav bar shows Back and the actions, and the title only
   * once the display title has scrolled away.
   */
  display?: boolean;
  eyebrow?: string;
  /** The display title when it is not the page's name (Stats' total, a folder's name). */
  displayTitle?: string;
  /** A detail page's own top block in place of the display title (a service's tile, name and state). */
  hero?: JSX.Element;
  testID?: string;
  headerRight?: JSX.Element;
  /** The page's controls for the side rail (`NavPage`'s `rail`): while the rail is up they leave the capsule for it. */
  rail?: readonly RailAction[];
  refreshing?: boolean;
  onRefresh?: () => void;
  /** The widest the content grows off wide, in points (720; a dashboard takes more). On wide every list page has the 680 column. */
  maxWidth?: number;
  /**
   * The whole right pane (NavPage's `"full"` column) for a page that lays itself out in columns there (a list beside its
   * detail); its content still stops at `maxWidth` (1200), centered.
   */
  full?: boolean;
  /** The page's scroll view, for a page that brings something at its top into view. */
  scrollRef?: (ref: ScrollRef) => void;
  /** A panel beside the scrolling page (a wide screen's details), or nothing. */
  aside?: JSX.Element;
  /** Beside `aside`, the scrolling page is a list this wide and the aside takes the rest (a list beside its detail). */
  list?: number;
  /** Laid over the page, not scrolling with it (a toast). */
  overlay?: JSX.Element;
  children?: JSX.Element;
}) {
  // Its column sits in a full-width scroll, so the scrollbar stays at the window's edge; the header row shares it.
  const page = pageColumnWidth("page", density() !== "phone")!;
  const width = () => (props.list ? props.list : props.full ? (props.maxWidth ?? 1200) : wide() ? page : (props.maxWidth ?? 720));
  // Whether the display title is on screen: the nav bar names the page once it has scrolled away.
  const display = untracked(() => Boolean(props.display));
  const titleAway = signal(!display);
  // On a phone the capsule floats over the page (SPEC §11): the content is padded for it and scrolls under it,
  // and the title joins Back in the capsule once it has scrolled past 50.
  const capsuled = onPhoneLayout();
  const away = capsuled ? CAPSULE.titleAway : DISPLAY_TITLE_AWAY;
  // With the side rail up, a display page whose controls are in the rail (or that has none) has an empty capsule at rest.
  const emptyAtRest = display && (!("headerRight" in props) || "rail" in props);
  const top = () => (rail() && emptyAtRest ? capsuleRailPageInset(safeArea().top) : capsulePageInset(safeArea().top));
  let view: ScrollRef | null = null;
  const place = keptScroll(`page:${untracked(() => props.testID ?? props.title)}`, (y) => view?.scrollTo({ y, animated: false }));
  const scroll = (
    <Scroll keyboardShouldPersistTaps="handled" ref={(ref) => {
      view = ref;
      props.scrollRef?.(ref);
    }} class="flex-1 bg-background" style={props.list ? { flexGrow: 0, flexShrink: 0, flexBasis: props.list, width: props.list } : undefined} contentClass="px-4 pt-2"
      contentStyle={{ paddingTop: capsuled ? top() + 8 : undefined, paddingBottom: 40 + bottomBarInset() }} refreshing={props.refreshing} onRefresh={props.onRefresh}
      onScroll={(e) => {
        place.moved(e.offset.y);
        if (display) titleAway.set(e.offset.y > away);
      }} scrollEventThrottle={64}>
      <View class="w-full self-center" style={{ maxWidth: width() }}>
        {display ? (props.hero ?? <DisplayTitle eyebrow={props.eyebrow} title={props.displayTitle ?? props.title} />) : null}
        {props.children}
      </View>
    </Scroll>
  );
  // Whether the page has a side panel is fixed when it is made; what the panel shows is not.
  const withAside = untracked(() => props.aside !== undefined);
  return (
    <NavPage title={titleAway() ? props.title : ""} testID={props.testID} headerRight={props.headerRight} rail={props.rail} column={props.full ? "full" : "page"} frame={false} capsuleUnder capsuleControls={"headerRight" in props}>
      <View class="flex-1 bg-background">
        <If when={withAside} else={<>{scroll}</>}><View class="flex-1 flex-row">{scroll}{props.aside}</View></If>
        {props.overlay ?? null}
      </View>
    </NavPage>
  );
}

/** How far the content scrolls before the display title counts as gone (its eyebrow and most of its line). */
export const DISPLAY_TITLE_AWAY = 56;

/**
 * A caption's line (SPEC §10.2 caption 13/18): a section label, an eyebrow, a day separator. One line; in a row it
 * takes the rest (`min-w-0 flex-1`), and a caption longer than its place ends in an ellipsis.
 */
export const CAPTION_LINE = "text-caption line-clamp-1";

/** A caption (`CAPTION_LINE`): soft, 600 unless `plain`; `inRow` in a row; `center` for a day separator. */
export function Caption(props: { text: string; plain?: boolean; center?: boolean; inRow?: boolean; class?: string; role?: AccessibilityRole; testID?: string }) {
  return (
    <Text testID={props.testID} role={props.role}
      class={`${CAPTION_LINE} ${props.inRow ? "min-w-0 flex-1" : props.center ? "self-stretch" : ""} text-muted-foreground ${props.plain ? "" : "font-semibold"} ${props.center ? "text-center" : ""} ${props.class ?? ""}`}>{props.text}</Text>
  );
}

/**
 * A pattern page's top block (SPEC §15): an eyebrow (caption 13/600, soft) over the title at display 32/700. With
 * `onPress` the title is a button that opens a menu of its own alternatives (Git's worktrees), a chevron after it.
 */
export function DisplayTitle(props: { title: string; eyebrow?: string; testID?: string; titleTestID?: string; onPress?: () => void; pressLabel?: string; pressRef?: (node: ViewRef) => void }) {
  const title = () => <Text testID={props.titleTestID} role="header" class="min-w-0 shrink text-display font-bold tracking-display" style={{ numberOfLines: 2 }}>{props.title}</Text>;
  return (
    <View testID={props.testID ?? "display-title"} class="gap-1 px-1 pb-2 pt-3">
      <If when={props.eyebrow}>{(eyebrowValue) => <Caption testID="display-eyebrow" text={eyebrowValue()} />}</If>
      <If when={props.onPress} else={title()}>{(onPress) => (
        <Button ref={props.pressRef} testID="display-title-menu" accessibilityLabel={props.pressLabel ?? props.title} onPress={onPress()} hitSlop={4} style={PRESS} activeStyle={PRESSED} class="flex-row items-center gap-2 self-start active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
          {title()}
          <Icon name="chevron-down" size={22} tone="soft" />
        </Button>
      )}</If>
    </View>
  );
}

/**
 * A section label with what the section holds (SPEC §15 Grouped list): an icon, the name, the count at the right.
 * Caption 13/600, soft, inset 16, 24 above and 8 below; pressing it folds the section when it can.
 */
export function SectionLabel(props: { title: string; icon?: IconName; count?: number | string; testID?: string; onPress?: () => void; folded?: boolean; trailing?: JSX.Element; accessibilityLabel?: string }) {
  const body = (
    <View class="min-h-[44px] flex-row items-center gap-2 px-4 pb-2 pt-6">
      <If when={props.icon}>{(icon) => <Icon name={icon()} size={16} tone="soft" />}</If>
      <Caption role="header" inRow text={props.title} />
      <If when={props.count !== undefined}><Text class="text-caption font-semibold text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{String(props.count)}</Text></If>
      {props.trailing ?? null}
      <If when={props.onPress}><Icon name={props.folded ? "chevron-right" : "chevron-down"} size={16} tone="faint" /></If>
    </View>
  );
  if (!props.onPress) return <View testID={props.testID} accessibilityLabel={props.accessibilityLabel}>{body}</View>;
  // The fold is the label's own button; what sits at its end (a group's Stage all) stays its own.
  if (props.trailing) {
    return (
      <View testID={props.testID ? `${props.testID}-row` : undefined} class="min-h-[44px] flex-row items-center gap-2 pb-2 pl-4 pr-2 pt-6">
        <View testID={props.testID} role="button" accessible accessibilityLabel={props.accessibilityLabel} accessibilityState={{ expanded: !props.folded }} onPress={props.onPress} style={PRESS} activeStyle={PRESSED} class="min-w-0 flex-1 flex-row items-center gap-2 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
          <If when={props.icon}>{(icon) => <Icon name={icon()} size={16} tone="soft" />}</If>
          <Caption role="header" inRow text={props.title} />
          <If when={props.count !== undefined}><Text class="text-caption font-semibold text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{String(props.count)}</Text></If>
          <Icon name={props.folded ? "chevron-right" : "chevron-down"} size={16} tone="faint" />
        </View>
        {props.trailing}
      </View>
    );
  }
  return (
    <View testID={props.testID} role="button" accessible accessibilityLabel={props.accessibilityLabel} accessibilityState={{ expanded: !props.folded }} onPress={props.onPress} style={PRESS} activeStyle={PRESSED} class="active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">{body}</View>
  );
}

/** The search field under a collection's title (SPEC §15): 44 pt on the surface, radius 14, a clear button once it holds text. */
export function SearchField(props: { value: string; placeholder: string; onChange: (value: string) => void; accessibilityLabel?: string; testID?: string; autoFocus?: boolean }) {
  holdsText(() => props.value);
  return (
    <View class="min-h-[44px] flex-row items-center gap-2 rounded-(--radius-control) bg-card px-3">
      <Icon name="search" size={16} tone="soft" />
      <Input
        testID={props.testID}
        accessibilityLabel={props.accessibilityLabel ?? props.placeholder}
        class="min-h-[44px] flex-1 py-2 text-body"
        value={props.value}
        placeholder={props.placeholder}
        autoFocus={props.autoFocus}
        autoCapitalize="none"
        autoCorrect={false}
        onChange={({ value }) => props.onChange(value)}
      />
      <If when={props.value}><Button accessibilityLabel="Clear search" onPress={() => props.onChange("")} hitSlop={6} style={PRESS} activeStyle={PRESSED} class="size-8 items-center justify-center active:opacity-60 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
          <Icon name="close-circle" size={16} tone="faint" />
        </Button></If>
    </View>
  );
}

/** A small ghost button on a row (Connect, Set up, Fix, Sign in, Allow): 36 high, radius 12, on the canvas, 15/600 (SPEC §10.4); 30 on the Mac's well. */
export function RowButton(props: { label: string; onPress: () => void; /** In ink: the one thing to do here (an update). */ primary?: boolean; disabled?: boolean; busy?: boolean; accessibilityLabel?: string; testID?: string }) {
  // `busy`: the label fades for the 16 pt ring from `wait.quiet` (SPEC §16.2 pattern 5), the button keeps its size.
  const ring = delayed(() => Boolean(props.busy));
  // Mewla for Mac (mac.css `.btn` in the window): 30 high, radius 9, 13/600, on the well, the same grey in a group and on a page.
  const size = dense({ phone: { box: "h-9 rounded-xl px-3.5", ghost: "bg-background", text: "text-sub" }, window: { box: "h-[30px] rounded-lg px-[14px]", ghost: "bg-accent", text: "text-mac-row" } });
  return (
    <Button testID={props.testID} accessibilityLabel={props.accessibilityLabel ?? props.label} disabled={props.disabled || props.busy} onPress={props.onPress} hitSlop={4} style={PRESS} activeStyle={PRESSED} class={`${size.box} ${props.primary ? "bg-primary" : size.ghost} items-center justify-center active:opacity-70 ${props.busy ? "" : "disabled:opacity-40"} hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
      <Text class={`${size.text} font-semibold ${props.primary ? "text-primary-foreground" : ""}`} style={{ opacity: ring() ? 0 : 1 }}>{props.label}</Text>
      <If when={ring()}>
        <View testID={props.testID ? `${props.testID}-ring` : undefined} class="absolute inset-0 items-center justify-center" style={{ pointerEvents: "none" }}>
          <Spinner size={16} label={props.label} tone="soft" />
        </View>
      </If>
    </Button>
  );
}

/**
 * A stat tile (SPEC §15 Metrics): label 13/600 soft, value 28/700 (soft while it is not known), a 13 soft line,
 * an optional 4 pt bar, and whatever the tile shows under them (a small history).
 */
export function StatTile(props: { label: string; value: string; detail?: string; status?: { word: string; tone: StateTone }; share?: number; muted?: boolean; testID?: string; valueTestID?: string; children?: JSX.Element }) {
  return (
    <View testID={props.testID} class="min-w-[140px] flex-1 gap-0.5 rounded-(--radius-group) bg-card p-4">
      <Text class="text-caption font-semibold text-muted-foreground line-clamp-1">{props.label}</Text>
      <Text testID={props.valueTestID} class={props.muted ? "text-stat font-bold text-muted-foreground line-clamp-1" : "text-stat font-bold line-clamp-1"} style={{ fontVariant: ["tabular-nums"] }}>{props.value}</Text>
      <If when={props.status} else={<If when={props.detail}>{(detail) => <Text class="text-caption text-muted-foreground line-clamp-2">{detail()}</Text>}</If>}>{(statusValue) => <View class="flex-row flex-wrap items-baseline gap-x-1">
          <Text testID={props.testID ? `${props.testID}-status` : undefined} class="text-caption font-semibold line-clamp-1" style={{ color: color(stateTextColor(statusValue().tone)) }}>{statusValue().word}</Text>
          <If when={props.detail}>{(detail) => <Text class="text-caption text-muted-foreground line-clamp-1">{`· ${detail()}`}</Text>}</If>
        </View>}</If>
      <If when={props.share !== undefined}><View class="mt-2"><Meter share={props.share!} /></View></If>
      <If when={"children" in props}><View class="mt-2 gap-2">{props.children}</View></If>
    </View>
  );
}

/** Stat tiles two across on a phone, four on wide (SPEC §15 Metrics); 12 between them. */
export function StatGrid(props: { testID?: string; children?: JSX.Element }) {
  return <View testID={props.testID} class="mt-3 flex-row flex-wrap gap-3">{props.children}</View>;
}

/** A ranked row (SPEC §15 Metrics): a glyph, the name over its second line, a bar of its share, the value; the bar and the value under the text on a phone. */
export function RankedRow(props: { title: string; subtitle?: string; subtitleOneLine?: boolean; share: number; value: string; icon?: IconName; lead?: Lead; tone?: ColorName; leading?: JSX.Element; testID?: string; accessibilityLabel?: string; accessibilityHint?: string; onPress?: () => void }) {
  // A row narrower than RANKED_INLINE (a phone, a narrow pane) gives the text the whole width: the name on one line, the
  // detail on one line, and under them the meter, as wide as the text, with the figure at its end. Wider, the meter and the
  // figure sit beside the text. It reads its own width, not the platform: a phone held wide and a narrow Mac pane both fit.
  const width = signal(0);
  const stacked = () => width() < RANKED_INLINE;
  return (
    <View onLayout={({ bounds }) => width.set(bounds.size.width)}>
      <Row
        testID={props.testID}
        icon={props.icon}
        lead={props.lead}
        leading={props.leading}
        title={props.title}
        titleOneLine={stacked()}
        subtitle={props.subtitle}
        subtitleOneLine={props.subtitleOneLine || stacked()}
        accessibilityLabel={props.accessibilityLabel}
        accessibilityHint={props.accessibilityHint}
        onPress={props.onPress}
        chevron={Boolean(props.onPress)}
        below={(
          <If when={stacked()}>
            <View testID="ranked-meter" class="mt-2 flex-row items-center gap-3">
              <View class="min-w-0 flex-1"><Meter share={props.share} tone={props.tone} /></View>
              <Text class="min-w-[56px] text-right text-sub text-muted-foreground" style={{ fontVariant: ["tabular-nums"], numberOfLines: 1 }}>{props.value}</Text>
            </View>
          </If>
        )}
        trailing={stacked() ? undefined : (
          <View class="flex-row items-center gap-3">
            <View class="w-[72px]"><Meter share={props.share} tone={props.tone} /></View>
            <Text class="min-w-[56px] text-right text-sub text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{props.value}</Text>
          </View>
        )}
      />
    </View>
  );
}

/** A ranked row's width from which the meter and the figure sit beside its text (a phone's row is about 360). */
const RANKED_INLINE = 460;

/**
 * A section label (caption, soft), one surface group of rows with inset hair dividers, an optional footnote.
 * `label` puts a SectionLabel (icon, name, count) in place of the plain one; `sheet` draws the group on a sheet's surface.
 */
export function Section(props: { title?: string; detail?: JSX.Element; footer?: string; testID?: string; label?: JSX.Element; sheet?: boolean; flush?: boolean; children?: JSX.Element }) {
  // Mewla for Mac: groups 12 apart, radius 14 (RESULT-DESIGN-PAIRS #8); the label and footnote start where the rows'
  // content does, 14 in (owner 12-17: one left edge, not the phone's 16 over 14 rows).
  const size = dense({ phone: { gap: "mt-6", radius: "rounded-(--radius-group)", inset: "px-4" }, window: { gap: "mt-3", radius: "rounded-(--radius-control)", inset: "px-[14px]" } });
  return (
    // Flush: right under what is above it, with no gap of its own (Calendar's Today card under its headline).
    <View class={props.label || props.flush ? "" : size.gap} testID={props.testID}>
      {props.label ?? null}
      <If when={!props.label && (props.title || props.detail)}><View class={`mb-2 min-h-[18px] flex-row items-center justify-between ${size.inset}`}>
          <Caption role="header" inRow text={props.title ?? ""} />
          {props.detail ?? null}
        </View></If>
      <View class={`overflow-hidden ${size.radius} ${props.sheet ? "bg-sheet-surface" : "bg-card"}`}>
        <View class="-mb-px">{props.children}</View>
      </View>
      <If when={props.footer}>{(footer) => <View class={`mt-2 ${size.inset}`}><Text class="text-caption text-muted-foreground">{footer()}</Text></View>}</If>
    </View>
  );
}

/** The hairline under a row; the section's card hides the last one. */
function Hairline(props: { inset: number }) {
  return <View class="absolute bottom-0 right-0 h-px bg-border" style={{ left: props.inset }} />;
}

export interface RowProps {
  title: string;
  subtitle?: string;
  /** The subtitle stays on one line (a commit's hash · author · age) instead of up to three. */
  subtitleOneLine?: boolean;
  /** The subtitle's end that is never cut ("19 models"): one line, and the subtitle gives way before it. */
  subtitleTail?: string;
  /**
   * A short name of the app's own with a chip after it: the title stays whole on one line and the chip has the rest of
   * the row, at the right. It goes under only when that rest is less than `trailingFloor`.
   */
  titleWhole?: boolean;
  /** With `titleWhole`: the width the chip may be cut to (it shows a person's name); unset, it keeps its own width. */
  trailingFloor?: number;
  /** The title stays on one line, cut with an ellipsis (a model id, a tool name), instead of up to two. */
  titleOneLine?: boolean;
  /** The title is a file or folder name: one line, cut in the middle so its end and extension stay (FileName). */
  fileName?: boolean;
  /** Under the text, inside its column (chips that must never push the text: a commit's refs). */
  below?: JSX.Element;
  /** The text column's own id (title, subtitle and `below`: it is as wide as the row less its chevron). */
  textTestID?: string;
  /** The subtitle is a state's words (SPEC §10.4): `warn` and `error` colour it, the rest stay soft. */
  subtitleTone?: StateTone;
  /** The title is a state's words (a Needs fixing row, SPEC §10.4): `warn` and `error` colour it. */
  titleTone?: StateTone;
  value?: string;
  /**
   * The value is being read (SPEC §16.2 pattern 4): the 16 pt ring in its place from `wait.quiet`; the row is there
   * from the start. Only for a read that ends: a ring that keeps turning keeps `nsh test` from ever going quiet.
   */
  reading?: boolean;
  icon?: IconName;
  /** Behind the first level (SPEC §10.4): the row's mark, art or tiled glyph, in place of a grey `icon`. */
  lead?: Lead;
  leading?: JSX.Element;
  trailing?: JSX.Element;
  chevron?: boolean;
  check?: boolean;
  destructive?: boolean;
  disabled?: boolean;
  mono?: boolean;
  testID?: string;
  onPress?: () => void;
  /** The pressable view, for giving the focus back to it (a page it opened closed). */
  nodeRef?: (node: ViewRef) => void;
  onLongPress?: () => void;
  /** What a screen reader says for the row, when its texts are not enough (its state, its account). */
  accessibilityLabel?: string;
  /** What pressing it does. */
  accessibilityHint?: string;
  /** What it is for screen readers ("button" when it can be pressed). */
  role?: AccessibilityRole;
  /** A radio or a choice that is the chosen one. */
  selected?: boolean;
  /** A row that opens and closes what is under it. */
  expanded?: boolean;
}

/**
 * What a title needs on a line of its own: its longest word, at 0.6 of the type's size per letter (a little over what the
 * words measure) and the text scale. A row with a control after its title gives the title less only when the word is wider
 * than the whole line beside the glyph.
 */
export function longestWordWidth(title: string, size: number, scale: number): number {
  const longest = title.split(/\s+/).reduce((most, word) => Math.max(most, [...word].length), 0);
  return Math.ceil(longest * 0.6 * size * scale);
}

/** The stems' end a row's file name keeps: enough to tell apart names that share a long start. */
const ROW_NAME_KEEPS = 12;

/** One row: a glyph, a title over a subtitle, a value or a control, a chevron when it opens something. */
export function Row(props: RowProps) {
  // Mewla for Mac: rows 44, 0 14 at the sides, labels 14, the hairline 14 in (RESULT-DESIGN-PAIRS #8).
  const size = dense({
    phone: { row: "min-h-[56px] px-4 py-3", text: "text-body", sub: "text-sub", inset: 16 },
    window: { row: "min-h-[44px] px-[14px] py-1.5", text: "text-mac-body", sub: "text-mac-sub", inset: 14 },
  });
  // A control or a value after the title (a button, a switch, a state, "Online") goes under it, at the right, when the title could not keep its
  // longest word whole beside it: a label never breaks inside a word (owner 12-17, "Appeara / nce"). A one-line title never breaks: it
  // is cut with an ellipsis instead, so it asks for no width of its own.
  const stacks = () => !props.titleWhole && Boolean(props.trailing || props.value) && !props.mono && props.title !== "";
  const oneLine = () => Boolean(props.titleOneLine || props.fileName || props.titleWhole);
  const word = () => (oneLine() ? 0 : longestWordWidth(props.title, size.inset === 16 ? 17 : 14, fontScale()));
  // What the glyph and the title ask of the line they share; a value or a control that does not fit after it goes under.
  const asks = () => (props.lead ? LEAD_SLOT + 14 : props.icon ? 24 + 12 : props.leading ? 40 + 12 : 0) + word();
  // A word too long for the whole width beside its glyph is cut on one line, never broken (and the glyph never leaves it).
  const textWidth = signal(0);
  // (`stacks()` last: each read of `props.trailing` makes the control anew.)
  const cut = () => oneLine() || (textWidth() > 0 && textWidth() < word() && stacks());
  // The check and the chevron end the row on its first line, outside what wraps (owner 12-19: an email title pushed the
  // chevron onto a line of its own, at the left).
  const body = (
    <View class={`${size.row} flex-row items-center ${props.lead ? "gap-3.5" : "gap-3"}`}>
      <View class={`min-w-0 flex-1 flex-row items-center ${stacks() || props.titleWhole ? "flex-wrap gap-y-2" : ""} ${props.lead ? "gap-3.5" : "gap-3"}`}>
        {/* The glyph and the title wrap as one: only what follows them may go under. */}
        <View class={`${props.titleWhole ? "shrink-0" : "min-w-0 flex-1"} flex-row items-center ${props.lead ? "gap-3.5" : "gap-3"}`} style={stacks() ? { flexGrow: 1, flexShrink: 1, flexBasis: asks() } : undefined}>
          {props.leading ?? (<If when={props.lead} else={<If when={props.icon}>{(icon) => <Icon name={icon()} size={24} tone={props.destructive ? "ink" : "soft"} />}</If>}>{(leadValue) => <RowTile lead={leadValue()} testID={props.testID ? `${props.testID}-lead` : undefined} />}</If>)}
          <View testID={props.textTestID} class={props.titleWhole ? "shrink-0" : "min-w-0 flex-1"} onLayout={(e) => textWidth.set(e.bounds.size.width)}>
            <If when={props.fileName} else={<Text class={props.destructive ? `${size.text} text-destructive` : props.mono ? "font-mono text-code" : size.text} style={props.titleTone === "warn" || props.titleTone === "error" ? { numberOfLines: cut() ? 1 : 2, color: color(stateTextColor(props.titleTone)) } : { numberOfLines: cut() ? 1 : 2 }}>{props.title}</Text>}>
              <FileName name={props.title} keep={ROW_NAME_KEEPS} class={size.text} />
            </If>
            <If when={props.subtitle}>{(subtitle) => <If when={props.subtitleTail} else={<Text class={`mt-0.5 ${size.sub} text-muted-foreground ${props.subtitleOneLine ? "line-clamp-1" : "line-clamp-3"}`} style={props.subtitleTone ? { color: color(stateTextColor(props.subtitleTone)) } : undefined}>{subtitle()}</Text>}>
              <View class="mt-0.5 flex-row">
                <Text class={`min-w-0 shrink ${size.sub} text-muted-foreground line-clamp-1`}>{subtitle()}</Text>
                <Text testID={props.testID ? `${props.testID}-tail` : undefined} class={`shrink-0 ${size.sub} text-muted-foreground`}>{` · ${props.subtitleTail}`}</Text>
              </View>
            </If>}</If>
            {props.below ?? null}
          </View>
        </View>
      <If when={props.reading} else={<If when={props.value}>{(value) => <Text class={`ml-auto max-w-[50%] text-right ${size.text} text-muted-foreground line-clamp-1`} style={{ fontVariant: ["tabular-nums"] }}>{value()}</Text>}</If>}>
        <Delayed><Spinner size={16} tone="soft" label={`Reading ${props.title}`} /></Delayed>
      </If>
      <If when={props.trailing}>{(trailing) => <View class={`${props.titleWhole ? "min-w-0 grow justify-end" : "ml-auto"} flex-row items-center gap-3`} style={props.titleWhole && props.trailingFloor !== undefined ? { flexBasis: props.trailingFloor, flexShrink: 1 } : undefined}>{trailing()}</View>}</If>
      </View>
      <If when={props.check}><Icon name="check" tone="ink" size={20} /></If>
      <If when={props.chevron}><View testID={props.testID ? `${props.testID}-chevron` : undefined}><Icon name="chevron-right" size={18} tone="faint" /></View></If>
      <Hairline inset={props.lead ? 60 : props.icon || props.leading ? 52 : size.inset} />
    </View>
  );
  if (!props.onPress && !props.onLongPress) {
    return (
      <View testID={props.testID} class={props.disabled ? "opacity-40" : ""} accessible={props.accessibilityLabel ? true : undefined} accessibilityLabel={props.accessibilityLabel} role={props.role}>
        {body}
      </View>
    );
  }
  // A long press, a hint or an open/closed state needs the plain pressable view (a Button takes none of them).
  if (props.onLongPress || props.accessibilityHint || props.expanded !== undefined) {
    return (
      <View
        ref={props.nodeRef}
        testID={props.testID}
        role={props.role ?? "button"}
        accessible
        accessibilityLabel={props.accessibilityLabel}
        accessibilityHint={props.accessibilityHint}
        accessibilityState={{ disabled: Boolean(props.disabled), selected: props.selected, expanded: props.expanded }}
        disabled={props.disabled}
        onPress={props.onPress}
        onLongPress={props.onLongPress}
        style={PRESS}
        activeStyle={PRESSED}
        class="hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:opacity-40"
      >
        {body}
      </View>
    );
  }
  return (
    <Button ref={props.nodeRef} testID={props.testID} disabled={props.disabled} selected={props.selected} accessibilityLabel={props.accessibilityLabel} role={props.role} onPress={props.onPress} style={PRESS} activeStyle={PRESSED} class="hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:opacity-40">
      {body}
    </Button>
  );
}

/**
 * A setting that takes effect at once. `busy` while the computer has not answered yet. It has no line to say what it
 * does (client/DESIGN.md, "Design says it, not a sentence"): `value` is a short figure beside it ("3 a day"), `fact`
 * something known about it (who turned it on, a model's id), `trouble` why it does not work or what it still needs.
 */
export function SwitchRow(props: { title: string; value?: string; fact?: string; trouble?: string; lead?: Lead; checked: boolean; busy?: boolean; disabled?: boolean; testID?: string; accessibilityLabel?: string; onChange: (checked: boolean) => void }) {
  // Mewla for Mac: 36 × 22, a 16 thumb 3 in; on ink, off the track (RESULT-DESIGN-PAIRS #8).
  const toggle = dense({
    phone: { track: "h-[30px] w-[50px] rounded-full bg-track checked:bg-primary", thumb: "m-[2px] size-[26px] rounded-full bg-card checked:translate-x-[20px]", value: "text-body" },
    window: { track: "h-[22px] w-[36px] rounded-full bg-track checked:bg-primary", thumb: "m-[3px] size-4 rounded-full bg-card checked:translate-x-[14px]", value: "text-mac-body" },
  });
  return (
    <Row
      title={props.title}
      lead={props.lead}
      subtitle={props.trouble || props.fact}
      subtitleTone={props.trouble ? "warn" : undefined}
      disabled={props.disabled}
      trailing={
        <View class="flex-row items-center gap-2">
          <If when={props.value}>{(value) => <Text class={`mr-1 ${toggle.value} text-muted-foreground`} style={{ fontVariant: ["tabular-nums"] }}>{value()}</Text>}</If>
          <If when={props.busy}><Spinner size={16} /></If>
          <Switch
            testID={props.testID}
            accessibilityLabel={props.accessibilityLabel ?? props.title}
            checked={props.checked}
            disabled={props.disabled || props.busy}
            onChange={({ checked }) => props.onChange(checked)}
            class="disabled:opacity-40"
            trackClass={toggle.track}
            thumbClass={toggle.thumb}
          />
        </View>
      }
    />
  );
}

/** What a page shows instead of its content: busy, empty or failed, with at most one way out. */
/** A page's state (busy, empty, failed) and its one way on. `onBlack`: on the full-screen remote's black, in white. */
export function EmptyState(props: { title?: string; detail?: string; busy?: boolean; icon?: IconName; tone?: ColorName; action?: string; onAction?: () => void; testID?: string; onBlack?: boolean; /** Busy: the read's own bound, when longer than `wait.fail` (git, the model list). */ failMs?: number }) {
  // Busy is a wait (SPEC §16.2): no spinner and no words on screen, but the placeholder, the slow line and the
  // named states of `BusyPlace`; the title names what is read for a screen reader.
  return (
    <If when={!props.busy} else={<BusyPlace label={props.title} testID={props.testID} onBlack={props.onBlack} failMs={props.failMs} />}>
      <View testID={props.testID} class="items-center gap-2 px-6 py-16">
        <If when={props.icon}>{(icon) => <Icon name={icon()} size={28} tone={props.onBlack ? "onBlack" : props.tone} />}</If>
        <If when={props.title}>{(titleValue) => <Text class={`mt-1 text-center text-title font-semibold tracking-title ${props.onBlack ? "text-white" : ""}`}>{titleValue()}</Text>}</If>
        <If when={props.detail}>{(detail) => <Text class={props.onBlack ? "text-center text-sub text-white/60" : "text-center text-sub text-muted-foreground"}>{detail()}</Text>}</If>
        <If when={props.action && props.onAction}><PillButton testID={props.testID ? `${props.testID}-action` : undefined} title={props.action!} onPress={props.onAction!} kind={props.onBlack ? "white" : undefined} onCanvas /></If>
      </View>
    </If>
  );
}

/**
 * A button (SPEC §11): `ink` when it is the one action, `ghost` otherwise, `seal` for Approve only.
 * 52 high (48 `small`), radius 16 (14 small), 17/600, never wrapping; pressed .7, disabled 40 %.
 * A ghost button is canvas inside a surface group, surface on the canvas (`onCanvas`).
 */
export function PillButton(props: {
  title: string;
  onPress: () => void;
  /** The ink button: the page's or the group's one action. */
  filled?: boolean;
  /** `white`: the one action on the full-screen remote's black. */
  kind?: "ink" | "ghost" | "seal" | "white";
  small?: boolean;
  onCanvas?: boolean;
  busy?: boolean;
  disabled?: boolean;
  destructive?: boolean;
  testID?: string;
}) {
  const kind = () => props.kind ?? (props.filled ? "ink" : "ghost");
  const fill = () => (kind() === "ink" ? "bg-primary" : kind() === "seal" ? "bg-seal" : kind() === "white" ? "bg-white" : props.onCanvas ? "bg-card" : "bg-muted");
  const size = () => (props.small ? "h-[48px] rounded-(--radius-control) px-4" : "h-[52px] rounded-2xl px-5");
  const ink = () => (kind() === "ink" ? "text-primary-foreground" : kind() === "seal" ? "text-seal-foreground" : kind() === "white" ? "text-black" : "text-foreground");
  // SPEC §16.2 pattern 5: the press alone under `wait.quiet`, then the label fades and the 20 pt ring takes
  // its place; the button keeps its size, and it is disabled from the press on.
  const ring = delayed(() => Boolean(props.busy));
  return (
    <Button testID={props.testID} disabled={props.disabled || props.busy} onPress={props.onPress} style={PRESS} activeStyle={PRESSED} class={`mt-2 flex-row items-center justify-center gap-2 active:opacity-70 ${props.busy ? "" : "disabled:opacity-40"} ${size()} ${fill()} hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
      <Text class={`text-body font-semibold line-clamp-1 ${ink()}`} style={{ opacity: ring() ? 0 : 1, transitionProperty: "opacity", transitionDuration: motion.dur.fast }}>{props.title}</Text>
      <If when={ring()}>
        <View testID={props.testID ? `${props.testID}-ring` : undefined} class="absolute inset-0 items-center justify-center" style={{ pointerEvents: "none" }}>
          <Spinner size={RING.button} label={props.title} tone={kind() === "ghost" ? "soft" : kind() === "white" ? "onBlackSoft" : "canvas"} />
        </View>
      </If>
    </Button>
  );
}

const NOTICE_GLYPH: Record<"warning" | "failed" | "success" | "info", { icon: IconName; tone: ColorName }> = {
  warning: { icon: "alert", tone: "soft" },
  failed: { icon: "alert", tone: "ink" },
  success: { icon: "check-circle", tone: "soft" },
  info: { icon: "info", tone: "soft" },
};

/**
 * A failure next to what failed, with nothing else to decide but trying again;
 * also a quiet word that something went through (`success`) or wants a look
 * (`info`), with its own glyph. `busy` while its action runs; `live` announces it.
 */
export function Notice(props: {
  title: string;
  detail?: string;
  action?: string;
  onAction?: () => void;
  tone?: "warning" | "failed" | "success" | "info";
  icon?: IconName;
  busy?: boolean;
  actionDisabled?: boolean;
  live?: boolean;
  testID?: string;
}) {
  const glyph = () => NOTICE_GLYPH[props.tone ?? "warning"];
  // Android hears a live region; VoiceOver is told.
  if (platform.os === "ios") {
    effect(() => {
      if (props.live) announce(props.title);
    });
  }
  return (
    <View testID={props.testID} android={{ accessibilityLiveRegion: props.live ? "polite" : "none" }} class="mt-4 min-h-[68px] gap-3 rounded-(--radius-group) bg-card px-4 py-3.5">
      <View class="flex-row items-start gap-3.5">
        <If when={props.busy} else={<Icon name={props.icon ?? glyph().icon} size={24} tone={glyph().tone} />}><View class="size-6 items-center justify-center"><Spinner size={RING.button} /></View></If>
        <View class="flex-1">
          <Text class="text-body font-semibold">{props.title}</Text>
          <If when={props.detail}>{(detail) => <Text class="mt-0.5 text-sub text-muted-foreground">{detail()}</Text>}</If>
        </View>
      </View>
      <If when={props.action && props.onAction}><View class="flex-row flex-wrap gap-2 pl-[38px]">
          <PillButton testID={props.testID ? `${props.testID}-action` : undefined} title={props.action!} kind="ink" small disabled={props.actionDisabled || props.busy} onPress={props.onAction!} />
        </View></If>
    </View>
  );
}

/** A quiet label on a row (not the red request tag): caption 600, soft, on a canvas pill. */
export function Tag(props: { label: string }) {
  return (
    <View class="rounded-full bg-muted px-2.5 py-1">
      <Text class="text-caption font-semibold text-muted-foreground">{props.label}</Text>
    </View>
  );
}

/** "Show N more items" / "Show fewer items" under a long card. */
export function ShowMore(props: { hidden: number; expanded: boolean; onToggle: () => void; testID?: string }) {
  return (
    <Button testID={props.testID} onPress={props.onToggle} style={PRESS} activeStyle={PRESSED} class="min-h-[52px] justify-center px-4 active:bg-accent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
      <Text class="text-sub text-muted-foreground">{props.expanded ? "Show fewer items" : `Show ${props.hidden} more ${props.hidden === 1 ? "item" : "items"}`}</Text>
    </Button>
  );
}

/** A thin bar: `share` of the width filled in ink, on the track. */
export function Meter(props: { share: number; tone?: ColorName; height?: number }) {
  return (
    <View class="overflow-hidden rounded-full bg-track" style={{ height: props.height ?? 4 }}>
      <View class="h-full rounded-full" style={{ width: `${Math.round(Math.max(0, Math.min(1, props.share)) * 1000) / 10}%`, backgroundColor: color(props.tone ?? "ink") }} />
    </View>
  );
}

/** A framed one-line field (or several lines) on the card, with what it is for above it. */
export function Field(props: {
  label?: string;
  value: string;
  placeholder?: string;
  masked?: boolean;
  mono?: boolean;
  multiline?: boolean;
  fixed?: boolean;
  keyboardType?: "default" | "url" | "email-address" | "number-pad";
  testID?: string;
  /** What a screen reader says when there is no visible label. */
  accessibilityLabel?: string;
  onChange: (value: string) => void;
  onSubmit?: () => void;
  /** The field lost focus: commit what was typed. */
  onCommit?: () => void;
  /** The field took the focus (and the keyboard), or let it go. */
  onFocus?: () => void;
  onBlur?: () => void;
  trailing?: JSX.Element;
  /** Takes the focus (and the keyboard) when it appears. */
  autoFocus?: boolean;
  /** Read only for now (while what it holds is being sent). */
  disabled?: boolean;
}) {
  holdsText(() => props.value);
  return (
    <View class="gap-1.5 px-4 py-3">
      <If when={props.label}>{(label) => <Caption text={label()} />}</If>
      <View class="flex-row items-center gap-2 rounded-(--radius-control) bg-background px-3">
        <Input
          testID={props.testID}
          accessibilityLabel={props.accessibilityLabel ?? props.label}
          class={props.fixed ? "h-[48px] min-w-0 flex-1 font-mono text-code" : props.mono ? "min-h-[48px] flex-1 py-3 font-mono text-code" : "min-h-[48px] flex-1 py-3 text-body"}
          value={props.value}
          placeholder={props.placeholder}
          masked={props.masked}
          multiline={props.multiline}
          keyboardType={props.keyboardType}
          autoFocus={props.autoFocus}
          disabled={props.disabled}
          autoCapitalize="none"
          autoCorrect={false}
          onChange={({ value }) => props.onChange(value)}
          onSubmit={() => (props.onSubmit ?? props.onCommit)?.()}
          onFocus={() => props.onFocus?.()}
          onBlur={() => {
            props.onBlur?.();
            props.onCommit?.();
          }}
        />
        {props.trailing ?? null}
      </View>
    </View>
  );
}

/**
 * What a long press on a value offers: a sheet of "Copy …" choices; the chosen one goes on
 * the clipboard. Stands in for selectable text, which the pages' texts are not.
 */
export async function copyMenu(title: string, choices: ReadonlyArray<{ label: string; value: string }>): Promise<void> {
  if (choices.length === 0) return;
  const answer = await showAlert({
    title,
    presentation: "actionSheet",
    actions: [...choices.map((choice, index) => ({ id: String(index), label: choice.label })), { id: "cancel", label: "Cancel", role: "cancel" as const }],
  });
  const chosen = answer.action && answer.action !== "cancel" ? choices[Number(answer.action)] : undefined;
  if (!chosen) return;
  try {
    await writeClipboard(chosen.value);
    announce("Copied");
  } catch {
    // A refused copy is not worth a message.
  }
}

/**
 * Asks before an irreversible step (the system alert); resolves true when the person chose `action`.
 * The action keeps the normal role: red is for what waits for you, so iOS must not paint it.
 */
export async function confirmDestructive(title: string, message: string, action: string): Promise<boolean> {
  const answer = await showAlert({
    title,
    description: message,
    actions: [
      { id: "cancel", label: "Cancel", role: "cancel" },
      { id: "go", label: action },
    ],
  });
  return answer.action === "go";
}
