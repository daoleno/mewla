import { Text, View } from "nsh";
import { Button } from "nsh/base";
import { Icon } from "../kit/Icon";
import { dropGlance, glance } from "./glance";

/**
 * Above Quick Chat's composer: the window read for the next message, "Safari · Page title", and × to send without
 * it. Nothing shows while there is none.
 */
export function GlanceChipRow() {
  return (
    <If when={glance()}>{(chip) =>
      <View testID="glance-chip" class="flex-row px-3 pt-2">
        <View class="min-w-0 shrink flex-row items-center gap-1.5 rounded-lg bg-muted" style={{ paddingLeft: 7, paddingRight: 2, height: 28 }}
          accessibilityLabel={`Reading ${chip().app}${chip().title ? `, ${chip().title}` : ""}`}>
          <Icon name="desktop" size={14} tone="soft" />
          <Text testID="glance-chip-text" class="min-w-0 shrink text-sub text-foreground line-clamp-1">{chip().title ? `${chip().app} · ${chip().title}` : chip().app}</Text>
          <Button testID="glance-chip-drop" accessibilityLabel="Don't send the screen" onPress={() => dropGlance()}
            class="size-6 items-center justify-center rounded-md hover:bg-accent active:bg-accent">
            <Icon name="close" size={12} tone="soft" />
          </Button>
        </View>
      </View>}
    </If>
  );
}
