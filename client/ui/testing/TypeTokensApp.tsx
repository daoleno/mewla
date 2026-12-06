import { mount, Text, View } from "nsh";
import { TYPE_TOKENS } from "./typeTokens";

// Every type token on one line each, so a test can read the line height NSH gave it (kit/TypeTokens.test.tsx).
mount(() => (
  <View class="flex-1 items-start bg-background p-4">
    {TYPE_TOKENS.map(([name]) => <Text testID={`type-${name}`} class={`text-${name}`}>Mewla</Text>)}
  </View>
));
