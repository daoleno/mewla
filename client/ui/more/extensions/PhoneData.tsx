import { cleanup, effect, lifecycle, openUrl, platform, signal, untracked, View } from "nsh";
import type { PluginAccount } from "../../../core/extensions/connections";
import { allowedShare, couldShare, KINDS, sharedBy, type PhoneKind, type PhoneLook } from "../../../core/phone/data";
import { serverDisplayName } from "../../../core/extensions/serverDisplayName";
import { confirmDestructive, EmptyState, Notice, Row, RowButton, Section, Spinner } from "../../kit/kit";
import { StateLine, tile } from "../../kit/RowTile";
import { connectPhoneKind, disconnectPhoneKind, lookAtPhoneKind, openPhoneData, phoneDataHere, phoneKinds } from "../../phone/data";
import { daemonName } from "../daemon";
import { PRIVACY_URL } from "../settings/Settings";
import { connection } from "../../session";
import { flowState, plugins } from "./plugins";

const computer = () => serverDisplayName(daemonName(), "This computer");

/** Whether this phone itself has something connected, which its own rows show better than the computer's account. */
export const phoneShowsItself = (): boolean => phoneDataHere() === true && (phoneKinds() ?? []).some((k) => k.state === "connected" || k.state === "taken_back");

/**
 * Extensions, Phone: the kinds of data on this phone the current computer may ask about. Each is connected by itself,
 * through the system's own sheet, and taken back here. Elsewhere than on a phone that can do it, only where it is done.
 */
export function PhoneDataPanel(props: { account: PluginAccount | null }) {
  const error = signal("");
  return (
    <View>
      <If when={error()}>{(text) => <Notice testID="phone-data-error" tone="failed" title="That did not work" detail={text()} />}</If>
      <If when={phoneShowsItself() && props.account && !props.account.enabled}>
        <Notice testID="phone-data-off" tone="info" title={`Turned off on ${computer()}`} action="Turn on" busy={flowState().running === `enabled:${props.account?.id}`} onAction={() => props.account && plugins()?.setEnabled(props.account, true)} />
      </If>
      <If when={phoneDataHere() !== false} else={<If when={!props.account}><Elsewhere /></If>}>
        <If when={phoneKinds()} else={<EmptyState busy title="Reading this phone" />}>
          {(kinds) => (
            <View>
              <Each of={kinds()} key={(k) => k.kind}>{(k) => <Kind kind={k()} onError={(text) => error.set(text)} />}</Each>
              <Section title="Your data">
                <Row title="Linked computers" value="Can ask too" />
                <Row title="Answers go through" value="Your agent's model" />
                <Row testID="phone-data-privacy" title="Privacy policy" chevron onPress={() => void openUrl(`${PRIVACY_URL}#phone-data`).catch(() => {})} />
              </Section>
            </View>
          )}
        </If>
      </If>
    </View>
  );
}

/** This client cannot connect it: where it is done. */
function Elsewhere() {
  if (platform.os === "ios") return <EmptyState testID="phone-data-elsewhere" icon="phone" title="Not on iPhone yet" />;
  if (platform.os === "android") return <EmptyState testID="phone-data-elsewhere" icon="phone" title="Not in this version of Mewla yet" />;
  return <EmptyState testID="phone-data-elsewhere" icon="phone" title="Connect it on your phone" detail="Open Mewla on your Android phone, then Extensions, Phone." />;
}

function Kind(props: { kind: PhoneKind; onError: (text: string) => void }) {
  const words = KINDS[untracked(() => props.kind.kind)]!;
  const id = untracked(() => props.kind.kind);
  const working = signal(false);
  const act = async (work: () => Promise<unknown>) => {
    if (working()) return;
    working.set(true);
    props.onError("");
    try {
      await work();
    } catch (reason) {
      props.onError(reason instanceof Error && reason.message ? reason.message : "Try again");
    } finally {
      working.set(false);
    }
  };
  const state = () => props.kind.state;
  /** The row's one button. */
  const fix = (): { label: string; run: () => Promise<unknown> } | null => {
    if (state() === "off") return { label: "Connect", run: () => connectPhoneKind(id) };
    if (state() === "taken_back") return { label: "Allow", run: () => connectPhoneKind(id) };
    if (state() === "update") return { label: "Update", run: () => openPhoneData(id, "update") };
    return null;
  };
  const trouble = () => (state() === "taken_back" ? "Permission taken back" : state() === "update" ? words.update : undefined);
  const on = () => state() === "connected";
  return (
    <View testID={`phone-${id}`}>
      <Section>
        <Row
          testID={`phone-${id}-row`}
          lead={tile(words.icon)}
          title={words.name}
          subtitle={trouble()}
          subtitleTone="warn"
          value={state() === "unsupported" ? "Not on this phone" : undefined}
          trailing={
            <If when={fix()} else={<If when={on()}><StateLine testID={`phone-${id}-state`} tone="ok" label="Connected" /></If>}>
              {(f) => <RowButton testID={`${id}-connect`} label={f().label} accessibilityLabel={`${f().label} ${words.name}`} busy={working()} onPress={() => void act(f().run)} />}
            </If>
          }
        />
        <If when={on()}>
          <Row testID={`phone-${id}-allowed`} title="Mewla may read" value={allowedShare(props.kind)} chevron onPress={() => void act(() => openPhoneData(id, "permissions"))} />
          <If when={!props.kind.background}><Row testID={`phone-${id}-closed`} title="With Mewla closed" value="Not allowed" chevron onPress={() => void act(() => openPhoneData(id, "permissions"))} /></If>
        </If>
        <If when={state() !== "unsupported"}>
          <Row title="Access" value={words.access} />
          <If when={words.deleting}>{(who) => <Row title="Deleting" value={who()} />}</If>
          <Row title={`Kept on ${computer()}`} value={words.kept} />
        </If>
      </Section>
      <If when={on() && words.shared}><SharedBy kind={id} onOpen={(app) => void act(() => openPhoneData(id, "share", app))} /></If>
      <If when={on() || state() === "taken_back"}>
        <Section>
          <Row
            testID={`${id}-disconnect`}
            title="Disconnect"
            destructive
            disabled={working()}
            onPress={() => void (async () => {
              const copy = connection() === "connected" ? `${computer()} deletes its copy.` : `${computer()} cannot be reached: it deletes its copy when Mewla next connects to it, and after ${words.keptAtMost} at the latest.`;
              if (!(await confirmDestructive(`Disconnect ${words.name}?`, `Mewla stops reading it. ${copy} Answers already in your chats stay.`, "Disconnect"))) return;
              await act(() => disconnectPhoneKind(id));
            })()}
          />
        </Section>
      </If>
    </View>
  );
}

/** The apps behind the data and how new it is; with none, the apps on this phone that have to share first. */
function SharedBy(props: { kind: string; onOpen: (app: string) => void }) {
  const look = signal<PhoneLook | null>(null);
  const failed = signal(false);
  const kind = untracked(() => props.kind);
  let live = true;
  cleanup(() => (live = false));
  // Read again when the person comes back from the other app's page.
  effect(() => {
    if (lifecycle() !== "active") return;
    untracked(() => void lookAtPhoneKind(kind).then(
      (read) => {
        if (!live) return;
        look.set(read);
        failed.set(false);
      },
      () => live && look() === null && failed.set(true),
    ));
  });
  const sharing = () => (look() ? sharedBy(kind, look()!, Date.now()) : []);
  const could = () => (look() ? couldShare(look()!) : []);
  return (
    <View>
      <If when={failed()}><Notice testID="phone-look-failed" tone="failed" title="Could not read Health Connect" /></If>
      <If when={!look() && !failed()}><Section title="Shared by"><Row title="Apps" trailing={<Spinner size={16} />} /></Section></If>
      <If when={look()}>
        <Section title="Shared by">
          <Each of={sharing()} key={(s) => s.package}>{(s) => <Row testID={`shared-${s().package}`} title={s().app} titleOneLine subtitle={s().what} value={s().newest} />}</Each>
          <If when={!sharing().length}><Row testID="shared-none" title="No app yet" subtitle={could().length ? undefined : "In the app your watch or band uses, turn on Health Connect."} /></If>
        </Section>
        <If when={could().length}>
          <Section title="Can share">
            <Each of={could()} key={(a) => `${a.package}:${a.allowed}`}>
              {(a) => <Row testID={`could-${a().package}`} title={a().app} titleOneLine subtitle={a().allowed ? "Allowed, nothing yet" : "Not allowed yet"} trailing={<RowButton label="Open" accessibilityLabel={`Open sharing for ${a().app}`} onPress={() => props.onOpen(a().package)} />} />}
            </Each>
          </Section>
        </If>
      </If>
    </View>
  );
}
