import { host, mount, Text, View } from "nsh";
import { installPlatform } from "../../core/platform";
import { nshPlatform } from "../platform";
import { Meter, Row, RowButton, Section } from "../kit/kit";
import { tile } from "../kit/RowTile";

// Rows as the pages make them: a title of the person's or the computer's own words with a control after it (a button, a
// value with its bar, a state), laid out by the engine under test (testing/RowWrap.test.tsx measures each title's frame).
installPlatform(nshPlatform());
const { rows } = host.params as { rows: Array<{ title: string; subtitle?: string; trailing: "button" | "meter" | "ranked" | "state" | "value" | "longvalue" | "size" | "none" | "empty"; lead?: boolean; chevron?: boolean; oneLine?: boolean; press?: boolean; hint?: boolean }> };
const trailing = (kind: string) =>
  kind === "button" ? <RowButton label="Remove" onPress={() => {}} /> :
  kind === "meter" ? <View class="flex-row items-center gap-3"><View class="w-[72px]"><Meter share={0.4} /></View><View class="min-w-[56px]" /></View> :
  kind === "ranked" ? <View class="flex-row items-center gap-3"><View class="w-[72px]"><Meter share={0.4} /></View><Text class="min-w-[56px] text-right text-sub text-muted-foreground">≈$1.2K</Text></View> :
  kind === "state" ? <View class="h-9 w-24 rounded-xl bg-muted" /> :
  // A control that shows only sometimes (a spinner while busy, a state that is not "Connected"), here showing nothing.
  kind === "empty" ? <If when={false}><View class="h-9 w-24" /></If> : undefined;
mount(() => (
  <View class="flex-1 bg-background px-4">
    <Section>
      {rows.map((row, i) => <Row testID={`row-${i}`} textTestID={`row-${i}-text`} lead={row.lead ? tile("folder") : undefined} title={row.title} titleOneLine={row.oneLine} subtitle={row.subtitle} trailing={trailing(row.trailing)} value={row.trailing === "value" ? "Online" : row.trailing === "longvalue" ? "Offline · last seen 9:14 AM" : row.trailing === "size" ? "174 KB" : undefined} chevron={row.chevron} onPress={row.press ? () => {} : undefined} accessibilityHint={row.hint ? "Opens it" : undefined} />)}
    </Section>
  </View>
));
