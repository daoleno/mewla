import { fontScale, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import { brainExecutorLabel } from "../../../core/brainMenu";
import { aboutUSD, feedADay, feedSpent, type FeedDay, type FeedHour, type FeedHourName } from "../../../core/feed/feed";
import { formatTime, formatUSD } from "../../../core/more/dates";
import { agentKindFromProvider } from "../../../core/sessions/workerPresentation";
import { currentBrain } from "../../brain/source";
import { chooseFeed, chooseFeedHour, feed, feedOn, feedSwitch, followFeed } from "../../feed/state";
import { AgentIcon } from "../../icons/AgentIcon";
import { color } from "../../kit/colors";
import { dense } from "../../kit/density";
import { Icon, type IconName } from "../../kit/Icon";
import { Caption, Page, Row, Section, SwitchRow } from "../../kit/kit";
import { PRESS, PRESSED } from "../../kit/press";

/**
 * Settings › General › Feed (owner 12-30: what it costs as a figure and a picture, not as a sentence): the switch, what
 * the last seven days took, day by day, and the rounds of its day, each with its price and a control of its own. A
 * person who has not had it yet sees what a day would take.
 */
export function FeedSettings() {
  followFeed();
  const hours = () => feed()?.hours ?? [];
  const spent = () => feedSpent(feed()?.cost);
  const pays = () => currentBrain.snapshot()?.host_executor;
  const whole = () => hours().find((one) => one.hour === "morning")?.usd ?? 0;
  return (
    <Page display title="Feed" testID="feed-settings">
      <Section>
        <SwitchRow testID="feed-switch" title="Feed" subtitle={feedSwitch().error || feed()?.trouble || feed()?.needs || undefined} checked={feedOn() || Boolean(feed()?.needs)} busy={feedSwitch().busy} onChange={chooseFeed} />
      </Section>
      <Section testID="feed-spend">
        <If when={spent()} else={<View class="gap-0.5 px-4 pb-4 pt-3.5"><Caption text="A day" /><Figure testID="feed-a-day" text={feedADay(hours())} /></View>}>
          {(now) => <Spent week={now().week} month={now().month} days={now().days} />}
        </If>
        <If when={pays()}>{(agent) => <Row testID="feed-pays" title="Paid by" trailing={(
          <View class="flex-row items-center gap-2">
            <AgentIcon kind={agentKindFromProvider(agent().provider)} size={18} slot={18} bare />
            <Text class={`${dense({ phone: "text-body", window: "text-mac-body" })} text-muted-foreground`}>{brainExecutorLabel(agent())}</Text>
          </View>
        )} />}</If>
      </Section>
      <If when={hours().length > 0}>
        <Section title="Every day" testID="feed-hours" detail={<If when={spent()}><Text testID="feed-a-day" class="text-caption font-semibold text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{feedADay(hours())}</Text></If>}>
          <View class="flex-row flex-wrap gap-2 p-3">
            <Each of={hours()} key={(one) => one.hour}>{(one) => <HourTile hour={one()} />}</Each>
          </View>
          <Row testID="feed-refresh-cost" title="Each refresh" value={aboutUSD(whole())} />
        </Section>
      </If>
    </Page>
  );
}

const Figure = (props: { text: string; testID?: string }) => (
  <Text testID={props.testID} class="text-stat font-bold line-clamp-1" style={{ fontVariant: ["tabular-nums"] }}>{props.text}</Text>
);

const BARS = 72;
/** A day of the person's as a date of its own, whatever the clock here says. */
const dateOf = (day: string): Date => { const [y, m, d] = day.split("-").map(Number); return new Date(y ?? 0, (m ?? 1) - 1, d ?? 1); };
const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] as const;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"] as const;
const dayName = (day: string): string => { const at = dateOf(day); return `${WEEKDAYS[at.getDay()]}, ${MONTHS[at.getMonth()]} ${at.getDate()}`; };

/** The last seven days: their sum, and each as a bar; a press on one says what it took, a second goes back to the sum. */
function Spent(props: { week: string; month: string; days: readonly FeedDay[] }) {
  const chosen = signal("");
  const day = () => props.days.find((one) => one.day === chosen());
  const most = () => Math.max(...props.days.map((one) => one.usd), 0.01);
  return (
    <View class="px-4 pb-3 pt-3.5">
      <View class="flex-row flex-wrap items-start justify-between gap-x-3 gap-y-1">
        <View class="max-w-full gap-0.5">
          <Caption testID="feed-spent-when" text={day() ? dayName(day()!.day) : "Last 7 days"} />
          <Figure testID="feed-spent" text={day() ? formatUSD(day()!.usd) : props.week} />
        </View>
        <If when={props.month}><View class="ml-auto items-end gap-0.5">
          <Caption text="30 days" />
          <Text testID="feed-spent-month" class="text-body text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{props.month}</Text>
        </View></If>
      </View>
      {/* From the first day that took something, each a seventh of the width; one alone would be a picture of nothing. */}
      <If when={props.days.length > 1}><View testID="feed-days" class="mt-3 flex-row">
        <Each of={props.days} key={(one) => one.day}>{(one) => (
          <Button testID={`feed-day-${one().day}`} accessibilityLabel={`${dayName(one().day)}, ${formatUSD(one().usd)}`} selected={chosen() === one().day} onPress={() => chosen.set(chosen() === one().day ? "" : one().day)}
            style={{ ...PRESS, width: `${100 / 7}%` }} activeStyle={PRESSED} class="items-center gap-1 rounded-lg active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
            <View class="w-full items-center justify-end" style={{ height: BARS }}>
              <View class="w-full rounded-md" style={{ maxWidth: 32, height: one().usd > 0 ? Math.max(4, Math.round((one().usd / most()) * BARS)) : 3, opacity: chosen() && chosen() !== one().day ? 0.35 : 1, backgroundColor: color(one().usd > 0 ? "meter" : "track") }} />
            </View>
            <Text class={`text-micro line-clamp-1 ${chosen() === one().day ? "font-semibold text-foreground" : "text-muted-foreground"}`} accessibilityElementsHidden>{WEEKDAYS[dateOf(one().day).getDay()]}</Text>
          </Button>
        )}</Each>
      </View></If>
    </View>
  );
}

const HOUR_GLYPH: Record<FeedHourName, IconName> = { morning: "sunrise", noon: "sun", evening: "moon" };
const HOUR_NAME: Record<FeedHourName, string> = { morning: "Morning", noon: "Noon", evening: "Evening" };

/** What a tile asks for "12:00 PM" on one line; where three do not fit (large text) they wrap. */
const TILE = 92;

/** A round of its day: when, what it takes, and whether it is made. The whole tile is the switch. */
function HourTile(props: { hour: FeedHour }) {
  const time = () => formatTime(new Date(2000, 0, 1, ...(props.hour.at.split(":").map(Number) as [number, number])));
  return (
    <View testID={`feed-hour-${props.hour.hour}`} role="switch" accessible accessibilityState={{ checked: props.hour.on }} accessibilityLabel={`${HOUR_NAME[props.hour.hour]} round, ${time()}, about ${formatUSD(props.hour.usd)}`}
      onPress={() => chooseFeedHour(props.hour.hour, !props.hour.on)} style={{ ...PRESS, flexGrow: 1, flexShrink: 1, flexBasis: TILE * fontScale() }} activeStyle={PRESSED}
      class={`min-w-0 gap-2 rounded-(--radius-control) p-3 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring border ${props.hour.on ? "border-transparent bg-accent" : "border-border"}`}>
      <View class="flex-row items-center justify-between">
        <Icon name={HOUR_GLYPH[props.hour.hour]} size={20} tone={props.hour.on ? "ink" : "faint"} />
        <Icon name={props.hour.on ? "check-circle-fill" : "circle"} size={18} tone={props.hour.on ? "ink" : "faint"} />
      </View>
      <View>
        <Text class={`text-sub font-semibold line-clamp-1 ${props.hour.on ? "" : "text-muted-foreground"}`} style={{ fontVariant: ["tabular-nums"] }}>{time()}</Text>
        <Text class="text-caption text-muted-foreground line-clamp-1" style={{ fontVariant: ["tabular-nums"] }}>{aboutUSD(props.hour.usd)}</Text>
      </View>
    </View>
  );
}
