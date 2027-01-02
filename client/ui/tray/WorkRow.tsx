import { computed, fontScale, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { TrayRow, TrayTarget } from "../../core/tray/model";
import { offlineLabel } from "../../core/tray/workReading";
import { progressMarkLabel } from "../../core/work/judgedProgress";
import { Icon } from "../kit/Icon";
import { PRESS, PRESSED } from "../kit/press";
import { ProgressHalo } from "../kit/ProgressHalo";
import { MacPane, RowHair } from "./rowParts";
import { SelectedWell } from "./SelectedWell";

/** Let a short clause move as a unit. A clause wider than the row still wraps
 * at the platform's ordinary line breaks. Search and speech use the original. */
function ReadingTitle(props: { text: string; mac: boolean }) {
  const clauses = computed(() => props.text.match(/[^、，]*[、，]|[^、，]+$/g) ?? [props.text]);
  return (
    <View testID="row-title" class="flex-row flex-wrap">
      <Each of={clauses()}>{(clause) =>
        <Text class={`max-w-full font-medium ${props.mac ? "text-mac-row" : "text-work-title"}`}>{clause()}</Text>}
      </Each>
    </View>
  );
}

export function WorkRow(props: {
  row: () => TrayRow;
  onPress: () => void;
  onTile: (target: TrayTarget) => void;
  onOffline: () => void;
  selected?: boolean;
  last?: boolean;
}) {
  const row = props.row;
  const mac = MacPane();
  const action = () => row().blocked || row().done ? row().end : row().condition || row().reading?.action || (row().until ? "" : row().end);
  const distinct = () => action() !== row().title && action() !== date() ? action() : "";
  const date = () => row().until && !row().blocked ? row().end : "";
  const offline = () => offlineLabel(row().reading?.offline ?? []);
  const session = () => mac ? undefined : row().tileTarget;
  const steps = () => {
    const mark = row().mark;
    return mark?.kind === "steps" ? `${mark.done}/${mark.total}` : "";
  };
  const controls = () => Boolean(offline() || session());
  const hasText = () => Boolean(distinct() || date() || row().mark);
  const extra = () => hasText() || controls();
  // A sibling button has its own focus and hit box. Reserve its actual
  // dimensions below the title, including at larger system font sizes.
  const tail = signal({ width: 0, height: 44 });
  const width = signal(0);
  const stack = () => controls() && width() > 0 && width() - tail().width < 132 * fontScale() && hasText();
  const small = mac ? "text-mac-small" : "text-work-action";
  return (
    <View>
      <Button style={PRESS} activeStyle={PRESSED} testID="tray-row" selected={props.selected} onPress={props.onPress}
        accessibilityLabel={[row().title, row().project, row().blocked ? "Blocked" : "", distinct(), date() ? `Next check ${date()}` : "", row().mark ? progressMarkLabel(row().mark!) : ""].filter(Boolean).join(", ")}
        class={`${mac ? "min-h-[34px] overflow-hidden rounded-lg px-2 pt-1" : "min-h-[48px] px-4"} ${controls() ? (mac ? "" : "pt-[7px]") : mac ? "pb-1" : "py-[11px]"} justify-center hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring`}>
        <If when={props.selected}><SelectedWell /></If>
        <ReadingTitle text={row().title} mac={mac} />
        <If when={extra()}>
          <View testID="work-subline" onLayout={(e) => width.set(e.bounds.size.width)}
            class={`${controls() && !stack() ? "" : mac ? "mt-0.5 min-h-[16px]" : "mt-[3px] min-h-[20px]"} flex-row flex-wrap content-center items-center gap-x-2.5`}
            style={controls() ? stack() ? { paddingBottom: tail().height } : { minHeight: tail().height, paddingRight: tail().width, paddingBottom: 8 } : {}}>
            <If when={distinct()}><Text testID="work-action" class={`max-w-full shrink line-clamp-2 ${small} ${row().blocked ? "text-warning" : "text-muted-foreground"}`}>{distinct()}</Text></If>
            <If when={row().mark}>{(mark) => <View class="flex-row items-center gap-1">
              <ProgressHalo mark={mark} size={14} />
              <If when={steps()}><Text class={`${small} text-muted-foreground`}>{steps()}</Text></If>
            </View>}</If>
            <If when={date()}><Text class={`ml-auto ${small} text-muted-foreground`} style={{ fontVariant: ["tabular-nums"] }}>{date()}</Text></If>
          </View>
        </If>
        <If when={!(mac || props.selected || props.last)}><RowHair left={() => 16} /></If>
      </Button>
      <If when={controls()}>
        <View class="absolute bottom-0 right-0 flex-row items-center" onLayout={(event) => tail.set(event.bounds.size)}>
          <If when={session()}>{(target) => <Button style={PRESS} activeStyle={PRESSED} testID="tray-row-session" accessibilityLabel="Open its Session" onPress={() => props.onTile(target())}
            class={`min-h-[44px] min-w-[44px] flex-row items-center justify-center gap-1.5 rounded-full pb-2 active:bg-accent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring ${hasText() || offline() ? "" : "px-4"}`}>
            <Icon name="sessions" size={16} tone="soft" />
            <If when={!hasText() && !offline()}><Text class="text-caption text-muted-foreground">Session</Text></If>
          </Button>}</If>
          <If when={offline()}>
            <Button style={PRESS} activeStyle={PRESSED} testID="row-offline" accessibilityLabel={`${offline()}, ${row().title}`} onPress={props.onOffline}
              class={`min-h-[44px] min-w-[44px] flex-row items-center gap-1.5 pb-2 pl-2 ${mac ? "pr-2" : "pr-4"} active:opacity-60 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
              <Icon name="wifi-off" size={16} tone="warning" />
              <Text class={`${mac ? "text-mac-small" : "text-caption"} text-warning`}>{offline()}</Text>
            </Button>
          </If>
        </View>
      </If>
    </View>
  );
}
