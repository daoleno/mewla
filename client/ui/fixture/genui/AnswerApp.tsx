import { mount, Scroll, View } from "nsh";
import Card from "./partsAnswer.gen";

/** An answer drawn with the card's real parts (shell.gen.tsx) at a phone's width, for headless tests and shots. */
mount(() => (
  <View class="flex-1 bg-background">
    <Scroll class="flex-1" contentClass="p-4" keyboardShouldPersistTaps="handled">
      <View testID="answer" style={{ width: 358 }}>
        <Card />
      </View>
    </Scroll>
  </View>
));
