import { effect, lifecycle, openUrl, platform, Scroll, signal, Text, untracked, View } from "nsh";
import type { JSX } from "nsh";
import type { PluginAccount } from "../../../core/extensions/connections";
import { allowedShare, couldShare, isConnected, KINDS, pageKinds, sharedBy, type PhoneAssistant, type PhoneKind } from "../../../core/phone/data";
import { serverDisplayName } from "../../../core/extensions/serverDisplayName";
import { confirmDestructive, EmptyState, Notice, PillButton, Row, RowButton, Section, Spinner } from "../../kit/kit";
import { StateLine, tile } from "../../kit/RowTile";
import { Sheet, SheetRoom } from "../../kit/Sheet";
import { connectPhoneKind, disconnectPhoneKind, lookAtPhoneKind, openPhoneAssistant, openPhoneData, phoneAssistant, phoneDataHere, phoneKinds, phoneLooks, wantedKind } from "../../phone/data";
import { appBuild } from "../../appBuild";
import { daemonName } from "../daemon";
import { PRIVACY_URL } from "../settings/Settings";
import { dismissAsk } from "../../../core/timeline/asks";
import { asks } from "../../home/asks";
import { connection, currentTransport } from "../../session";
import { flowState, plugins } from "./plugins";

const computer = () => serverDisplayName(daemonName(), "This computer");

/** Whether this phone itself has something connected, which its own rows show better than the computer's account. */
export const phoneShowsItself = (): boolean => phoneDataHere() === true && (phoneKinds() ?? []).some(isConnected);

/** What a kind's row and its sheet do: one thing at a time, and what went wrong said where the person is. */
interface Acting {
  busy: () => string | null;
  error: () => string;
  run: (kind: string, work: () => Promise<unknown>) => Promise<void>;
  /** The person tapped Connect or Allow, on the kind's row or its sheet. */
  connect: (kind: string) => void;
}

/** Google Play has an app say what it reads and where that goes right before Android asks, so there every Connect goes through the kind's sheet. */
const saysFirst = () => appBuild().channel === "play";

/**
 * Extensions, Phone: the kinds of data on this phone the current computer may ask about, one row each, the ones wanted most in front. A row connects
 * its kind through the system's own sheet, then shows what Mewla may read and opens the kind's sheet, where that is
 * changed or taken back. Where the data goes is the same for every kind and said once, behind Your data.
 */
export function PhoneDataPanel(props: { account: PluginAccount | null }) {
  const busy = signal<string | null>(null);
  const error = signal("");
  const acting: Acting = {
    busy,
    error,
    run: async (kind, work) => {
      if (busy()) return;
      busy.set(kind);
      error.set("");
      try {
        await work();
      } catch (reason) {
        error.set(reason instanceof Error && reason.message ? reason.message : "Try again");
      } finally {
        busy.set(null);
      }
    },
    connect: (kind) => {
      if (!saysFirst()) return void acting.run(kind, () => connectKind(kind));
      show(null);
      wanted.set(kind);
    },
  };
  const opened = signal<string | null>(null);
  const yourData = signal(false);
  // A kind Brain's button or a link brought the person to (ui/phone/data.ts wantedKind): shown, and connected by nobody but them.
  const wanted = signal<string | null>(null);
  const wantedNow = () => (phoneKinds() ?? []).find((k) => k.kind === wanted()) ?? null;
  effect(() => {
    const kind = wantedKind();
    if (!kind || !phoneKinds()) return;
    untracked(() => {
      wantedKind.set(null);
      const now = (phoneKinds() ?? []).find((k) => k.kind === kind);
      if (now?.state === "connected") show(kind);
      else wanted.set(kind);
    });
  });
  effect(() => {
    if (wantedNow()?.state === "connected") untracked(() => wanted.set(null));
  });
  // The open sheet's kind; gone from it when the kind was disconnected.
  const openKind = () => (phoneKinds() ?? []).find((k) => k.kind === opened() && isConnected(k)) ?? null;
  // Disconnected, its sheet closed for good: connecting the kind again does not bring it back.
  effect(() => {
    if (opened() && phoneKinds() && !openKind()) opened.set(null);
  });
  /** The kinds behind More are shown, until the page is left. */
  const more = signal(false);
  const row = (kind: () => PhoneKind) => <KindRow kind={kind()} acting={acting} onOpen={() => show(kind().kind)} />;
  const show = (kind: string | null) => {
    error.set("");
    opened.set(kind);
  };
  return (
    <View>
      <If when={openKind() ? "" : error()}>{(text) => <Notice testID="phone-data-error" tone="failed" title="That did not work" detail={text()} />}</If>
      <If when={phoneShowsItself() && props.account && !props.account.enabled}>
        <Notice testID="phone-data-off" tone="info" title={`Turned off on ${computer()}`} action="Turn on" busy={flowState().running === `enabled:${props.account?.id}`} onAction={() => props.account && plugins()?.setEnabled(props.account, true)} />
      </If>
      <If when={phoneDataHere() !== false} else={<If when={!props.account}><Elsewhere /></If>}>
        <If when={phoneKinds()} else={<EmptyState busy title="Reading this phone" />}>
          {(kinds) => (
            <View>
              <Section>
                <Each of={pageKinds(kinds()).front} key={(k) => k.kind}>{row}</Each>
                <If when={pageKinds(kinds()).more.length}>
                  <If when={more()} else={<Row testID="phone-more" lead={tile("more-horizontal")} title="More" chevron onPress={() => more.set(true)} />}>
                    <Each of={pageKinds(kinds()).more} key={(k) => k.kind}>{row}</Each>
                  </If>
                </If>
              </Section>
              <If when={phoneAssistant()}>{(assistant) => <Section><AssistantRow assistant={assistant()} acting={acting} /></Section>}</If>
              <Section>
                <Row testID="phone-your-data" lead={tile("shield-check")} title="Your data" chevron onPress={() => yourData.set(true)} />
              </Section>
            </View>
          )}
        </If>
      </If>
      <Sheet testID="phone-kind-sheet" open={() => openKind() !== null} onClose={() => show(null)} title={() => KINDS[openKind()?.kind ?? ""]?.name ?? ""}>
        <If when={openKind()}>{(kind) => <KindSheet kind={kind()} acting={acting} />}</If>
      </Sheet>
      <Sheet testID="phone-wanted-sheet" open={() => wantedNow() !== null} onClose={() => { error.set(""); wanted.set(null); }} title={() => KINDS[wantedNow()?.kind ?? ""]?.name ?? ""}>
        <If when={wantedNow()}>{(kind) => <WantedSheet kind={kind()} acting={acting} />}</If>
      </Sheet>
      <Sheet testID="phone-your-data-sheet" open={yourData} onClose={() => yourData.set(false)} title="Your data">
        <YourData />
      </Sheet>
    </View>
  );
}

const takesPlace = (assistant: PhoneAssistant | null): string | undefined => (assistant && !assistant.held && assistant.holder ? assistant.holder : undefined);

/** Mewla as the phone's default assistant: chosen, and given back, on Android's own page. */
function AssistantRow(props: { assistant: PhoneAssistant; acting: Acting }) {
  const open = () => void props.acting.run("assistant", openPhoneAssistant);
  // A row takes its press when it is made (KindRow).
  return (
    <If when={props.assistant.held} else={
      <Row testID="phone-assistant" lead={tile("chatbox-dots")} title="Default assistant" subtitle={takesPlace(props.assistant) ? `Takes the place of ${takesPlace(props.assistant)}` : undefined}
        trailing={<RowButton testID="assistant-choose" label="Choose" accessibilityLabel="Choose the default assistant" busy={props.acting.busy() === "assistant"} onPress={open} />} />
    }>
      <Row testID="phone-assistant" lead={tile("chatbox-dots")} title="Default assistant" value="Mewla" chevron onPress={open} />
    </If>
  );
}

/** Where every kind's data goes: the same for all of them, so said once. */
function YourData() {
  return (
    <SheetBody>
      <Section flush sheet>
        <Row title={`Copies on ${computer()}`} value="Up to 7 days" />
        <Row title="Linked computers" value="Can ask too" />
        <Row title="Answers go through" value="Your agent's model" />
        <Row title="Deleting on this phone" value="Android asks you" />
        <Row testID="phone-data-privacy" title="Privacy policy" chevron onPress={() => void openUrl(`${PRIVACY_URL}#phone-data`).catch(() => {})} />
      </Section>
    </SheetBody>
  );
}

/** What a sheet of this page shows, scrolling in the room the sheet leaves. */
function SheetBody(props: { children: JSX.Element }) {
  const room = SheetRoom();
  return <Scroll keyboardShouldPersistTaps="handled" style={{ maxHeight: room() }}><View class="px-4 pb-2">{props.children}</View></Scroll>;
}

/** This client cannot connect it: where it is done. */
function Elsewhere() {
  if (platform.os === "ios") return <EmptyState testID="phone-data-elsewhere" icon="phone" title="Not on iPhone yet" />;
  // Android: a build without it does not offer the page (phoneDataOffered).
  if (platform.os === "android") return null;
  return <EmptyState testID="phone-data-elsewhere" icon="phone" title="Connect it in Mewla on your Android phone" />;
}

/** What gets a kind that is not connected going; null when nothing here does. */
function fixOf({ kind, state }: PhoneKind): { label: string; run: () => Promise<unknown> } | null {
  if (state === "off") return { label: "Connect", run: () => connectKind(kind) };
  if (state === "taken_back") return { label: "Allow", run: () => connectKind(kind) };
  if (state === "locked") return { label: "Unlock", run: () => openPhoneData(kind, "permissions") };
  if (state === "assistant") return { label: "Choose", run: openPhoneAssistant };
  if (state === "update") return { label: "Update", run: () => openPhoneData(kind, "update") };
  return null;
}

function troubleOf({ kind, state }: PhoneKind): string | undefined {
  if (state === "taken_back") return "Permission taken back";
  if (state === "old_computer") return `Update Mewla on ${computer()} first`;
  if (state === "locked") return "In App info: ⋮, then Allow restricted settings";
  if (state === "assistant") return "Needs Mewla as the default assistant";
  return state === "update" ? KINDS[kind]?.update : undefined;
}

/** Connects a kind. A no to Android's question is also the no to Brain, when it asked for that kind: it is not offered again. */
async function connectKind(kind: string): Promise<void> {
  await connectPhoneKind(kind);
  // A page of Android's settings left as it was is no answer.
  if (KINDS[kind]?.settings || phoneKinds()?.find((k) => k.kind === kind)?.state !== "off") return;
  const ask = asks().find((item) => item.state === "open" && item.connect === kind);
  const transport = currentTransport();
  if (ask && transport) await dismissAsk(transport, ask.id).catch(() => {});
}

/** A kind the person was brought to: what it would give, and Connect. */
function WantedSheet(props: { kind: PhoneKind; acting: Acting }) {
  const words = () => KINDS[props.kind.kind]!;
  const why = () => asks().find((item) => item.state === "open" && item.connect === props.kind.kind)?.question;
  return (
    <SheetBody>
      <If when={props.acting.error()}>{(text) => <Notice testID="phone-data-error" tone="failed" title="That did not work" detail={text()} />}</If>
      <If when={why()}>{(question) => <View class="px-4 pb-4"><Text testID="phone-wanted-why" class="text-body text-foreground">{question()}</Text></View>}</If>
      <Section flush sheet footer={troubleOf(props.kind) ?? words().note}>
        <If when={!words().onlyActs}><Row title="Agents may read" value={`Your ${words().name}`} /></If>
        <If when={words().acts}>{(acts) => <Row title={acts()} value="Asks first" />}</If>
        <If when={words().phoneKeeps}>{(time) => <Row title="Kept on this phone" value={time()} />}</If>
        <If when={saysFirst()}>
          <If when={!words().onlyActs}><Row title="With Mewla closed" value={props.kind.onlyOpen ? "No" : "Yes"} /></If>
          <If when={props.kind.state === "assistant" ? takesPlace(phoneAssistant()) : undefined}>{(holder) => <Row title="Takes the place of" value={holder()} />}</If>
          <Row title="Goes to" value={computer()} />
          <Row title="Answers go through" value="Your agent's model" />
        </If>
      </Section>
      <If when={fixOf(props.kind)}>{(fix) => (
        <View class="pt-4"><PillButton testID="phone-wanted-connect" title={fix().label} filled busy={props.acting.busy() === props.kind.kind} onPress={() => void props.acting.run(props.kind.kind, fix().run)} /></View>
      )}</If>
    </SheetBody>
  );
}

function KindRow(props: { kind: PhoneKind; acting: Acting; onOpen: () => void }) {
  const id = untracked(() => props.kind.kind);
  const words = KINDS[id]!;
  const state = () => props.kind.state;
  /** The row's one button. */
  const fix = () => fixOf(props.kind);
  const trouble = () => troubleOf(props.kind);
  // Read again when the person comes back from another app's page.
  effect(() => {
    if (words.shared && lifecycle() === "active" && state() === "connected") untracked(() => void lookAtPhoneKind(id));
  });
  // Connected, and no app has put anything there yet: its sheet has the way to them.
  const empty = () => {
    const look = phoneLooks()[id];
    return Boolean(words.shared && look && look !== "failed" && !look.sources.length);
  };
  // A row takes its press when it is made, so one that starts or stops opening its sheet is made anew.
  const row = (open?: () => void) => (
    <Row
      testID={`phone-${id}`}
      lead={tile(words.icon)}
      title={words.name}
      subtitle={trouble()}
      subtitleTone="warn"
      value={state() === "unsupported" ? "Not on this phone" : undefined}
      trailing={
        <If when={fix()} else={<If when={state() === "connected"}><StateLine testID={`phone-${id}-state`} tone={empty() ? "warn" : "off"} label={empty() ? "No data yet" : allowedShare(props.kind)} /></If>}>
          {(f) => <RowButton testID={`${id}-connect`} label={f().label} accessibilityLabel={`${f().label} ${words.name}`} busy={props.acting.busy() === id} onPress={() => (state() === "off" || state() === "taken_back" || state() === "assistant" ? props.acting.connect(id) : void props.acting.run(id, f().run))} />}
        </If>
      }
      chevron={Boolean(open)}
      onPress={open}
    />
  );
  return <If when={isConnected(props.kind)} else={row()}>{() => row(() => props.onOpen())}</If>;
}

/** One connected kind: what Mewla may read of it, who shares it, and the end of it. */
function KindSheet(props: { kind: PhoneKind; acting: Acting }) {
  const id = untracked(() => props.kind.kind);
  const words = KINDS[id]!;
  const act = (work: () => Promise<unknown>) => void props.acting.run(id, work);
  const on = () => props.kind.state === "connected";
  const disconnect = async () => {
    const copy = !words.keptAtMost ? "" : connection() === "connected" ? `${computer()} deletes its copy.` : `${computer()} cannot be reached: it deletes its copy when Mewla next connects to it, and after ${words.keptAtMost} at the latest.`;
    if (!(await confirmDestructive(`Disconnect ${words.name}?`, [words.onlyActs ? "Agents can no longer ask for it." : "Mewla stops reading it.", copy, words.settings ? "Android keeps the access until you turn it off in its settings." : "", words.stays].filter(Boolean).join(" "), "Disconnect"))) return;
    act(() => disconnectPhoneKind(id));
  };
  return (
    <SheetBody>
      <If when={props.acting.error()}>{(text) => <Notice testID="phone-data-error" tone="failed" title="That did not work" detail={text()} />}</If>
      <If when={on()} else={<If when={props.kind.state === "taken_back"}><Section flush sheet><Row testID={`phone-${id}-allow`} title="Mewla may read" value="Nothing" chevron onPress={() => props.acting.connect(id)} /></Section></If>}>
        <Section flush sheet footer={words.note}>
          <Row testID={`phone-${id}-allowed`} title={words.onlyActs ? "Allowed" : "Mewla may read"} value={allowedShare(props.kind)} chevron onPress={() => act(() => openPhoneData(id, "permissions"))} />
          <If when={!props.kind.background}><Row testID={`phone-${id}-closed`} title="With Mewla closed" value="Not allowed" chevron={!props.kind.onlyOpen} onPress={props.kind.onlyOpen ? undefined : () => act(() => openPhoneData(id, "background"))} /></If>
          <If when={words.acts}>{(acts) => <Row testID={`phone-${id}-acts`} title={acts()} value="Asks first" />}</If>
          <If when={words.phoneKeeps}>{(time) => <Row title="Kept on this phone" value={time()} />}</If>
        </Section>
      </If>
      <If when={on() && words.shared}><SharedBy kind={id} onOpen={(app) => act(() => openPhoneData(id, "share", app))} /></If>
      <Section sheet><Row testID={`${id}-disconnect`} title="Disconnect" destructive disabled={props.acting.busy() === id} onPress={() => void disconnect()} /></Section>
    </SheetBody>
  );
}

/** The apps behind the data and how new it is; with none, the apps on this phone that have to share first. */
function SharedBy(props: { kind: string; onOpen: (app: string) => void }) {
  const kind = untracked(() => props.kind);
  const failed = () => phoneLooks()[kind] === "failed";
  const look = () => {
    const read = phoneLooks()[kind];
    return read && read !== "failed" ? read : null;
  };
  const sharing = () => (look() ? sharedBy(kind, look()!, Date.now()) : []);
  const could = () => (look() ? couldShare(look()!) : []);
  return (
    <View>
      <If when={failed()}><Notice testID="phone-look-failed" tone="failed" title="Could not read Health Connect" /></If>
      <If when={!look() && !failed()}><Section sheet title="Shared by"><Row title="Apps" trailing={<Spinner size={16} />} /></Section></If>
      <If when={look()}>
        <Section sheet title="Shared by">
          <Each of={sharing()} key={(s) => s.package}>{(s) => <Row testID={`shared-${s().package}`} title={s().app} titleOneLine subtitle={s().what} value={s().newest} />}</Each>
          <If when={!sharing().length}><Row testID="shared-none" title="No app yet" /></If>
        </Section>
        <If when={could().length}>
          <Section sheet title="Nothing shared yet">
            <Each of={could()} key={(a) => `${a.package}:${a.allowed}`}>
              {(a) => <Row testID={`could-${a().package}`} title={a().app} titleOneLine subtitle={a().allowed ? "Allowed, nothing yet" : "Not allowed yet"} trailing={<RowButton label="Open" accessibilityLabel={`Open sharing for ${a().app}`} onPress={() => props.onOpen(a().package)} />} />}
            </Each>
          </Section>
        </If>
      </If>
    </View>
  );
}
