import { cleanup, computed, effect, Scroll, signal, Text, untracked, View, type ScrollRef } from "nsh";
import { Button, type NavStackState } from "nsh/base";
import { setWorkShown } from "../../core/work/brainWork";
import { holdNew, newsOf, rowSections, thingRow, type WorkListRow, type WorkSection } from "../../core/work/list";
import { sectionRow, type TrayRow as Row, type TrayTarget } from "../../core/tray/model";
import type { AboutWork } from "../../core/timeline/types";
import { clock } from "../calendar/clock";
import { EmptyState, DISPLAY_TITLE_AWAY } from "../kit/kit";
import { headerSize } from "../kit/density";
import { Icon } from "../kit/Icon";
import { createMenuAnchor, showMenu, type MenuItem } from "../kit/Menu";
import { isMacApp } from "../mac/app";
import { connection, currentTransport, workers } from "../session";
import { showAlert } from "../shell/alert";
import { sheetsOpen } from "../shell/AppSheet";
import { bottomBarInset } from "../shell/below";
import { MoreAction, runShellMenuItem, shellMenuItems } from "../shell/HeaderAction";
import { haptic } from "../shell/haptics";
import { capsuleScrollTop, NavPage, PageStack } from "../shell/NavPage";
import { openSession } from "../shell/nav";
import { Label, TrayRow } from "../tray/Tray";
import { inFront, sawNews } from "../tray/news";
import { createRowsSeen, SeenRow } from "../tray/rowsSeen";
import { EditSheet } from "./EditSheet";
import { workList } from "./state";
import { SELECTION } from "../chat/TimelineRows";

const SECTION = { needs: "Needs you", fresh: "New", progress: "In progress", stuck: "Stuck", waiting: "Waiting" } as const;

/**
 * Several Works for one thing (client/DESIGN.md "Work"): its name, the sentence about all of it, and its Works in the
 * sections the Work page has, each opening its own page. A thing of one Work has no such page: its row opens the Work.
 */
export function WorkThing(props: { thing: string; nav: NavStackState<any>; askBrain: (work: AboutWork) => void; /** The page in front of the person: none is pushed over it. */ onTop: () => boolean }) {
  // While the page is open the last row stays: a thing whose Works have all come back says so in place.
  let last: WorkListRow | undefined;
  const row = computed(() => (last = thingRow(workList(), props.thing) ?? last));
  const listed = () => Boolean(thingRow(workList(), props.thing));
  const standing = computed(() => (row() && listed() ? rowSections(workList(), row()!) : []));
  // What is new here stays as it is while the page is open, as on the Work page: a Work read on its own page is there on
  // Back, and the news the person saw here is said to be seen when they leave.
  const held = signal<ReadonlyMap<string, WorkListRow>>(new Map());
  const sections = computed(() => holdNew(standing(), held()));
  let scroll: ScrollRef | null = null;
  const seen = createRowsSeen({
    looking: () => inFront() && props.onTop() && !sheetsOpen(),
    box: () => scroll,
    insets: () => ({ top: capsuleScrollTop() }),
    news: (key) => newsOf(workList(), [key.slice("work:".length)]),
    watch: () => [sections(), workList()],
  });
  const leave = () => {
    sawNews(seen.take());
    held.set(new Map());
  };
  effect(() => {
    const fresh = standing().find((part) => part.section === "fresh")?.rows ?? [];
    const front = inFront();
    untracked(() => {
      if (!front) return leave();
      const came = fresh.filter((work) => !held().has(work.id));
      if (came.length) held.set(new Map([...came.map((work) => [work.id, work] as const), ...held()]));
    });
  });
  cleanup(leave);
  const sessions = computed(() => new Map(workers().map((worker) => [worker.id, worker] as const)));
  /** Here a Work in progress says its sentence, for which the Work page has no room; its few words until it has one. */
  const drawn = (section: WorkSection, work: WorkListRow & { read?: boolean }): Row => {
    const out = sectionRow(section, work, sessions(), clock().now);
    if (work.read) return { ...out, unread: undefined };
    return section === "progress" && work.line ? { ...out, line: work.line, end: "" } : section === "stuck" ? { ...out, line: work.line ?? "" } : out;
  };
  const title = () => row()?.title ?? "";
  const state = () => (standing().length ? SECTION[standing()[0]!.section] : "Closed");
  const dot = () => ({ "Needs you": "bg-seal", "In progress": "bg-foreground" } as Record<string, string>)[state()];
  const open = (target: TrayTarget) => {
    if (target.open === "work") props.nav.push({ name: "workDetail", workId: target.workId });
    else if (target.open === "session") openSession(target.workerId);
  };

  const menuAnchor = createMenuAnchor();
  const renaming = signal(false);
  const name = signal("");
  const pageStack = PageStack();
  const items = (): MenuItem[] => [...(isMacApp() ? shellMenuItems(pageStack) : []), ...(row() ? [{ id: "rename", label: "Rename" }] : [])];
  const menu = async () => {
    const choice = await showMenu({ title: untracked(title), items: untracked(items), anchor: menuAnchor.node(), testID: "work-menu-popover" });
    if (runShellMenuItem(pageStack, choice) || choice !== "rename") return;
    name.set(untracked(title));
    renaming.set(true);
  };
  const rename = async () => {
    const value = untracked(name).trim();
    renaming.set(false);
    const work = untracked(row)?.id;
    if (!work) return;
    const transport = untracked(connection) === "connected" ? currentTransport() : null;
    try {
      if (!transport) throw new Error("Offline");
      await setWorkShown(transport, work, "thing_name", value);
      haptic.notification("success");
    } catch (error) {
      void showAlert({ title: "Not saved", description: error instanceof Error ? error.message : undefined, actions: [{ id: "ok", label: "OK" }] });
    }
  };

  const titleAway = signal(false);
  const more = (
    <If when={isMacApp()} else={<If when={row()}><Button ref={menuAnchor.ref} testID="work-menu" accessibilityLabel="Work menu" onPress={() => void menu()} class="size-[44px] items-center justify-center rounded-full active:bg-accent">
        <Icon name="more-horizontal" size={22} tone="ink" />
      </Button></If>}><MoreAction ref={menuAnchor.ref} testID="work-menu" label="Work menu" onPress={() => void menu()} /></If>
  );
  return (
    <NavPage title={titleAway() ? title() : ""} testID="work-thing" capsuleUnder
      {...(isMacApp() ? {
        headerTitle: <Text role="header" class={`min-w-0 shrink ${headerSize().name} text-foreground line-clamp-1`}>{title()}</Text>,
        headerRight: more,
        headerMenu: () => void menu(),
      } : { headerRight: more })}>
      <View class="flex-1 bg-background">
        <Scroll ref={(node) => { scroll = node; }} onLayout={() => seen.soon()} keyboardShouldPersistTaps="handled" class="flex-1" contentClass="px-4 pt-2" contentStyle={{ paddingTop: capsuleScrollTop() ? capsuleScrollTop() + 8 : undefined, paddingBottom: 32 }}
          onScroll={(e) => { seen.moved(); titleAway.set(e.offset.y > DISPLAY_TITLE_AWAY); }} scrollEventThrottle={64}>
          <If when={row()} else={<EmptyState testID="work-missing" icon="document" tone="soft" title="Nothing is open here" />}>
            <View class="px-1 pt-3">
              <View selectable><Text testID="thing-title" role="header" class={`text-display font-bold tracking-display ${SELECTION}`}>{title()}</Text></View>
              <View testID="thing-state" class="mt-2 min-h-[32px] flex-row items-center gap-x-2">
                <If when={dot()}><View class={`size-2 rounded-full ${dot()}`} /></If>
                <Text class="text-sub font-semibold">{state()}</Text>
              </View>
              <If when={listed() && row()?.line}><View selectable><Text testID="thing-line" class={`pt-2 text-body ${SELECTION}`}>{row()!.line}</Text></View></If>
            </View>
            <Each of={sections()} key={(part) => part.section}>{(part) => <View testID={`thing-${untracked(part).section}`}>
                <Label title={SECTION[untracked(part).section]} count={part().rows.length} flush />
                <View class="overflow-hidden rounded-(--radius-group) bg-card">
                  <Each of={part().rows.map((work) => drawn(part().section, work))} key={(work) => work.key}>
                    {(work, index) => <SeenRow rows={seen} id={work().key}><TrayRow row={work} last={index() === part().rows.length - 1} onPress={() => open(untracked(work).target)} onTile={open} /></SeenRow>}
                  </Each>
                </View>
              </View>}</Each>
          </If>
        </Scroll>
        <If when={row()}><View testID="work-foot" class="px-4 pt-2" style={{ paddingBottom: 12 + bottomBarInset() }}>
            <Button testID="work-ask-brain" accessibilityLabel="Ask Brain about this" onPress={() => props.askBrain({ id: untracked(row)!.id, title: untracked(title) })}
              class="h-[48px] flex-row items-center justify-center gap-2 rounded-full bg-card active:opacity-70">
              <Icon name="brain" size={18} tone="ink" />
              <Text class="text-body font-semibold">Ask Brain</Text>
            </Button>
          </View></If>
      </View>
      <EditSheet copy={() => (renaming() ? { heading: "Rename", note: "Your name for this. It stays as you write it; empty lets Mewla name it again.", button: "Rename" } : null)} value={name} placeholder={title} onCancel={() => renaming.set(false)} onSave={() => void rename()} />
    </NavPage>
  );
}
