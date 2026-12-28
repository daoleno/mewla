import { signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { AboutWork } from "../../core/timeline/types";
import { Icon } from "../kit/Icon";
import { onTransport } from "../session";
import { StateDotMark } from "../tray/StateControl";
import { heldCard, openFeed } from "../feed/state";
import { workSurface } from "./state";

/**
 * The Work attached to Brain's draft (owner 12-09: a Work's page has no composer; Ask Brain opens Brain's chat with the
 * Work attached and the person types there). It goes with the next message: Brain reads that message framed with the
 * Work, the person's bubble shows their words with the Work's title above them (daemon brain/work_input.go). Another
 * computer's Brain never gets it. A card of the feed goes the same way (Discuss, ui/feed).
 */
export const brainAboutWork = signal<AboutWork | null>(null);
onTransport(() => () => brainAboutWork.set(null));

/**
 * The Work's own mark, the same one its pull wears (owner 12-17, home/SidePull.tsx): its state's dot, never a picture. It asks
 * of you: red; it runs: ink; anything else (queued, waiting, back, closed, or no longer on the list): the quiet ring.
 */
function WorkDot(props: { id: () => string }) {
  const dot = () => {
    const slip = workSurface().slips.find((s) => s.workId === props.id());
    return !slip || slip.closed ? "ring" : slip.group === "needs" ? "seal" : slip.group === "running" ? "ink" : "ring";
  };
  return <StateDotMark dot={dot()} />;
}

function AboutMark(props: { work: () => AboutWork }) {
  return <If when={props.work().card} else={<WorkDot id={() => props.work().id} />}><Icon name="reader" size={16} tone="soft" /></If>;
}

/** The chip above Brain's composer: the Work's title, × takes it off. */
export function AboutWorkChip(props: { work: () => AboutWork; onRemove: () => void; /** The field's width: the cat lies on it (ui/home/BoxCat.tsx). */ wide?: boolean }) {
  return (
    <View class="mb-2">
      <View testID="about-work-chip" class={`h-11 max-w-full flex-row items-center gap-2 ${props.wide ? "" : "self-start"} rounded-(--radius-control) border border-border bg-sheet-surface pl-3`}>
        <AboutMark work={props.work} />
        <Text class={`min-w-0 text-sub text-foreground line-clamp-1 ${props.wide ? "flex-1" : "shrink"}`}>{props.work().title || "Work"}</Text>
        <Button testID="about-work-remove" accessibilityLabel={props.work().card ? "Remove the card" : "Remove the Work"} onPress={props.onRemove} class="size-11 items-center justify-center">
          <Icon name="close" size={16} tone="soft" />
        </Button>
      </View>
    </View>
  );
}

/** Above the person's bubble: the Work their message is about, one tap to its page; a feed card opens while the computer has it. */
export function SentAboutWork(props: { work: () => AboutWork; onOpen?: (workId: string) => void }) {
  const open = () => (props.work().card ? (heldCard(props.work().id) ? (id: string) => openFeed(id) : undefined) : props.onOpen);
  return (
    <Button testID="user-message-work" accessibilityLabel={`About ${props.work().title || "a Work"}`} disabled={!open()} onPress={() => open()?.(props.work().id)}
      class="max-w-full flex-row items-center gap-1.5 self-end rounded-full bg-card px-3 py-1.5 active:opacity-70">
      <AboutMark work={props.work} />
      <Text class="min-w-0 shrink text-caption text-muted-foreground line-clamp-1">{props.work().title || "Work"}</Text>
    </Button>
  );
}
