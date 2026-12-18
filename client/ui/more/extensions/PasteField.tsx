import { cleanup, Clipboard, signal, Text, View } from "nsh";
import { Field } from "../../kit/kit";
import { IconAction } from "./Action";

/** Read only on a tap. A platform that refuses the clipboard still has its Paste menu. */
export async function pasteText(change: (value: string) => void, error: (message: string) => void) {
  let value: string;
  try { value = (await Clipboard.readText()).trim(); }
  catch { return error("Paste directly into the field."); }
  if (!value) return error("Nothing to paste. Copy the text first.");
  change(value);
}

/** All extension credentials use the same single-line input, including long CLI codes and JSON. */
export function PasteField(props: {
  testID: string; label?: string; accessibilityLabel?: string; placeholder: string;
  value: string; onChange: (value: string) => void; onSubmit?: () => void;
  masked?: boolean; disabled?: boolean; keyboardType?: "url"; pasteID?: string;
}) {
  const error = signal("");
  let mounted = true;
  cleanup(() => { mounted = false; });
  const change = (value: string) => {
    if (!mounted || props.disabled) return;
    error.set("");
    props.onChange(value.replace(/[\r\n]/g, ""));
  };
  return (
    <View>
      <Field fixed mono testID={props.testID} label={props.label} accessibilityLabel={props.accessibilityLabel}
        value={props.value} onChange={change} onSubmit={props.onSubmit} disabled={props.disabled}
        masked={props.masked} placeholder={props.placeholder} keyboardType={props.keyboardType}
        trailing={<IconAction testID={props.pasteID ?? props.testID + "-paste"} icon="clipboard"
          label={`Paste ${props.label ?? props.accessibilityLabel}`} disabled={props.disabled}
          onPress={() => void pasteText(change, (message) => error.set(message))} />} />
      <If when={error()}><View class="px-4"><Text role="alert" class="text-sub text-destructive">{error()}</Text></View></If>
    </View>
  );
}
