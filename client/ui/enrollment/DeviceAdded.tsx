import { signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { AppSheet } from "../shell/AppSheet";
import { pairedFromWords, revokeDevice } from "../../core/settings/computer";
import { formatTime } from "../../core/more/dates";
import { current } from "../session";
import { newDevice, settleDevice } from "./newDevices";

/**
 * A device was paired with the current computer (newDevices.ts): who, from where, when; Revoke in one tap, or "It's
 * mine". Shown on every device of the person's but the one that let it in.
 */
export function DeviceAdded() {
  const busy = signal(false);
  const problem = signal("");
  const revoke = async () => {
    const server = untracked(current);
    const device = untracked(newDevice);
    if (!server || !device || untracked(busy)) return;
    busy.set(true);
    problem.set("");
    try {
      if (!(await revokeDevice(server, device.id))) throw new Error("revoke");
      settleDevice(device.id);
    } catch {
      problem.set("Could not revoke. Try again.");
    } finally {
      busy.set(false);
    }
  };
  const mine = () => {
    const device = untracked(newDevice);
    if (device && !untracked(busy)) settleDevice(device.id);
  };
  const line = () => {
    const device = newDevice();
    return device ? [pairedFromWords(device), formatTime(device.added_at)].filter(Boolean).join(" · ") : "";
  };
  return (
    <AppSheet open={Boolean(newDevice())} onOpenChange={({ open }) => !open && mine()} popupClass="rounded-t-(--radius-sheet) bg-background pt-5" sidePadding={20} backdropClass="bg-black/40">
      <View testID="device-added" class="gap-4 pb-8">
        <Text class="text-title font-semibold">New device paired</Text>
        <View class="gap-1 rounded-xl border border-border bg-card px-3 py-2.5">
          <Text testID="device-added-name" class="text-body font-semibold">{newDevice()?.name ?? ""}</Text>
          <If when={line()}><Text testID="device-added-from" class="text-sub text-muted-foreground">{line()}</Text></If>
        </View>
        <Text class="text-body">{`It has full use of ${current()?.name || "this computer"}. If this wasn't you, revoke it.`}</Text>
        <If when={problem()}><Text class="text-sub text-destructive">{problem()}</Text></If>
        <Button testID="device-added-revoke" disabled={busy()} onPress={() => void revoke()} class={busy() ? "items-center rounded-full border border-border py-3 opacity-50" : "items-center rounded-full border border-border py-3 active:bg-accent"}>
          <Text class="text-body font-semibold text-destructive">{busy() ? "Revoking…" : "Revoke"}</Text>
        </Button>
        <Button testID="device-added-mine" disabled={busy()} onPress={mine} class="items-center rounded-full border border-border py-3 active:bg-accent">
          <Text class="text-body font-semibold">It's mine</Text>
        </Button>
      </View>
    </AppSheet>
  );
}
