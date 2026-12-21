// Compound interest
import { computed, Text, View } from "nsh";
import { Area, Grid, Line, Plot, PlotAxis } from "nsh/base/plot";
import { Action, send, Slider, state } from "mewla/card";

export default function Card() {
  const rate = state("rate", 5);
  const years = state("years", 20);
  const rows = computed(() => {
    const out = [];
    for (let y = 0; y <= years(); y++) out.push({ y, v: 10000 * Math.pow(1 + rate() / 100, y) });
    return out;
  });
  const money = (v: number) => "$" + Math.round(v).toLocaleString("en-US");
  return (
    <View class="gap-3">
      <Text class="text-sub font-semibold text-foreground">{`${money(rows()[years()]!.v)} after ${years()} years`}</Text>
      <Plot data={rows()} x={(d: { y: number }) => d.y} style={{ height: 180, marginLeft: 44, marginBottom: 20 }}>
        <Grid class="stroke-border" />
        <Area y1={(d: { v: number }) => d.v} class="fill-primary/10" />
        <Line y={(d: { v: number }) => d.v} class="stroke-primary stroke-2" />
        <PlotAxis placement="left" ticks={4} format={(v) => "$" + Math.round(v / 1000) + "k"} labelClass="pr-2 text-caption text-muted-foreground" />
        <PlotAxis placement="bottom" ticks={5} labelClass="pt-1 text-caption text-muted-foreground" />
      </Plot>
      <Text class="text-caption text-muted-foreground">{`Rate ${rate()}%`}</Text>
      <Slider min={1} max={12} step={0.5} value={rate()} onChange={(e) => rate.set(e.value as number)} />
      <Text class="text-caption text-muted-foreground">{`Years ${years()}`}</Text>
      <Slider min={1} max={40} value={years()} onChange={(e) => years.set(e.value as number)} />
      <Action onPress={() => send(`Plan with ${rate()}% for ${years()} years`, { rate: rate(), years: years() })}>Use this plan</Action>
    </View>
  );
}
