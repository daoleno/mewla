// The wrapping card (cardWrap.tsx) as the card shell lays it out (`p-4`, daemon/genui/shell.tsx) in a card as wide as
// on the owner's phone (331 points: 299 inside), for CardWrap.test.tsx. Never bundled.
import { mount, View } from "nsh";
import Card from "./cardWrap";

mount(() => (
  <View class="flex-1 bg-background gap-4 p-2">
    <View testID="card-331" class="p-4 bg-card" style={{ width: 331 }}><Card /></View>
  </View>
));
