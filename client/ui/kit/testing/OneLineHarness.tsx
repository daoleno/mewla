import { mount, signal, Text, View } from "nsh";
import { OneLine } from "../OneLine";

/** Lines in a 220 pt row, for `nsh test`: one that fits, one cut after a word, one whose cut would land after a hyphen. */
const reported = signal(0);

function Harness() {
  return (
    <View style={{ width: 220 }}>
      {/* Two lines where the text engine reports its wrapping (Chrome, a phone); the headless layout reports one. */}
      <Text testID="probe" class="text-body" onTextLayout={(e) => reported.set(e.lines.length)}>Cache layer for the catalogue service</Text>
      <Text testID="probe-lines">{`${reported()} lines`}</Text>
      <OneLine testID="fits" size="body" class="text-body font-semibold" text={() => "Flaky checkout"} />
      <OneLine testID="words" size="body" class="text-body font-semibold" text={() => "Cache layer for the catalogue service"} />
      <OneLine testID="hyphen" size="sub" class="text-sub" text={() => "Pick 14-day or 7-day trial for the pricing page"} />
    </View>
  );
}

mount(Harness);
