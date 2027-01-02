import { Scroll, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { TrayRow } from "../../core/tray/model";
import { openComputer } from "../computer/ComputerDetail";
import { Icon } from "../kit/Icon";
import { PRESS, PRESSED } from "../kit/press";
import { connection } from "../session";
import { AppSheet } from "../shell/AppSheet";
import { holdsApp } from "../shell/held";

export function OfflineSheet(props: {
  row: () => TrayRow | undefined;
  close: () => void;
  openWork: (row: TrayRow) => void;
  computers: () => void;
}) {
  holdsApp(() => Boolean(props.row()));
  const fact = (label: string, step: () => string) => (
    <View class="min-h-[50px] flex-row flex-wrap items-baseline gap-x-3 gap-y-1 border-t border-border px-4 py-3">
      <Text class="min-w-[60px] text-caption text-muted-foreground">{label}</Text>
      <Text class="min-w-[100px] flex-1 text-sub">{step()}</Text>
    </View>
  );
  return (
    <AppSheet open={Boolean(props.row())} onOpenChange={({ open }) => { if (!open) props.close(); }} sidePadding={16}
      popupClass="max-h-[90%] rounded-t-(--radius-sheet) bg-sheet pt-2" backdropClass="bg-black/40">
      <If when={props.row()}>{(row) => <View testID="offline-sheet" class="shrink pb-5">
        <View class="mb-2 flex-row items-center pl-1">
          <Text role="header" class="flex-1 text-title font-semibold">{row().reading!.offline.length === 1 ? "Device offline" : "Devices offline"}</Text>
          <Button style={PRESS} activeStyle={PRESSED} testID="offline-close" accessibilityLabel="Close" onPress={props.close} class="size-11 items-center justify-center rounded-full active:bg-accent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"><Icon name="close" size={22} tone="ink" /></Button>
        </View>
        <Scroll class="shrink" contentClass="gap-3" keyboardShouldPersistTaps="handled">
          <View class="overflow-hidden rounded-(--radius-group) bg-sheet-surface">
            <Each of={row().reading!.offline}>{(device) => <View>
              <Button style={PRESS} activeStyle={PRESSED} testID="offline-device" accessibilityLabel={device().name} accessibilityHint={device().id ? "Opens device details" : "Opens Computers"}
                onPress={() => {
                  const id = device().id;
                  props.close();
                  if (id) openComputer(id);
                  else props.computers();
                }} class="min-h-[54px] flex-row items-center gap-3 px-4 py-3 active:bg-accent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
                <Icon name="wifi-off" size={21} tone="warning" />
                <Text class="min-w-0 flex-1 text-body font-medium">{device().name}</Text>
                <Icon name="chevron-right" size={16} tone="faint" />
              </Button>
              <Each of={device().affected}>{(step) => fact("Affected", step)}</Each>
            </View>}</Each>
            <Each of={row().reading!.running}>{(step) => fact(connection() === "connected" ? "Running" : "Last report", step)}</Each>
          </View>
          <Button style={PRESS} activeStyle={PRESSED} testID="offline-work" onPress={() => {
            const target = row();
            props.close();
            props.openWork(target);
          }} class="min-h-[64px] flex-row items-center gap-3 rounded-(--radius-group) bg-sheet-surface px-4 py-3 active:bg-accent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
            <View class="min-w-0 flex-1 gap-1">
              <Text class="text-body font-medium">{row().title}</Text>
              <Text class="text-caption text-muted-foreground">View work</Text>
            </View>
            <Icon name="chevron-right" size={16} tone="faint" />
          </Button>
        </Scroll>
      </View>}</If>
    </AppSheet>
  );
}
