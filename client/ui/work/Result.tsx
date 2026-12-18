import { Text, View, type JSX } from "nsh";
import { Button } from "nsh/base";
import { REPORT_WORD, reportNote, workResult, type ResultWorker } from "../../core/work/result";
import type { WorkDeliverable, WorkThreadItem } from "../../core/work/thread";
import type { PictureLoader } from "../chat/ChatImage";
import { Icon } from "../kit/Icon";
import { DeliverableRow, type DeliverableOpen, type WorkFileCard } from "./Deliverables";
import { LinkedText } from "../chat/LinkedText";
import { FoldedText, WorkerItem, type Opened, type WorkThreadHandlers } from "./WorkThread";

function Label(props: { text: string; testID?: string }) {
  return <Text testID={props.testID} class="mx-1 mb-1 mt-6 text-caption font-semibold text-muted-foreground">{props.text}</Text>;
}

/**
 * A Work's latest report and what it produced, the same for a Work on this computer or another: the newest report in
 * its Worker's words (folded to a few lines, More opens it in place), what of it the page holds when that is not the
 * whole of it, the earlier reports opened in place under it (another Worker's, or an earlier word), the Workers that
 * ended without one, and the files, each one tap from its file. Before outcomes it is the page's answer; with them,
 * it is under the checklist with only the files no outcome names.
 */
function Reports(props: {
  label: () => string;
  thread: () => WorkThreadItem[];
  workers: () => ResultWorker[];
  /** What shows while no report came back: nothing (under a checklist), or the running Workers' words. */
  none?: () => JSX.Element;
  opened: Opened;
  handlers: WorkThreadHandlers;
}) {
  const view = () => workResult(props.thread(), props.workers());
  const earlierOpen = () => props.opened.isOpen("work-earlier-reports");
  return (
    <View>
      <If when={view().latest} else={props.none?.()}>
        <Label testID="work-result-label" text={props.label()} />
        <WorkerItem item={view().latest!} opened={props.opened} handlers={props.handlers} words={REPORT_WORD} testID="work-report" />
        <If when={reportNote(view().latest)}><View class="-mt-1 px-1"><LinkedText testID="work-report-note" text={reportNote(view().latest)!} links={props.handlers} class="text-caption text-muted-foreground" /></View></If>
        <If when={view().earlier.length}>
          <Button testID="work-earlier-reports" accessibilityLabel={`Earlier reports, ${view().earlier.length}`} accessibilityState={{ expanded: earlierOpen() }}
            onPress={() => props.opened.toggle("work-earlier-reports")} hitSlop={{ top: 4, bottom: 4 }} class="mt-1 min-h-[36px] flex-row items-center gap-1 self-start px-1 active:opacity-60">
            <Text class="text-caption font-semibold text-muted-foreground">{`Earlier reports · ${view().earlier.length}`}</Text>
            <Icon name={earlierOpen() ? "chevron-up" : "chevron-down"} size={14} tone="soft" />
          </Button>
          <If when={earlierOpen()}><View testID="work-earlier-list">
              {view().earlier.map((item) => (
                <View>
                  <WorkerItem item={item} opened={props.opened} handlers={props.handlers} words={REPORT_WORD} testID="work-earlier-report" />
                  <If when={reportNote(item)}><View class="-mt-1 px-1"><LinkedText text={reportNote(item)!} links={props.handlers} class="text-caption text-muted-foreground" /></View></If>
                </View>
              ))}
            </View></If>
        </If>
      </If>
      <If when={view().silent.length}>
        <View class="mt-1 px-1"><Text testID="work-silent" class="text-sub text-muted-foreground">{`${view().silent.join(", ")} ended without a report.`}</Text></View>
      </If>
    </View>
  );
}

/**
 * What a Work's page shows first while the judge has set no outcomes for it, above the decision (Accept): the task
 * as the person reads it (the Work's brief without Mewla's protocol), the latest report and the earlier ones in place
 * (`Reports`), and what the Work produced. While nothing came back yet, what its running Workers say they are doing.
 * The report's word is the Worker's ("Reported", "Failed"): it is not the Work delivered.
 */
export function WorkResult(props: {
  objective: () => string | undefined;
  thread: () => WorkThreadItem[];
  workers: () => ResultWorker[];
  /** The Workers running on it now: their names and what each says it is doing. */
  running: () => { name: string; summary: string }[];
  deliverables: () => WorkDeliverable[];
  file: () => WorkFileCard | undefined;
  project: () => string | undefined;
  load: PictureLoader;
  open: DeliverableOpen;
  opened: Opened;
  handlers: WorkThreadHandlers;
}) {
  const many = () => workResult(props.thread(), props.workers()).reports.length > 1;
  return (
    <View testID="work-result">
      <If when={props.objective()?.trim()}>
        <Label text="Task" />
        <View testID="work-task" class="px-1"><FoldedText id="work-task" text={props.objective()!.trim()} lines={3} opened={props.opened} links={props.handlers} /></View>
      </If>
      <Reports label={() => (many() ? "Latest report" : "Report")} thread={props.thread} workers={props.workers} opened={props.opened} handlers={props.handlers}
        none={() => (
          <View>
            <Label testID="work-result-label" text={props.running().length ? "Latest" : "Report"} />
            <If when={props.running().length} else={<View class="px-1"><Text testID="work-no-report" class="text-sub text-muted-foreground">Nothing reported.</Text></View>}>
              <View testID="work-latest" selectable class="gap-1 px-1">
                {props.running().map((w) => <LinkedText text={w.summary ? `${w.name}: ${w.summary}` : `${w.name} is working. Nothing reported yet.`} links={props.handlers} class="text-sub" />)}
              </View>
            </If>
          </View>
        )} />
      <DeliverableRow deliverables={props.deliverables} file={props.file} project={props.project} load={props.load} open={props.open} />
    </View>
  );
}

/**
 * Under a Work's checklist: its latest report and the earlier ones in place (`Reports`), and the files no outcome
 * names (a report's file, what a Worker produced that the judge did not attach). Nothing when there is neither.
 */
export function WorkReport(props: {
  thread: () => WorkThreadItem[];
  workers: () => ResultWorker[];
  /** The Work's deliverables no outcome's proof names. */
  deliverables: () => WorkDeliverable[];
  file: () => WorkFileCard | undefined;
  project: () => string | undefined;
  load: PictureLoader;
  open: DeliverableOpen;
  opened: Opened;
  handlers: WorkThreadHandlers;
}) {
  return (
    <View testID="work-report-section">
      <Reports label={() => "Latest report"} thread={props.thread} workers={props.workers} opened={props.opened} handlers={props.handlers} />
      <DeliverableRow deliverables={props.deliverables} file={props.file} project={props.project} load={props.load} open={props.open} />
    </View>
  );
}
