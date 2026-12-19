import { googleCallback, googleClientJSON, googleClientMismatch, googleMismatchLine, googleSession, type GoogleSession } from "../../../core/extensions/googleSignIn";
import { PasteField, pasteText } from "./PasteField";
import { announce, computed, openUrl, platform, signal, Text, untracked, View } from "nsh";
import type { JSX } from "nsh";
import { accessControl, connectsWithForm, signInAddressFromText } from "../../../core/extensions/pluginConnectionsModel";
import { Field } from "../../kit/kit";
import { pluginJobs } from "../../../core/extensions/pluginOnboarding";
import { color, type ColorName } from "../../kit/colors";
import { Spinner } from "../../kit/kit";
import { Icon, type IconName } from "../../kit/Icon";
import { RowTile } from "../../kit/RowTile";
import type { PageNav } from "../routes";
import { Action, GhostAction, IconAction } from "./Action";
import { serviceRowLead } from "./ServiceMark";
import { flowState, plugins } from "./plugins";
import { ProfileName } from "./ProfileName";

type CardView = { key: string; render: () => JSX.Element | null };

/**
 * The one sign-in in progress, or how it ended, on top of every Extensions page.
 * The card is built again only when what it shows changes (its key), so a poll
 * every few seconds never resets a field the person is typing in.
 */
export function ConnectCard(props: { nav: PageNav }) {
  const flow = () => plugins()!;
  const starting = () => flowState().running === `connect:${flowState().service}`;
  const verifying = () => flowState().phase === "verifying";
  const retry = () => {
    const service = flowState().service;
    if (!service) return flow().dismiss();
    if (connectsWithForm(service)) {
      flow().dismiss();
      props.nav.push({ name: "extensions-service", id: service });
    } else void flow().connect(service);
  };
  const open = () => void flow().openBrowser();
  const cancel = () => void flow().cancel();
  const submit = (text: string) => flow().submitAddress(text);

  const view = computed<CardView>(
    () => {
      const s = flowState();
      const serviceName = flow()?.plugin(s.service)?.name ?? null;
      const service = s.service;
      const f = s.flow?.flow;
      const none: CardView = { key: "none", render: () => null };
      if (!s.service && !s.connectError) return none;
      if (serviceName === null) {
        // A sign-in that came back to a page still loading the list waits for it to name the service.
        if (s.service && !s.loaded) return none;
        return s.connectError
          ? { key: `ended:${s.connectError}`, render: () => <Card glyph="info-fill" title="That sign-in already ended" detail={s.connectError} onClose={() => flow().dismiss()} closeLabel="Dismiss" /> }
          : none;
      }
      // Open, first and filled while the browser has not opened the page (it blocked a tab that came late); quiet once it has.
      const openButton = (testID: string, disabled?: boolean, label = `Open ${serviceName}`) => (
        <If when={flowState().blocked} else={<GhostAction testID={testID} icon="open-external" label={label} disabled={disabled} onPress={open} />}>
          <Action filled testID={testID} label={label} disabled={disabled} onPress={open} />
        </If>
      );
      if (f?.install_required && f.status === "waiting") {
        return {
          key: `install:${f.id}:${f.message ?? ""}:${f.install_manual}:${f.install_failed}`,
          render: () => (
            <Card service={service} title={f.install_failed ? `Couldn't install ${serviceName} CLI` : `Install ${serviceName} CLI`} detail={f.message || undefined} tone={f.install_failed ? "sealInk" : undefined} glyph={f.install_failed ? "alert-circle-fill" : undefined} onClose={cancel}>
              <Action filled testID="install-cli" label={f.install_manual ? "Check again" : f.install_failed ? "Retry" : "Install and sign in"} busy={starting() || verifying()} onPress={() => void submit("").catch(() => {})} />
              <If when={f.install_manual && f.install_url}><GhostAction icon="download" label="Download" accessibilityLabel={`Download ${serviceName} CLI`} onPress={() => void openUrl(f.install_url!)} /></If>
            </Card>
          ),
        };
      }
      // Adding AWS accounts: the organization's access portal (IAM Identity Center), or aws login for an account without one.
      if (f?.portal_required && f.status === "waiting") return { key: `portal:${f.id}:${f.message ?? ""}`, render: () => <AwsPortalEntry reason={f.message || undefined} onClose={cancel} /> };
      if (f?.installing && f.status === "waiting") return { key: `installing:${f.id}`, render: () => <Card busy title={`Installing ${serviceName} CLI`} onClose={cancel} /> };
      // Adding a Google account: which one first. Its client, its console page and its sign-in are that account's.
      if (f?.integration === "gws" && f.account_required && (s.phase === "waiting" || s.phase === "verifying")) {
        return { key: `google-account:${f.id}`, render: () => <Card service={service} title="Add a Google account" onClose={cancel}><GoogleAccountEntry onSubmit={submit} /></Card> };
      }
      if (f?.code_required && (s.phase === "waiting" || s.phase === "verifying")) {
        // Tailscale and Google Workspace: an OAuth client made in the service's console, pasted here; the computer says how.
        const setup = f.integration === "gws" && f.setup_required;
        const secret = f.integration === "tailscale" || setup;
        const noun = setup ? "client ID and secret" : secret ? "client secret" : "code";
        return {
          key: `code:${f.id}:${noun}`,
          render: () => {
            // The console's steps are the computer's words, a paragraph: behind Steps, for whoever needs them.
            const steps = signal(false);
            return (
              <Card service={service} title={setup ? (f.identity ? `Create a client for ${f.identity}` : "Create a Google client") : secret ? `Paste the ${noun}` : `Paste the code from ${serviceName}`} onClose={cancel}>
                <View class="flex-row flex-wrap gap-2">
                  <If when={f.authorization_url}>{openButton("open-again", false, setup ? "Open Google Cloud" : secret ? "Open console" : `Open ${serviceName}`)}</If>
                  <If when={secret && flowState().flow?.flow.message}><GhostAction testID="sign-in-steps" icon="help" label="Steps" accessibilityLabel={steps() ? "Hide the steps" : "Show the steps"} onPress={() => steps.set(!steps())} /></If>
                </View>
                <If when={steps()}><View selectable><Text testID="sign-in-steps-text" class="text-sub text-muted-foreground">{flowState().flow?.flow.message ?? ""}</Text></View></If>
                <If when={setup} else={<PasteEntry kind="code" noun={noun} label={noun === "code" ? `Code from ${serviceName}` : noun.charAt(0).toUpperCase() + noun.slice(1)} onSubmit={submit} />}><GoogleClientEntry onSubmit={submit} /></If>
              </Card>
            );
          },
        };
      }
      if (f?.status === "confirm") {
        const identity = f.identity || `${serviceName} account`;
        return {
          key: `confirm:${f.id}`,
          render: () => (
            <Card service={service} title={`Use ${identity}?`} onClose={cancel}>
              <Action filled label="Connect" accessibilityLabel={`Connect ${identity}`} busy={starting()} onPress={() => void flow().importGitHub()} />
            </Card>
          ),
        };
      }
      if (s.phase === "opening") return { key: `opening:${serviceName}`, render: () => <Card busy title={`Opening ${serviceName}`} /> };
      if ((s.phase === "waiting" || s.phase === "verifying") && f?.address_required) {
        if (f.integration === "gws") {
          const automatic = flow().googleAutomatic;
          const session = googleSession(f.id, f.authorization_url ?? "");
          return {
            key: `google:${f.id}:${automatic}:${session?.port}:${s.googleClosed}`,
            render: () => {
              const showLink = signal(false);
              return (
                <Card service={service} title={f.identity ? `Sign in as ${f.identity}` : "Sign in with Google"} onClose={cancel}>
                  {openButton("open-again", verifying(), "Open Google sign-in")}
                  {/* The client signs in only its own account; another account is added, with a client of its own. */}
                  {/* Closed with nothing back: Google's own page keeps a refusal, such as another account than the client's. */}
                  <If when={s.googleClosed && f.identity}><Text testID="google-mismatch" class="text-sub text-muted-foreground">{googleMismatchLine(f.identity)}</Text></If>
                  <GhostAction testID="google-other-account" icon="add" label="Use another account" disabled={verifying()} onPress={() => void flow().connect("gws")} />
                  <If when={!automatic && !flowState().blocked}>
                    <If when={showLink()} else={<GhostAction testID="google-help" label="Page didn’t load?" icon="help" onPress={() => showLink.set(true)} />}>
                      <Text class="text-sub text-muted-foreground">After you sign in, if the page won’t load, copy the full link from the browser’s address bar.</Text>
                      <PasteEntry kind="address" noun="link" google={session} owner={f.identity} label="Paste the link Google opened" onSubmit={submit} />
                    </If>
                  </If>
                </Card>
              );
            },
          };
        }
        return {
          key: `address:${f.id}`,
          render: () => (
            <Card service={service} title="Paste the address you landed on" onClose={cancel}>
              {openButton("open-again", verifying())}
              <PasteEntry kind="address" noun="address" label="Address from the browser" onSubmit={submit} />
            </Card>
          ),
        };
      }
      if (s.phase === "verifying") return { key: `verifying:${serviceName}`, render: () => <Card busy title={`Checking your ${serviceName} account`} /> };
      if (s.phase === "waiting" && f?.user_code) {
        const code = f.user_code;
        return {
          key: `device:${f.id}:${code}`,
          render: () => (
            <Card service={service} title={`Enter this code on ${serviceName}`} onClose={cancel}>
              <View selectable>
                <Text testID="device-code" class="py-2 text-center font-mono text-display font-semibold tracking-widest" accessibilityLabel={`Code ${code.split("").join(" ")}`}>{code}</Text>
              </View>
              <Action filled testID="open-code-page" label={`Copy and open ${serviceName}`} onPress={open} />
              <If when={s.service === "github"}><GhostAction icon="desktop" label="Use this computer's login" accessibilityLabel="Use the GitHub login on this server" onPress={() => void flow().useServerGitHub()} /></If>
            </Card>
          ),
        };
      }
      if (s.phase === "waiting") {
        const detail = f?.message || s.connectError || undefined;
        return {
          key: `waiting:${f?.id}:${detail ?? ""}`,
          render: () => (
            <Card busy title={`Waiting for ${serviceName}`} detail={detail} onClose={cancel} closeTestID="cancel-sign-in">
              <If when={f?.authorization_url}>{openButton("open-again")}</If>
            </Card>
          ),
        };
      }
      const connected = s.accounts.find((account) => account.id === s.connectedId) ?? null;
      if (s.phase === "connected" && connected && connected.access?.read === "none" && connected.access.write === "none") {
        return {
          key: `custom:${connected.id}`,
          render: () => (
            <Card glyph="check-circle-fill" tone="ok" title={`${connected.name} connected`} onClose={() => flow().dismiss()} closeLabel="Later">
              <Action filled label="Choose tools" onPress={() => { flow().dismiss(); props.nav.push({ name: "extensions-tools", service: connected.integration, account: connected.id }); }} />
            </Card>
          ),
        };
      }
      if (s.phase === "connected" && connected) {
        const changes = accessControl(connected, "write");
        const changesOn = changes.kind === "switch" && changes.on;
        const job = s.service ? pluginJobs[s.service] : undefined;
        // Google Workspace asks for changes in its one sign-in: what Google's page left out is one line, with Grant.
        const gap = connected.integration === "gws" ? connected.access?.grant_gap ?? "" : "";
        const offerChanges = connected.integration !== "gws" && changes.kind !== "none" && !changesOn;
        // A new AWS profile is offered a readable name before it is left with the CLI's own.
        const naming = connected.integration === "aws" && !!connected.profile;
        return {
          key: `connected:${connected.id}:${offerChanges}:${naming}:${gap}`,
          render: () => (
            <Card testID="connected-card" glyph="check-circle-fill" tone="ok" title={`${serviceName} connected`} onClose={() => flow().dismiss()} closeLabel="Done" closeTestID="connect-done">
              <If when={naming}><View class="-mx-4 -mt-2">
                  <ProfileName account={connected} suggest onDone={() => flow().dismiss()} />
                </View></If>
              <If when={gap}><Text testID="grant-gap" class="text-sub text-muted-foreground">{gap}</Text>
                <GhostAction testID="grant-missing" icon="refresh" label="Grant" accessibilityLabel={`${gap}. Grant it in Google`} disabled={starting()} onPress={() => flow().recover(connected, "reconnect")} /></If>
              <If when={offerChanges}><GhostAction icon="edit" label="Allow changes" accessibilityLabel={job?.write ? `Allow changes too. ${job.write}` : "Allow changes too"} busy={flowState().running === `write:${connected.id}`} onPress={() => flow().setAccess(connected, "write", true)} /></If>
            </Card>
          ),
        };
      }
      if ((s.phase === "failed" || s.phase === "cancelled") && s.connectError) {
        const failed = s.phase === "failed";
        // A cancel the person made needs no card of its own.
        if (!failed) return none;
        return {
          key: `${s.phase}:${s.connectError}`,
          render: () => (
            <Card testID="connect-failed" glyph="alert-circle-fill" tone="sealInk" title={`Couldn't connect ${serviceName}`} detail={s.connectError} onClose={() => flow().dismiss()} closeLabel="Dismiss">
              <Action filled label="Try again" busy={starting()} onPress={retry} />
            </Card>
          ),
        };
      }
      return none;
    },
    { equals: (a, b) => a.key === b.key },
  );

  return <View>{untrackedRender(view())}</View>;
}

/** Builds a card without tracking what building it reads; its own expressions track what they show. */
function untrackedRender(view: CardView): JSX.Element | null {
  return untracked(view.render);
}

let lastAnnounced = "";

/**
 * The sign-in's card: the service's mark (a ring while it waits), one line saying what to do, × to stop, then
 * the one thing to do now. It is made again for each step, and each step is heard: Waiting, then Connected.
 */
function Card(props: { title: string; detail?: string; service?: string | null; busy?: boolean; glyph?: IconName; tone?: ColorName; testID?: string; onClose?: () => void; closeLabel?: string; closeTestID?: string; children?: JSX.Element }) {
  if (platform.os === "ios") {
    // Every Plugins page on the stack shows the card: the step is said once.
    const words = untracked(() => [props.title, props.detail].filter(Boolean).join(". "));
    if (words !== lastAnnounced) {
      lastAnnounced = words;
      announce(words);
    }
  }
  const service = untracked(() => props.service);
  return (
    <View testID={props.testID ?? "connect-card"} android={{ accessibilityLiveRegion: "polite" }} class="mt-4 gap-3 rounded-(--radius-group) bg-card px-4 py-4">
      <View class="min-h-[30px] flex-row items-center gap-3">
        <View class="size-[30px] items-center justify-center">
          <If when={props.busy} else={<If when={props.glyph} else={<If when={service}>{(id) => <RowTile lead={serviceRowLead(id(), 28)} />}</If>}>{(glyph) => <Icon name={glyph()} size={24} tone={props.tone ?? "soft"} />}</If>}><Spinner size={20} /></If>
        </View>
        <Text class="min-w-0 flex-1 text-body font-semibold" role="header">{props.title}</Text>
        <If when={props.onClose}><IconAction testID={props.closeTestID ?? "close-sign-in"} icon="close" label={props.closeLabel ?? "Cancel sign-in"} onPress={() => props.onClose?.()} /></If>
      </View>
      <If when={props.detail}>{(detail) => <Text class="text-sub text-muted-foreground">{detail()}</Text>}</If>
      <If when={"children" in props}><View class="gap-2">{props.children}</View></If>
    </View>
  );
}

export { Action };

function EntryError(props: { message: string }) {
  return <If when={props.message}><Text testID="sign-in-error" role="alert" class="text-sub" style={{ color: color("sealInk") }}>{props.message}</Text></If>;
}

/** The Google account being added: its address picks its own client and sends Google's pages to it. */
function GoogleAccountEntry(props: { onSubmit: (text: string) => Promise<void> }) {
  const account = signal("");
  const error = signal("");
  const busy = signal(false);
  const ready = () => /^[^\s@<>"]+@[^\s@<>"]+\.[^\s@<>"]+$/.test(account().trim());
  const submit = async () => {
    if (busy() || !ready()) return;
    busy.set(true);
    error.set("");
    try {
      await props.onSubmit(account().trim());
    } catch (failure) {
      error.set(failure instanceof Error ? failure.message : "Check the address.");
    } finally { busy.set(false); }
  };
  return (
    <View class="gap-2">
      <View class="-mx-4">
        <Field testID="google-account" label="Google account" placeholder="you@gmail.com" keyboardType="email-address" autoFocus value={account()} disabled={busy()}
          onChange={(value) => { if (!busy()) { error.set(""); account.set(value.trim()); } }} onSubmit={() => void submit()} />
      </View>
      <EntryError message={error()} />
      <Action filled testID="google-account-continue" label="Continue" busy={busy()} disabled={!ready()} onPress={() => void submit()} />
    </View>
  );
}

function GoogleClientEntry(props: { onSubmit: (text: string) => Promise<void> }) {
  const id = signal("");
  const secret = signal("");
  const error = signal("");
  const busy = signal(false);
  let project = "";
  const change = (field: "id" | "secret" | "json", value: string) => {
    if (busy()) return;
    error.set("");
    if (field === "json" || value.includes("{")) {
      try {
        // A native paste inserts at the caret, possibly inside an existing credential.
        const client = googleClientJSON(field === "json" ? value : value.slice(value.indexOf("{"), value.lastIndexOf("}") + 1));
        id.set(client.id);
        secret.set(client.secret);
        project = client.project;
      } catch (failure) {
        error.set((failure as Error).message);
      }
    } else if (field === "id") {
      id.set(value);
      project = "";
    } else secret.set(value);
  };
  const ready = () => !!id().trim() && !!secret().trim();
  const submit = async () => {
    if (busy() || !ready()) return;
    busy.set(true);
    error.set("");
    try {
      await props.onSubmit(JSON.stringify({ installed: { client_id: id().trim(), client_secret: secret().trim(), project_id: project } }));
    } catch (failure) {
      error.set(failure instanceof Error ? failure.message : "Check the client ID and secret.");
    } finally { busy.set(false); }
  };
  return (
    <View class="gap-2">
      <View class="-mx-4">
        <PasteField testID="google-client-id" label="Client ID" placeholder="…apps.googleusercontent.com" value={id()} disabled={busy()} onChange={(v) => change("id", v)} onSubmit={() => void submit()} />
        <PasteField testID="google-client-secret" label="Client secret" placeholder="GOCSPX-…" masked value={secret()} disabled={busy()} onChange={(v) => change("secret", v)} onSubmit={() => void submit()} />
      </View>
      <GhostAction testID="google-client-json" label="Paste downloaded JSON" icon="clipboard" disabled={busy()} onPress={() => void pasteText((v) => change("json", v), (message) => error.set(message))} />
      <EntryError message={error()} />
      <Action filled testID="sign-in-code-continue" label="Sign in with Google" busy={busy()} disabled={!ready()} onPress={() => void submit()} />
    </View>
  );
}

function PasteEntry(props: { kind: "address" | "code"; google?: GoogleSession | null; owner?: string; noun: string; label: string; onSubmit: (text: string) => Promise<void> }) {
  const text = signal("");
  const error = signal("");
  const busy = signal(false);
  const address = props.kind === "address";
  const google = props.google !== undefined;
  const submit = async () => {
    if (busy()) return;
    const value = google ? props.google && googleCallback(props.google, text()) : address ? signInAddressFromText(text()) : text().trim();
    if (!value) {
      if (google && googleClientMismatch(text())) error.set(googleMismatchLine(props.owner));
      else if (address) error.set(google ? "Copy the full localhost link from this Google sign-in, including ?code=…" : "Paste the whole address, even if the page didn’t load.");
      return;
    }
    busy.set(true);
    error.set("");
    try {
      await props.onSubmit(value);
    } catch (failure) {
      error.set(failure instanceof Error ? failure.message : `Couldn’t send the ${props.noun}. Try again.`);
    } finally { busy.set(false); }
  };
  return (
    <View class="-mx-4 -my-3 gap-2">
      <PasteField testID={address ? "sign-in-address" : "sign-in-code"} pasteID="sign-in-paste"
        label={google ? props.label : undefined} accessibilityLabel={props.label} value={text()}
        disabled={busy()} keyboardType={address ? "url" : undefined}
        placeholder={google ? "http://localhost:…/?code=…" : address ? "http://…" : props.label}
        onChange={(value) => {
          // A paste arrives all at once. Do not submit a partial code as the person types.
          const pasted = value.length > text().length + 1 || value.startsWith("http://") && !value.startsWith(text());
          text.set(value);
          error.set("");
          if (google && pasted && value.trim()) void submit();
        }}
        onSubmit={() => void submit()} />
      <View class="gap-2 px-4 pb-3">
        <EntryError message={error()} />
        <If when={!google || !!error()}><Action filled testID={address ? "sign-in-address-continue" : "sign-in-code-continue"} label={google ? "Try again" : "Continue"} busy={busy()} disabled={!text().trim()} onPress={() => void submit()} /></If>
      </View>
    </View>
  );
}

/**
 * Adding AWS accounts when the computer knows no IAM Identity Center: the organization's access portal, whose
 * sign-in renews itself for as long as the organization allows; aws login (12 hours at most) for an account
 * without one. A d-… .awsapps.com portal does not name its Region, so it is asked for. A portal whose sign-in
 * could not start comes back here with AWS's reason.
 */
function AwsPortalEntry(props: { reason?: string; onClose: () => void }) {
  const portal = signal("");
  const region = signal("");
  const busy = () => flowState().running !== null;
  const regionless = () => /\.awsapps\.com/i.test(portal());
  const go = () => {
    if (portal().trim()) void plugins()?.addAWS({ portal: portal(), region: regionless() ? region() : undefined });
  };
  return (
    <Card service="aws" testID="aws-portal-card" title="Your AWS access portal" detail={props.reason} onClose={props.onClose}>
      <View class="-mx-4 -my-3 gap-2">
        <PasteField testID="aws-portal-url" label="Access portal URL" accessibilityLabel="AWS access portal URL" placeholder="https://d-1234567890.awsapps.com/start" keyboardType="url" value={portal()} onChange={(value) => portal.set(value)} onSubmit={go} />
        <If when={regionless()}><PasteField testID="aws-portal-region" label="Region" accessibilityLabel="AWS access portal Region" placeholder="us-east-1" value={region()} onChange={(value) => region.set(value)} onSubmit={go} /></If>
        <View class="gap-2 px-4 pb-3">
          <Action filled testID="aws-portal-continue" label="Continue" busy={busy()} disabled={!portal().trim() || busy()} onPress={go} />
          <View class="items-center"><GhostAction testID="aws-login-instead" icon="person-circle" label="No access portal" accessibilityLabel="Sign in to an AWS account without IAM Identity Center" disabled={busy()} onPress={() => void plugins()?.addAWS({ awsLogin: true })} /></View>
        </View>
      </View>
    </Card>
  );
}
