import { PasteField } from "./PasteField";
import { cleanup, computed, effect, openUrl, platform, signal, Text, untracked, View } from "nsh";
import type { JSX } from "nsh";
import { accountRow, openAccountId } from "../../../core/extensions/accountListModel";
import { AWS_SESSION_LENGTHS, cloudProfileGroups, sessionLengthLabel } from "../../../core/extensions/cloudProfilesModel";
import { showMenu } from "../../kit/Menu";
import { accountStatus, type ConnectionRequest, type PluginAccount, type PluginIntegration } from "../../../core/extensions/connections";
import {
  accessControl,
  accountRecovery,
  accountTone,
  allowedToolCount,
  awsAccountSummary,
  canDisconnect,
  connectLabel,
  isConnecting,
  networkLabel,
  serviceState,
} from "../../../core/extensions/pluginConnectionsModel";
import { serverDisplayName } from "../../../core/extensions/serverDisplayName";
import { daemonName } from "../daemon";
import { confirmDestructive, DisplayTitle, EmptyState, Field, Notice, Row, RowButton, Section, Spinner, SwitchRow } from "../../kit/kit";
import { LeadHero, StateLine, tile, type Lead } from "../../kit/RowTile";
import { Icon } from "../../kit/Icon";
import { connectionStateTone } from "../../../core/extensions/colour";
import type { PageNav } from "../routes";
import { Action, GhostAction } from "./Action";
import { connectingService, PluginsFrame, ToolUpdateNotices } from "./Pages";
import { ProfileName } from "./ProfileName";
import { flowState, plugins } from "./plugins";
import { serviceRowLead } from "./ServiceMark";
import { writeClipboard } from "../../kit/clipboard";
import { MailOffer, MailPanel, mailArrivals } from "./Mail";
import { AgentMailMark } from "./AgentMailMark";
import { PhoneDataPanel, phoneShowsItself } from "./PhoneData";
import { phoneDataOffered } from "../../phone/data";

const API_WALLETS = "https://app.hyperliquid.xyz/API";
const CLI_NAMES: Record<string, string> = { aws: "AWS CLI", gws: "Google Workspace CLI", gcp: "Google Cloud CLI" };

/** One service: what Brain may do with it, its accounts, and how to connect another. */
export function ServicePage(props: { id: string; nav: PageNav }) {
  // Read from the state, so a page opened before the list came (a reloaded or shared /extensions/<id> on the web) names its service when it comes.
  const plugin = () => flowState().catalog.find((item) => item.id === props.id) ?? null;
  const accounts = () => flowState().accounts.filter((account) => account.integration === props.id && account.status !== "disconnected").sort((a, b) => a.name.localeCompare(b.name));
  const custom = props.id === "mcp" || props.id === "openapi";
  const hasAccounts = computed(() => accounts().length > 0);
  // Agent Mail on: its account's id. Off (or never on), its page offers Turn on and nothing else.
  const mailOn = computed(() => accounts().find((account) => account.enabled)?.id ?? null);
  // A kept place, or an address, of the phone's page in a build that has none: back to the list. Another phone's account stays.
  let left = false;
  effect(() => {
    if (props.id !== "phone" || left || phoneDataOffered() || !flowState().loaded || hasAccounts()) return;
    left = true;
    untracked(() => props.nav.pop());
  });
  // Built again only when the service itself changes, so a form keeps what was typed.
  const view = computed(
    () => {
      const p = plugin();
      return { key: p ? `${p.id}:${p.available}` : flowState().loaded ? "gone" : "loading", plugin: p };
    },
    { equals: (a, b) => a.key === b.key },
  );
  // A WeRead key that was reset or expired: the field for the new one comes first.
  const staleKey = computed(() => accounts().some((account) => account.integration === "weread" && account.enabled && account.status === "authorization_required"));
  // The trading form is offered as "Add another key" once an account holds a key.
  const keyed = computed(() => accounts().some((account) => !!account.signer));
  const body = (p: PluginIntegration | null): JSX.Element => {
    if (!p) return <If when={flowState().loaded} else={<EmptyState busy title="Loading services" />}><Notice tone="failed" title="Service unavailable" detail={`${serverDisplayName(daemonName(), "This server")} does not offer this service.`} /></If>;
    return (
      <View>
        <ToolUpdateNotices service={p.id} />
        <If when={p.id === "weread" && staleKey()}><WeReadForm plugin={p} stale /></If>
        <If when={p.id === "mail" ? mailOn() : undefined}>{(id) => <MailPanel accountId={id()} />}</If>
        <If when={p.id === "phone"}><PhoneDataPanel account={accounts()[0] ?? null} /></If>
        <If when={p.id === "mail" ? mailOn() : hasAccounts() && !(p.id === "phone" && phoneShowsItself())} else={<If when={!custom && p.id !== "hyperliquid" && p.id !== "weread" && p.id !== "phone"}><If when={p.id === "mail"} else={<ConnectOffer plugin={p} />}><MailOffer /></If></If>}><AccountList plugin={p} accounts={accounts()} nav={props.nav} /></If>
        <If when={custom}><CustomServiceForm plugin={p} again={untracked(hasAccounts)} /></If>
        <If when={p.id === "weread" && !staleKey()}><WeReadForm plugin={p} again={hasAccounts()} /></If>
        <If when={p.id === "hyperliquid" && hyperliquidTradingOffered()}><HyperliquidForm plugin={p} keyed={keyed()} /></If>
        <If when={hasAccounts() && !custom && p.id !== "hyperliquid" && p.id !== "mail" && p.id !== "weread" && p.id !== "phone" && p.available}><Section>
            <Row
              testID="add-another"
              lead={tile("add")}
              title="Add account"
              accessibilityLabel={`Add another ${p.name} account`}
              trailing={<If when={connectingService() === p.id}><Spinner size={16} /></If>}
              disabled={flowState().running !== null || connectingService() !== null}
              onPress={() => void plugins()?.connect(p.id)}
            />
          </Section></If>
        <CliVersion plugin={p} />
      </View>
    );
  };
  return (
    <PluginsFrame title={plugin()?.name ?? "Service"} testID="service-page" service={props.id} nav={props.nav} hero={<If when={plugin()} else={<DisplayTitle title="Service" />}><Header plugin={plugin()!} accounts={accounts()} /></If>}>
      {((current) => untracked(() => body(current.plugin)))(view())}
    </PluginsFrame>
  );
}

/** The 40 pt mark on a service's page: its own, and for Agent Mail the one that moves when mail comes in. */
function heroLead(id: string): Lead {
  if (id !== "mail") return serviceRowLead(id, 40);
  return { kind: "logo", node: <AgentMailMark size={40} arrivals={mailArrivals} /> };
}

/**
 * The detail's top block (SPEC §15 Collection): a 64 pt tile, the name in display type, the state line. An account
 * to sign in again says so on its card; Agent Mail has no card, so its line says it.
 */
function Header(props: { plugin: PluginIntegration; accounts: PluginAccount[] }) {
  const state = () => {
    const s = serviceState(props.plugin, props.accounts);
    if (s.kind === "reconnect" && props.plugin.id === "mail") return { kind: "status" as const, label: accountStatus(s.account), tone: accountTone(s.account) };
    return s;
  };
  // Made once, so Agent Mail's moving mark keeps what it has already shown.
  const lead = heroLead(untracked(() => props.plugin.id));
  return (
    <View testID="service-header" class="gap-3 px-1 pb-2 pt-3">
      <LeadHero testID="service-hero-lead" lead={lead} />
      <View class="gap-1">
        <Text class="text-display font-bold tracking-display" role="header" style={{ numberOfLines: 2 }}>{props.plugin.name}</Text>
        <If when={(() => {
          const s = state();
          // The phone's rows say each kind's own state.
          if (props.plugin.id === "phone" && phoneShowsItself()) return undefined;
          return s.kind === "status" ? s : undefined;
        })()}>{(s) => <StateLine testID="service-state" tone={connectionStateTone(s().tone)} label={s().label} />}</If>
      </View>
    </View>
  );
}

/**
 * Which CLI the service runs through, and whose it is: a fact looked up rarely, so the page's last row.
 */
function CliVersion(props: { plugin: PluginIntegration }) {
  const name = CLI_NAMES[props.plugin.id];
  const cli = props.plugin.cli;
  if (!name || !cli) return null;
  return (
    <Section>
      <Row testID="service-cli" lead={tile("terminal")} title={name} value={cli.managed ? cli.version : `${cli.version} · yours`} accessibilityLabel={`${name} ${cli.version}, ${cli.managed ? "managed by Mewla" : "your own installation"}`} />
    </Section>
  );
}

/** A service with nothing connected: the one way to connect, first. While its sign-in runs, the card above is that way. */
function ConnectOffer(props: { plugin: PluginIntegration }) {
  if (!props.plugin.available) {
    return <Section><Row testID="service-unavailable" lead={tile("info")} title={props.plugin.unavailable_reason || "Not available yet"} /></Section>;
  }
  const connecting = () => connectingService() === props.plugin.id;
  const busy = () => flowState().running !== null || (connectingService() !== null && !connecting());
  // The card shows the sign-in under way, or how it failed, with its own buttons: the offer steps aside for it.
  const signingIn = () => flowState().service === props.plugin.id && (isConnecting(flowState().phase) || flowState().phase === "failed");
  return (
    <If when={!signingIn()}>
      <View class="mt-2 gap-2">
        <Action filled testID="service-connect" label={connectLabel(props.plugin)} busy={connecting()} disabled={busy()} onPress={() => void plugins()?.connect(props.plugin.id)} />
        <If when={props.plugin.id === "github"}><View class="items-center"><GhostAction icon="desktop" label="Use this computer's login" accessibilityLabel="Use the GitHub login on this server" disabled={busy() || connecting()} onPress={() => void plugins()?.useServerGitHub()} /></View></If>
      </View>
    </If>
  );
}

/**
 * A row is kept while its account is the same: the computer's news about other accounts (each list, each
 * `connections_changed`) leaves it, and the buttons on its card keep a tap under way. An account that changed is
 * drawn again.
 */
const accountKey = (account: PluginAccount) => JSON.stringify(account);

/**
 * The accounts of one service: one collapsed row each, a lone account open. Cloud
 * profiles put the expired ones last, and a long list can be filtered.
 */
function AccountList(props: { plugin: PluginIntegration; accounts: PluginAccount[]; nav: PageNav }) {
  const chosen = signal<string | null | undefined>(undefined);
  const query = signal("");
  const showExpired = signal(false);
  // Expiry labels ("Up to 3h left") count down while the page is open.
  const now = signal(Date.now());
  const tick = setInterval(() => now.set(Date.now()), 60_000);
  cleanup(() => clearInterval(tick));
  // Every service lists its accounts the same way; a long list (more than eight) can be filtered.
  const filterVisible = computed(() => props.accounts.length > 8);
  const groups = () => cloudProfileGroups(props.accounts, filterVisible() ? query() : "");
  const filtering = () => filterVisible() && !!query().trim();
  const shown = () => { const g = groups(); return [...g.signedIn, ...g.unchecked]; };
  const expired = () => groups().expired;
  const row = (account: PluginAccount) => {
    const open = () => openAccountId(props.accounts, chosen()) === account.id;
    const info = () => accountRow(account, now());
    return (
      <View>
        <Section>
          <Row
            testID={`account-${account.id}`}
            lead={tile("person-circle")}
            title={info().name}
            // An account's name (often an email, one long word) stays on one line, cut with an ellipsis (owner 12-19).
            titleOneLine
            subtitle={[info().identity, info().expiry?.label].filter(Boolean).join(" · ") || undefined}
            // Connected is the page's own state line: an account adds a word only when it is something else.
            trailing={<If when={info().status.tone !== "success"}><StateLine tone={connectionStateTone(info().status.tone)} label={info().status.label} /></If>}
            chevron={!open()}
            accessibilityLabel={[info().name, info().identity, info().status.label].filter(Boolean).join(", ")}
            accessibilityHint="Show account actions"
            expanded={open()}
            onPress={() => chosen.set(open() ? null : account.id)}
          />
          <If when={open()}><AccountCard plugin={props.plugin} account={account} nav={props.nav} /></If>
        </Section>
        <If when={open()}><AccountEnd account={account} /></If>
      </View>
    );
  };
  return (
    <View>
      <If when={filterVisible()}><View class="-mx-4 mt-2">
          <Field testID="filter-accounts" accessibilityLabel="Filter accounts" placeholder="Filter accounts" value={query()} onChange={(value) => query.set(value)} />
        </View></If>
      <If when={shown().length || expired().length} else={<If when={query()}><EmptyState title="No matching accounts" /></If>}>
        <View>
          <Each of={shown()} key={accountKey}>{(account) => row(account())}</Each>
          <If when={expired().length}>{(length) => <View>
              <Section>
                <Row title={`Expired (${length()})`} chevron={!(showExpired() || filtering())} expanded={showExpired() || filtering()} onPress={() => showExpired.set(!showExpired())} />
              </Section>
              <If when={showExpired() || filtering()}><Each of={expired()} key={accountKey}>{(account) => row(account())}</Each></If>
            </View>}</If>
        </View>
      </If>
    </View>
  );
}

function disconnectCopy(account: PluginAccount): { title: string; detail: string; action: string } {
  if (account.integration === "phone") return { title: `Disconnect ${account.identity || account.name}?`, detail: "Mewla stops reading it and deletes this computer's copy. Answers already in your chats stay.", action: "Disconnect" };
  if (account.integration === "gws") return { title: `Sign ${account.identity || account.name} out of Google Workspace on this computer?`, detail: "Your Google client stays, so connecting again is quick.", action: "Sign out" };
  if (account.integration === "gcp") return { title: `Delete ${account.identity || account.name} from this computer?`, detail: "This signs it out of gcloud and removes its configurations. Other accounts are kept.", action: "Delete account" };
  if (account.profile) return { title: `Delete profile ${account.profile}${account.aws?.account_id ? ` (${account.aws.account_id})` : ""} from this computer?`, detail: "It will also disappear from the AWS CLI. A backup is kept.", action: "Delete profile" };
  return { title: `Disconnect ${account.name}?`, detail: "Brain loses access right away, and Mewla removes its saved sign-in.", action: "Disconnect" };
}

/** What tells one account apart, for its Details: looked up rarely, so behind a tap. */
function accountFacts(account: PluginAccount, custom: boolean): { label: string; value: string; copy?: boolean }[] {
  const aws = awsAccountSummary(account);
  const facts: { label: string; value: string; copy?: boolean }[] = [];
  if (account.profile) facts.push({ label: "Profile", value: account.profile, copy: true });
  if (account.profile_kind) facts.push({ label: "Kind", value: account.profile_kind });
  if (account.project) facts.push({ label: "Project", value: account.project, copy: true });
  if (account.region) facts.push({ label: "Region", value: account.region });
  if (aws) facts.push(...aws.details);
  else if (account.integration === "gcp" && account.identity) facts.push({ label: "Identity", value: account.identity, copy: true });
  if (custom && account.endpoint) facts.push({ label: "Endpoint", value: account.endpoint, copy: true });
  return facts;
}

/**
 * One account: its switch, the one fix it needs if any, what Brain may do, its
 * tools, then its details behind a tap, and Disconnect after one confirm.
 */
function AccountCard(props: { plugin: PluginIntegration; account: PluginAccount; nav: PageNav }) {
  const account = () => flowState().accounts.find((item) => item.id === props.account.id) ?? props.account;
  const running = () => flowState().running;
  const busy = () => running() !== null;
  const custom = props.plugin.id === "mcp" || props.plugin.id === "openapi";
  const showDetails = signal(false);
  const copied = signal<string | null>(null);
  const renaming = signal(false);
  const flow = () => plugins()!;

  const group = (name: "read" | "write"): JSX.Element | null => {
    const a = account();
    const control = accessControl(a, name);
    if (control.kind === "none") return null;
    const title = name === "read" ? "Read and search" : "Make changes";
    const pending = running() === `${name}:${a.id}` || (name === "write" && control.kind === "consent" && running() === `connect:${props.plugin.id}`);
    if (control.kind === "consent") {
      return <Row lead={tile("edit")} title={title} trailing={<If when={pending} else={<RowButton label="Allow" accessibilityLabel={`Allow changes in ${props.plugin.name}. ${props.plugin.name} asks you to approve this once.`} disabled={busy()} onPress={() => flow().setAccess(a, name, true)} />}><Spinner size={16} /></If>} />;
    }
    return <SwitchRow testID={`${name}-${a.id}`} lead={tile(name === "read" ? "eye" : "edit")} title={title} subtitle={control.note || undefined} checked={control.on} busy={pending} disabled={busy() && !pending} onChange={(on) => flow().setAccess(a, name, on)} />;
  };

  return (
    <View>
      {(() => {
        const a = account();
        const recovery = accountRecovery(a, props.plugin.name);
        const network = a.network === "testnet" ? networkLabel(a.network) : null;
        const tools = allowedToolCount(a);
        const facts = accountFacts(a, custom);
        const renamable = a.integration === "aws" && !!a.profile;
        return (
          <View>
            {/* An account that is off reads quieter; its switch still turns it on. */}
            <View style={{ opacity: a.enabled ? 1 : 0.6 }}>
            <SwitchRow
              testID={`enabled-${a.id}`}
              accessibilityLabel={`${props.plugin.name} ${a.name} on`}
              lead={tile("power")}
              title={network ? `On · ${network}` : "On"}
              checked={a.enabled}
              busy={running() === `enabled:${a.id}`}
              disabled={busy() && running() !== `enabled:${a.id}`}
              onChange={(on) => flow().setEnabled(a, on)}
            />
            </View>
            {/* What Google's one consent page left out, where it is missing: one line, and Grant signs this account in again. */}
            <If when={a.integration === "gws" ? a.access?.grant_gap : undefined}>{(gap) => <Row
                testID={`grant-gap-${a.id}`}
                lead={tile("key")}
                title={gap()}
                trailing={<If when={connectingService() === props.plugin.id} else={<RowButton label="Grant" accessibilityLabel={`${gap()}. Grant it in Google`} disabled={busy()} onPress={() => flow().recover(a, "reconnect")} />}><Spinner size={16} /></If>}
              />}</If>
            {/* A cloud profile signs in again often (AWS ends a session within 12 h): its own row, right under the switch. */}
            <If when={a.profile}><Row
                testID={`sign-in-again-${a.id}`}
                lead={tile("refresh")}
                title="Sign in again"
                trailing={<If when={connectingService() === props.plugin.id} else={<RowButton label="Sign in" accessibilityLabel={`Sign in to ${props.plugin.name} again`} disabled={busy()} onPress={() => flow().recover(a, "reconnect")} />}><Spinner size={16} /></If>}
              /></If>
            {/* The cloud's CLI could not be set up: the cause the computer gave, and a try again. */}
            <If when={a.profile_status === "unavailable" && a.unavailable ? a.unavailable : null}>{(reason) => <Row
                testID={`unavailable-${a.id}`}
                lead={tile("alert-circle")}
                title="Unavailable"
                subtitle={reason()}
                subtitleTone="warn"
                trailing={<If when={running() === `recover:${a.id}`} else={<RowButton label="Check now" disabled={busy()} onPress={() => flow().recover(a, "refresh")} />}><Spinner size={16} /></If>}
              />}</If>
            {/* An Identity Center sign-in ends when the organization's length has passed: AWS does not say it, so it is learned or set here once. */}
            <If when={a.integration === "aws" && a.profile_kind === "SSO"}><Row
                testID={`session-length-${a.id}`}
                lead={tile("calendar-blank")}
                title="Sign-in lasts"
                value={a.profile_session_length_s ? sessionLengthLabel(a.profile_session_length_s) : "Not known"}
                trailing={<If when={running() === `length:${a.id}`}><Spinner size={16} /></If>}
                disabled={busy()}
                chevron
                onPress={() => void showMenu({
                  title: "As set in IAM Identity Center",
                  testID: "session-length-menu",
                  items: AWS_SESSION_LENGTHS.map((seconds) => ({ id: String(seconds), label: sessionLengthLabel(seconds), checked: a.profile_session_length_s === seconds })),
                }).then((choice) => { if (choice) flow().setSessionLength(a, Number(choice)); })}
              /></If>
            <If when={!a.profile ? recovery : null}>{(recovery) => <Row
                testID={`recover-${a.id}`}
                lead={tile(recovery().tone === "neutral" ? "pause-circle" : "alert-circle")}
                title={recovery().title}
                // Only the cause is worth a line: the computer's (a service out of reach) or the failure that marked the account.
                subtitle={recovery().action === "refresh" ? a.unavailable || a.status_reason || undefined : undefined}
                subtitleTone="warn"
                // Whichever fix it is (check, sign in again, finish the removal), its button turns while it runs.
                trailing={<If when={running() === `recover:${a.id}` || (recovery().action === "reconnect" && connectingService() === props.plugin.id) || (recovery().action === "disconnect" && running() === `disconnect:${a.id}`)} else={<RowButton label={recovery().actionLabel} disabled={busy()} onPress={() => flow().recover(a, recovery().action)} />}><Spinner size={16} /></If>}
              />}</If>
            {custom ? null : group("read")}
            {custom ? null : group("write")}
            <Row
              testID={`tools-${a.id}`}
              lead={tile("list")}
              title="Tools & activity"
              value={!tools.total ? undefined : `${tools.allowed}/${tools.total}`}
              chevron
              onPress={() => props.nav.push({ name: "extensions-tools", service: props.plugin.id, account: a.id })}
            />
            <If when={facts.length || renamable}><View>
                <Row testID={`details-${a.id}`} lead={tile("info")} title="Details" chevron={!showDetails()} expanded={showDetails()} onPress={() => showDetails.set(!showDetails())} />
                <If when={showDetails()}><View>
                    {facts.map((detail) => (
                      <Row
                        title={detail.label}
                        accessibilityLabel={detail.copy ? `Copy ${detail.label}` : undefined}
                        subtitle={detail.value}
                        value={copied() === detail.label ? "Copied" : undefined}
                        trailing={<If when={detail.copy && copied() !== detail.label}><Icon name="copy" size={16} tone="faint" /></If>}
                        onPress={detail.copy ? () => void writeClipboard(detail.value).then(() => copied.set(detail.label)) : undefined}
                      />
                    ))}
                    <If when={renamable}><If when={renaming()} else={<Row testID={`rename-${a.id}`} lead={tile("edit")} title="Rename profile" onPress={() => renaming.set(true)} />}><ProfileName account={a} onDone={() => renaming.set(false)} /></If></If>
                  </View></If>
              </View></If>
          </View>
        );
      })()}
    </View>
  );
}

/** An open account's irreversible steps, alone in the last group (SPEC §15): removing its trading key, Disconnect. */
function AccountEnd(props: { account: PluginAccount }) {
  const account = () => flowState().accounts.find((item) => item.id === props.account.id) ?? props.account;
  const running = () => flowState().running;
  const busy = () => running() !== null;
  const flow = () => plugins()!;
  return (
    <View>
      {(() => {
        const a = account();
        const copy = disconnectCopy(a);
        if (!a.signer && !a.profile && !canDisconnect(a)) return null;
        return (
          <Section>
            <If when={a.signer}>{(signer) => <Row
                icon="key"
                title="Remove trading key"
                subtitle={`API wallet ${signer().slice(0, 6)}…${signer().slice(-4)}`}
                trailing={<If when={running() === `key:${a.id}`}><Spinner size={16} /></If>}
                destructive
                disabled={busy()}
                onPress={() =>
                  void confirmDestructive(`Remove the trading key from ${a.name}?`, "Brain can still read it, and can no longer place or cancel orders. Mewla deletes the saved key.", "Remove key").then((yes) => yes && flow().removeKey(a))
                }
              />}</If>
            <If when={!(!a.profile && !canDisconnect(a))}><Row
                testID={`disconnect-${a.id}`}
                icon="remove-circle"
                title={copy.action}
                trailing={<If when={running() === `disconnect:${a.id}`}><Spinner size={16} /></If>}
                destructive
                disabled={busy()}
                onPress={() => void confirmDestructive(copy.title, copy.detail, copy.action).then((yes) => yes && flow().disconnect(a))}
              /></If>
          </Section>
        );
      })()}
    </View>
  );
}

/** A custom service's address and sign-in, handed to the one connect action. */
function CustomServiceForm(props: { plugin: PluginIntegration; again: boolean }) {
  const name = signal("");
  const endpoint = signal("");
  const token = signal("");
  const spec = signal("");
  const browser = signal(props.plugin.id === "mcp");
  const trust = signal(false);
  const networks = signal("");
  const error = signal("");
  const open = signal(!props.again);
  const connect = async () => {
    error.set("");
    let document: unknown;
    if (props.plugin.id === "openapi") {
      try {
        document = JSON.parse(spec());
      } catch {
        return error.set("Enter a valid OpenAPI JSON document.");
      }
    }
    const input: NonNullable<ConnectionRequest["input"]> = {
      integration: props.plugin.id,
      name: name().trim() || props.plugin.name,
      endpoint: endpoint().trim(),
      credential: token(),
      spec: document,
      trusted_networks: trust() ? networks().split(",").map((s) => s.trim()).filter(Boolean) : undefined,
    };
    token.set("");
    await plugins()?.connect(props.plugin.id, { input, signIn: browser() });
  };
  return (
    <View>
      <If when={open()} else={<View class="mt-4">
          <Action label={props.plugin.id === "mcp" ? "Add another MCP server" : "Add another OpenAPI service"} onPress={() => open.set(true)} />
        </View>}><View>
          <Section title="Service">
            <Field label="Name" accessibilityLabel="Service name" testID="custom-name" placeholder={props.plugin.name} value={name()} onChange={(value) => name.set(value)} />
            <PasteField label="Endpoint" accessibilityLabel="Service endpoint" testID="custom-endpoint" placeholder="https://service.example.com/mcp" keyboardType="url" value={endpoint()} onChange={(value) => endpoint.set(value)} />
          </Section>
          <Section title="Authorization">
            <If when={props.plugin.id === "mcp"}><SwitchRow testID="custom-browser" title="Sign in with browser" checked={browser()} onChange={(on) => browser.set(on)} /></If>
            <If when={!browser()}><PasteField label="Token" accessibilityLabel="Service token" testID="custom-token" placeholder="Optional for public services" masked value={token()} onChange={(value) => token.set(value)} /></If>
          </Section>
          <If when={props.plugin.id === "openapi"}><Section title="OpenAPI document">
              <PasteField label="OpenAPI 3 JSON" accessibilityLabel="OpenAPI document" testID="custom-spec" placeholder="Paste the JSON document" value={spec()} onChange={(value) => spec.set(value)} />
            </Section></If>
          <Section title="Network">
            <SwitchRow title="Allow a private network" checked={trust()} onChange={(on) => trust.set(on)} />
            <If when={trust()}><Field label="Trusted ranges" accessibilityLabel="Trusted network ranges" placeholder="192.168.1.10/32" value={networks()} onChange={(value) => networks.set(value)} /></If>
          </Section>
          <If when={error()}><Notice tone="failed" title="Check the form" detail={error()} /></If>
          <View class="mt-4">
            <Action filled testID="custom-connect" label={browser() ? "Continue in browser" : "Connect service"} busy={connectingService() === props.plugin.id} disabled={!endpoint().trim() || (trust() && !networks().trim())} onPress={() => void connect()} />
          </View>
          <View class="mt-2 px-4"><Text testID="custom-note" class="text-caption text-muted-foreground">{`Credentials stay on ${serverDisplayName(daemonName())}. Each tool needs your permission.`}</Text></View>
        </View></If>
    </View>
  );
}

/**
 * WeRead: one key, copied from WeRead's own page after a scan. A second account,
 * or a new key ahead of time, is one row until the person wants it.
 */
function WeReadForm(props: { plugin: PluginIntegration; again?: boolean; stale?: boolean }) {
  const open = signal(false);
  const key = signal("");
  const connect = async () => {
    const credential = key().trim();
    if (!credential) return;
    key.set("");
    await plugins()?.connect(props.plugin.id, { input: { integration: props.plugin.id, credential }, signIn: false });
    if (flowState().phase === "connected") open.set(false);
  };
  return (
    <If when={!props.again || open()} else={<Section>
        <Row testID="add-another" lead={tile("add")} title="Add account" accessibilityLabel={`Add another ${props.plugin.name} account`} onPress={() => open.set(true)} />
      </Section>}><View>
        <Section title={props.stale ? "New key" : undefined}>
          <PasteField testID="weread-key" label="API key" accessibilityLabel="WeRead API key" placeholder="wrk-…" masked value={key()} onChange={(value) => key.set(value)} onSubmit={() => void connect()} />
        </Section>
        <View class="mt-4 gap-2">
          <Action filled testID="weread-connect" label="Connect" busy={connectingService() === props.plugin.id} disabled={!key().trim() || flowState().running !== null} onPress={() => void connect()} />
          <Action testID="weread-get-key" label="Get your key" onPress={() => void openUrl(props.plugin.setup_url)} />
        </View>
      </View></If>
  );
}

/**
 * Setting up a trading key is not offered on the phone apps (Android and iOS): the stores treat crypto trading as a
 * financial feature (owner, 2026-12-07; Google Play's Financial features answer is "No"). The desktop and web client keep
 * it; reading, and keys already on the computer, are untouched.
 */
export const hyperliquidTradingOffered = (): boolean => platform.os !== "android" && platform.os !== "ios";

/**
 * Hyperliquid: reading needs nothing; trading needs an API wallet key, an
 * optional step that stays one row until the person wants it.
 */
function HyperliquidForm(props: { plugin: PluginIntegration; keyed: boolean }) {
  const open = signal(false);
  const key = signal("");
  const connect = async () => {
    const credential = key().trim();
    key.set("");
    await plugins()?.connect(props.plugin.id, { input: { integration: props.plugin.id, credential }, signIn: false });
  };
  return (
    <View>
      <If when={!open()} else={<View>
          <Section title="Trading" footer={`The key stays on ${serverDisplayName(daemonName())}.`}>
            <PasteField label="API wallet key" testID="hyperliquid-key" accessibilityLabel="Hyperliquid API wallet key" placeholder="0x…" masked value={key()} onChange={(value) => key.set(value)} />
          </Section>
          <View class="mt-4 gap-2">
            <Action filled label="Add key" busy={connectingService() === props.plugin.id} disabled={!key().trim()} onPress={() => void connect()} />
            <Action label="Create an API wallet" onPress={() => void openUrl(API_WALLETS)} />
          </View>
        </View>}><Section title="Trading">
          <Row testID="hyperliquid-add-key" lead={tile("key")} title={props.keyed ? "Add another key" : "Add API wallet key"} chevron onPress={() => open.set(true)} />
        </Section></If>
    </View>
  );
}

export { accountTone };
