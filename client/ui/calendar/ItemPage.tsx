import { Button, TextView } from "nsh/base";
import { NavPage } from "../shell/NavPage";
import type { NavStackState } from "nsh/base";
import { effect, Scroll, signal, Text, View } from "nsh";
import {
  itemSummary, kindLabel, mergeRunResults, nextLine, plainLine, runPreview, runsNewestFirst, runWhen, scheduleLine, statusLabel,
  type CalendarItem, type CalendarRun,
} from "../../core/calendar/model";
import { codexAsset } from "../../core/session/sessionRequests";
import { ROW_PICTURE_EDGE } from "../../core/timeline/pictureRetry";
import { ChatImage } from "../chat/ChatImage";
import { PictureViewer } from "../chat/PictureViewer";
import { PictureNote } from "../chat/pictureActions";
import { derived } from "../kit/derived";
import { markdownPictures, pictureKey, samePictures } from "../../core/timeline/threadPictures";
import { brain, currentTransport, workers } from "../session";
import { clock } from "./clock";
import { CalendarEditor, openEditor } from "./Editor";
import { Row, SectionTitle, StatusDot } from "./parts";
import { Icon } from "../kit/Icon";
import { LeadHero } from "../kit/RowTile";
import { calendarLead } from "../../core/calendar/colour";
import type { CalendarStatus } from "../../core/calendar/model";

/** A run's mark (SPEC §10.4): done is `check-circle` in ok, failed `alert-circle` in warning; the rest keep the dot. */
/** How a run went (agenda.ts `runState`: what its agent said wins over its status): a check, amber, the seal or the dot. */
function RunMark(props: { run: CalendarRun }) {
  const state = () => runState(props.run);
  return (
    <If when={state() === "done"} else={<If when={state() === "failed"} else={<StatusDot status={state() === "needs_you" ? "waiting" : props.run.status} />}><Icon name="alert-circle" size={16} tone="warning" /></If>}>
      <Icon name="check-circle" size={16} tone="ok" />
    </If>
  );
}
import type { Route } from "../shell/routes";
import { runState, runWord } from "../../core/calendar/agenda";
import { calendar, calendarItems } from "./state";
import { showAlert } from "../shell/alert";
import { feed, feedOn, openFeed } from "../feed/state";
import { feedResult } from "../../core/feed/feed";

const RUNS_SHOWN = 5;

/**
 * An image in a run's result, by its path on the computer: read as the same result reads in Brain's
 * conversation, in Brain's host Session's folder (a relative path is under it).
 */
function loadResultImage(path: string, full?: boolean): Promise<string | null> {
  const transport = currentTransport();
  if (!transport) return Promise.reject(new Error("No computer yet."));
  return codexAsset(transport, path, brain()?.host_worker?.cwd, full ? undefined : ROW_PICTURE_EDGE);
}

/** The item with its runs' full results, fetched for a scheduled action and again when it changes. */
function useFullItem(id: string) {
  const full = signal<CalendarItem | null>(null);
  let fetchedFor = "";
  effect(() => {
    const item = calendarItems().find((i) => i.id === id);
    const model = calendar();
    if (!item || !model || item.kind !== "scheduled_action") return;
    const version = `${item.updated_at}:${item.revision}`;
    if (version === fetchedFor) return;
    fetchedFor = version;
    void model.full(id).then((value) => full.set(value), () => undefined);
  });
  return () => {
    const item = calendarItems().find((i) => i.id === id);
    return item ? mergeRunResults(item, full()) : null;
  };
}

export function ItemPage(props: { id: string; nav: NavStackState<Route>; openSession: (sessionId: string) => void }) {
  const item = useFullItem(props.id);
  const busy = signal(false);
  const failure = signal("");
  const allRuns = signal(false);

  const act = async (work: () => Promise<unknown>) => {
    busy.set(true);
    failure.set("");
    try {
      await work();
    } catch (error) {
      failure.set(error instanceof Error ? error.message : "That did not go through.");
    } finally {
      busy.set(false);
    }
  };

  const cancel = async (target: CalendarItem) => {
    const answer = await showAlert({
      title: "Cancel calendar item?",
      description: "It will remain in Calendar as cancelled.",
      actions: [{ id: "keep", label: "Keep", role: "cancel" }, { id: "cancel", label: "Cancel item", role: "destructive" }],
    });
    // Cancelled, it stays in Calendar's history; the page goes back to the agenda.
    if (answer.action === "cancel") await act(async () => {
      await calendar()!.cancel(target);
      props.nav.pop();
    });
  };

  const toFeed = (i: CalendarItem) => i.results === "feed";
  const inFeed = () => feedResult(feed(), props.id);
  /** What the page changes of the item: its own times stay. */
  const readIn = (i: CalendarItem) => act(() => calendar()!.update(i, { title: i.title, kind: i.kind, timezone: i.timezone, recurrence: i.recurrence, due_at: i.due_at, results: toFeed(i) ? "" : "feed" }));
  const header = (i: CalendarItem) => [scheduleLine(i, clock()), nextLine(i, clock())].filter(Boolean).join(" · ");
  const runs = () => runsNewestFirst(item() ?? {});
  /** An item-level failure, unless the newest run already says it. */
  const itemFailure = (i: CalendarItem) => (i.status === "failed" && i.failure_reason && runs()[0]?.failure_reason !== i.failure_reason ? i.failure_reason : "");

  return (
    <NavPage title={item()?.title ?? "Calendar"} testID="calendar-item-page">
      <Scroll keyboardShouldPersistTaps="handled" class="flex-1 bg-background">
        <If when={!item()} else={<View class="pb-10">
            <View class="gap-1.5 px-4 pb-2 pt-4">
              <LeadHero testID="item-lead" lead={calendarLead(item()!)} />
              <Text testID="item-title" class="text-title font-semibold">{item()!.title}</Text>
              <Text testID="item-schedule" class="text-body text-muted-foreground">{header(item()!)}</Text>
              <View class="flex-row items-center gap-1.5">
                <StatusDot status={item()!.status} />
                <Text class="text-sub text-muted-foreground">{[item()!.status === "scheduled" ? "" : statusLabel[item()!.status], kindLabel[item()!.kind], item()!.quiet ? "In chat" : ""].filter(Boolean).join(" · ")}</Text>
              </View>
            </View>
            <If when={itemSummary(item()!)}><View class="px-4 py-2"><Text class="text-body">{itemSummary(item()!)}</Text></View></If>
            <If when={item()!.kind === "event" && item()!.end_at}><View class="px-4 py-1"><Text class="text-body text-muted-foreground">{`Ends ${clock().format.dateTime(Date.parse(item()!.end_at!), item()!.timezone, true)}`}</Text></View></If>
            <If when={item()!.notes}><View class="px-4 py-2"><Text class="text-body">{item()!.notes!}</Text></View></If>
            <If when={item()!.action_instruction}><View>
                <SectionTitle title="Instructions" />
                <View selectable class="px-4"><Text class="text-body text-muted-foreground">{item()!.action_instruction!}</Text></View>
              </View></If>
            <If when={itemFailure(item()!)}><View class="px-4 pt-3"><Text class="text-body text-warning">{itemFailure(item()!)}</Text></View></If>

            <If when={runs().length}><SectionTitle title="Runs" /></If>
            <View class="border-t border-border">
              {/* Keyed: a row stays the same view while the clock, the zone table or the item changes, so a tap that lands as
                  one of them changes is not lost with a row made anew (11-15: every row was made again by each of them). */}
              <Each of={allRuns() ? runs() : runs().slice(0, RUNS_SHOWN)} key={(run: CalendarRun) => run.id}>{(run: () => CalendarRun) => (
                <Button testID={`run-${run().id}`}
                  // A run still running opens its Session while the computer lists it; the others, and one whose Session has gone, their result (parity #45).
                  onPress={() => (run().status === "running" && run().worker_session && workers().some((worker) => worker.id === run().worker_session)
                    ? props.openSession(run().worker_session!) : props.nav.push({ name: "run", itemId: props.id, runId: run().id }))} class="gap-1 border-b border-border bg-card px-4 py-3 active:bg-accent">
                  <View class="flex-row items-center gap-1.5">
                    <RunMark run={run()} />
                    <Text class="text-sub text-muted-foreground">{`${runWhen(run(), item()!, clock())} · ${runWord(run())}`}</Text>
                  </View>
                  <If when={runPreview(run())}><Text class="text-body line-clamp-2">{runPreview(run())}</Text></If>
                </Button>
              )}</Each>
              <If when={!allRuns() && runs().length > RUNS_SHOWN}><Row title={`Show all ${runs().length}`} onPress={() => allRuns.set(true)} /></If>
            </View>

            <If when={item()!.kind === "scheduled_action" && feedOn()}><View class="mt-6 border-t border-border">
                <Row testID="item-results" title="Results" detail={toFeed(item()!) ? "Feed" : "Chat"} disabled={busy() || item()!.status !== "scheduled"} onPress={() => void readIn(item()!)} />
                <If when={toFeed(item()!) && item()!.skipped_at && inFeed() && !inFeed()!.seen}><Row testID="item-skipped" title="Waits until you read the last one" /></If>
                <If when={inFeed()}><Row testID="item-open-feed" title="Open in Feed" onPress={() => openFeed(inFeed()!.cards[0]!.id)} /></If>
              </View></If>
            <View class="mt-6 border-t border-border">
              <If when={item()!.kind === "scheduled_action" && item()!.status !== "running" && item()!.status !== "cancelled"}><Row testID="run-now" title={item()!.status === "failed" ? "Retry now" : "Run now"} tone="primary" disabled={busy()} onPress={() => void act(() => calendar()!.runNow(props.id))} /></If>
              <Row testID="edit-item" title="Edit" disabled={busy() || item()!.status === "running"} onPress={() => openEditor(item()!)} />
              <Row testID="cancel-item" title="Cancel" tone="destructive" disabled={busy() || item()!.status === "running" || item()!.status === "cancelled"} onPress={() => void cancel(item()!)} />
            </View>
            <If when={failure()}><View class="px-4 pt-3"><Text testID="item-failure" class="text-body text-destructive">{`That did not go through. ${failure()}`}</Text></View></If>
          </View>}><View class="items-center px-6 py-16"><Text class="text-body text-muted-foreground">This item is no longer in Calendar.</Text></View></If>
      </Scroll>
      {/* Edit's sheet, on the page that opens it (an item opened from a push has no agenda under it). */}
      <CalendarEditor />
    </NavPage>
  );
}

export function RunPage(props: { itemId: string; runId: string; nav: NavStackState<Route>; openSession: (sessionId: string) => void }) {
  // The result's width, which its pictures take.
  const resultWidth = signal(0);
  const item = useFullItem(props.itemId);
  const run = (): CalendarRun | undefined => item()?.runs?.find((r) => r.id === props.runId);
  // The result's pictures open the chat's viewer, stepping through them in order (Save and Share there too).
  const viewing = signal<string | null>(null);
  const pictures = derived(() => markdownPictures(run()?.result ?? "").map((image) => ({ key: pictureKey(props.runId, image.src), src: image.src, alt: image.alt })), { equals: samePictures });
  return (
    <NavPage title="Run" testID="calendar-run-page">
      <PictureViewer pictures={pictures} open={viewing} load={loadResultImage} />
      <Scroll keyboardShouldPersistTaps="handled" class="flex-1 bg-background">
        <If when={!run()} else={<View class="gap-3 px-4 pb-10 pt-4">
            <View class="flex-row items-center gap-1.5">
              <RunMark run={run()!} />
              <Text testID="run-word" class="text-sub text-muted-foreground">{`${runWhen(run()!, item()!, clock())} · ${runWord(run()!)}${run()!.manual ? " · Run by you" : ""}`}</Text>
            </View>
            <If when={run()!.status === "failed"} else={<If when={run()!.result} else={<Text class="text-body text-muted-foreground">{run()!.result_preview ? `${plainLine(run()!.result_preview)}…` : run()!.status === "running" ? "Still running." : "No result."}</Text>}><View onLayout={({ bounds }) => resultWidth.set(bounds.size.width)}>
                    <TextView testID="run-result" markdown={run()!.result!} renderImage={(image) => <ChatImage src={image.src} alt={image.alt} load={loadResultImage} width={resultWidth} onOpen={() => viewing.set(pictureKey(props.runId, image.src))} />} />
                  </View></If>}><View selectable><Text class="text-body text-warning">{run()!.failure_reason || "It failed without saying why."}</Text></View></If>
            {/* Its Session while the computer lists it, as the Expo app's run sheet did (parity #45). */}
            <If when={run()!.worker_session && workers().some((worker) => worker.id === run()!.worker_session)}><Button testID="open-session" onPress={() => props.openSession(run()!.worker_session!)} class="self-start rounded-full border border-border px-4 py-2 active:bg-accent">
                <Text class="text-body">Open Session</Text>
              </Button></If>
            <If when={run()!.work_id}><Button testID="open-work-file" onPress={() => props.nav.push({ name: "workFile", id: run()!.work_id! })} class="self-start rounded-full border border-border px-4 py-2 active:bg-accent">
                <Text class="text-body">Open its Work</Text>
              </Button></If>
          </View>}><View class="items-center px-6 py-16"><Text class="text-body text-muted-foreground">This run is no longer listed.</Text></View></If>
      </Scroll>
      <PictureNote class="absolute bottom-8 left-4 right-4" />
    </NavPage>
  );
}
