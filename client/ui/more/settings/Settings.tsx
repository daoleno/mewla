import { effect, host, openUrl, platform, signal, Storage, setColorScheme, untracked, View, lifecycle } from "nsh";
import { openWhatsNew } from "../../whatsnew/state";
import { loadStrongAlerts, setStrongAlerts, strongAlerts } from "../../calendar/state";
import manifest from "../../nsh.json";
import { daemon } from "../daemon";
import { Page, Row, RowButton, Section, SwitchRow } from "../../kit/kit";
import { tile } from "../../kit/RowTile";
import { followFriends, friendsEnabled } from "../friends/state";
import { pet } from "../../pets/pets";
import { followVirtualScreen, virtualScreenState } from "../screen/VirtualScreen";
import type { PageNav } from "../routes";
import { current } from "../../session";
import { AboutUpdateRow } from "../../update/AboutUpdateRow";
import { markAppUpdateSeen, markMovedSeen, movedCard } from "../../update/hint";
import { MovedCard, MovedRow } from "../../update/MovedRows";
import { appUpdateWaiting } from "../../update/update";
import { chooseUsage, followUsage, usageLockedText, usageState } from "./usage";
import { computerAgentUse } from "../../computer/state";
import { offCount } from "../../../core/permissions/items";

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
 * offer: the Calendar section goes there (as v0.3.1). Labs stays for Friends,
 * whose account is the computer's.
 */
const onWeb = () => platform.os === "web";

export const PRIVACY_URL = "https://mewla.ai/privacy/";
export const SUPPORT_URL = "https://mewla.ai/support/";

/**
 * Settings: what this phone decides and what this app connects to, then About. The computers
 * (which one is in use, pairing, each one's details) are on the cat's computer page.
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
  followFriends();
  if (!onWeb()) void loadStrongAlerts();
  followVirtualScreen();
  followUsage();
  // Back from Android's settings: ask again whether the lock-screen alert is allowed.
  effect(() => {
    if (lifecycle() === "active") untracked(readAlertCapabilities);
  });
  return (
    <Page display title="Settings" testID="settings">
      {/* While this app's update waits, its row comes first (About is at the page's end); then it is About's again. */}
      <If when={appUpdateWaiting()}><Section testID="settings-update"><AboutUpdateRow /></Section></If>
      <If when={movedCard()}><Section testID="settings-moved"><MovedCard /></Section></If>
      {/* Every permission of the computer in use, in one place (DESIGN mewla-permissions-settings-1214). */}
      <Section>
        <Row testID="settings-permissions" lead={tile("shield-check")} title="Permissions" value={current() ? offCount(computerAgentUse()) : "No current server"}
          disabled={!current()} chevron onPress={current() ? () => props.nav.push({ name: "settings-permissions" }) : undefined} />
      </Section>
      <Section title="Agents">
        <Row
          testID="settings-providers"
          lead={tile("key")}
          title="Model Providers"
          subtitle={current() ? undefined : "No current server"}
          accessibilityHint="Choose how Codex and Claude connect to models"
          chevron
          onPress={() => props.nav.push({ name: "settings-providers" })}
        />
        <If when={daemon() && !virtualScreenState().unsupported}><Row testID="settings-virtual-screen" lead={tile("desktop")} title="Virtual screen" value={virtualScreenState().enabled ? "On" : virtualScreenState().enabled === false ? "Off" : undefined} chevron onPress={() => props.nav.push({ name: "settings-virtual-screen" })} /></If>
      </Section>

      {/* Labs: Friends, still a trial. iPhone use, Phone use and Outside agents are in Permissions. */}
      <Section title="Labs">
        <Row testID="settings-friends" lead={tile("people")} title="Friends" value={friendsEnabled() ? "On" : "Off"} chevron onPress={() => props.nav.push({ name: "settings-friends" })} />
      </Section>

      <If when={!onWeb()}><Section title="Calendar">
          <SwitchRow testID="strong-alerts" lead={tile("bell")} title="Strong calendar alerts" checked={strongAlerts()} onChange={(on) => void setStrongAlerts(on)} />
          <If when={platform.os === "android" && strongAlerts() && fullScreenAllowed() === false}><Row
              testID="full-screen-alerts"
              lead={tile("lock")}
              title="Allow full-screen alerts"
              chevron
              onPress={() => void host.call("calendar.alertsOpenSettings").catch(() => {})}
            /></If>
        </Section></If>

      <Section title="Appearance">
        {(["system", "light", "dark"] as const).map((choice) => (
          <Row
            testID={`appearance-${choice}`}
            lead={tile(choice === "system" ? "contrast" : choice === "light" ? "sun" : "moon")}
            title={choice === "system" ? "Auto" : choice === "light" ? "Light" : "Dark"}
            check={appearance() === choice}
            role="radio"
            selected={appearance() === choice}
            onPress={() => chooseAppearance(choice)}
          />
        ))}
      </Section>

      <Section title="Pet">
        <Row testID="settings-pet" lead={{ kind: "art", src: pet().art.portrait }} title="Pet" value={pet().name} chevron onPress={() => props.nav.push({ name: "settings-pet" })} />
      </Section>

      {/* Usage counts: the current computer holds the switch, for itself and its phones; an older Mewla has none. */}
      <If when={usageState().enabled !== null}><Section title="Privacy">
        <SwitchRow
          testID="usage-counts"
          lead={tile("stats")}
          title="Share anonymous usage counts"
          subtitle={usageLockedText(usageState().locked) || usageState().error || undefined}
          checked={usageState().enabled === true}
          busy={usageState().busy}
          disabled={usageState().locked !== ""}
          onChange={chooseUsage}
        />
      </Section></If>

      <Section title="About">
        <Row lead={tile("info")} title="Mewla" value={`Version ${manifest.version}`} accessibilityLabel={`Mewla, Version ${manifest.version}`} />
        <Row testID="settings-whats-new" lead={tile("bulb")} title="What's new" chevron onPress={() => openWhatsNew()} />
        <If when={!appUpdateWaiting()}><AboutUpdateRow /></If>
        <MovedRow />
        <Row lead={tile("shield-check")} title="Privacy Policy" chevron onPress={() => void openUrl(PRIVACY_URL)} />
        <Row lead={tile("help")} title="Support" chevron onPress={() => void openUrl(SUPPORT_URL)} />
        <Row testID="settings-licenses" lead={tile("book")} title="Open-source Licenses" chevron onPress={() => props.nav.push({ name: "settings-licenses" })} />
      </Section>
      <View class="h-6" />
    </Page>
  );
}
