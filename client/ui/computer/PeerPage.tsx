import { Text, View } from "nsh";
import { cpuBusy, type PairedComputer } from "../../core/computer/computers";
import { formatBytes } from "../../core/resources/resourceTelemetry";
import type { Worker } from "../../core/sessions/workers";
import { color } from "../kit/colors";
import { Page, Row, Section, StatGrid, StatTile } from "../kit/kit";
import { stateTextColor, tile } from "../kit/RowTile";
import { brain, workers } from "../session";
import { openSession } from "../shell/nav";
import { computersView, when } from "./computers";

/** The Workers of this computer's Brain that run on the computer with daemonId, newest first. */
export function workersOn(all: readonly Worker[], daemonId: string): Worker[] {
  return all.filter((w) => w.computer_id?.toLowerCase() === daemonId).sort((a, b) => String(b.updated_at ?? "").localeCompare(String(a.updated_at ?? "")));
}

/** The Work a Worker serves now, by its title. */
function workTitle(worker: Worker): string | undefined {
  const items = (brain()?.current_work ?? []) as { attempt_session_id?: string; title?: string }[];
  return items.find((work) => work.attempt_session_id === worker.id)?.title || undefined;
}

const STATE_WORD: Record<string, string> = { running: "Running", waiting: "Waiting", needs_input: "Needs input", done: "Done", failed: "Failed", unknown: "Not heard from" };

/**
 * Another computer the current one uses, seen from here (no switch): whether it is there, how busy it is (the
 * figures its own Resources page shows) and the Workers running there for this computer's Brain, each opening
 * live like a local one.
 */
export function PeerPage(props: { daemonId: string }) {
  const peer = (): PairedComputer | undefined => computersView()?.computers.find((c) => c.daemonId === props.daemonId);
  const load = () => peer()?.load;
  const here = () => workersOn(workers(), props.daemonId);
  const state = () => (peer()?.online ? "Online" : peer()?.lastSeen ? `Offline · last seen ${when(peer()!.lastSeen!)}` : "Offline");
  const share = (used?: number, total?: number) => (used !== undefined && total ? Math.min(1, used / total) : undefined);
  return (
    <Page display title={peer()?.name || "Computer"} testID="peer-page">
      <View class="flex-row items-center gap-2 px-4 pb-2">
        <View class="size-2 rounded-full" style={{ backgroundColor: color(peer()?.online ? "ok" : "soft") }} />
        <Text testID="peer-state" class="text-sub" style={{ color: color(stateTextColor(peer()?.online ? "ok" : "off")) }}>{state()}</Text>
      </View>
      <If when={load()}>{(l) => (
        <View class="px-4">
          <StatGrid testID="peer-load">
            <StatTile testID="peer-cpu" label="CPU" value={cpuBusy(l()) === undefined ? "—" : `${Math.round(cpuBusy(l())!)}%`}
              detail={l().cores ? `Load ${l().load1.toFixed(1)} · ${l().cores} cores` : `Load ${l().load1.toFixed(1)}`} share={cpuBusy(l()) === undefined ? undefined : cpuBusy(l())! / 100} />
            <StatTile testID="peer-memory" label="Memory" value={formatBytes(l().memoryUsed)} detail={l().memoryTotal ? `of ${formatBytes(l().memoryTotal)}` : undefined} share={share(l().memoryUsed, l().memoryTotal)} />
            <StatTile testID="peer-disk" label="Disk" value={l().diskFree === undefined ? "—" : `${formatBytes(l().diskFree)} free`} detail={l().diskTotal ? `of ${formatBytes(l().diskTotal)}` : undefined}
              share={l().diskFree !== undefined && l().diskTotal ? share(l().diskTotal! - l().diskFree!, l().diskTotal) : undefined} />
          </StatGrid>
        </View>
      )}</If>
      <If when={here().length > 0}><Section title="Workers" testID="peer-workers">
          <Each of={here()} key={(w) => w.id}>{(w) => (
            <Row testID={`peer-worker-${w().id}`} lead={tile("terminal")} title={workTitle(w()) || w().name}
              subtitle={[STATE_WORD[w().status] ?? w().status, w().summary].filter(Boolean).join(" · ")} chevron
              onPress={() => openSession(w().id)} />
          )}</Each>
        </Section></If>
      <View class="h-6" />
    </Page>
  );
}
