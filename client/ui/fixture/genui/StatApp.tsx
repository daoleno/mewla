import { mount, View } from "nsh";
import Card from "./statAnswer.gen";

/** A Stat on a Panel and one on its own (daemon/genui fixtures_test.go statAnswer), at a phone's width. */
mount(() => (
  <View class="flex-1 bg-background p-4">
    <View style={{ width: 358 }}>
      <Card />
    </View>
  </View>
));
