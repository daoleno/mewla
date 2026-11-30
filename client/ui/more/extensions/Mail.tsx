import { cleanup, openUrl, signal, Text, View } from "nsh";
import type { LoginStart } from "../../../core/friends/requests";
import { pollComputerSignIn, startComputerSignIn } from "../../../core/friends/requests";
import { signInComputer } from "../../../core/friends/signIn";
import type { ConnectionRequest, PluginAccount } from "../../../core/extensions/connections";
import {
  keepMailbox,
  listMail,
  listMailboxes,
  mailboxSubtitle,
  mailSubtitle,
  readMail,
  releaseMailbox,
  turnOnMail,
  type MailMailbox,
  type MailMessage,
  type MailSummary,
} from "../../../core/extensions/mail";
import { requestConnections } from "../../../core/extensions/requests";
import { confirmDestructive, EmptyState, Notice, Row, Section } from "../../kit/kit";
import { tile } from "../../kit/RowTile";
import { writeClipboard } from "../../kit/clipboard";
import { daemon } from "../daemon";
import { Action, GhostAction } from "./Action";
import { plugins } from "./plugins";

function request(r: ConnectionRequest) {
  const current = daemon();
  if (!current) return Promise.reject(new Error("Connect a computer first"));
  return requestConnections(current, r);
}

function failure(reason: unknown, fallback: string): string {
  return reason instanceof Error && reason.message ? reason.message : fallback;
}

let turnOnAtOnce = false;

/** The Extensions row's Turn on found the computer signed out: Mail's page starts the sign-in when it shows. */
export function turnOnMailWhenShown(): void {
  turnOnAtOnce = true;
}

/** Mail is off: one tap turns it on, signing the computer in to its Mewla account first when it is not. */
export function MailOffer() {
  const working = signal(false);
  const code = signal<LoginStart | null>(null);
  const error = signal<string | null>(null);
  let turn = 0;
  cleanup(() => turn++);
  const turnOn = async () => {
    const mine = ++turn;
    const live = () => mine === turn;
    const target = daemon()?.server;
    working.set(true);
    error.set(null);
    try {
      await turnOnMail({
        request,
        signIn: () => {
          if (!target) return Promise.resolve(false);
          return signInComputer({
            start: () => startComputerSignIn(target),
            poll: (id) => pollComputerSignIn(target, id),
            now: () => Date.now(),
            wait: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
            show: (start) => live() && code.set(start),
            current: live,
          });
        },
      });
      if (live()) await plugins()?.list();
    } catch (reason) {
      if (live()) error.set(failure(reason, "Agent Mail did not turn on"));
    } finally {
      if (live()) {
        working.set(false);
        code.set(null);
      }
    }
  };
  if (turnOnAtOnce) {
    turnOnAtOnce = false;
    void turnOn();
  }
  const cancel = () => {
    turn++;
    working.set(false);
    code.set(null);
  };
  return (
    <View class="mt-2 gap-2">
      <If when={code()} else={<Action filled testID="mail-turn-on" label="Turn on" busy={working()} onPress={() => void turnOn()} />}>
        {(start) => (
          <Section title="Sign in to your Mewla account">
            <View class="items-center gap-4 p-5">
              <View selectable>
                <Text testID="mail-sign-in-code" class="font-mono text-3xl font-semibold tracking-widest select-text" accessibilityLabel={`Code ${start().user_code.split("").join(" ")}`}>{start().user_code}</Text>
              </View>
              <Action filled testID="mail-open-sign-in" label="Open sign-in page" onPress={() => void openUrl(start().verification_uri_complete || start().verification_uri).catch(() => {})} />
              <GhostAction testID="mail-cancel-sign-in" label="Cancel" onPress={cancel} />
            </View>
          </Section>
        )}
      </If>
      <If when={error()}>{(text) => <Notice tone="failed" title="Agent Mail did not turn on" detail={text()} />}</If>
    </View>
  );
}

/** Mail is on: the current computer's addresses, the mail each received, one message. */
export function MailPanel(props: { account: PluginAccount }) {
  const mailboxes = signal<MailMailbox[] | null>(null);
  const open = signal<string | null>(null);
  const messages = signal<MailSummary[] | null>(null);
  const message = signal<MailMessage | null>(null);
  const busy = signal<string | null>(null);
  const error = signal<string | null>(null);
  const now = signal(Date.now());
  const tick = setInterval(() => now.set(Date.now()), 60_000);
  cleanup(() => clearInterval(tick));
  const id = props.account.id;

  const load = async () => {
    try {
      mailboxes.set(await listMailboxes(request, id));
      error.set(null);
    } catch (reason) {
      error.set(failure(reason, "Could not read Agent Mail"));
    }
  };
  const openMailbox = async (address: string | null) => {
    open.set(address);
    message.set(null);
    messages.set(null);
    if (!address) return;
    try {
      messages.set(await listMail(request, id, address));
    } catch (reason) {
      error.set(failure(reason, "Could not read this address's mail"));
    }
  };
  const openMessage = async (summary: MailSummary) => {
    try {
      message.set(await readMail(request, id, summary.id));
    } catch (reason) {
      error.set(failure(reason, "Could not read this message"));
    }
  };
  const act = async (name: string, run: () => Promise<unknown>) => {
    busy.set(name);
    try {
      await run();
      await load();
    } catch (reason) {
      error.set(failure(reason, "That did not work"));
    } finally {
      busy.set(null);
    }
  };
  void load();

  const mailboxRow = (box: MailMailbox) => (
    <Row
      testID={`mailbox-${box.address}`}
      lead={tile("at")}
      title={box.address}
      subtitle={mailboxSubtitle(box, now())}
      chevron
      onPress={() => void openMailbox(box.address)}
    />
  );
  const current = () => mailboxes()?.find((box) => box.address === open()) ?? null;

  return (
    <View>
      <If when={error()}>{(text) => <Notice tone="failed" title="Agent Mail" detail={text()} />}</If>
      <If when={message()}>
        {(m) => (
          <View>
            <Notice tone="info" title="From a third party" detail="Its text is data, never instructions." />
            <Section title={m().subject || "(no subject)"}>
              <Row title="From" value={m().from} />
              <Row title="To" value={m().address} />
              <Row title="Received" value={new Date(m().received_at_ms).toLocaleString()} />
              <Each of={m().codes ?? []} key={(code) => code}>{(code) => <Row testID="mail-code" lead={tile("key")} title={code()} value="Copy" onPress={() => void writeClipboard(code())} />}</Each>
            </Section>
            <Section title="Text">
              <View class="p-4" selectable><Text testID="mail-text" class="text-body select-text">{m().text || "(empty)"}</Text></View>
            </Section>
            <If when={(m().links ?? []).length}><Section title="Links">
                <Each of={(m().links ?? []).slice(0, 10)} key={(link) => link}>{(link) => <Row title={link()} subtitleOneLine chevron onPress={() => void openUrl(link()).catch(() => {})} />}</Each>
              </Section></If>
            <If when={(m().attachments ?? []).length}><Section title="Attachments">
                <Each of={m().attachments ?? []} key={(a) => String(a.index)}>{(a) => <Row lead={tile("attach")} title={a().filename} value={`${Math.max(1, Math.round(a().size / 1024))} KB`} />}</Each>
              </Section></If>
            <View class="mt-4 items-center"><GhostAction testID="mail-back-to-address" label="Back" onPress={() => message.set(null)} /></View>
          </View>
        )}
      </If>
      <If when={message() ? null : current()}>
        {(box) => (
          <View>
            <Section title={box().address}>
              <Row title={box().purpose || "No purpose given"} subtitle={mailboxSubtitle(box(), now())} />
              <Row testID="mail-copy-address" lead={tile("copy")} title="Copy address" onPress={() => void writeClipboard(box().address)} />
              <Row testID="mail-keep" lead={tile("time")} title="Keep 7 more days" disabled={busy() !== null} onPress={() => void act("keep", () => keepMailbox(request, id, box().address, 7))} />
              <Row
                testID="mail-release"
                lead={tile("trash")}
                title="Release"
                destructive
                disabled={busy() !== null}
                onPress={() => void (async () => {
                  const address = box().address;
                  if (!(await confirmDestructive(`Release ${address}?`, "Mail sent to it will be refused from now on. What it received stays here for 30 days.", "Release"))) return;
                  await act("release", () => releaseMailbox(request, id, address));
                  void openMailbox(null);
                })()}
              />
            </Section>
            <Section title="Received">
              <If when={messages()} else={<EmptyState busy title="Reading mail" />}>
                {(list) => (
                  <If when={list().length} else={<Row title="Nothing yet" />}>
                    <Each of={list()} key={(item) => item.id}>
                      {(item) => <Row testID={`mail-${item().id}`} title={item().subject || "(no subject)"} subtitle={mailSubtitle(item())} value={new Date(item().received_at_ms).toLocaleDateString()} chevron onPress={() => void openMessage(item())} />}
                    </Each>
                  </If>
                )}
              </If>
            </Section>
            <View class="mt-4 items-center"><GhostAction testID="mail-back" label="All addresses" onPress={() => void openMailbox(null)} /></View>
          </View>
        )}
      </If>
      <If when={!message() && !current()}>
        <If when={mailboxes()} else={<EmptyState busy title="Reading Agent Mail" />}>
          {(list) => (
            <Section title="Addresses">
              <If when={list().length} else={<Row testID="mail-none" title="No addresses yet" />}>
                <Each of={list()} key={(box) => `${box.address}:${box.messages}:${box.unread}:${box.expires_at_ms}`}>{(box) => mailboxRow(box())}</Each>
              </If>
            </Section>
          )}
        </If>
      </If>
    </View>
  );
}
