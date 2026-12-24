import { Text, View } from "nsh";
import { Button } from "nsh/base";
import type { AttachmentQueueItem } from "../../core/files/attachmentUploadQueue";
import { Icon } from "../kit/Icon";
import { AttachmentTile, createWhy } from "../more/files/Attachments";
import type { TerminalAttach } from "./attach";

/** A surface floating over the grid at the Mac's density (DESIGN-MAC.md §2.3.1): radius 10, with its edge. */
const FLOAT = "rounded-lg border-[0.5px] border-border bg-card shadow-[0_6px_18px_rgba(0,0,0,0.12)]";

/**
 * Mewla for Mac's terminal attachments: the composer's tiles (`AttachmentTile`) floating over the grid at its top right,
 * 12 from the top and 16 from the right, one row; the grid never resizes. A file that is ready leaves (its path is at
 * the prompt); a failed one stays with its retry mark and ×; a pick that could not start is a chip of its own.
 */
export function MacAttachChips(props: { attach: TerminalAttach }) {
  const uploads = props.attach.uploads;
  const going = () => uploads.items().filter((item) => item.status !== "ready");
  const why = createWhy(going);
  return (
    <View testID="terminal-attach-chips" class="absolute right-4 top-3 items-end gap-2" style={{ pointerEvents: "box-none" }}>
      <If when={going().length > 0}>
        <View class={`${FLOAT} max-w-full flex-row flex-wrap justify-end p-2 pr-0 pt-0`}>
          {/* Keyed by the file: a tile is made once, its state read in the JSX. */}
          <Each of={going()} key={(item: AttachmentQueueItem) => item.id}>{(item: () => AttachmentQueueItem) => <AttachmentTile item={item} uploads={uploads} onWhy={why.tell} />}</Each>
        </View>
      </If>
      <If when={why.text()}><View class={`${FLOAT} max-w-[320px] px-3 py-1.5`}><Text testID="attachment-reason" class="text-mac-sub text-seal-ink line-clamp-2">{why.text()}</Text></View></If>
      <If when={props.attach.problem()}>
        <View testID="terminal-attach-problem" class={`${FLOAT} min-h-[44px] max-w-[320px] flex-row items-center gap-2.5 px-3 py-1.5`}>
          <Icon name="alert-circle" size={16} tone="seal" />
          <Text class="min-w-0 shrink text-mac-sub text-seal-ink line-clamp-2">{props.attach.problem()}</Text>
          <Button testID="terminal-attach-problem-close" accessibilityLabel="Dismiss" onPress={props.attach.dismissProblem} class="size-6 items-center justify-center rounded-md hover:bg-accent">
            <Icon name="close" size={14} tone="soft" />
          </Button>
        </View>
      </If>
    </View>
  );
}
