import { cleanup, computed, safeArea, Scroll, signal, Text, untracked, View, type ScrollRef } from "nsh";
import { Button } from "nsh/base";
import { CHANGE_KINDS, historyRow, type Change, type ChangeKind } from "../../core/tray/news";
import { WORK_STATES, type TrayFilter, type TrayRow as Row } from "../../core/tray/model";
import { clock } from "../calendar/clock";
import { PRESS, PRESSED } from "../kit/press";
import { current } from "../session";
import { sheetsOpen } from "../shell/AppSheet";
import { currentReceipts, inFront } from "./news";
import { MacPane } from "./rowParts";
import { createRowsSeen, SeenRow } from "./rowsSeen";
import { Group, Label, TrayRow } from "./Tray";

export function Changes(props: {
  events: () => Change[];
  filter: () => TrayFilter;
  looking: () => boolean;
  onOpen: (change: Change) => void;
}) {
  const mac = MacPane();
  const server = untracked(current)?.id;
  const receipts = untracked(currentReceipts);
  const tab = signal<ChangeKind | "All">("All");
  const tabs = computed(() => ["All" as const, ...(["Done", "New", "Blocked", "Needs you", "Resumed"] as const).filter((kind) => props.events().some((event) => event.kind === kind))]);
  const active = () => tabs().includes(tab()) ? tab() : "All";
  // Keep this visit's unread marks and order through scrolling, tabs and
  // a trip to detail. Commit just the rows actually shown on leaving.
  const viewed = new Set<string>();
  cleanup(() => queueMicrotask(() => receipts?.mark([...viewed])));
  const sections = computed(() => {
    const read = receipts?.read();
    const kinds = CHANGE_KINDS.filter((kind) => active() === "All" || active() === kind);
    return [true, false].flatMap((unread) => kinds.map((kind) => ({
      kind, unread, rows: props.events().filter((event) => event.kind === kind && Boolean(read?.has(event.id)) !== unread),
    })).filter((part) => part.rows.length));
  });
  const scope = () => {
    const { project, status } = props.filter();
    return ["Last 7 days", project || "All", status ? WORK_STATES[status] : ""].filter(Boolean).join(" · ");
  };
  let scroll: ScrollRef | null = null;
  const seen = createRowsSeen({
    looking: () => server === current()?.id && props.looking() && inFront() && !sheetsOpen(),
    box: () => scroll,
    insets: () => ({ bottom: safeArea().bottom }),
    watch: sections,
    onSeen: (ids) => ids.forEach((id) => viewed.add(id)),
  });
  const row = (event: Change): Row => {
    const c = clock();
    const zone = c.zones.device;
    const time = c.format.time(event.at, zone);
    const end = c.zones.dateKey(event.at, zone) === c.zones.dateKey(c.now, zone) ? time : `${c.format.shortDate(event.at, zone)} · ${time}`;
    return historyRow(event, end);
  };
  return (
    <Scroll keyboardShouldPersistTaps="handled" testID="work-changes" ref={(node) => { scroll = node; }} class="flex-1" contentClass={mac ? "px-2" : "px-4"} style={{ paddingBottom: safeArea().bottom + 16 }} onScroll={seen.moved} onLayout={seen.soon}>
      <Text testID="changes-scope" class={`mx-1 mb-4 mt-2 text-muted-foreground ${mac ? "text-mac-small" : "text-sub"}`}>{scope()}</Text>
      <If when={tabs().length > 2}>
        <Scroll keyboardShouldPersistTaps="handled" horizontal scrollbar={false} class="max-h-[44px] grow-0" contentClass="flex-row gap-1.5">
          <Each of={tabs()} key={(name) => name}>{(name) => (
            <Button style={PRESS} activeStyle={PRESSED} testID={`changes-${name()}`} selected={active() === name()} hitSlop={{ top: 6, bottom: 6 }}
              onPress={() => tab.set(name())} class={`h-8 shrink-0 items-center justify-center rounded-full focus-visible:ring-2 focus-visible:ring-ring ${mac ? "px-3" : "min-w-[68px] px-4"} ${active() === name() ? "bg-foreground" : "bg-sheet-surface"}`}>
              <Text class={`${mac ? "text-mac-small" : "text-sub"} ${active() === name() ? "text-background" : ""}`}>{name()}</Text>
            </Button>
          )}</Each>
        </Scroll>
      </If>
      <Each of={sections()} key={(part) => `${part.unread}:${part.kind}`}>{(section, i) => (
        <View>
          <If when={!section().unread && i() > 0 && sections()[i() - 1]?.unread}>
            <Text role="header" class="mx-1 mt-6 border-t border-border pt-3 text-caption text-muted-foreground">Earlier</Text>
          </If>
          <View class="flex-row items-center">
            <If when={section().unread}><View testID="changes-unread" accessible accessibilityLabel="Unread" class="ml-2 mt-2 size-2 rounded-full bg-meter" /></If>
            <Label title={section().kind} count={section().rows.length} />
          </View>
          <Group>
            <Each of={section().rows} key={(event) => event.id}>{(event, index) => (
              <SeenRow rows={seen} id={event().id}>
                <TrayRow row={() => row(event())} last={index() === section().rows.length - 1} compact onPress={() => { viewed.add(event().id); props.onOpen(event()); }} onTile={() => {}} />
              </SeenRow>
            )}</Each>
          </Group>
        </View>
      )}</Each>
      <If when={!sections().length}><Text class="mt-8 text-center text-sub text-muted-foreground">No recent changes</Text></If>
    </Scroll>
  );
}
