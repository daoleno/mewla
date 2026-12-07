import { Text, View } from "nsh";
import { Button } from "nsh/base";
import { MOVED_CARD, MOVED_ROW_TITLE } from "../../core/update/moved";
import { Row } from "../kit/kit";
import { tile } from "../kit/RowTile";
import { getNewApp, movedCard } from "./hint";
import { newAppLink, openNewApp } from "./moved";

/** The old app's one-time card (core/update/moved.ts): Mewla moved, install the new app, pair once, remove this one. One button. */
export function MovedCard() {
  return (
    <Row
      testID="moved-card"
      lead={tile("download")}
      title={MOVED_CARD.title}
      subtitle={MOVED_CARD.subtitle}
      trailing={
        <Button testID="moved-card-action" onPress={getNewApp} class="rounded-full bg-primary px-3.5 py-1.5 active:opacity-70">
          <Text class="text-sub font-medium text-primary-foreground">{MOVED_CARD.button}</Text>
        </Button>
      }
    />
  );
}

/** About's permanent row in the old app: one tap to the new app's page, no second line. */
export function MovedRow() {
  return <If when={newAppLink() !== null && !movedCard()}><Row testID="moved-row" lead={tile("download")} title={MOVED_ROW_TITLE} chevron onPress={() => void openNewApp()} /></If>;
}
