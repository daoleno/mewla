import { signal, Text, untracked, View } from "nsh";
import { Icon } from "../icons/Icon";
import { Button } from "nsh/base";
import { quotesQuestion, type MessageTimelineItem } from "../../core/timeline/types";
import { isEditablePrompt, messageEditMode, type MessageEdit } from "../../core/timeline/messageActionsModel";
import { composerEdits, DockLine, type ComposerText } from "./Composer";

const INPUT_NOT_CLEAN = "Rewound, but the agent's input box still has text. Clear it in the Terminal, then send.";

/**
 * Edit puts one of the person's messages in the composer. Sending it either
 * rewinds the agent to before that message and then sends the new text (a
 * Session whose CLI can rewind), or sends it as a new message (Brain, and
 * every other Session). A rewind that fails sends nothing and leaves an honest
 * copy; one that leaves the agent's input box dirty is done and not repeated.
 */
export function createMessageEdit(options: {
  text: ComposerText;
  brain: boolean;
  messageRewind: () => boolean;
  rewind?: (eventId: string) => Promise<{ composerClean: boolean }>;
  send: (text: string, answers?: MessageEdit["answers"]) => void;
}) {
  const edit = signal<MessageEdit | null>(null);
  const error = signal("");
  const busy = signal(false);
  let saved = "";
  const open = (item: MessageTimelineItem) => {
    if (busy()) return;
    if (!untracked(edit)) saved = untracked(options.text.text);
    const answers = item.reply && quotesQuestion(item.reply) ? { reply: item.reply, ...(item.work ? { work: item.work } : {}) } : undefined;
    edit.set({ id: item.id, original: item.body, mode: messageEditMode({ messageRewind: options.messageRewind(), brain: options.brain }), ...(answers ? { answers } : {}) });
    error.set("");
    options.text.set(item.body);
  };
  const cancel = () => {
    if (busy()) return;
    edit.set(null);
    error.set("");
    options.text.set(saved);
  };
  /** The composer's Send while editing; it clears the composer itself once the text went out. */
  const send = async (value: string) => {
    const current = untracked(edit);
    if (!current || busy() || !value.trim()) return;
    if (current.mode === "rewind" && !current.rewound && options.rewind) {
      busy.set(true);
      error.set("");
      try {
        const { composerClean } = await options.rewind(current.id);
        if (!composerClean) {
          edit.set({ ...current, rewound: true });
          error.set(INPUT_NOT_CLEAN);
          return;
        }
      } catch (reason) {
        edit.set({ ...current, mode: "copy" });
        error.set(reason instanceof Error && reason.message ? reason.message : "Could not rewind.");
        return;
      } finally {
        busy.set(false);
      }
    }
    edit.set(null);
    error.set("");
    options.send(value, current.answers);
    options.text.set(saved);
  };
  composerEdits.set(options.text, { open: () => edit() !== null, cancel });
  return { edit, error, busy, open, cancel, send };
}
export type MessageEditor = ReturnType<typeof createMessageEdit>;

/**
 * The edit's chip above the composer (soft-final SPEC §1.4, §11 chips): 56 pt, radius 14, "Editing" and
 * the message's first words, × to leave it (Esc too). The field holds the text being edited.
 */
export function EditChip(props: { editor: MessageEditor; /** The field's width: the cat lies on it (ui/home/BoxCat.tsx). */ wide?: boolean }) {
  const e = props.editor;
  return (
    <View class="mb-2 gap-1">
      <View testID="edit-chip" class={`h-14 max-w-full flex-row items-center gap-2 rounded-(--radius-control) border border-border bg-sheet-surface pl-3 ${props.wide ? "" : "self-start"}`}>
        <Icon name="edit" size={18} color="muted-foreground" />
        <Text class={`min-w-0 text-sub text-foreground line-clamp-1 ${props.wide ? "flex-1" : "shrink"}`}>
          <Text class="font-semibold">{e.busy() ? "Rewinding…" : "Editing"}</Text>
          {`  ${e.edit()?.original ?? ""}`}
        </Text>
        <Button testID="edit-cancel" accessibilityLabel="Stop editing" onPress={e.cancel} disabled={e.busy()} class="size-11 items-center justify-center">
          <Icon name="close" size={16} color="muted-foreground" />
        </Button>
      </View>
      <If when={e.error()}><DockLine testID="edit-error" class="text-foreground">{e.error()}</DockLine></If>
    </View>
  );
}

/**
 * A tap on one of the person's own sent messages: it goes into the composer to edit (the ✎ Editing chip, ×
 * leaves it), where it can be edited (a sent text-only prompt of a connected, idle chat). Copying is the
 * system's: a long press selects the text.
 */
export function editOnTap(item: MessageTimelineItem, env: { editor: MessageEditor; connected: boolean; running: boolean }): void {
  const subject = { role: item.role, body: item.body, hasAttachments: item.attachments.length > 0, pending: Boolean(item.pending) };
  if (isEditablePrompt(subject, { connected: env.connected, running: env.running })) env.editor.open(item);
}
