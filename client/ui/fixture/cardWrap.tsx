// Tiles that wrap
// A card (it imports only nsh, so it is also an app's view): Each's tiles in a wrapping row three ways, as the guide
// teaches (`grow basis-32`), at fixed widths (130 points: two to a row inside any phone's card) and as chips
// (pattern 3's times). Its tests: CardWrap.test.tsx (headless and with --target), client/ios GenuiCardTests
// (GenuiWrapFixture, built by client/scripts/genui-ios-fixture.sh) and client/scripts/flows/card-wrap.sh (Android).
import { Text, View } from "nsh";

const tiles = ["Computers 21", "Apps 19", "Accounts 10", "Installs 30", "Stars 20", "Downloads 12k"];
const times = ["18:30", "19:00", "19:45"];

export default function Card() {
  return (
    <View class="gap-3">
      <View class="flex-row flex-wrap gap-2">
        <Each of={tiles}>{(t) => (
          <View testID={`grow ${t()}`} class="grow basis-32 bg-muted rounded-xl p-2">
            <Text class="text-sub text-foreground">{`Grow ${t()}`}</Text>
          </View>
        )}</Each>
      </View>
      <View class="flex-row flex-wrap gap-2">
        <Each of={tiles}>{(t) => (
          <View testID={`fixed ${t()}`} class="bg-muted rounded-xl p-2" style={{ width: 130 }}>
            <Text class="text-caption text-foreground">{`Fixed ${t()}`}</Text>
          </View>
        )}</Each>
      </View>
      <View class="flex-row flex-wrap gap-2">
        <Each of={times}>{(t) => (
          <View testID={`time ${t()}`} class="rounded-full border border-border px-4 py-2">
            <Text class="text-sub text-foreground">{t()}</Text>
          </View>
        )}</Each>
      </View>
    </View>
  );
}
