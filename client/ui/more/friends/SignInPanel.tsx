import { openUrl, platform, Text, View } from "nsh";
import { Button } from "nsh/base";
import type { LoginStart } from "../../../core/friends/requests";
import { methodPage, signInChoices, type SignInChoice, type SignInMethod } from "../../../core/friends/signInMethods";
import { Icon } from "../../kit/Icon";
import { MarkView } from "../../kit/RowTile";
import { GhostAction } from "../extensions/Action";

/** Apple's own devices, where Sign in with Apple stands beside Google and GitHub (App Store guideline 4.8). */
export function appleDevice(): boolean {
  return platform.os === "ios" || platform.os === "macos";
}

/** Opens the sign-in page, on one method when one was picked. */
export function openSignIn(start: LoginStart, method?: SignInMethod): void {
  void openUrl(methodPage(start, method)).catch(() => {});
}

function SignInButton(props: { method?: SignInMethod; label: string; onPress: () => void; testID?: string }) {
  return (
    <Button
      testID={props.testID}
      accessibilityLabel={props.label}
      onPress={props.onPress}
      class={`h-[52px] flex-row items-center justify-center gap-2.5 rounded-2xl px-5 active:opacity-70 ${props.method ? "bg-muted" : "bg-primary"}`}
    >
      <If when={props.method === "email"}><Icon name="at" size={20} tone="ink" /></If>
      <If when={props.method && props.method !== "email" ? props.method : null}>{(mark) => <MarkView mark={mark()} size={20} />}</If>
      <Text class={`text-body font-semibold ${props.method ? "" : "text-primary-foreground"}`}>{props.label}</Text>
    </Button>
  );
}

/**
 * A started sign-in: its code, which the sign-in page shows too, and a button per way to sign in (Google, Apple on
 * Apple's devices, GitHub, email), each opening the page on that way. An older service names no ways: one button
 * opens its page.
 */
export function SignInPanel(props: { start: LoginStart; onCancel: () => void; testID: string }) {
  const choices = () => signInChoices(props.start.methods, appleDevice());
  return (
    <View testID={props.testID} class="gap-3 p-5">
      <View selectable class="items-center pb-1">
        <Text testID={`${props.testID}-code`} class="font-mono text-display font-semibold tracking-widest select-text" accessibilityLabel={`Code ${props.start.user_code.split("").join(" ")}`}>
          {props.start.user_code}
        </Text>
      </View>
      <If when={choices().length > 0} else={<SignInButton label="Open sign-in page" testID={`${props.testID}-open`} onPress={() => openSignIn(props.start)} />}>
        <Each of={choices()} key={(choice: SignInChoice) => choice.method}>{(choice: () => SignInChoice) => (
          <SignInButton method={choice().method} label={choice().label} testID={`${props.testID}-${choice().method}`} onPress={() => openSignIn(props.start, choice().method)} />
        )}</Each>
      </If>
      <View class="items-center pt-1">
        <GhostAction testID={`${props.testID}-cancel`} label="Cancel" onPress={props.onCancel} />
      </View>
    </View>
  );
}
