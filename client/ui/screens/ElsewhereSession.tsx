import { Text, View } from "nsh";
import { Button } from "nsh/base";
import { serverForComputer } from "../../core/timeline/computerMessageCardModel";
import { workerComputerLabel } from "../../core/sessions/workerPresentation";
import { listTime } from "../../core/sessions/listRow";
import type { Worker } from "../../core/sessions/workers";
import { current, servers } from "../session";
import { openNotificationLink } from "../push/push";

/**
 * A Worker of this computer's Brain that runs on another computer: its terminal and Screen are there. Exactly one
 * computer is current, so the page offers to open it there (the app becomes that computer's), or says to pair it.
 */
export function ElsewhereSession(props: { worker: () => Worker }) {
  const w = props.worker;
  const target = () => serverForComputer(servers(), w().computer_id, current()?.id ?? null);
  const quiet = () => (w().computer_quiet_since ? `Not heard from since ${listTime(w().computer_quiet_since, new Date())}. It keeps running there.` : "");
  return (
    <View testID="session-elsewhere" class="flex-1 items-center justify-center gap-3 px-6">
      <Text class="text-title font-semibold text-center">{w().name}</Text>
      <Text class="text-sub text-muted-foreground text-center">{`Runs ${workerComputerLabel(w())}`}</Text>
      <Text class="text-sub text-muted-foreground text-center">{quiet()}</Text>
      <If when={Boolean(target())} else={<Text class="text-sub text-muted-foreground text-center">{`Pair ${w().computer} with this phone to see its terminal and screen.`}</Text>}>
        <Button testID="session-elsewhere-open" accessibilityLabel={`Open on ${w().computer}`}
          onPress={() => { const server = target(); if (server) openNotificationLink(`mewla://sessions/${encodeURIComponent(w().id)}?serverId=${encodeURIComponent(server.id)}`); }}
          class="rounded-full bg-primary px-5 py-2.5 active:opacity-80">
          <Text class="text-sm font-semibold text-primary-foreground">Open on {w().computer}</Text>
        </Button>
      </If>
    </View>
  );
}
