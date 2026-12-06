import { Canvas, cleanup, keymap, signal, Text, View } from "nsh";
import {
  BRAIN_KEY,
  dimensionRows,
  heatGrid,
  heatLevel,
  heatMetricFor,
  heatReadout,
  hourLabel,
  NONE_KEY,
  peakCell,
  rowFigure,
  rowLine,
  rowName,
  rowsUseCost,
  rowValue,
  shareLabel,
  WEEKDAYS,
  type HeatMetric,
  type InsightDimension,
} from "../../../core/stats/insight";
import type { Insight, SpendRow } from "../../../core/stats/statsPayload";
import { color, withAlpha } from "../../kit/colors";
import { RankedRow, Section, ShowMore } from "../../kit/kit";
import { Segmented } from "../../kit/Segmented";

/**
 * Where the range's time and tokens went (daemon/stats/insight.go): one card answers "on what" (projects, kinds of
 * work, Works) with each slice's share, one map answers "when" (weekday × hour, by spend or by the agents' time).
 */

const ROWS = 6;
const dimension = signal<InsightDimension>("projects");
const heatMetric = signal<HeatMetric>("cost");
const whereOpen = signal(false);

const DIMENSIONS: ReadonlyArray<{ key: InsightDimension; label: string }> = [
  { key: "projects", label: "Projects" },
  { key: "kinds", label: "Kinds" },
  { key: "works", label: "Works" },
];

/** The stacked bar over the list: the first five slices in steps of one hue, the rest on the track. */
function ShareBar(props: { rows: readonly SpendRow[]; total: number; usesCost: boolean }) {
  const total = () => props.total;
  const top = () => props.rows.slice(0, 5);
  const rest = () => Math.max(0, total() - top().reduce((sum, row) => sum + rowValue(row, props.usesCost), 0));
  return (
    <View testID="where-share" class="mx-4 mb-1.5 mt-3.5 h-[10px] flex-row gap-[2px] overflow-hidden rounded-full" accessibilityElementsHidden>
      {top().map((row, i) => <View style={{ flex: rowValue(row, props.usesCost) / Math.max(1, total()), backgroundColor: withAlpha(color("meter"), 1 - i * 0.17) }} />)}
      <If when={rest() > 0}><View class="bg-track" style={{ flex: rest() / Math.max(1, total()) }} /></If>
    </View>
  );
}

export function WhereItWent(props: { insight: Insight; total: number; onOpenWork?: (workId: string) => void }) {
  const rows = () => dimensionRows(props.insight, dimension());
  // Shares are of the whole range (every project's sum), Works included.
  const usesCost = () => rowsUseCost(props.insight.projects);
  const total = () => props.insight.projects.reduce((sum, row) => sum + rowValue(row, usesCost()), 0);
  const max = () => Math.max(1, ...rows().map((row) => rowValue(row, usesCost())));
  const shown = () => (whereOpen() ? rows() : rows().slice(0, ROWS));
  const opens = (row: SpendRow) => dimension() === "works" && row.key !== BRAIN_KEY && row.key !== NONE_KEY && Boolean(props.onOpenWork);
  return (
    <Section
      title="Where it went"
      testID="stats-where"
      detail={<Segmented fit testID="where-dimension" accessibilityLabel="Where it went by" options={DIMENSIONS} value={dimension()} onChange={(key) => { dimension.set(key); whereOpen.set(false); }} />}
    >
      <ShareBar rows={rows()} total={total()} usesCost={usesCost()} />
      {shown().map((row) => (
        <RankedRow
          testID={`where-${dimension()}-${row.key}`}
          tone="meter"
          subtitleOneLine
          title={rowName(row, dimension())}
          subtitle={[shareLabel(rowValue(row, usesCost()), total()), rowLine(row, dimension())].filter(Boolean).join(" · ")}
          share={rowValue(row, usesCost()) / max()}
          value={rowFigure(row, usesCost())}
          onPress={opens(row) ? () => props.onOpenWork!(row.key) : undefined}
        />
      ))}
      <If when={rows().length > ROWS}><ShowMore testID="more-where" hidden={rows().length - ROWS} expanded={whereOpen()} onToggle={() => whereOpen.set(!whereOpen())} /></If>
    </Section>
  );
}

const LABEL_WIDTH = 30;
const GAP = 2;
const METRICS: ReadonlyArray<{ key: HeatMetric; label: string }> = [
  { key: "cost", label: "Spend" },
  { key: "time", label: "Time" },
];
const LEVEL_ALPHA = [0, 0.28, 0.5, 0.74, 1];

/**
 * The week by hour: a row a weekday, a cell an hour, one hue whose strength is the hour's spend (or agent time) over
 * the busiest hour's. The readout over it names the busiest hour; a tap, the pointer or the arrow keys pick another.
 */
export function WhenHeat(props: { insight: Insight }) {
  const width = signal(0);
  const focus = signal<{ day: number; hour: number } | null>(null);
  const metric = () => heatMetricFor(props.insight, heatMetric());
  const grid = () => heatGrid(props.insight, metric());
  const max = () => Math.max(0, ...grid().map((row) => Math.max(0, ...row)));
  const cell = () => Math.max(4, (width() - LABEL_WIDTH - GAP * 23) / 24);
  const height = () => cell() * 7 + GAP * 6;
  const active = () => focus() ?? peakCell(grid()) ?? { day: 0, hour: 0 };
  const at = (x: number, y: number) => {
    const step = cell() + GAP;
    const hour = Math.floor((x - LABEL_WIDTH) / step);
    const day = Math.floor(y / step);
    return hour >= 0 && hour < 24 && day >= 0 && day < 7 ? { day, hour } : null;
  };
  let unbind: (() => void) | null = null;
  const release = () => {
    unbind?.();
    unbind = null;
  };
  cleanup(release);
  const move = (days: number, hours: number) => {
    const from = active();
    focus.set({ day: (from.day + days + 7) % 7, hour: (from.hour + hours + 24) % 24 });
  };
  return (
    <Section
      title="When"
      testID="stats-when"
      detail={<Segmented fit testID="when-metric" accessibilityLabel="When by" options={METRICS} value={metric()} onChange={(key) => heatMetric.set(key)} />}
    >
      <View class="px-4 pb-3 pt-3">
        <View class="self-start rounded-full bg-primary px-2.5 py-1">
          <Text testID="when-readout" class="text-caption font-semibold text-primary-foreground" style={{ fontVariant: ["tabular-nums"] }}>{heatReadout(props.insight, active().day, active().hour)}</Text>
        </View>
        <View
          testID="when-grid"
          class="mt-2.5"
          style={{ height: height() }}
          role="adjustable"
          focusable
          accessibilityLabel={metric() === "cost" ? "Spend by hour of the week" : "Agent time by hour of the week"}
          accessibilityValue={{ text: heatReadout(props.insight, active().day, active().hour) }}
          accessibilityActions={[{ name: "increment" }, { name: "decrement" }]}
          onAccessibilityAction={({ actionName }) => move(0, actionName === "increment" ? 1 : -1)}
          onLayout={({ bounds }) => width.set(bounds.size.width)}
          onMouseMove={(e) => {
            const picked = at(e.position.x, e.position.y);
            if (picked) focus.set(picked);
          }}
          onMouseLeave={() => focus.set(null)}
          onPress={(e) => focus.set(at(e.position.x, e.position.y))}
          onFocus={() => {
            release();
            unbind = keymap.bind({ left: () => move(0, -1), right: () => move(0, 1), up: () => move(-1, 0), down: () => move(1, 0) }, { when: "notEditing" });
          }}
          onBlur={() => {
            release();
            focus.set(null);
          }}
        >
          {/* Every other weekday named (a row is shorter than a line of text), each centred on its row. */}
          {WEEKDAYS.map((day, i) => (
            <If when={i % 2 === 0}>
              <Text class="absolute left-0 text-caption text-muted-foreground" accessibilityElementsHidden style={{ top: i * (cell() + GAP) + cell() / 2 - 8, lineHeight: 16 }}>{day}</Text>
            </If>
          ))}
          <Canvas
            style={{ position: "absolute", left: LABEL_WIDTH, top: 0, width: Math.max(0, width() - LABEL_WIDTH), height: height() }}
            accessibilityElementsHidden
            draw={(cx) => {
              const size = cell();
              const peak = max();
              const chosen = active();
              const values = grid();
              for (let day = 0; day < 7; day++) {
                for (let hour = 0; hour < 24; hour++) {
                  const level = heatLevel(values[day]?.[hour] ?? 0, peak);
                  cx.fillStyle = level === 0 ? color("track") : withAlpha(color("meter"), LEVEL_ALPHA[level]);
                  const x = hour * (size + GAP);
                  const y = day * (size + GAP);
                  cx.beginPath();
                  cx.roundRect(x, y, size, size, Math.min(3, size / 3));
                  cx.fill();
                  if (day === chosen.day && hour === chosen.hour) {
                    cx.strokeStyle = color("ink");
                    cx.lineWidth = 2;
                    cx.beginPath();
                    cx.roundRect(x + 1, y + 1, size - 2, size - 2, Math.min(3, size / 3));
                    cx.stroke();
                  }
                }
              }
            }}
          />
        </View>
        <View class="mt-1.5 h-[16px]" accessibilityElementsHidden>
          {[0, 6, 12, 18].map((hour) => (
            <Text class="absolute text-caption text-muted-foreground" style={{ left: LABEL_WIDTH + hour * (cell() + GAP) }}>{hourLabel(hour)}</Text>
          ))}
        </View>
      </View>
    </Section>
  );
}
