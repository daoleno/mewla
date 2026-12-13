import { Text, View } from "nsh";
import { REPORT_WORD, workResult, type ResultWorker } from "../../core/work/result";
import type { WorkDeliverable, WorkThreadItem } from "../../core/work/thread";
import type { PictureLoader } from "../chat/ChatImage";
import { DeliverableRow, type DeliverableOpen, type WorkFileCard } from "./Deliverables";
import { FoldedText, WorkerItem, type Opened, type WorkThreadHandlers } from "./WorkThread";

function Label(props: { text: string; testID?: string }) {
  return <Text testID={props.testID} class="mx-1 mb-1 mt-6 text-caption font-semibold text-muted-foreground">{props.text}</Text>;
}

/**
 * What a Work's page shows first while the judge has set no outcomes for it, above the decision (Accept): the task
 * as the person reads it (the Work's brief without Mewla's protocol), each Worker's latest report in its own words
 * (folded to a few lines, More opens it whole; one card per Worker when the Work changed Workers), the Workers that
 * ended without reporting, and what the Work produced, each one tap from its file. While nothing came back yet it
 * says so. The report's word is the Worker's ("Reported", "Failed"): it is not the Work delivered.
 */
export function WorkResult(props: {
  objective: () => string | undefined;
  thread: () => WorkThreadItem[];
  workers: () => ResultWorker[];
  running: () => boolean;
  deliverables: () => WorkDeliverable[];
  file: () => WorkFileCard | undefined;
  project: () => string | undefined;
  load: PictureLoader;
  open: DeliverableOpen;
  opened: Opened;
  handlers: WorkThreadHandlers;
}) {
  const view = () => workResult(props.thread(), props.workers());
  const reports = () => view().reports;
  return (
    <View testID="work-result">
      <If when={props.objective()?.trim()}>
        <Label text="Task" />
        <View testID="work-task" class="px-1"><FoldedText id="work-task" text={props.objective()!.trim()} lines={3} opened={props.opened} /></View>
      </If>
      <Label testID="work-result-label" text={reports().length > 1 ? "Reports" : "Report"} />
      <If when={reports().length} else={
        <Text testID="work-no-report" class="px-1 text-sub text-muted-foreground">{props.running() ? "Nothing reported yet. Its Worker is still on it." : "Nothing reported."}</Text>}>
        {reports().map((item) => <WorkerItem item={item} opened={props.opened} handlers={props.handlers} words={REPORT_WORD} testID="work-report" />)}
      </If>
      <If when={view().silent.length}>
        <Text testID="work-silent" class="px-1 text-sub text-muted-foreground">{`${view().silent.join(", ")} ended without a report.`}</Text>
      </If>
      <DeliverableRow deliverables={props.deliverables} file={props.file} project={props.project} load={props.load} open={props.open} />
    </View>
  );
}
