import { Text, View } from "nsh";

/** A shortcut hint as macOS draws one: the system font, medium, muted. "⌘K" runs together; "Ctrl K" keeps its space. */
export function shortcutHint(label: string): string {
  return /[⌘⌥⌃⇧]/.test(label) ? label.replace(/\s*\+\s*|\s+/g, "") : label.replace(/\s*\+\s*/g, " ");
}

export function ShortcutKey(props: { text: string; testID?: string; size?: string; class?: string }) {
  return (
    <View class={`rounded-md px-1.5 py-0.5 ${props.class ?? "bg-background"}`}>
      <Text testID={props.testID} class={`${props.size ?? "text-caption"} font-medium text-muted-foreground`}>{shortcutHint(props.text)}</Text>
    </View>
  );
}
