import { Text, View, type Signal } from "nsh";
import { Button, Input } from "nsh/base";
import { AppSheet } from "../shell/AppSheet";
import { holdsApp } from "../shell/held";

/** What one sheet changes: its heading, a line about it when it needs one, and its button. */
export type EditCopy = { heading: string; note?: string; button: string };

/** A sheet of one field: the person's name for a Work or a thing, or the project it is under. */
export function EditSheet(props: { copy: () => EditCopy | null; value: Signal<string>; placeholder: () => string; onCancel: () => void; onSave: () => void }) {
  holdsApp(() => props.copy() !== null);
  return (
    <AppSheet open={props.copy() !== null} onOpenChange={({ open }) => { if (!open) props.onCancel(); }} popupClass="rounded-t-(--radius-sheet) bg-background py-4 gap-3" sidePadding={16} backdropClass="bg-black/40">
      <If when={props.copy()}>{(copy) => <View class="gap-3 pb-6">
          <Text class="text-body font-semibold">{copy().heading}</Text>
          <If when={copy().note}><Text class="text-sub text-muted-foreground">{copy().note!}</Text></If>
          <Input testID="work-edit-input" value={props.value()} placeholder={props.placeholder()} onChange={({ value }) => props.value.set(value)}
            class="rounded-xl border border-border bg-card px-3.5 py-2.5 text-body" />
          <View class="flex-row justify-end gap-4">
            <Button onPress={props.onCancel}><Text class="text-body text-muted-foreground">Cancel</Text></Button>
            <Button testID="work-edit-save" onPress={props.onSave}><Text class="text-body font-semibold text-primary">{copy().button}</Text></Button>
          </View>
        </View>}</If>
    </AppSheet>
  );
}
