import { colorScheme, context, effect, keymap, platform, safeArea, split, Text, untracked, View } from "nsh";
import type { JSX } from "nsh";
import { Button, NavPage as BaseNavPage, Tooltip, type NavPageProps, type StatusBar } from "nsh/base";
import { isAvailable as mobile } from "nsh/mobile";
import { CAPSULE, capsulePageInset, capsuleRailPageInset } from "../../core/shell/capsule";
import { statusBarForeground } from "../../core/settings/statusBar";
import { backMark } from "../../core/tray/model";
import { nativeHeaderTitleWidth, pageColumnWidth, type PageColumn } from "../../core/web/places";
import { tray } from "../tray/state";
import { Icon } from "../kit/Icon";
import { animateSwitch, Capsule, CapsulePage } from "./Capsule";
import { inspector, leftShown, onPhoneLayout, rail, stackWidth, wide } from "./layout";
import { isMacApp } from "../mac/app";
import { HeaderAction } from "./HeaderAction";
import { paneRowInsets } from "./PaneToggles";
import { shortcutHint } from "./ShortcutKey";
import { ENLARGE_KEY } from "../../core/shell/panes";
import { bottomBarInset } from "./below";
import { joinRail, type RailAction } from "./railPages";
import { density, headerSize } from "../kit/density";
import { macLightsRow } from "../mac/local";
import { windowZoom } from "../mac/zoom";
import { UpdateButton } from "../update/UpdateButton";
import { HoldToSwitch } from "../computer/Switcher";
import { lightsLead } from "../../core/mac/frame";
import { afterLights, STRIP, stripCorner } from "../../core/mac/strip";

/**
 * Where a Mac pane's header row starts: the pane's content inset (a Session's chat, a Work, a list page's column: 16),
 * so the title stands over the content's edge (client/DESIGN.md "The strip").
 */
export const PANE_INSET = 16;

/** The stack a page is on, for its header's Back (the shell provides it per page). */
/**
 * What a page's header offers: Back (the stack holds more than its first page), and on a laptop's preview pane ×
 * (`close`: what closes the pane, or null when the stack has none; client/DESIGN.md "The wide layout", Beside).
 */
export const PageStack = context<{
  canGoBack: () => boolean;
  back: () => void;
  close?: () => (() => void) | null;
  /**
   * Mewla for Mac's inspector: its page onto the whole window (`enlarge`, expand) and a whole-window page that came
   * from it back beside the thread (`restore`, contract); null when the stack has none.
   */
  enlarge?: () => (() => void) | null;
  restore?: () => (() => void) | null;
  /** Which of the shell's stacks the page is on, for the pane toggles drawn over its header (ui/shell/PaneToggles.tsx); none outside the shell. */
  edge?: "main" | "beside";
}>({ canGoBack: () => false, back: () => {} });

export type AppNavPageProps = NavPageProps & {
  /** The page's column (client/DESIGN.md): its header row and, framed, its content share it. Default `"page"`. */
  column?: PageColumn;
  /** The header row's column when it differs from the content's (a Session on the Mac: its controls stay put across views). */
  headerColumn?: PageColumn;
  /** Mewla for Mac: the page's menu (the one its title opens), opened by a right-click anywhere on its bar. */
  headerMenu?: () => void;
  /** The content is held in the column (default); false for a page that centers its own inside a full-width scroll. */
  frame?: boolean;
  /**
   * On a phone, the page's capsule header (`shell/Capsule.tsx`) instead of the system header: the system
   * header is hidden, the content starts at the screen's top and the capsule floats over it. The desktops
   * and the web keep the page's header from `headerTitle`.
   */
  capsule?: JSX.Element;
  /**
   * A pushed page on a phone pads its own scroll for the capsule (`capsulePageInset`) and its content scrolls
   * under it; without, the page's content starts below the capsule.
   */
  capsuleUnder?: boolean;
  /** Whether the page has controls of its own for the capsule (default: whether it passes `headerRight`). */
  capsuleControls?: boolean;
  /**
   * The page's controls as the side rail shows them (client/DESIGN.md "The side rail"): while the rail is up they
   * leave the page's header for it. A page without leaves its `headerRight` in its header.
   */
  rail?: readonly RailAction[];
};

/**
 * A pushed page that runs its own scroll and passes `capsuleUnder`: its content's top padding, so on a phone it
 * starts below the capsule at rest and scrolls under it as a kit `Page` does (SPEC §11); 0 elsewhere (the
 * desktops, the web and wide keep a header the content starts under). Read it in JSX: it follows the safe area.
 */
export function capsuleScrollTop(): number {
  if (!onPhoneLayout()) return 0;
  // With the side rail up such a page's capsule holds nothing at rest (Back and its controls are in the rail).
  return rail() ? capsuleRailPageInset(safeArea().top) : capsulePageInset(safeArea().top);
}

/**
 * The top padding of a column beside a `capsuleUnder` page's scroll (a detail beside its list: Providers, a file, a diff):
 * it starts where the list's content does, below the capsule and the status bar on a phone, or undefined (the column's own
 * padding) elsewhere. Without it a phone held wide (an open foldable, a 1280 dp phone on its side) drew the detail's title
 * under the status bar: only the list's scroll was inset.
 */
export function capsuleBesideTop(): number | undefined {
  const top = capsuleScrollTop();
  return top ? top + 8 : undefined;
}

/**
 * NSH draws a Text with no color of its own black, and the system header in the platform's light
 * colors: in Dark both were unreadable on the dark page (FINAL-VERIFY 6387f88f settings [94]). A
 * page gives its texts the theme's ink (a text's or a button's own color still wins), and its
 * system header the page's paper and ink in both appearances.
 */
const INK = "text-foreground";
const HEADER = "bg-background text-foreground tint-foreground";

/** A page's status bar: its content in the app's appearance (`core/settings/statusBar.ts`), then the page's own fields. Read in the JSX, so it follows a change of appearance. */
export function pageStatusBar(own?: StatusBar): StatusBar {
  return { foreground: statusBarForeground(colorScheme() === "dark" ? "dark" : "light"), ...own };
}

/**
 * A desktop page's paper: its own `bg-*` (from its class), else the app's canvas. NSH's desktop stack puts an opaque
 * backdrop in the system's window colour (white, or 30/30/30 in dark) inside every screen, above the screen's own
 * background: the paper is a child of the screen, or a page that paints only its column showed that backdrop on both
 * sides of it (the Mac window's white bands beside Brain's thread and Calendar, 11-22).
 */
export function paperOf(cls: string | undefined): string {
  const own = (cls ?? "").split(/\s+/).filter((c) => c.startsWith("bg-"));
  return own.length > 0 ? own.join(" ") : "bg-background";
}

/**
 * The page's content in its column (client/DESIGN.md): always the same view, so a page that changes
 * column (a Session between chat and terminal) or a window crossing the wide gate never makes its content
 * again; only the width changes. On a phone and a narrow window the whole width.
 */
function Column(props: { width: () => number | null; children: JSX.Element }) {
  return <View class="w-full flex-1 self-center" style={{ maxWidth: props.width() ?? undefined }}>{props.children}</View>;
}

/**
 * The app's page. iOS and Android draw their system header from `title`,
 * `headerLeft`, `headerTitle` and `headerRight`; the desktops and the web draw
 * none, so there these become the page's own 52 pt header: Back when the page
 * is not its stack's first, the title, the actions on the right, on the page's
 * centered column so the title lines up with the content below it. On wide
 * (any device) the content sits in its column: 680 for a list page, 760 for a
 * thread, the whole pane for the terminal, a diff and Screen (SPEC §14.1).
 */
export function NavPage(props: AppNavPageProps) {
  joinRail(() => props.rail);
  const mac = density() !== "phone";
  const width = () => (props.frame === false ? null : pageColumnWidth(props.column ?? "page", mac));
  const stack = PageStack();
  /** Back's connection mark on a pushed page (SPEC §1.3); null when connected or on the stack's first page. */
  const mark = () => (stack.canGoBack() ? backMark(tray().state.kind) : null);
  const phone = onPhoneLayout();
  // A header on black (Screen, SPEC §15 Full-screen remote: `tint-white`) draws its own Back in white, not ink (craft V14).
  const backTone = (): BackTone => ((props.headerClass ?? "").includes("tint-white") ? "onBlack" : "ink");
  if (phone && "capsule" in props) {
    const [own, rest] = split(props, ["rail", "headerColumn", "headerMenu", "capsule", "capsuleUnder", "capsuleControls", "headerLeft", "headerTitle", "headerRight", "column", "frame", "class", "headerClass", "statusBar", "children"]);
    return (
      <BaseNavPage {...rest} headerVisible={false} class={`${INK} ${own.class ?? ""}`} statusBar={pageStatusBar(own.statusBar)}>
        <CapsulePage>
          {own.children}
          {own.capsule}
        </CapsulePage>
      </BaseNavPage>
    );
  }
  // Every other pushed page on a phone (SPEC §11: Settings, the computer page, every pushed page): the capsule
  // holds Back, and the title and the page's controls whenever the page's own title is not on screen. A page that
  // shows and hides its header itself (Screen's full bleed, black in both themes) keeps the system's.
  if (phone && !("headerVisible" in props) && untracked(stack.canGoBack)) {
    const [own, rest] = split(props, ["rail", "headerColumn", "headerMenu", "capsuleUnder", "capsuleControls", "headerLeft", "headerTitle", "headerRight", "column", "frame", "class", "headerClass", "statusBar", "children"]);
    const under = untracked(() => Boolean(own.capsuleUnder));
    const controls = "capsuleControls" in props ? untracked(() => Boolean(own.capsuleControls)) : "headerRight" in props;
    // With the side rail up, a page that gives the rail its controls keeps none in its capsule, and Back is the rail's:
    // the capsule holds the title once it has scrolled away, or the controls of a page that has no rail list (a switch).
    const railed = untracked(() => props.rail !== undefined);
    const capsuleControls = () => controls && !(rail() && railed);
    // Where the content starts: under the capsule, or under the status strip while the capsule is empty at rest
    // (read at the page's first title, so the content never moves when the title joins the capsule).
    const restTitled = untracked(() => Boolean(props.title));
    const top = () => (rail() && !restTitled && !capsuleControls() ? capsuleRailPageInset(safeArea().top) : capsulePageInset(safeArea().top));
    return (
      <BaseNavPage {...rest} headerVisible={false} class={`${INK} ${own.class ?? ""}`} statusBar={pageStatusBar(own.statusBar)}>
        <CapsulePage>
          {/* Below the capsule, and above the system's bottom bar: the page's foot (a PDF's last page, a list's end) never hides under it. */}
          <If when={under} else={<View class="flex-1" style={{ paddingTop: top(), paddingBottom: bottomBarInset() }}>{own.children}</View>}>{own.children}</If>
          <PageCapsule title={() => props.title ?? ""} controls={capsuleControls} right={() => own.headerRight} />
        </CapsulePage>
      </BaseNavPage>
    );
  }
  if (mobile) {
    // The system's Back can't carry a dot: while the mark shows, the page's own Back stands in for it.
    const [slots, page] = split(props, ["headerLeft", "headerTitle"]);
    // With the side rail up, Back is the rail's: the system header's own Back and the marked one stand down.
    const markedBack = () => (<If when={mark() && !rail()}><MarkedBack mark={mark()!} back={stack.back} tone={backTone()} /></If>);
    // Android draws the header's leading item after the title: there Back and the leading item go into
    // the title's place, ahead of the title, so they lead as on iOS. Read by key, the slots are made once.
    const android = platform.os === "android";
    const hasLeft = "headerLeft" in props;
    // Android's system Back is Material's arrow, and it insets a custom title 72 dp after it: every page draws its
    // own Back there, the chevron every other platform and the mock show (craft V12), right before the title.
    const ownTitle = "headerTitle" in props;
    const ownBack = () => android && Boolean(mark() || stack.canGoBack());
    const back = () => (<If when={mark()} else={<If when={ownBack()}><PlainBack back={stack.back} tone={backTone()} /></If>}>{markedBack()}</If>);
    const left = () => (<If when={!android}><If when={mark() && !rail()} else={<>{slots.headerLeft}</>}><View class="flex-row items-center gap-2">{markedBack()}{slots.headerLeft ?? null}</View></If></If>);
    // A page's own title view is as wide as the bar, not as its content (`nativeHeaderTitleWidth`): its
    // controls stay on screen and its text ends in "…" before them.
    const titleWidth = () => (ownTitle ? nativeHeaderTitleWidth({ stackWidth: stackWidth(), os: platform.os, systemBack: stack.canGoBack() && !ownBack() }) : undefined);
    const title = () =>
      <If when={android && (ownBack() || hasLeft)} else={<If when={ownTitle} else={<>{slots.headerTitle}</>}><View class="flex-row items-center" style={{ width: titleWidth() }}>{slots.headerTitle}</View></If>}><View class={`min-w-0 flex-1 flex-row items-center ${ownTitle ? "gap-1" : "gap-4"}`} style={{ width: titleWidth() }}>
          {back()}
          {slots.headerLeft ?? null}
          {slots.headerTitle ?? <Text role="header" class="shrink text-body font-semibold text-foreground line-clamp-1">{page.title ?? ""}</Text>}
        </View></If>;
    // A phone's page that keeps the system header stays the system's own, with nothing around its content, also in the
    // right pane of an open iPhone Duo (its pushed pages wear the capsule above).
    if (platform.idiom === "phone") {
      const [own, rest] = split(page, ["rail", "headerColumn", "headerMenu", "capsuleUnder", "capsuleControls", "column", "frame", "class", "headerClass", "statusBar"]);
      return <BaseNavPage {...rest} headerBackVisible={!ownBack() && !mark() && !rail()} headerLeft={left()} headerTitle={title()} class={`${INK} ${own.class ?? ""}`} headerClass={own.headerClass ?? HEADER} statusBar={pageStatusBar(own.statusBar)} />;
    }
    const [own, rest] = split(page, ["rail", "headerColumn", "headerMenu", "capsuleUnder", "capsuleControls", "column", "frame", "class", "headerClass", "statusBar", "children"]);
    return (
      <BaseNavPage {...rest} headerBackVisible={!ownBack() && !mark() && !rail()} headerLeft={left()} headerTitle={title()} class={`${INK} ${own.class ?? ""}`} headerClass={own.headerClass ?? HEADER} statusBar={pageStatusBar(own.statusBar)}>
        {/* The column is narrower than the pane (760 for a thread): the pane's own paper fills the rest, as on the desktops
            below, or the native screen's window colour showed as grey bands at both sides (a 10-inch tablet's Brain). */}
        <View testID="page-paper" class={`flex-1 ${paperOf(own.class)}`}><Column width={width}>{own.children}</Column></View>
      </BaseNavPage>
    );
  }
  // Read once each, into the one header: forwarded too, they would be made twice.
  const [own, rest] = split(props, ["rail", "header", "capsuleUnder", "capsuleControls", "headerLeft", "headerRight", "headerTitle", "column", "headerColumn", "headerMenu", "frame", "children", "class"]);
  const macColumn = density() !== "phone";
  const headerWidth = () => pageColumnWidth(own.headerColumn ?? own.column ?? "page", macColumn);
  return (
    <BaseNavPage {...rest} class={`${INK} ${own.class ?? ""}`}
      header={own.header ?? <PageHeader title={props.title} menu={own.headerMenu} titleView={own.headerTitle} left={own.headerLeft} right={own.headerRight} width={headerWidth} canGoBack={stack.canGoBack} back={stack.back} close={() => stack.close?.() ?? null} enlarge={() => stack.enlarge?.() ?? null} restore={() => stack.restore?.() ?? null} mark={mark} edge={stack.edge} />}>
      <View testID="page-paper" class={`flex-1 ${paperOf(own.class)}`}><Column width={width}>{own.children}</Column></View>
    </BaseNavPage>
  );
}

/** The bar of a page on the desktops and the web; the agent's full view, which is no page of a stack, wears it too (screenview/AgentView.tsx). */
export function PageHeader(props: {
  title?: string;
  menu?: () => void;
  titleView?: JSX.Element;
  left?: JSX.Element;
  right?: JSX.Element;
  width: () => number | null;
  canGoBack: () => boolean;
  back: () => void;
  close: () => (() => void) | null;
  enlarge: () => (() => void) | null;
  restore: () => (() => void) | null;
  mark: () => ReturnType<typeof backMark>;
  edge?: "main" | "beside";
}) {
  const size = headerSize();
  const macBar = density() === "window";
  const mac = isMacApp();
  // The pane toggles drawn over this header (a desktop window): its row gives way where it reaches them.
  const pad = () => {
    if (!props.edge) return undefined;
    const room = paneRowInsets(props.edge, props.width(), macBar ? { left: PANE_INSET, right: stripCorner(), inside: false } : { left: 16, right: 16, inside: false });
    return room.left || room.right ? { paddingLeft: room.left, paddingRight: room.right } : undefined;
  };
  // The Update button waits in the left pane; while the pane is hidden (or not there) it is the main stack's header's.
  const update = () => !wide() || (props.edge === "main" && !leftShown());
  // Mewla for Mac in one column (under 1024, the first-run window): the traffic lights sit in this row, so it starts
  // after them at 84, as Home's column header does (w-small). Two panes keep them in the left pane.
  const lights = () => lightsLead(wide(), macLightsRow(), windowZoom()) > 0;
  return (
    // No hairline under the bar on a phone, a tablet or the web (the mock; in dark the border showed where light's did
    // not, craft V11); on the Mac the strip's one hairline, at the same height under every pane (client/DESIGN.md "The
    // strip"). The row starts at the pane's content inset and ends a corner from the window's edge.
    <View testID="page-header" class={`justify-center bg-background ${macBar ? "border-b-[0.5px] border-border " : ""}${size.bar}`}
      style={macBar ? { height: STRIP.height, paddingLeft: PANE_INSET, paddingRight: stripCorner() } : undefined}
      onContextMenu={mac && props.menu ? () => props.menu?.() : undefined}>
      <View class="w-full flex-row items-center gap-2 self-center" style={{ maxWidth: props.width() ?? undefined, ...pad() }}>
        <If when={lights()}><View testID="page-header-lights" style={{ width: afterLights(windowZoom()) - PANE_INSET }} /></If>
        <If when={props.canGoBack()}><Button testID="page-back" accessibilityLabel={props.mark()?.label ?? "Back"} onPress={props.back} class={`group ${size.back} items-center justify-center rounded-full hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
            <Icon name="chevron-left" size={size.backIcon} tone="ink" />
            <If when={props.mark()}><MarkDot tone={props.mark()!.tone} /></If>
          </Button></If>
        {props.left ?? null}
        <View class="min-w-0 flex-1">
          {props.titleView ?? <Text role="header" class={`${size.title} line-clamp-1`}>{props.title ?? ""}</Text>}
        </View>
        <If when={update()}><UpdateButton /></If>
        <If when={mac} else={<>
          <If when={"right" in props}><View class="flex-row items-center gap-3">{props.right}</View></If>
          <If when={props.restore()}><Button testID="page-restore" accessibilityLabel="Back to the inspector" tooltip={<Tooltip class="rounded-md border border-border bg-popover px-2 py-1 shadow-float"><Text class="text-caption text-foreground">{`Back to the inspector  ${shortcutHint("Esc")}`}</Text></Tooltip>}
              onPress={() => props.restore()?.()} class={`group ${size.back} items-center justify-center rounded-full hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
              <Icon name="contract" size={size.backIcon - 2} tone="ink" />
            </Button></If>
          <If when={props.enlarge()}><Button testID="page-enlarge" accessibilityLabel="Show on the whole window" tooltip={<Tooltip class="rounded-md border border-border bg-popover px-2 py-1 shadow-float"><Text class="text-caption text-foreground">{`Show on the whole window  ${shortcutHint(keymap.label(ENLARGE_KEY))}`}</Text></Tooltip>}
              onPress={() => props.enlarge()?.()} class={`group ${size.back} items-center justify-center rounded-full hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
              <Icon name="expand" size={size.backIcon - 2} tone="ink" />
            </Button></If>
          <If when={props.close()}><Button testID="page-close" accessibilityLabel="Close" onPress={() => props.close()?.()} class={`group ${size.back} items-center justify-center rounded-full hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
              <Icon name="close" size={size.backIcon - 2} tone="ink" />
            </Button></If>
        </>}>
          {/* Mewla for Mac's bar (client/DESIGN.md "Mewla for Mac: chat and inspector"; owner 12-17, header-sheet H1b): the page's
              content actions, then the shell's one (onto the whole window, or back to the inspector), each a 44 frame with no gap,
              so the glyphs sit 44 apart; its menu is on its title and a right-click, never a ⋯ here. A clear gap, then the pane
              toggle alone in the window's corner, the inspector's one close (⌥⌘0): no × beside it. */}
          <View testID="page-actions" class="flex-row items-center" style={{ gap: STRIP.gap }}>
            {props.right ?? null}
            {/* A page with a menu has these as its first rows (header-sheet C1: shellMenuItems); one without keeps them here. */}
            <If when={!props.menu && props.restore()}><HeaderAction testID="page-restore" label="Back to the inspector" icon="pane-contract" tip={`Back to the inspector  ${shortcutHint("Esc")}`} onPress={() => props.restore()?.()} /></If>
            <If when={!props.menu && props.enlarge()}><HeaderAction testID="page-enlarge" label="Show on the whole window" icon="pane-expand" tip={`Show on the whole window  ${shortcutHint(keymap.label(ENLARGE_KEY))}`} onPress={() => props.enlarge()?.()} /></If>
            <If when={props.close() && !inspector()}><HeaderAction testID="page-close" label="Close" icon="close" onPress={() => props.close()?.()} /></If>
          </View>
        </If>
      </View>
    </View>
  );
}

/**
 * A pushed page's capsule (SPEC §11, site/v/capsule): always the compact shape, as wide as what it holds, so it
 * never shows a hollow middle. Back, then the title (17/600, at most 220) once the page's own title has scrolled
 * under it (`title` is empty until then), then the page's actions right after. A page with no actions and its
 * title on screen has Back alone, a 44 circle. It never collapses while the person reads.
 */
function PageCapsule(props: { title: () => string; controls: () => boolean; right: () => JSX.Element | undefined }) {
  const titled = () => Boolean(props.title());
  // The title coming or going is the capsule's one transition (width over `dur.move`).
  let was = untracked(titled);
  effect(() => {
    const now = titled();
    if (now === was) return;
    was = now;
    untracked(animateSwitch);
  });
  // With the side rail up Back is the rail's: a capsule with neither the title nor controls is not drawn.
  const back = () => !rail();
  return (
    <Capsule collapsed={() => !titled()} compact alone={() => !titled() && !props.controls()} hidden={() => !back() && !titled() && !props.controls()}>
      <If when={back()}><CapsuleBack /></If>
      <If when={titled()}>
        <Text testID="page-title" role="header" class="min-w-0 shrink font-semibold text-foreground line-clamp-1"
          style={{ fontSize: CAPSULE.pageTitle.size, lineHeight: CAPSULE.pageTitle.line, maxWidth: CAPSULE.pageTitleMax, marginLeft: back() ? 2 : 14, marginRight: props.controls() ? 4 : 14 }}>{props.title()}</Text>
      </If>
      <If when={props.controls()}><View class="flex-row items-center">{props.right() ?? null}</View></If>
    </Capsule>
  );
}

/** A capsule's Back (`shell/Capsule.tsx`), 44 pt, with the connection mark while it shows (SPEC §1.3). Held, the computers
 * to switch to, as the cat that stands here on Brain. */
export function CapsuleBack(props: { testID?: string }) {
  const stack = PageStack();
  const mark = () => (stack.canGoBack() ? backMark(tray().state.kind) : null);
  return (
    <HoldToSwitch testID={props.testID ?? "page-back"} label={mark()?.label ?? "Back"} onPress={stack.back} class="size-11 items-center justify-center rounded-full active:bg-accent">
      <Icon name="chevron-left" size={22} tone="ink" />
      <If when={mark()}>{(m) => <MarkDot tone={m().tone} />}</If>
    </HoldToSwitch>
  );
}

/** The 8 pt connection dot at Back's top-right corner (SPEC §1.3). */
function MarkDot(props: { tone: "grey" | "red" }) {
  return <View testID="back-mark" class={`absolute right-1.5 top-1.5 size-2 rounded-full ${props.tone === "red" ? "bg-seal" : "bg-muted-foreground"}`} />;
}

/** Android: the page's own Back, where a custom title view needs it close (the system's has the mark's place otherwise). */
type BackTone = "ink" | "onBlack";

function PlainBack(props: { back: () => void; tone?: BackTone }) {
  return (
    <HoldToSwitch hitSlop={2} testID="page-back" label="Back" onPress={props.back} class="size-10 items-center justify-center rounded-full active:bg-accent">
      <Icon name="chevron-left" size={22} tone={props.tone ?? "ink"} />
    </HoldToSwitch>
  );
}

/** iOS and Android: Back with the connection mark, leading the system header while the mark shows (on Android from the title's place). */
function MarkedBack(props: { mark: { tone: "grey" | "red"; label: string }; back: () => void; tone?: BackTone }) {
  return (
    <HoldToSwitch hitSlop={2} testID="page-back" label={props.mark.label} onPress={props.back} class="size-10 items-center justify-center rounded-full active:bg-accent">
      <Icon name="chevron-left" size={22} tone={props.tone ?? "ink"} />
      <MarkDot tone={props.mark.tone} />
    </HoldToSwitch>
  );
}
