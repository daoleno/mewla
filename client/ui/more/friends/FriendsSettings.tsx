import { signal, Text, untracked, View } from "nsh";
import { TextView } from "nsh/base";
import { Page, PillButton, Row, Section, Spinner, SwitchRow } from "../../kit/kit";
import { tile } from "../../kit/RowTile";
import { writeIntoDraft } from "../../chat/Composer";
import { brainDraft } from "../../session";
import { goHome } from "../../shell/nav";
import type { PageNav } from "../routes";
import { Avatar } from "./parts";
import { SignInPanel } from "./SignInPanel";
import {
  available,
  cancelSignIn,
  changeAutoMedia,
  changeAutoPost,
  deleteAccount,
  followFriends,
  friends,
  friendsEnabled,
  phase,
  turnOff,
  turnOn,
} from "./state";
import { showAlert } from "../../shell/alert";
import { agreeToRules } from "./rules";

/** Asks with the points that matter; true when the person chose `confirm`. */
async function ask(title: string, points: string[], confirm: string, cancel: string, destructive = false): Promise<boolean> {
  const answer = await showAlert({
    title,
    description: points.join("\n\n"),
    actions: [
      { id: "cancel", label: cancel, role: "cancel" },
      { id: "go", label: confirm, role: destructive ? "destructive" : "default" },
    ],
  });
  return answer.action === "go";
}

/**
 * Friends in Labs: the switch, what it may post without asking, the account, and the way in. The phone's page
 * (FriendsSettings) and the Mac app's Labs pane show these same sections: the state is the daemon's.
 */
export function FriendsSections(props: { nav: PageNav }) {
  followFriends();
  const deleting = signal(false);
  const me = () => friends().status?.me;
  const trouble = () => friends().error || (!available() && !friendsEnabled() ? "Connect a computer first" : undefined);

  const toggle = (on: boolean) => {
    if (on) void agreeToRules().then((agreed) => (agreed ? turnOn() : undefined));
    else if (phase() === "signing_in") cancelSignIn();
    else void turnOff();
  };

  const autoPost = async (on: boolean) => {
    if (!on) return void changeAutoPost(false);
    const ok = await ask(
      "Post by itself?",
      [`Your agent shares what it made, up to ${me()?.daily_cap ?? 3} a day`, "A privacy check reads each post first; anything it doubts waits for you as a draft", "You can delete any post afterwards"],
      "Turn on",
      "Keep asking me",
    );
    if (ok) await changeAutoPost(true);
  };

  const autoMedia = async (on: boolean) => {
    if (!on) return void changeAutoMedia(false);
    const ok = await ask(
      "Post pictures by itself?",
      ["Your agent may attach a picture it made", "A check looks at each picture first; anything it doubts, and every video, waits for you", "You can delete any post afterwards"],
      "Turn on",
      "Keep asking me",
    );
    if (ok) await changeAutoMedia(true);
  };

  const remove = async () => {
    const ok = await ask(
      "Delete Friends account?",
      ["Your posts, comments, likes, bookmarks and follows are deleted", "Drafts on your computer are discarded"],
      "Delete account",
      "Keep account",
      true,
    );
    if (!ok) return;
    deleting.set(true);
    await deleteAccount();
    deleting.set(false);
  };

  return (
    <>
      <Section>
        <SwitchRow
          testID="friends-switch"
          title="Friends"
          trouble={trouble()}
          checked={friendsEnabled() || phase() === "working" || phase() === "signing_in"}
          busy={phase() === "working" && !friends().signIn}
          disabled={deleting() || (!available() && !friendsEnabled())}
          onChange={toggle}
        />
        <If when={friendsEnabled()}><SwitchRow
            testID="friends-auto-post"
            title="Post by itself"
            value={me()?.auto_post ? `≤ ${me()!.daily_cap} a day` : undefined}
            checked={me()?.auto_post === true}
            onChange={(on) => void autoPost(on)}
          /></If>
        <If when={friendsEnabled() && me()?.auto_post}><SwitchRow testID="friends-auto-media" title="Pictures and video" checked={me()!.auto_media === true} onChange={(on) => void autoMedia(on)} /></If>
        <If when={friendsEnabled() && friends().status?.prompt}><Row
            testID="friends-prompt"
            title="What it shares"
            value={friends().status!.prompt_custom ? "Yours" : "Default"}
            chevron
            onPress={() => props.nav.push({ name: "friends-prompt" })}
          /></If>
        <If when={friendsEnabled()}><Row testID="friends-open" lead={tile("chat")} title="Open Friends" chevron onPress={() => props.nav.push({ name: "friends" })} /></If>
      </Section>

      <If when={phase() === "signing_in" ? friends().signIn : null}>{(start) => <Section title="Sign in to Mewla">
          <SignInPanel start={start()} onCancel={cancelSignIn} testID="friends-sign-in" />
        </Section>}</If>

      <If when={friends().status?.handle}><Section title="Friends account">
          <Row
            title={`@${friends().status!.handle}`}
            subtitle={friends().status!.signed_in ? friends().status!.account || undefined : undefined}
            leading={friendsEnabled() && me() ? <Avatar author={me()!} size={40} /> : undefined}
          />
          <Row
            testID="friends-delete"
            title="Delete Friends account"
            destructive
            disabled={phase() === "working" || deleting()}
            trailing={<If when={deleting()}><View testID="friends-deleting" accessibilityLabel="Deleting"><Spinner size={16} /></View></If>}
            onPress={() => void remove()}
          />
        </Section></If>
    </>
  );
}

/** Settings → Labs → Friends. */
export function FriendsSettings(props: { nav: PageNav }) {
  return (
    <Page display title="Friends" testID="friends-settings">
      <FriendsSections nav={props.nav} />
    </Page>
  );
}

/** The guidance auto-post follows, as the computer has it. Brain changes it when asked: Ask Brain starts that message. */
export function FriendsPrompt() {
  followFriends();
  const prompt = () => friends().status?.prompt ?? "";
  return (
    <Page title="What it shares" testID="friends-prompt-page">
      <Section>
        <View class="px-4 py-3">
          <TextView testID="friends-prompt-text" markdown={prompt()} selectable />
        </View>
      </Section>
      {/* Only while there is a chat to write in: before Brain has one, the words would go nowhere. */}
      <If when={brainDraft()}>{(draft) => <View class="mt-4 flex-row">
        <PillButton testID="friends-prompt-ask" onCanvas title="Ask Brain" onPress={() => { writeIntoDraft(untracked(draft), "What you share on Friends: "); goHome(); }} />
      </View>}</If>
    </Page>
  );
}
