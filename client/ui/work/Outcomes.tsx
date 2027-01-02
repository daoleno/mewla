import { Text, View, type Signal } from "nsh";
import { Button } from "nsh/base";
import type { JudgedOutcome } from "../../core/work/judgedProgress";
import { outcomeProofs, outcomeSections } from "../../core/work/outcomes";
import { deliverableName, deliverableType, type WorkDeliverable } from "../../core/work/thread";
import type { PictureLoader } from "../chat/ChatImage";
import { Icon } from "../kit/Icon";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { deliverablePicture, FILE_ICON, openDeliverable, Thumb, type DeliverableOpen } from "./Deliverables";

/** The line connects real outcomes in the order Brain supplied them. */
function Mark(props: { state: JudgedOutcome["state"]; first: boolean; last: boolean }) {
  const done = props.state === "done";
  return (
    <View testID={`outcome-mark-${props.state}`} class="w-6 items-center self-stretch justify-center" accessible
      accessibilityLabel={done ? "Completed" : props.state === "doing" ? "In progress" : "Pending"}>
      <View class={`w-[2px] flex-1 ${props.first ? "" : props.state === "todo" ? "bg-border" : "bg-foreground"}`} />
      <View class="my-1">
        <If when={done} else={<If when={props.state === "doing"} else={<Icon name="circle" size={21} tone="faint" />}>
          <View class="size-5 items-center justify-center rounded-full border-2 border-foreground"><View class="size-2 rounded-full bg-foreground" /></View>
        </If>}>
          <View class="size-5 items-center justify-center rounded-full bg-foreground"><Icon name="check" size={16} tone="canvas" /></View>
        </If>
      </View>
      <View class={`w-[2px] flex-1 ${props.last ? "" : done ? "bg-foreground" : "bg-border"}`} />
    </View>
  );
}

const SLOP = { top: 10, bottom: 10, left: 4, right: 4 };

/** One proof beside its outcome, opened where it is read: a pull request by its number, a picture small, a file or page by its glyph. */
function Proof(props: { d: WorkDeliverable; load: PictureLoader; open: DeliverableOpen }) {
  const d = props.d;
  const label = d.kind === "pull_request" ? `Pull request #${d.number ?? ""}${d.title ? `, ${d.title}` : ""}` : `${deliverableName(d)}, ${deliverableType(d)}`;
  const picture = deliverablePicture(d);
  return (
    <Button testID={`work-proof-${d.kind}`} accessibilityLabel={label} onPress={() => openDeliverable(d, props.open)} hitSlop={SLOP}
      class="min-h-[28px] min-w-[28px] items-center justify-center overflow-hidden rounded-lg bg-card active:opacity-70">
      <If when={d.kind === "pull_request"} else={
        <If when={picture} else={<View class="px-1.5"><Icon name={FILE_ICON[d.kind] ?? "document"} size={15} tone="soft" /></View>}>
          <View class="size-7"><Thumb path={picture!} load={props.load} /></View>
        </If>}>
        <View class="px-2"><Text class="text-caption">{`#${d.number ?? ""}`}</Text></View>
      </If>
    </Button>
  );
}

function OutcomeRow(props: { outcome: JudgedOutcome; first: boolean; last: boolean; deliverables: () => WorkDeliverable[]; load: PictureLoader; open: DeliverableOpen; links: TextLinks }) {
  const proofs = () => outcomeProofs(props.outcome, props.deliverables());
  const done = props.outcome.state === "done";
  return (
    <View testID={done ? "work-outcome-done" : "work-outcome"} class="min-h-[62px] flex-row items-center gap-3 px-3.5">
      <Mark state={props.outcome.state} first={props.first} last={props.last} />
      <View selectable class="min-w-0 flex-1 py-3">
        <LinkedText text={props.outcome.text} links={props.links} class={`text-body ${props.outcome.state === "doing" ? "font-semibold" : "text-muted-foreground"}`} />
      </View>
      <If when={proofs().length}><View testID="work-proofs" class="max-w-[45%] flex-row flex-wrap justify-end gap-1.5 pt-px">
          {proofs().map((d) => <Proof d={d} load={props.load} open={props.open} />)}
        </View></If>
    </View>
  );
}

/** A long completed stretch can still be folded without hiding its evidence. */
export function OutcomeList(props: { outcomes: () => JudgedOutcome[]; deliverables: () => WorkDeliverable[]; doneOpen: Signal<boolean>; load: PictureLoader; open: DeliverableOpen; links: TextLinks }) {
  const sections = () => outcomeSections(props.outcomes());
  const visible = () => sections().fold && !props.doneOpen() ? props.outcomes().filter((row) => row.state !== "done") : props.outcomes();
  return (
    <If when={props.outcomes().length}>
      <View testID="work-outcomes" class="mt-5 overflow-hidden rounded-(--radius-group) bg-card">
        {visible().map((outcome, index, list) => <OutcomeRow outcome={outcome} first={index === 0} last={index === list.length - 1}
          deliverables={props.deliverables} load={props.load} open={props.open} links={props.links} />)}
        <If when={sections().fold}>
          <Button testID="work-done-fold" accessibilityLabel={props.doneOpen() ? "Hide completed steps" : `Show completed steps, ${sections().done.length}`} accessibilityState={{ expanded: props.doneOpen() }} onPress={() => props.doneOpen.set(!props.doneOpen())}
            class="min-h-[48px] flex-row items-center justify-between border-t border-border px-4 active:opacity-60">
            <Text class="text-body">{`Done · ${sections().done.length}`}</Text>
            <Icon name={props.doneOpen() ? "chevron-up" : "chevron-down"} size={16} tone="soft" />
          </Button>
        </If>
      </View>
    </If>
  );
}
