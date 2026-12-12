import { Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { writeIntoDraft } from "../chat/Composer";
import { brainDraft } from "../session";

/** What a person can try first, in Brain's empty thread: a tap puts it in the composer, to change or send. */
export const STARTERS = ["What can you do for me?", "Fix a failing test in my project", "Remind me at 6 pm to stretch"];

export function Starters() {
  return (
    <View testID="brain-starters" class="flex-row flex-wrap items-center justify-center gap-2">
      {STARTERS.map((starter, index) => (
        <Button testID={`brain-starter-${index}`} onPress={() => writeIntoDraft(untracked(brainDraft), starter)}
          class="min-h-[36px] justify-center rounded-full bg-card px-3.5 py-1.5 hover:opacity-80 active:opacity-70">
          <Text class="text-sub text-foreground">{starter}</Text>
        </Button>
      ))}
    </View>
  );
}
