import { computed, effect, host, openUrl, platform, signal, Storage, setColorScheme, Text, untracked, View, lifecycle } from "nsh";
import { openWhatsNew } from "../../whatsnew/state";
import { loadStrongAlerts, setStrongAlerts, strongAlerts } from "../../calendar/state";
import manifest from "../../nsh.json";
import { dense } from "../../kit/density";
import { Page, Row, Section, SwitchRow } from "../../kit/kit";
import { Sheet } from "../../kit/Sheet";
import { tile } from "../../kit/RowTile";
import { followFriends, friendsEnabled } from "../friends/state";
import { pet } from "../../pets/pets";
import type { PageNav } from "../routes";
import { current } from "../../session";
import { AboutUpdateRow } from "../../update/AboutUpdateRow";
import { earlyUpdatesChanged, runningBuild } from "../../update/packageUpdate";
import { earlyUpdates, earlyUpdatesOffered, keepEarlyUpdates, loadEarlyUpdates } from "../../update/early";
import { markAppUpdateSeen, markMovedSeen, movedCard } from "../../update/hint";
import { MovedCard, MovedRow } from "../../update/MovedRows";
import { appUpdateWaiting } from "../../update/update";
import { chooseUsage, followUsage, usageState } from "./usage";
import { chooseFeed, feed, feedOn, feedSwitch, followFeed } from "../../feed/state";
import { checkComicsReady, chooseComics, comicsOn, comicsSwitch, comicsToCheck, followComicsSwitch } from "../../chat/comic/state";
import { cardsOn, cardsSwitch, chooseCards, followCardsSwitch } from "../../chat/genui/state";
import { computerAgentUse } from "../../computer/state";
import { FEED_SPENDS, feedCostLine } from "../../../core/feed/feed";
import { offCount } from "../../../core/permissions/items";
import { isMacApp } from "../../mac/local";
import { MacConnectionsSection, MacGeneralRows, MacVersionRow, MacWatchRow } from "../../mac/MacSettingsRows";

/** The appearance this phone chose: the system's, or always light or dark. */
export type Appearance = "system" | "light" | "dark";
const APPEARANCE_KEY = "mewla:theme_preference";
export const appearance = signal<Appearance>("system");

function appearanceOf(stored: string | null): Appearance {
  return stored === "classic-light" ? "light" : stored === "classic-dark" ? "dark" : "system";
}

/** Applies the stored appearance once at start (the Expo app's key and values). */
export function restoreAppearance(): void {
  void Storage.getItem(APPEARANCE_KEY).then((stored) => {
    // A Mac says in the app's log what it read and what it chose: its proof runs have no other window on it.
    if (platform.os === "macos") console.log(`appearance: read ${JSON.stringify(stored)}`);
    appearance.set(appearanceOf(stored));
    setColorScheme(appearanceOf(stored));
  }).catch(() => {});
}

const APPEARANCE_CHOICES: ReadonlyArray<{ key: Appearance; label: string }> = [
  { key: "system", label: "Auto" },
  { key: "light", label: "Light" },
  { key: "dark", label: "Dark" },
];

/** The word Settings shows for the appearance chosen. */
export const appearanceLabel = (value: Appearance) => APPEARANCE_CHOICES.find((choice) => choice.key === value)?.label ?? "Auto";

export function chooseAppearance(next: Appearance): void {
  if (platform.os === "macos") console.log(`appearance: chose ${next}`);
  appearance.set(next);
  setColorScheme(next);
  void Storage.setItem(APPEARANCE_KEY, next === "system" ? "system" : `classic-${next}`).catch(() => {});
}

/** Whether Android lets the calendar alert show over the lock screen (null: not asked, or not Android). */
const fullScreenAllowed = signal<boolean | null>(null);

function readAlertCapabilities(): void {
  if (platform.os !== "android" || !host.available()) return;
  void host
    .call<{ fullScreen?: boolean }>("calendar.alertsCapabilities")
    .then((caps) => fullScreenAllowed.set(caps?.fullScreen !== false))
    .catch(() => fullScreenAllowed.set(null));
}

/**
 * A browser is served by its computer and has no phone, alerts or iPhone of its own to
 * offer: the calendar alerts go there (as v0.3.1). Friends stays, its account is the computer's.
 */
const onWeb = () => platform.os === "web";

export const PRIVACY_URL = "https://mewla.ai/privacy/";
export const SUPPORT_URL = "https://mewla.ai/support/";

/**
 * Settings: what this phone decides and what this app connects to, then About. The computers
 * (which one is in use, pairing, each one's details) are on the cat's computer page. The one Settings on every
 * device: Mewla for Mac adds its own rows to these groups (mac/MacSettingsRows.tsx) and has no window of its own.
 */
export function Settings(props: { nav: PageNav }) {
  const depth = untracked(() => {
    const routes = props.nav.routes?.() ?? [];
    const at = routes.findIndex((route) => route.name === "settings");
    return at >= 0 ? at + 1 : routes.length;
  });
  // Shown with this app's update row on top: the cat's dot for that version goes.
  effect(() => {
    const top = (props.nav.routes?.().length ?? depth) === depth;
    if (top && lifecycle() === "active" && appUpdateWaiting()) untracked(markAppUpdateSeen);
    if (top && lifecycle() === "active" && movedCard()) untracked(markMovedSeen);
  });
  const choosingAppearance = signal(false);
  void loadEarlyUpdates();
  // Turning it off may start the app again as its own code, on this page (update/packageUpdate.ts).
  const changingEarly = signal(false);
  const chooseEarly = async (on: boolean) => {
    changingEarly.set(true);
    try {
      await keepEarlyUpdates(on);
      if (!(await earlyUpdatesChanged(on))) await keepEarlyUpdates(!on);
    } finally {
      changingEarly.set(false);
    }
  };
  followFriends();
  if (!onWeb()) void loadStrongAlerts();
  followUsage();
  followCardsSwitch();
  followComicsSwitch();
  followFeed();
  // Asked each time Settings comes to the front, back from Extensions too; the answer itself changes the switch's state.
  const comicsWaiting = computed(comicsToCheck);
  const inFront = computed(() => (props.nav.routes?.().length ?? depth) === depth && lifecycle() === "active");
  effect(() => {
    if (comicsWaiting() && inFront()) untracked(checkComicsReady);
  });
  // Back from Android's settings: ask again whether the lock-screen alert is allowed.
  effect(() => {
    if (lifecycle() === "active") untracked(readAlertCapabilities);
  });
  // Owner 12-17: a few groups a person can name, the most used first, none of one row only where it can be helped:
  // what agents may use and with which models (the computer's), this app's own choices, privacy, then About with this
  // app's version and its update.
  return (
    <Page display title="Settings" testID="settings">
      <If when={movedCard()}><Section testID="settings-moved"><MovedCard /></Section></If>
      <Section title="Agents" testID="settings-agents">
        {/* Every permission of the computer in use, in one place (DESIGN mewla-permissions-settings-1214). */}
        <Row testID="settings-permissions" lead={tile("shield-check")} title="Permissions" value={current() ? offCount(computerAgentUse()) : "No current server"}
          disabled={!current()} chevron onPress={current() ? () => props.nav.push({ name: "settings-permissions" }) : undefined} />
        <Row
          testID="settings-providers"
          lead={tile("key")}
          title="Model Providers"
          subtitle={current() ? undefined : "No current server"}
          accessibilityHint="Choose how Codex and Claude connect to models"
          chevron
          onPress={() => props.nav.push({ name: "settings-providers" })}
        />
        <If when={isMacApp()}><MacWatchRow /></If>
      </Section>

      <Section title="General" testID="settings-general">
        <If when={isMacApp()}><MacGeneralRows /></If>
        {/* A value row like Pet and Friends: a segmented control beside the label took the row's width and broke the word (owner 12-17). */}
        <Row testID="settings-appearance" lead={tile("contrast")} title="Appearance" value={appearanceLabel(appearance())} chevron
          accessibilityLabel={`Appearance, ${appearanceLabel(appearance())}`} onPress={() => choosingAppearance.set(true)} />
        <Row testID="settings-pet" lead={{ kind: "art", src: pet().art.portrait }} title="Pet" value={pet().name} chevron onPress={() => props.nav.push({ name: "settings-pet" })} />
        {/* A browser is served by its computer: no alerts of its own (as v0.3.1). */}
        <If when={!onWeb()}>
          <SwitchRow testID="strong-alerts" lead={tile("bell")} title="Strong calendar alerts" checked={strongAlerts()} onChange={(on) => void setStrongAlerts(on)} />
          <If when={platform.os === "android" && strongAlerts() && fullScreenAllowed() === false}><Row
              testID="full-screen-alerts"
              lead={tile("lock")}
              title="Allow full-screen alerts"
              chevron
              onPress={() => void host.call("calendar.alertsOpenSettings").catch(() => {})}
            /></If>
        </If>
        {/* The Feed: on for everybody since 12-30, so no trial of Labs any more; the computer holds the switch. */}
        <If when={feed() !== null}><SwitchRow testID="settings-feed" lead={tile("reader")} title="Feed" subtitle={feedSwitch().error || feed()?.trouble || feed()?.needs || undefined}
          checked={feedOn() || Boolean(feed()?.needs)} busy={feedSwitch().busy} onChange={chooseFeed} /></If>
        {/* What it spends stands beside its switch (owner 12-30). */}
        <If when={feed() !== null}><Row testID="settings-feed-cost" lead={tile("stats")} title="Feed cost" subtitle={FEED_SPENDS}
          below={<If when={feed()?.cost}>{(cost) => <Text testID="settings-feed-spent" class={`mt-0.5 ${dense({ phone: "text-sub", window: "text-mac-sub" })} text-muted-foreground`}>{feedCostLine(cost())}</Text>}</If>} /></If>
        {/* Friends, still a trial. iPhone use, Phone use and Outside agents are in Permissions. */}
        <Row testID="settings-friends" lead={tile("people")} title="Friends" value={friendsEnabled() ? "On" : "Off"} chevron onPress={() => props.nav.push({ name: "settings-friends" })} />
      </Section>

      <If when={isMacApp()}><MacConnectionsSection /></If>

      {/* Labs: first-level features still being tried, off until turned on; the current computer holds each switch, but for Early updates, which is this phone's. */}
      <If when={cardsSwitch().enabled !== null || comicsSwitch().enabled !== null || earlyUpdatesOffered}>
        <Section title="Labs" testID="settings-labs">
          <If when={earlyUpdatesOffered}><SwitchRow testID="labs-early" lead={tile("refresh")} title="Early updates" checked={earlyUpdates()} busy={changingEarly()} onChange={(on) => void chooseEarly(on)} /></If>
          <If when={cardsSwitch().enabled !== null}><SwitchRow testID="labs-cards" lead={tile("flask")} title="Interactive cards" subtitle={cardsSwitch().error || undefined}
            checked={cardsOn()} busy={cardsSwitch().busy} onChange={chooseCards} /></If>
          <If when={comicsSwitch().enabled !== null}><SwitchRow testID="labs-comics" lead={tile("paw")} title="Comics" subtitle={comicsSwitch().error || comicsSwitch().say || undefined}
            checked={comicsOn()} busy={comicsSwitch().busy} onChange={chooseComics} /></If>
        </Section>
      </If>

      {/* Usage counts: the current computer holds the switch, for itself and its phones; an older Mewla has none. */}
      <Section title="Privacy" testID="settings-privacy">
        <If when={usageState().enabled !== null}><SwitchRow
          testID="usage-counts"
          lead={tile("stats")}
          title="Share anonymous usage counts"
          subtitle={usageState().error || undefined}
          checked={usageState().enabled === true}
          busy={usageState().busy}
          disabled={usageState().locked !== ""}
          onChange={chooseUsage}
        /></If>
        <Row lead={tile("shield-check")} title="Privacy Policy" chevron onPress={() => void openUrl(PRIVACY_URL)} />
      </Section>

      {/* This app's version, its update right under it (owner 12-17: the update is About's, never a card of its own). */}
      <Section title="About" testID="settings-about">
        {/* Mewla for Mac: its version and its update in one row (update/desktopUpdate). */}
        <If when={isMacApp()} else={<>
          <Row testID="settings-version" lead={tile("info")} title="Mewla" subtitle={runningBuild()} value={`Version ${manifest.version}`} accessibilityLabel={`Mewla, Version ${manifest.version}`} />
          <AboutUpdateRow />
        </>}><MacVersionRow /></If>
        <MovedRow />
        <Row testID="settings-whats-new" lead={tile("bulb")} title="What's new" chevron onPress={() => openWhatsNew()} />
        <Row lead={tile("help")} title="Support" chevron onPress={() => void openUrl(SUPPORT_URL)} />
        <Row testID="settings-licenses" lead={tile("book")} title="Open-source Licenses" chevron onPress={() => props.nav.push({ name: "settings-licenses" })} />
      </Section>
      <View class="h-6" />
      <Sheet testID="appearance-sheet" open={choosingAppearance} onClose={() => choosingAppearance.set(false)} title="Appearance">
        <View testID="appearance" role="radiogroup" accessibilityLabel="Appearance" class="px-4">
          <View class="overflow-hidden rounded-(--radius-group) bg-sheet-surface">
            <View class="-mb-px">
              {APPEARANCE_CHOICES.map((choice) => (
                <Row testID={`appearance-${choice.key}`} role="radio" title={choice.label} check={appearance() === choice.key} selected={appearance() === choice.key}
                  onPress={() => { chooseAppearance(choice.key); choosingAppearance.set(false); }} />
              ))}
            </View>
          </View>
        </View>
      </Sheet>
    </Page>
  );
}
