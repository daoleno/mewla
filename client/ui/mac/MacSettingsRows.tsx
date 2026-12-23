import { cleanup, effect, keymap, signal, Text, untracked, View } from "nsh";
import { getAgentUse, getWatch, setWatch, type AgentUseStatus, type WatchSwitch } from "../../core/settings/computer";
import { grantOf, grantRow } from "../../core/settings/macGrants";
import { anywhereAddress, noWifiWords } from "../../core/mac/thisMac";
import { itemNames } from "../../core/permissions/items";
import { desktopUpdateControl } from "../../core/update/desktopUpdate";
import { Meter, Row, RowButton, Section, SwitchRow } from "../kit/kit";
import { tile } from "../kit/RowTile";
import manifest from "../nsh.json";
import { openPermissions } from "../permissions/jump";
import { connection, current } from "../session";
import { appUpdateOwner } from "../update/update";
import { quickScreen, readQuickScreenState, setQuickScreen } from "./glance";
import { daemonPairing, isThisMac, setMacLAN, type DaemonPairing } from "./local";
import { atLogin, readStartAtLogin, setStartAtLogin } from "./login";
import { macShortcut, ShortcutRecorder } from "./QuickChatShortcut";

/**
 * Mewla for Mac's own rows in the one Settings (owner 12-17: ⌘,, the menu's Settings…, the gear and the cat reach the
 * same place; the Settings window is gone). Each sits in the group a person would look in: Start at login, Quick chat
 * and Screen in Quick Chat in General; Watch in Agents; how phones reach this Mac in Connections; the version with its
 * update in About. This Mac's rows show while this Mac is the computer in use.
 */

/** General: Start at login, Quick chat's key, and Screen in Quick Chat with what it still needs. */
export function MacGeneralRows() {
  readStartAtLogin();
  // A click on the key cap records a new one.
  const recording = signal(false);
  return (
    <>
      <SwitchRow testID="mac-settings-login" lead={tile("power")} title="Start at login" checked={atLogin()} onChange={(on) => void setStartAtLogin(on)} />
      <Row lead={tile("keyboard")} title="Quick chat" accessibilityLabel={macShortcut() ? `Quick chat, ${keymap.label(macShortcut()!)}` : "Quick chat, held by another app"}
        trailing={<ShortcutRecorder compact testID="mac-settings-shortcut" recording={recording} onRecording={(on) => recording.set(on)} />} />
      <QuickScreenRows />
    </>
  );
}

/**
 * Screen in Quick Chat (mac/glance.ts), off until turned on: Quick Chat reads the window it opens over, and Brain may
 * act on the screen. Turned on, Mewla takes the person to Permissions at the first grant it lacks; a line says what it
 * still needs, with Open, until both count.
 */
function QuickScreenRows() {
  const agentUse = signal<AgentUseStatus | null>(null);
  const read = () => {
    const server = untracked(current);
    if (!server || !isThisMac(server)) return;
    void readQuickScreenState();
    void getAgentUse(server).then((status) => agentUse.set(status)).catch(() => agentUse.set(null));
  };
  effect(() => {
    if (connection() !== "connected" || !isThisMac(current())) return;
    untracked(read);
    // macOS gives no event for a grant: read again while the page is open.
    const timer = setInterval(read, 3_000);
    cleanup(() => clearInterval(timer));
  });
  const grants = ["accessibility", "screen_recording"] as const;
  const row = (id: string) => grantRow(grantOf(agentUse()?.computer?.permissions, id)?.state);
  const missing = () => grants.filter((id) => row(id) !== "allowed");
  const turn = (on: boolean) => {
    void setQuickScreen(on).then(() => {
      const first = untracked(missing)[0];
      if (on && first) openPermissions({ item: first });
    }).catch((error) => {
      console.warn("quick screen:", error);
      read();
    });
  };
  return (
    <If when={isThisMac(current()) && quickScreen()}><>
      <SwitchRow testID="mac-quick-screen" lead={tile("desktop")} title="Screen in Quick Chat" checked={quickScreen()?.enabled === true} onChange={turn} />
      <If when={quickScreen()?.enabled && agentUse() && missing().length > 0}>
        <Row testID="mac-quick-screen-needs" lead={tile("alert-circle")} title={`Needs ${itemNames(missing())}`}
          trailing={<RowButton testID="mac-quick-screen-open" label="Open" accessibilityLabel={`Open Permissions: ${itemNames(missing())}`} onPress={() => openPermissions({ item: missing()[0] })} />} />
      </If>
    </></If>
  );
}

/** Agents: Watch's switch on this Mac's daemon; nothing for a daemon without /watch, or another computer. */
export function MacWatchRow() {
  const watch = signal<WatchSwitch | null>(null);
  const readWatch = () => {
    const server = untracked(current);
    if (server && isThisMac(server)) void getWatch(server).then((status) => watch.set(status)).catch(() => watch.set(null));
  };
  effect(() => {
    if (connection() === "connected" && isThisMac(current())) untracked(readWatch);
  });
  const turnWatch = (on: boolean) => {
    const server = untracked(current);
    if (!server) return;
    watch.set({ enabled: on });
    void setWatch(server, on).then((status) => watch.set(status)).catch((error) => {
      console.warn("watch:", error);
      readWatch();
    });
  };
  return (
    <If when={isThisMac(current()) ? watch() : null}>{(on) =>
      <SwitchRow testID="mac-access-watch" lead={tile("eye")} title="Notice what changes in your projects" checked={on().enabled} onChange={turnWatch} />
    }</If>
  );
}

/** Connections: where phones reach this Mac, and trusted LAN access while it is on. */
export function MacConnectionsSection() {
  const pairing = signal<DaemonPairing | null>(null);
  const changing = signal(false);
  const error = signal("");
  const turnOffLAN = async () => {
    if (changing()) return;
    changing.set(true);
    error.set("");
    try {
      await setMacLAN(false);
      pairing.set(await daemonPairing());
    } catch (cause) {
      error.set(cause instanceof Error ? cause.message : String(cause));
    } finally {
      changing.set(false);
    }
  };
  effect(() => {
    if (connection() !== "connected" || !isThisMac(current())) return;
    untracked(() => {
      void daemonPairing().then((next) => pairing.set(next)).catch(() => pairing.set(null));
    });
  });
  const host = (address?: string) => (address ? address.replace(/^[a-z]+:\/\//, "").replace(/\/$/, "") : "");
  return (
    <If when={isThisMac(current())}>
      <Section title="Connections" testID="settings-connections">
        <Row testID="mac-settings-remote" lead={tile("cloud")} title="Anywhere" value={host(anywhereAddress(pairing())) || "Off"} />
        <Row testID="mac-settings-wifi" lead={tile("radio")} title="This Wi‑Fi" value={host(pairing()?.wifi_address) || noWifiWords(pairing())} />
        <If when={pairing()?.mac_lan}>
          <Row lead={tile("lock-open")} title="Trusted LAN access" trailing={<RowButton testID="mac-lan-off" label={changing() ? "Turning off…" : "Turn off LAN"} onPress={() => void turnOffLAN()} />} />
        </If>
        <If when={error()}>{(message) => <View class="px-4 py-2"><Text class="text-sub">{message()}</Text></View>}</If>
      </Section>
    </If>
  );
}

/**
 * "Mewla X" and this app's update in one control (owner 12-17: no way to check from Settings): Check for updates (Up
 * to date once it found none), busy while it looks, the download's share, Restart to update once a newer Mewla is
 * ready, Try again with why it failed. Nothing for a build with no update source (Mewla Dev).
 */
export function MacVersionRow() {
  const control = () => desktopUpdateControl(appUpdateOwner().state());
  return (
    <Row testID="mac-settings-version" lead={tile("info")} title={`Mewla ${manifest.version}`} subtitle={control()?.detail}
      value={control()?.value}
      trailing={<If when={control()?.label} else={<If when={control()?.progress !== undefined}><View style={{ width: 64 }}><Meter share={control()!.progress!} tone="meter" height={4} /></View></If>}>{(label) =>
        <RowButton testID="mac-settings-update" label={label()} busy={control()?.busy} onPress={() => appUpdateOwner().press()} />}</If>} />
  );
}
