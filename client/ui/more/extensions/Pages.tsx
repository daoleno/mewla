import { computed, effect, signal, Text, untracked, View } from "nsh";
import type { JSX, ScrollRef } from "nsh";
import { accountRow } from "../../../core/extensions/accountListModel";
import { cloudProfilesSummary } from "../../../core/extensions/cloudProfilesModel";
import { isConnecting, needsReconnect, pluginCatalogRows, toolUpdates, type ServiceRow } from "../../../core/extensions/pluginConnectionsModel";
import type { PluginAccount } from "../../../core/extensions/connections";
import { pluginJobs } from "../../../core/extensions/pluginOnboarding";
import { connectionStateTone } from "../../../core/extensions/colour";
import { daemon } from "../daemon";
import { color } from "../../kit/colors";
import { EmptyState, Notice, Page, Row, RowButton, SearchField, Section, Spinner } from "../../kit/kit";
import { stateTextColor } from "../../kit/RowTile";
import type { PageNav } from "../routes";
import { AgentPage } from "./agents/AgentPage";
import { AgentToolsSection } from "./agents/AgentToolsSection";
import { FixButton } from "./Action";
import { BandPage, BandRow, followBand } from "./Band";
import { BAND_ID, BAND_NAME, bandAdded, bandOffered } from "./bandState";
import { ConnectCard } from "./ConnectCard";
import { catalogLoading, catalogProblem, deferredFor, flowState, plugins } from "./plugins";
import type { ExtensionsPage } from "./routes";
import { phoneDataOffered } from "../../phone/data";
import { serviceRowLead } from "./ServiceMark";
import { ServicePage } from "./Service";
import { ToolsPage } from "./Tools";
import { turnOnMailWhenShown } from "./Mail";

export function ExtensionsPageView(props: { route: ExtensionsPage; nav: PageNav }) {
  const route = props.route;
  switch (route.name) {
    case "extensions": return <Extensions nav={props.nav} />;
    case "extensions-service":
      if (route.id === BAND_ID) return <BandPage nav={props.nav} />;
      return <ServicePage id={route.id} nav={props.nav} />;
    case "extensions-tools": return <ToolsPage service={route.service} account={route.account} nav={props.nav} />;
    case "extensions-agent": return <AgentPage scope={route.scope} project={route.project} nav={props.nav} />;
  }
}

/** The service whose sign-in is starting or under way: its row spins, the others wait. */
export function connectingService(): string | null {
  const state = flowState();
  if (state.running?.startsWith("connect:")) return state.running.slice("connect:".length);
  return isConnecting(state.phase) ? state.service : null;
}

/**
 * What every Plugins page has above its own content: a return kept for another
 * computer, a request that failed, the sign-in in progress. Without a current
 * computer, only the way to choose one.
 *
 * The sign-in's card shows on Extensions (where a browser's return lands) and on the pages of the service it is
 * for (`service`), not over another service's page.
 */
export function PluginsFrame(props: { title: string; nav: PageNav; testID?: string; service?: string; onRefresh?: () => unknown; hero?: JSX.Element; children?: JSX.Element }) {
  const service = untracked(() => props.service);
  const cardHere = () => service === undefined || flowState().service === service;
  // The ring at the top is the person's pull only: the computer's own reads (on connect, after a change) don't show it.
  const pulled = signal(false);
  const refresh = () => {
    pulled.set(true);
    void Promise.resolve(props.onRefresh ? props.onRefresh() : plugins()?.list()).finally(() => pulled.set(false));
  };
  let scroll: ScrollRef | null = null;
  // A card that asks for an address, a code or a CLI install comes into view, even
  // when it was started from the bottom of a long page.
  const asking = computed(
    () => {
      const state = flowState();
      const f = state.flow?.flow;
      return f && (f.address_required || f.code_required || f.install_required) && (state.phase === "waiting" || state.phase === "verifying") ? f.id : null;
    },
    { equals: (a, b) => a === b },
  );
  effect(() => {
    if (asking()) untracked(() => setTimeout(() => scroll?.scrollTo({ y: 0, animated: false }), 0));
  });
  return (
    <Page display hero={props.hero} title={props.title} testID={props.testID} scrollRef={(ref) => (scroll = ref)} refreshing={pulled()} onRefresh={refresh}>
      <If when={deferredFor()}><Notice testID="authorization-saved" icon="swap-horizontal" title={`Authorization saved for ${deferredFor()}`} detail="Switch to that server in Settings to finish." action="Settings" onAction={() => props.nav.push({ name: "settings" })} /></If>
      <If when={flowState().error && flowState().catalog.length}><Notice tone="failed" testID="plugins-error" title="That didn't go through" detail={flowState().error} /></If>
      <If when={daemon() && cardHere()}><ConnectCard nav={props.nav} /></If>
      <If when={!daemon()} else={<>{props.children}</>}><EmptyState icon="server" title="No current server" detail="Choose one in Settings." action="Open Settings" onAction={() => props.nav.push({ name: "settings" })} /></If>
    </Page>
  );
}

/** Notices for tools a service added or changed, which wait for a confirm. */
export function ToolUpdateNotices(props: { service?: string }) {
  // Kept by account: the computer's news updates a notice in place, so its Confirm keeps a tap under way.
  const accounts = () => flowState().accounts.filter((account) => !props.service || account.integration === props.service);
  return (
    <View>
      <Each of={accounts()} key={(account) => account.id}>
        {(account) => {
          const updates = () => toolUpdates(account(), plugins()?.serviceLabel(account()) ?? account().name);
          return (
            <If when={updates()}>
              {(updates) => (
                <Notice
                  testID={`tool-updates-${account().id}`}
                  tone="info"
                  icon="sync"
                  title={updates().title}
                  detail={updates().detail}
                  busy={flowState().running === `updates:${account().id}`}
                  actionDisabled={flowState().running !== null}
                  action="Confirm"
                  onAction={() => flowState().running === null && plugins()?.confirmUpdates(account(), updates().names)}
                />
              )}
            </If>
          );
        }}
      </Each>
    </View>
  );
}

/**
 * Extensions: the services Brain may use on this computer, by state (SPEC §15 Collection): Connected,
 * Needs fixing, Available; then what each agent installed itself. The search narrows every section.
 */
function Extensions(props: { nav: PageNav }) {
  const query = signal("");
  const rows = () => {
    const { services, custom } = pluginCatalogRows(flowState().catalog, flowState().accounts, pluginJobs);
    // A build without phone data does not offer it; what another phone connected still shows.
    return { services: services.filter((row) => row.plugin.id !== "phone" || row.accounts.length > 0 || phoneDataOffered()), custom };
  };
  const groups = () => {
    const q = query().trim().toLowerCase();
    const all = [...rows().services.map((row) => ({ row, custom: false })), ...rows().custom.map((row) => ({ row, custom: true }))]
      .filter(({ row }) => !q || `${row.plugin.name} ${row.plugin.description ?? ""} ${accountNames(row)}`.toLowerCase().includes(q));
    return {
      connected: all.filter(({ row }) => row.state.kind === "status"),
      fixing: all.filter(({ row }) => row.state.kind === "reconnect"),
      // What can't be connected on this computer goes last, quiet: nothing to do there.
      available: [...all.filter(({ row }) => row.state.kind === "connect"), ...all.filter(({ row }) => row.state.kind === "unavailable")],
    };
  };
  // What this phone holds itself, among the computer's services: there also while the computer has not answered.
  followBand();
  const bandFound = () => BAND_NAME.toLowerCase().includes(query().trim().toLowerCase());
  const bandIn = (added: boolean) => bandFound() && (added ? bandAdded() : bandOffered());
  // Rows are kept by service: the computer's news updates a row in place, so its button keeps a tap under way.
  const section = (title: string, items: () => { row: ServiceRow; custom: boolean }[], phone: () => boolean = () => false) => (
    <If when={items().length > 0 || phone()}>
      <Section title={title}>
        <If when={phone()}><BandRow nav={props.nav} /></If>
        <Each of={items()} key={(item) => item.row.plugin.id}>{(item) => <ServiceRowView row={item().row} nav={props.nav} custom={item().custom} />}</Each>
      </Section>
    </If>
  );
  return (
    <PluginsFrame title="Extensions" testID="extensions-page" nav={props.nav}>
      <ToolUpdateNotices />
      <If when={catalogLoading()} else={<If when={!flowState().catalog.length} else={<View>
          <View class="mt-2">
            <SearchField testID="extensions-search" placeholder="Search services" value={query()} onChange={(value) => query.set(value)} />
          </View>
          {section("Connected", () => groups().connected, () => bandIn(true))}
          {section("Needs fixing", () => groups().fixing)}
          <AgentToolsSection nav={props.nav} />
          {section("Available", () => groups().available, () => bandIn(false))}
          <If when={query().trim() && !groups().connected.length && !groups().fixing.length && !groups().available.length && !bandIn(true) && !bandIn(false)}><EmptyState title="No matching services" /></If>
        </View>}><If when={catalogProblem()} else={<EmptyState icon="puzzle" title="No services" action="Try again" onAction={() => void plugins()?.list()} />}><EmptyState testID="services-unavailable" icon="cloud-offline" title="Services unavailable" detail={catalogProblem()} action="Try again" onAction={() => void plugins()?.list()} /></If></If>}><EmptyState busy title="Loading services" /></If>
      <If when={catalogLoading() || !flowState().catalog.length}>
        <If when={bandAdded()}><Section title="Connected"><BandRow nav={props.nav} /></Section></If>
        <AgentToolsSection nav={props.nav} />
      </If>
    </PluginsFrame>
  );
}

/** Who is connected: the cloud summary for AWS and Google Cloud, a count past two accounts, else their names. */
function accountNames(row: ServiceRow): string {
  const { plugin, accounts } = row;
  if (plugin.id === "aws" || plugin.id === "gcp") return cloudProfilesSummary(accounts);
  return accounts.length > 2 ? `${accounts.length} accounts` : accounts.map((account) => account.name).join(" · ");
}

/** The row's second line: whose accounts are connected (never the service's own name again), or what needs fixing. */
function rowSubtitle(row: ServiceRow): string {
  if (row.state.kind === "unavailable" || row.state.kind === "connect") return "";
  if (row.state.kind === "reconnect") return needsFixingWho(row);
  const names = accountNames(row);
  return names === row.plugin.name ? "" : names;
}

/** The accounts of a row under Needs fixing that need signing in again. */
function expiredAccounts(row: ServiceRow) {
  return row.accounts.filter(needsReconnect);
}

/**
 * Under Needs fixing the section says what is wrong (owner 11-14: "Sign-in expired" on every row under it, and
 * every account named, the working ones too). A row names only which account, when that tells it apart: the one
 * of several, or how many of them. One account, or all of them: nothing.
 */
function needsFixingWho(row: ServiceRow): string {
  const expired = expiredAccounts(row);
  if (row.accounts.length <= 1 || expired.length === row.accounts.length) return "";
  if (expired.length === 1) return accountRow(expired[0]!).name;
  return `${expired.length} of ${row.accounts.length}`;
}

/** What a screen reader says for the row: the service and its state, which the row's parts say apart. */
function rowLabel(row: ServiceRow): string {
  const state = row.state;
  if (state.kind === "reconnect") {
    const expired = expiredAccounts(row);
    // An account that only lacks newer permissions did not expire: it needs Reconnect, not "sign-in again".
    const what = (account: PluginAccount) => (account.status === "authorization_required" ? "needs sign-in again" : "needs Reconnect");
    return expired.length > 1 ? `${row.plugin.name}, ${expired.length} accounts need sign-in again` : `${row.plugin.name}, ${state.account.name} ${what(state.account)}`;
  }
  if (state.kind === "status") return `${row.plugin.name}, ${accountNames(row)}, ${state.label}`;
  if (state.kind === "unavailable") return `${row.plugin.name}, ${state.label}. ${row.plugin.unavailable_reason ?? ""}`.trim();
  return row.plugin.name;
}

function ServiceRowView(props: { row: ServiceRow; nav: PageNav; custom?: boolean }) {
  // The row follows its service's news (`props.row` is new on every update); what it shows is made once.
  const row = () => props.row;
  const id = untracked(() => props.row.plugin.id);
  const kind = computed(() => row().state.kind);
  const open = () => props.nav.push({ name: "extensions-service", id });
  const connect = () => {
    void plugins()
      ?.connect(id)
      .then((outcome) => {
        if (outcome !== "form") return;
        // Mail on a computer not signed in to its Mewla account: its page signs it in at once, no second tap.
        if (id === "mail") turnOnMailWhenShown();
        open();
      });
  };
  // Several accounts to sign in again: their page, where each has its own Sign in.
  const several = () => kind() === "reconnect" && expiredAccounts(row()).length > 1;
  const press = () => {
    const state = row().state;
    if (state.kind === "reconnect" && several()) open();
    else if (state.kind === "reconnect" && id === "mail") {
      // Agent Mail signed out: its page signs the computer in at once.
      turnOnMailWhenShown();
      open();
    } else if (state.kind === "reconnect") void plugins()?.recover(state.account, "reconnect");
    else connect();
  };
  const connecting = () => connectingService() === id;
  // A button waits only while the computer answers a request. A sign-in left waiting for another service doesn't
  // hold it (owner 11-14: every Reconnect read as disabled): starting this one ends that one.
  const blocked = () => flowState().running !== null;
  const label = () => (kind() === "reconnect" ? (several() ? "Fix" : id === "mail" ? "Sign in" : "Reconnect") : props.custom ? "Add" : id === "mail" ? "Turn on" : "Connect");
  // Under Connected the section says it: a row adds a word only when it is something else (Off, Read only, a warning).
  const stateLabel = () => {
    const state = row().state;
    if (state.kind === "unavailable") return "Unavailable";
    return state.kind === "status" && state.tone !== "success" ? state.label : "";
  };
  const tone = () => {
    const state = row().state;
    return state.kind === "status" && connectionStateTone(state.tone) === "warn" ? "warn" : "off";
  };
  const trailing = (
    <If when={kind() === "unavailable"} else={
      <If when={connecting()} else={
        <If when={kind() === "connect" || kind() === "reconnect"} else={
          // Grouped by state, the section label says it: no dot, only a word that needs a look is coloured (SPEC §10.4).
          <If when={stateLabel()}><Text testID={`service-${id}-state`} class="text-sub line-clamp-1" style={{ color: color(stateTextColor(tone())) }}>{stateLabel()}</Text></If>
        }>
          <If when={kind() === "reconnect"} else={
            <RowButton testID={`connect-${id}`} label={label()} accessibilityLabel={`${label()} ${row().plugin.name}`} disabled={blocked()} onPress={press} />
          }>
            <FixButton
              testID={`connect-${id}`}
              label={label()}
              accessibilityLabel={(() => {
                const state = row().state;
                if (several()) return `Fix ${row().plugin.name}: ${expiredAccounts(row()).length} accounts to sign in again`;
                if (state.kind === "reconnect" && id === "mail") return `Sign in for ${row().plugin.name}`;
                return state.kind === "reconnect" ? `Reconnect ${state.account.name}` : label();
              })()}
              disabled={blocked()}
              onPress={press}
            />
          </If>
        </If>
      }>
        <Spinner size={16} />
      </If>
    }>
      <Text testID={`service-${id}-state`} class="text-sub text-muted-foreground line-clamp-1">{stateLabel()}</Text>
    </If>
  );
  const available = () => kind() !== "unavailable";
  return (
    <Row
      testID={`service-${id}`}
      lead={serviceRowLead(id)}
      title={row().plugin.name}
      subtitle={rowSubtitle(row()) || undefined}
      trailing={trailing}
      // A row under Needs fixing has its button; one control, no chevron beside it.
      chevron={available() && kind() !== "reconnect"}
      disabled={!available()}
      accessibilityLabel={rowLabel(row())}
      accessibilityHint={available() ? "Opens the service" : undefined}
      onPress={() => available() && open()}
    />
  );
}
