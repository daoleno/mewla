import { cleanup, effect, fontScale, lifecycle, signal, Text, untracked, View } from "nsh";
import { providerUsage } from "../../../core/providers/requests";
import {
  errorLine,
  requestCostLabel,
  requestTokensLine,
  usageAgentName,
  usageWhen,
  usageCostLabel,
  USAGE_DAYS,
  usageSince,
  usageTotals,
  localDay,
  type ProviderUsage as Usage,
  type ProviderUsageRequest,
} from "../../../core/providers/usage";
import { formatTokens } from "../../../core/stats/format";
import { AgentIcon } from "../../icons/AgentIcon";
import { Caption, Row, Section, ShowMore, StatGrid, StatTile } from "../../kit/kit";
import { dense } from "../../kit/density";
import { tile } from "../../kit/RowTile";
import { connected, daemon } from "../daemon";

/** Rows shown before "Show more". */
const FIRST_ROWS = 5;
/** How often an open Provider page reads its usage again. */
const REREAD_MS = 10_000;

/** The model wraps in the space beside its price. Only the price and text scale decide when it needs a line of its own. */
function RequestRow(props: { request: ProviderUsageRequest; now: number; testID: string }) {
  const r = props.request;
  const model = r.model || "Unknown model";
  const cost = requestCostLabel(r) || "No price";
  const size = dense({
    phone: { row: "px-4 py-3", title: "text-body", detail: "text-sub" },
    window: { row: "px-[14px] py-2", title: "text-mac-body", detail: "text-mac-sub" },
  });
  const width = signal(0);
  // Two pairs of counts and the time fit side by side in a wide pane. On a phone the cache gets its own line.
  const wide = () => width() >= 540 * fontScale();
  const compact = () => width() < 260 * fontScale();
  // Both pairs start their second count at the same inset unless the first needs more space.
  const column = () => width() * (wide() ? 0.21 : compact() ? 0.38 : 0.43);
  const tokens = (value: number, label: string, first = false) => (
    <View class="max-w-full flex-row items-baseline gap-1" style={{ minWidth: first ? column() : 0 }}>
      <Text class={size.detail} style={{ fontVariant: ["tabular-nums"] }}>{formatTokens(value)}</Text>
      <Text class={`${size.detail} text-muted-foreground`}>{label}</Text>
    </View>
  );
  const cache = () => (
    <View class={`flex-row flex-wrap gap-x-2 gap-y-0.5 ${wide() ? "flex-1" : ""}`}>
      <If when={r.cacheRead > 0}>{tokens(r.cacheRead, "cached", true)}</If>
      <If when={r.cacheWrite > 0}>{tokens(r.cacheWrite, "to cache")}</If>
    </View>
  );
  return (
    <View
      class={`${size.row} gap-1`}
      testID={props.testID}
      accessible
      accessibilityLabel={`${model}, ${usageAgentName(r.agent)}, ${usageWhen(r.at, props.now)}, ${requestTokensLine(r)}, ${cost}`}
    >
      <View class="flex-row flex-wrap items-start gap-x-2">
        <View class="min-w-0 flex-row items-start gap-1.5" style={{ flexGrow: 1, flexShrink: 1, flexBasis: 120 * fontScale() }}>
          <AgentIcon kind={r.agent === "codex" ? "codex" : "claude"} size={20} slot={20} />
          <Text class={`min-w-0 flex-1 ${compact() ? `${size.detail} font-semibold` : size.title}`}>{model}</Text>
        </View>
        <Text
          class={`ml-auto max-w-full text-right ${compact() ? "" : "mt-0.5"} ${r.priced ? "font-semibold" : "text-muted-foreground"} ${size.detail}`}
          style={{ fontVariant: ["tabular-nums"] }}
        >{cost}</Text>
      </View>
      <View class="gap-0.5" onLayout={({ bounds }) => width.set(bounds.size.width)}>
        <View class="flex-row flex-wrap items-start gap-x-2">
          <View class="min-w-0 flex-row flex-wrap gap-x-2 gap-y-0.5" style={{ flexGrow: 1, flexShrink: 1, flexBasis: wide() ? 0 : 80 * fontScale() }}>
            {tokens(r.input, "in", true)}
            {tokens(r.output, "out")}
          </View>
          <If when={wide()}>{cache()}</If>
          <Text class={`ml-auto ${size.detail} text-muted-foreground`} style={{ fontVariant: ["tabular-nums"] }}>{usageWhen(r.at, props.now)}</Text>
        </View>
        <If when={!wide() && (r.cacheRead > 0 || r.cacheWrite > 0)}>{cache()}</If>
      </View>
      <View class="absolute bottom-0 left-4 right-0 h-px bg-border" />
    </View>
  );
}

/**
 * What one Provider was asked, as its daemon kept it: the last 30 days in tiles, then its recent requests (tokens,
 * cache, cost when the model's price is known) and its recent failures.
 */
export function ProviderUsage(props: { connectionId: string }) {
  const usage = signal<Usage | null>(null);
  const now = signal(Date.now());
  const allRequests = signal(false);
  const allErrors = signal(false);

  async function read(): Promise<void> {
    const current = untracked(daemon);
    if (!current) return;
    const next = await providerUsage(current, props.connectionId);
    now.set(Date.now());
    if (next) usage.set(next);
  }
  effect(() => {
    if (!connected() || lifecycle() !== "active") return;
    untracked(() => void read());
    const timer = setInterval(() => void read(), REREAD_MS);
    cleanup(() => clearInterval(timer));
  });

  const month = () => usageTotals(usage()!, usageSince(now(), USAGE_DAYS));
  const today = () => usageTotals(usage()!, localDay(now()));
  const requests = () => (allRequests() ? usage()!.requests : usage()!.requests.slice(0, FIRST_ROWS));
  const errors = () => (allErrors() ? usage()!.errors : usage()!.errors.slice(0, FIRST_ROWS));

  return (
    <If when={usage()}>
      <View testID="provider-usage">
        {/* Tiles stand on the page, as Stats' do, under a group's title. */}
        <View class="mt-6">
          <View class="min-h-[18px] flex-row items-center px-4"><Caption role="header" inRow text={`Usage · ${USAGE_DAYS} days`} /></View>
          <StatGrid testID="provider-usage-totals">
            <StatTile label="Cost" valueTestID="provider-usage-cost" value={usageCostLabel(month())} muted={!month().costKnown && month().cost === 0} detail={`${usageCostLabel(today())} today`} />
            <StatTile label="Tokens" valueTestID="provider-usage-tokens" value={formatTokens(month().tokens)} detail={`${formatTokens(today().tokens)} today`} />
            <StatTile
              label="Requests"
              valueTestID="provider-usage-requests"
              value={String(month().requests)}
              status={month().errors > 0 ? { word: `${month().errors} failed`, tone: "warn" } : undefined}
              detail={`${today().requests} today`}
            />
          </StatGrid>
        </View>
        <If when={usage()!.requests.length > 0}><Section title="Recent requests" testID="provider-usage-recent">
          <>
            {requests().map((r, i) => (
              <RequestRow testID={`provider-usage-request-${i}`} request={r} now={now()} />
            ))}
            <If when={usage()!.requests.length > FIRST_ROWS}><ShowMore testID="provider-usage-more" hidden={usage()!.requests.length - FIRST_ROWS} expanded={allRequests()} onToggle={() => allRequests.set(!allRequests())} /></If>
          </>
        </Section></If>
        <If when={usage()!.errors.length > 0}><Section title="Recent errors" testID="provider-usage-errors">
          <>
            {errors().map((e, i) => (
              <Row testID={`provider-usage-error-${i}`} lead={tile("warning")} title={e.message} subtitle={errorLine(e, now())} subtitleOneLine />
            ))}
            <If when={usage()!.errors.length > FIRST_ROWS}><ShowMore testID="provider-usage-errors-more" hidden={usage()!.errors.length - FIRST_ROWS} expanded={allErrors()} onToggle={() => allErrors.set(!allErrors())} /></If>
          </>
        </Section></If>
      </View>
    </If>
  );
}
