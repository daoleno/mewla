import { Text, untracked, View, type Signal } from "nsh";
import { Button } from "nsh/base";
import type { JudgedOutcome } from "../../core/work/judgedProgress";
import { outcomeProofs, outcomeSections } from "../../core/work/outcomes";
import { deliverableName, deliverableType, type WorkDeliverable } from "../../core/work/thread";
import type { PictureLoader } from "../chat/ChatImage";
import { Icon } from "../kit/Icon";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { deliverablePicture, FILE_ICON, openDeliverable, Thumb, type DeliverableOpen } from "./Deliverables";

/**
 * An outcome's mark (owner 12-16, one family with the Mac's icons): a faint ring not started, a short arc turning slowly
 * inside the ring under way (P2 of the icon sheet; the half-filled disc read as a theme switch), a ring with its tick done. A tick that
 * comes true while the page is open draws itself in; one that was already there does not.
 */
function Mark(props: { state: JudgedOutcome["state"] }) {
  const was = untracked(() => props.state);
  return (
    <View testID={`outcome-mark-${props.state}`} class="h-6 w-5 items-center justify-center">
      <If when={props.state === "done"} else={
        <If when={props.state === "doing"} else={<Icon name="circle" size={16} tone="faint" />}><View class="size-4"><Icon name="circle" size={16} tone="faint" /><View class="absolute inset-0"><Icon name="inner-arc" size={16} tone="ink" motion="spin-slow" /></View></View></If>}>
        <Icon name="check-circle" size={16} tone="soft" motion={was === "done" ? undefined : "draw"} />
      </If>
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

function OutcomeRow(props: { outcome: JudgedOutcome; deliverables: () => WorkDeliverable[]; load: PictureLoader; open: DeliverableOpen; links: TextLinks }) {
  const proofs = () => outcomeProofs(props.outcome, props.deliverables());
  const done = props.outcome.state === "done";
  return (
    <View testID={done ? "work-outcome-done" : "work-outcome"} class="flex-row items-start gap-3 px-1 py-2.5">
      <Mark state={props.outcome.state} />
      <View selectable class="min-w-0 flex-1">
        <LinkedText text={props.outcome.text} links={props.links} class={`text-body ${done ? "text-muted-foreground" : ""}`} />
      </View>
      <If when={proofs().length}><View testID="work-proofs" class="max-w-[45%] flex-row flex-wrap justify-end gap-1.5 pt-px">
          {proofs().map((d) => <Proof d={d} load={props.load} open={props.open} />)}
        </View></If>
    </View>
  );
}

function SectionLabel(props: { text: string }) {
  return <Text class="mx-1 mb-1 mt-7 text-caption font-semibold text-muted-foreground">{props.text}</Text>;
}

/**
 * What the Work is for, as the judge keeps it: what is not done first, then what is done, which folds behind one
 * "Done N" row when it is many and something is still open. Each outcome's proofs at its right. `doneOpen` is the
 * page's, so a snapshot that draws the list again keeps it open.
 */
export function OutcomeList(props: { outcomes: () => JudgedOutcome[]; deliverables: () => WorkDeliverable[]; doneOpen: Signal<boolean>; load: PictureLoader; open: DeliverableOpen; links: TextLinks }) {
  const sections = () => outcomeSections(props.outcomes());
  const row = (outcome: JudgedOutcome) => <OutcomeRow outcome={outcome} deliverables={props.deliverables} load={props.load} open={props.open} links={props.links} />;
  return (
    <View testID="work-outcomes">
      <If when={sections().open.length}>
        <SectionLabel text="Not done" />
        {sections().open.map(row)}
      </If>
      <If when={sections().done.length}>
        <If when={sections().fold} else={<SectionLabel text="Done" />}>
          <Button testID="work-done-fold" accessibilityLabel={props.doneOpen() ? "Hide what is done" : `Show what is done, ${sections().done.length}`} onPress={() => props.doneOpen.set(!props.doneOpen())}
            class="mt-2 min-h-[44px] flex-row items-center justify-between px-1 active:opacity-60">
            <Text class="text-body">Done</Text>
            <View class="flex-row items-center gap-1">
              <Text class="text-body text-muted-foreground">{`${sections().done.length}`}</Text>
              <Icon name={props.doneOpen() ? "chevron-up" : "chevron-down"} size={14} tone="soft" />
            </View>
          </Button>
        </If>
        <If when={!sections().fold || props.doneOpen()}>{sections().done.map(row)}</If>
      </If>
    </View>
  );
}
