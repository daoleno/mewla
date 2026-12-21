import { effect, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import type { DeviceRow } from "../../core/mac/thisMac";
import { dense } from "../kit/density";
import { Page, Row, Section } from "../kit/kit";
import { LeadHero, tile, type Lead } from "../kit/RowTile";
import { PRESS, PRESSED } from "../kit/press";
import type { PageNav } from "../more/routes";
import { current } from "../session";
import { deviceById, devicesFailed, devicesRead, readDevices, renameDeviceRow, revokeDeviceRow } from "./devices";
import { systemLead } from "./SystemMark";

/** One fact: its label at the left, its value after it in soft ink, at the right, on up to two lines (an address). */
function FactRow(props: { label: string; value: string; testID: string }) {
  const size = dense({ phone: { row: "min-h-[56px] px-4 py-3", text: "text-body", inset: 16 }, window: { row: "min-h-[44px] px-[14px] py-1.5", text: "text-mac-body", inset: 14 } });
  return (
    <View testID={props.testID} accessible accessibilityLabel={`${props.label}, ${props.value}`} class={`${size.row} flex-row items-center gap-4`}>
      <Text class={`shrink-0 ${size.text}`}>{props.label}</Text>
      <Text class={`min-w-0 flex-1 text-right ${size.text} text-muted-foreground`} style={{ numberOfLines: 2, fontVariant: ["tabular-nums"] }}>{props.value}</Text>
      <View class="absolute bottom-0 right-0 h-px bg-border" style={{ left: size.inset }} />
    </View>
  );
}

/** A device's mark: the Mac's own for Mewla for Mac, else its glyph on the tile. */
export function deviceLead(row: Pick<DeviceRow, "icon">): Lead {
  return row.icon === "desktop" ? systemLead("darwin", undefined, "desktop") : tile(row.icon);
}

/**
 * One phone, browser or Mewla app paired with the computer in use (owner 12-21: a page of its own, as a phone's
 * Settings shows a device): its mark and name (pressed, Rename), one fact a row, Rename, and Revoke access at the
 * bottom, asked first. Revoked, the page goes back and the list's toast offers Undo. A device that is gone (revoked
 * elsewhere, another computer in use) leaves the page.
 */
export function DevicePage(props: { id: string; nav: PageNav }) {
  const row = () => deviceById(props.id);
  const serverId = untracked(current)?.id ?? "";
  let left = false;
  const leave = () => {
    if (left) return;
    left = true;
    props.nav.pop();
  };
  untracked(() => devicesFailed.set(""));
  untracked(readDevices);
  effect(() => {
    if ((current()?.id ?? "") !== serverId || (devicesRead() && !row())) untracked(leave);
  });
  const facts = (device: DeviceRow): { key: string; label: string; value: string }[] =>
    [
      { key: "kind", label: "Kind", value: device.kind },
      { key: "version", label: "Version", value: device.version },
      { key: "paired", label: "Paired", value: device.paired },
      { key: "from", label: "From", value: device.from },
      { key: "seen", label: "Last seen", value: device.lastSeen },
    ].filter((fact) => fact.value);
  const revoke = async (device: DeviceRow) => {
    if (await revokeDeviceRow(device)) leave();
  };
  return (
    <Page display title={row()?.name ?? "Device"} testID="device-page"
      hero={<If when={row()}>{(device) => (
        <View testID="device-header" class="gap-3 px-1 pb-2 pt-3">
          <LeadHero lead={deviceLead(device())} />
          <Button testID="device-name" accessibilityLabel={`${device().name}, rename`} onPress={() => void renameDeviceRow(device())} hitSlop={4} style={PRESS} activeStyle={PRESSED}
            class="self-start active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
            <Text role="header" class="text-display font-bold tracking-display" style={{ numberOfLines: 2 }}>{device().name}</Text>
          </Button>
        </View>
      )}</If>}>
      <If when={row()}>{(device) => (
        <View>
          <If when={facts(device()).length}><Section testID="device-facts">
            <Each of={facts(device())} key={(fact) => fact.key}>{(fact) => (
              <FactRow testID={`device-fact-${fact().key}`} label={fact().label} value={fact().value} />
            )}</Each>
          </Section></If>
          <Section footer={devicesFailed() || undefined}>
            <Row testID="device-rename" title="Rename" onPress={() => void renameDeviceRow(device())} />
          </Section>
          <Section>
            <Row testID="device-revoke" destructive titleTone="error" title="Revoke access" onPress={() => void revoke(device())} />
          </Section>
        </View>
      )}</If>
    </Page>
  );
}
