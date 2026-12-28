import { cleanup, effect, lifecycle, Text, untracked, View } from "nsh";
import { agoWords } from "../../../core/mac/thisMac";
import { confirmDestructive, EmptyState, Page, Row, RowButton, Section, Spinner, SwitchRow } from "../../kit/kit";
import { LeadHero, StateLine, tile } from "../../kit/RowTile";
import type { PageNav } from "../routes";
import { serviceRowLead } from "./ServiceMark";
import { band, BAND_ID, BAND_NAME, bandAdded, bandOffered, readBand, removeBand, switchBand } from "./bandState";

/** The phone says how the band is while one of these is on screen, and again when the person comes back to Mewla. */
export function followBand(): void {
  effect(() => {
    if (lifecycle() === "active") untracked(readBand);
  });
  const timer = setInterval(readBand, 10_000);
  cleanup(() => clearInterval(timer));
}

/** Its row in Extensions: Add while it is not in Mewla, then what is wrong or Off, as the computer's services have it. */
export function BandRow(props: { nav: PageNav }) {
  const open = () => props.nav.push({ name: "extensions-service", id: BAND_ID });
  return (
    <Row
      testID="extension-band"
      lead={serviceRowLead(BAND_ID)}
      title={BAND_NAME}
      subtitle={(bandAdded() && band().error) || undefined}
      trailing={
        <If when={bandOffered()} else={<If when={!band().on && !band().error && !band().busy}><Text testID="extension-band-off" class="text-sub text-muted-foreground">Off</Text></If>}>
          <RowButton testID="extension-band-add" label="Add" accessibilityLabel={`Add ${BAND_NAME}`} onPress={() => { open(); void switchBand(true); }} />
        </If>
      }
      chevron
      accessibilityHint="Opens the extension"
      onPress={open}
    />
  );
}

export function BandPage(props: { nav: PageNav }) {
  followBand();
  const state = (): { tone: "ok" | "warn" | "off"; label: string } => {
    const b = band();
    if (b.busy === "on") return { tone: "off", label: "Turning on" };
    if (b.error) return { tone: "warn", label: b.error };
    if (!b.on) return { tone: "off", label: "Off" };
    return { tone: "ok", label: b.sentAt ? `Sent ${agoWords(new Date(b.sentAt).toISOString(), new Date()).replace(/^[JY]/, (c) => c.toLowerCase())}` : "On" };
  };
  const remove = () =>
    void confirmDestructive(`Remove ${BAND_NAME}?`, "Your counts stop going to it.", "Remove").then(async (yes) => {
      if (!yes) return;
      await removeBand();
      if (!untracked(bandAdded)) props.nav.pop();
    });
  const hero = (
    <View class="gap-3 px-1 pb-2 pt-3">
      <LeadHero lead={serviceRowLead(BAND_ID)} />
      <View class="gap-1">
        <Text class="text-display font-bold tracking-display" role="header" style={{ numberOfLines: 2 }}>{BAND_NAME}</Text>
        <If when={bandAdded()}><StateLine testID="band-state" tone={state().tone} label={state().label} /></If>
      </View>
    </View>
  );
  return (
    <Page display hero={hero} title={BAND_NAME} testID="band-page">
      <If when={bandAdded()} else={
        <If when={bandOffered()} else={<EmptyState testID="band-none" title="Not on this phone" />}>
          <Section><Row testID="band-add" lead={tile("add")} title="Add" onPress={() => void switchBand(true)} /></Section>
        </If>
      }>
        <Section>
          <SwitchRow testID="band-switch" lead={tile("power")} title="Counts on my band" checked={band().on} busy={band().busy === "on" || band().busy === "off"} onChange={(on) => void switchBand(on)} />
        </Section>
        <Section>
          <Row testID="band-remove" icon="remove-circle" title="Remove" destructive disabled={band().busy !== null}
            trailing={<If when={band().busy === "remove"}><Spinner size={16} /></If>} onPress={remove} />
        </Section>
      </If>
    </Page>
  );
}
