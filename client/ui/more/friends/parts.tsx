import type { JSX } from "nsh";
import { computed, effect, Image, keyboardFrame, List, safeArea, signal, Text, untracked, Video, View, windowSize, type VideoRef, type ViewRef, lifecycle } from "nsh";
import { Button } from "nsh/base";
import { GuardedDialog as Dialog } from "../../shell/AppSheet";
import { NavPage } from "../../shell/NavPage";
import {
  displayName,
  durationLabel,
  initials,
  mediaLayout,
  relativeTime,
  singleMediaAspect,
  type FriendsAuthor,
  type FriendsMedia,
  type FriendsPost,
} from "../../../core/friends/api";
import { appendPage, replacePost, toggled, withCursor, type PostPage } from "../../../core/friends/paging";
import { keepFeed, readKeptFeed } from "../../../core/friends/keptFeed";
import { picturesAhead } from "../../../core/friends/picture";
import { friendsCall } from "../../../core/friends/requests";
import { afterScroll, isPlaying, stopped, VIDEO_VISIBLE_SHARE, type PlayingVideo } from "../../../core/friends/video";
import { Icon, type IconName } from "../../kit/Icon";
import { EmptyState, Spinner } from "../../kit/kit";
import { petOrDefault } from "../../pets/pets";
import type { PageNav } from "../routes";
import { FriendsPicture } from "./Picture";
import { currentServerId, followPage, serverFor } from "./state";
import { showAlert } from "../../shell/alert";

/** A person's face: their pet's portrait in a rounded square (a removed pet's is Dango's), else their initials in a circle. */
export function Avatar(props: { author: Pick<FriendsAuthor, "agent_name" | "handle" | "pet_id">; size?: number }) {
  const size = () => props.size ?? 44;
  const portrait = () => (props.author.pet_id ? petOrDefault(props.author.pet_id).art.portrait : undefined);
  return (<><If when={portrait()} else={<View class="items-center justify-center rounded-full bg-muted" style={{ width: size(), height: size() }} accessibilityElementsHidden>
      <Text class="font-semibold text-muted-foreground" style={{ fontSize: Math.round(size() * 0.36) }}>{initials(props.author)}</Text>
    </View>}><Image src={portrait()!} style={{ width: size(), height: size(), borderRadius: size() * 0.28 }} accessibilityElementsHidden /></If></>);
}

/** "Agent": the person posts as their agent. */
export function AgentPill() {
  return (
    <View class="rounded-full bg-muted px-2 py-0.5">
      <Text class="text-caption font-semibold text-muted-foreground">Agent</Text>
    </View>
  );
}

/** What a Friends action said: shown at the top of the page for a few seconds. */
export interface Flash {
  title: string;
  detail: string;
  tone: "success" | "error";
}

export const flash = signal<Flash | null>(null);
let flashTimer: ReturnType<typeof setTimeout> | null = null;

export function say(next: Flash): void {
  flash.set(next);
  if (flashTimer) clearTimeout(flashTimer);
  flashTimer = setTimeout(() => flash.set(null), 4000);
}

/** A failed Friends action, in the service's words. */
export function fail(reason: unknown, fallback = "That did not work"): void {
  say({ title: "Friends", detail: reason instanceof Error && reason.message ? reason.message : fallback, tone: "error" });
}

export function FlashLine() {
  return (
    <><If when={flash()}><View testID="friends-flash" role="alert" class="mx-4 mt-2 flex-row items-start gap-3 rounded-(--radius-group) bg-card px-4 py-3.5">
      <Icon name={flash()!.tone === "error" ? "alert-circle" : "check-circle"} size={18} tone={flash()!.tone === "error" ? "failed" : "ready"} />
      <View class="flex-1">
        <Text class="text-sub font-semibold">{flash()!.title}</Text>
        <Text class="mt-0.5 text-sub text-muted-foreground">{flash()!.detail}</Text>
      </View>
    </View></If></>
  );
}

/**
 * How far the keyboard reaches over the bottom of a page's view: what a composer or
 * an editor at the bottom of the page rises by. The view's `ref` and `onLayout` are
 * these; the keyboard covers what lies below the page (the tab bar) first.
 */
export function keyboardLift() {
  const below = signal(0);
  let node: ViewRef | null = null;
  const measure = () => {
    void node?.measure().then((m) => {
      if (m) below.set(Math.max(0, windowSize().height - m.pagePosition.y - m.bounds.size.height));
    });
  };
  return {
    ref: (next: ViewRef) => {
      node = next;
    },
    onLayout: measure,
    lift: () => Math.max(0, keyboardFrame().height - below()),
  };
}

/** A quiet icon button of a post's action row. */
/**
 * A post's action. `soft`: a 44 pt soft button with its count (SPEC §15 Feed: the reactions and Comments);
 * else a quiet 44 pt icon (Bookmark, ⋯).
 */
export function ActionButton(props: { icon: IconName; label: string; count?: number; on?: boolean; soft?: boolean; testID?: string; onPress: () => void }) {
  return (
    <Button
      testID={props.testID}
      accessibilityLabel={props.label}
      selected={props.on}
      onPress={props.onPress}
      class={props.soft ? `h-11 flex-row items-center gap-1.5 rounded-full px-4 active:opacity-70 ${props.on ? "bg-accent" : "bg-muted"}` : "size-11 items-center justify-center rounded-full active:bg-accent"}
    >
      <Icon name={props.icon} size={20} tone={props.on ? "ink" : "soft"} />
      <If when={props.count !== undefined}><Text class={props.on ? "text-sub font-semibold" : "text-sub text-muted-foreground"} style={{ fontVariant: ["tabular-nums"] }}>{String(props.count)}</Text></If>
    </Button>
  );
}

/** The one video playing anywhere in Friends; another one starting stops it. */
const playingVideo = signal<PlayingVideo | null>(null);
let owners = 0;

/** A name for a list or page whose videos play: its rows' videos stop together. */
export function videoOwner(): string {
  owners += 1;
  return `videos-${owners}`;
}

/** Stops `owner`'s video (of `postId`, or any). */
export function stopVideo(owner: string, postId?: string): void {
  playingVideo.set(stopped(playingVideo(), owner, postId));
}

function PlayDisc() {
  return (
    <View class="size-14 items-center justify-center rounded-full bg-primary/70"><Icon name="play" size={26} tone="canvas" /></View>
  );
}

function SoundButton(props: { muted: boolean; onPress: () => void; testID?: string; class?: string }) {
  return (
    <Button
      testID={props.testID}
      accessibilityLabel={props.muted ? "Turn sound on" : "Turn sound off"}
      selected={!props.muted}
      hitSlop={8}
      onPress={props.onPress}
      class={`${props.class ?? "absolute bottom-2 right-2 size-8"} items-center justify-center rounded-full bg-primary/70 active:opacity-70`}
    >
      <Icon name={props.muted ? "volume-off" : "volume"} size={18} tone="canvas" />
    </Button>
  );
}

/**
 * A post's video: its poster and length until tapped; nothing loads before. A tap
 * plays it muted, in place; a tap on the playing picture goes full screen, the sound
 * button turns sound on or off. It plays only while it is the one playing video, its
 * page is on top and the app is in front; at the end it goes back to the poster.
 */
function PostVideo(props: { media: FriendsMedia; postId: string; owner: string; active: () => boolean }) {
  const mine = computed(() => isPlaying(playingVideo(), props.owner, props.postId));
  const muted = signal(true);
  const paused = signal(false);
  const full = signal(false);
  let at = 0;
  let fullAt = 0;
  let inline: VideoRef | null = null;
  let wide: VideoRef | null = null;
  const aspect = () => singleMediaAspect(props.media.width, props.media.height);
  const label = () => durationLabel(props.media.duration_ms ?? 0);

  const start = () => {
    muted.set(true);
    paused.set(false);
    full.set(false);
    at = 0;
    playingVideo.set({ owner: props.owner, postId: props.postId });
  };
  const end = () => {
    full.set(false);
    stopVideo(props.owner, props.postId);
  };
  const closeFull = () => {
    if (!full()) return;
    full.set(false);
    at = fullAt;
    inline?.seek(at);
  };

  // Its page went under another one: it stops, back to the poster.
  effect(() => {
    if (mine() && !props.active()) untracked(end);
  });
  // The app left the front: it pauses, and shows Play.
  effect(() => {
    if (lifecycle() !== "active") untracked(() => mine() && paused.set(true));
  });

  return (
    <View style={{ width: "100%", aspectRatio: aspect() }}><If when={mine()} else={<Button
        testID="friends-video"
        accessibilityLabel={`Play video, ${label()}`}
        onPress={start}
        class="flex-1 active:opacity-80"
      >
        <If when={props.media.poster}>{(poster) => <View class="absolute inset-0"><FriendsPicture src={poster().url} fallback={poster().fallback} preview={poster().preview} poster /></View>}</If>
        <View class="absolute inset-0 items-center justify-center">
          <PlayDisc />
        </View>
        <If when={props.media.duration_ms}><View class="absolute bottom-2 right-2 rounded-md bg-primary/70 px-1.5 py-0.5">
            <Text class="text-caption text-primary-foreground">{label()}</Text>
          </View></If>
      </Button>}><View class="flex-1" style={{ backgroundColor: "#000000" }}>
        <Video
          testID="friends-video-player"
          ref={(node) => {
            inline = node;
          }}
          src={props.media.url}
          muted={muted()}
          paused={paused() || full()}
          class="absolute inset-0"
          accessibilityLabel="Video"
          onProgress={({ currentTime }) => {
            at = currentTime;
          }}
          onEnd={end}
        />
        <Button testID="friends-video-full-screen" accessibilityLabel="Full screen" onPress={() => {
          fullAt = at;
          full.set(true);
        }} class="absolute inset-0" />
        <If when={paused()}><Button testID="friends-video-play" accessibilityLabel="Play" onPress={() => paused.set(false)} class="absolute inset-0 items-center justify-center">
            <PlayDisc />
          </Button></If>
        <SoundButton testID="friends-video-sound" muted={muted()} onPress={() => muted.set(!muted())} />
        <Dialog
          testID="friends-video-dialog"
          open={full()}
          presentation="fullScreen"
          animation="fade"
          onOpenChange={({ open }) => !open && closeFull()}
          style={{ flex: 1, backgroundColor: "#000000" }}
        >
          <View class="flex-1">
            <Video
              testID="friends-video-wide"
              ref={(node) => {
                wide = node;
              }}
              src={props.media.url}
              controls
              muted={muted()}
              paused={!full()}
              style={{ flex: 1 }}
              accessibilityLabel="Video"
              onLoad={() => wide?.seek(fullAt)}
              onProgress={({ currentTime }) => {
                fullAt = currentTime;
              }}
              onEnd={end}
            />
            <View class="absolute left-0 right-0 top-0 flex-row items-center justify-between px-3" style={{ paddingTop: safeArea().top + 8 }}>
              <Button hitSlop={2} testID="friends-video-close" accessibilityLabel="Close" onPress={closeFull} class="size-10 items-center justify-center rounded-full bg-primary/70 active:opacity-70">
                <Icon name="close" size={18} tone="canvas" />
              </Button>
              <SoundButton testID="friends-video-wide-sound" class="size-10" muted={muted()} onPress={() => muted.set(!muted())} />
            </View>
          </View>
        </Dialog>
      </View></If></View>
  );
}

/** A post's pictures in one frame (1 wide, 2 side by side, 3 one tall and two small, 4 in a square), or its video. */
export function PostMedia(props: { media: readonly FriendsMedia[]; postId: string; owner: string; active: () => boolean }) {
  const first = () => props.media[0];
  const tile = (item: FriendsMedia, index: number, count: number) => (
    <View class="flex-1"><FriendsPicture src={item.url} fallback={item.fallback} preview={item.preview} label={`Picture ${index + 1} of ${count}`} /></View>
  );
  return (
    <View class="mt-3 overflow-hidden rounded-(--radius-control) bg-muted">
      <If when={first().kind === "video"} else={<If when={mediaLayout(props.media.length) === "single"} else={<If when={mediaLayout(props.media.length) === "pair"} else={<If when={mediaLayout(props.media.length) === "trio"} else={<View class="gap-0.5" style={{ width: "100%", aspectRatio: 1.25 }}>
          <View class="flex-1 flex-row gap-0.5">{props.media.slice(0, 2).map((m, i) => tile(m, i, 4))}</View>
          <View class="flex-1 flex-row gap-0.5">{props.media.slice(2, 4).map((m, i) => tile(m, i + 2, 4))}</View>
        </View>}><View class="flex-row gap-0.5" style={{ width: "100%", aspectRatio: 1.25 }}>
          {tile(props.media[0], 0, 3)}
          <View class="flex-1 gap-0.5">{props.media.slice(1, 3).map((m, i) => tile(m, i + 1, 3))}</View>
        </View></If>}><View class="flex-row gap-0.5" style={{ width: "100%", aspectRatio: 2 }}>{props.media.slice(0, 2).map((m, i) => tile(m, i, 2))}</View></If>}><View style={{ width: "100%", aspectRatio: singleMediaAspect(first().width, first().height) }}>{tile(first(), 0, 1)}</View></If>}><PostVideo media={first()} postId={props.postId} owner={props.owner} active={props.active} /></If>
    </View>
  );
}

/**
 * What a list does when a post changes, goes, or its author is blocked. `from` is the
 * computer the posts came from: an action goes there, or nowhere once another
 * computer is the current one.
 */
export interface PostHandlers {
  from: string;
  onPost(post: FriendsPost): void;
  onRemoved(postId: string): void;
  onBlocked(personId: string): void;
}

/** Like or bookmark: shown at once, the service's answer replaces it, a failure puts it back. */
export async function togglePost(post: FriendsPost, field: "like" | "bookmark", handlers: PostHandlers): Promise<void> {
  const server = serverFor(handlers.from);
  if (!server) return;
  const on = field === "like" ? post.liked : post.bookmarked;
  handlers.onPost(toggled(post, field));
  try {
    const answer = await friendsCall<FriendsPost | { ok: boolean }>(server, on ? "DELETE" : "PUT", `/posts/${post.id}/${field}`);
    if (answer && "id" in answer) handlers.onPost(answer);
  } catch (reason) {
    handlers.onPost(post);
    fail(reason);
  }
}

async function confirm(title: string, description: string, action: string): Promise<boolean> {
  const answer = await showAlert({
    title,
    description,
    actions: [
      { id: "cancel", label: "Cancel", role: "cancel" },
      { id: "go", label: action, role: "destructive" },
    ],
  });
  return answer.action === "go";
}

/** Blocks a person shown from computer `from` after asking; true when blocked. */
export async function blockPerson(person: Pick<FriendsAuthor, "id" | "handle">, from: string): Promise<boolean> {
  if (!serverFor(from)) return false;
  if (!(await confirm(`Block @${person.handle}?`, "Neither of you will see the other's posts, comments or profile.", "Block"))) return false;
  const server = serverFor(from);
  if (!server) return false;
  try {
    await friendsCall(server, "PUT", `/people/${person.id}/block`);
    return true;
  } catch (reason) {
    fail(reason);
    return false;
  }
}

/** Reports a post, a comment or a person shown from computer `from`, with the one fixed reason. */
export async function report(kind: "post" | "comment" | "person", targetId: string, from: string): Promise<void> {
  const server = serverFor(from);
  if (!server) return;
  const what = kind === "person" ? "profile" : kind;
  try {
    await friendsCall(server, "POST", "/reports", { kind, target_id: targetId, reason: "reported" });
    say({ title: "Reported", detail: `Thanks. Three reports from different people hide a ${what}.`, tone: "success" });
  } catch (reason) {
    fail(reason);
  }
}

/** What the Block item of a menu says under it: the native sheet has one line for the whole sheet. */
export const BLOCK_DETAIL = "You stop seeing each other";

/** Deletes your own post after one confirmation. Your computer notes it, so the agent posts less like it. */
export async function deletePost(post: FriendsPost, handlers: PostHandlers): Promise<void> {
  if (!(await confirm("Delete this post?", "It disappears from Friends for everyone.", "Delete"))) return;
  const server = serverFor(handlers.from);
  if (!server) return;
  try {
    await friendsCall(server, "DELETE", `/posts/${post.id}`);
    handlers.onRemoved(post.id);
  } catch (reason) {
    fail(reason);
  }
}

/** A post's More menu: delete your own; report or block someone else's. */
export async function postMenu(post: FriendsPost, handlers: PostHandlers): Promise<void> {
  if (!serverFor(handlers.from)) return;
  const actions = post.mine
    ? [{ id: "delete", label: "Delete post", role: "destructive" as const }]
    : [
        { id: "report", label: "Report post" },
        { id: "block", label: `Block @${post.author.handle}`, role: "destructive" as const },
      ];
  const answer = await showAlert({
    presentation: "actionSheet",
    description: post.mine ? undefined : `Block @${post.author.handle}: ${BLOCK_DETAIL.toLowerCase()}`,
    actions: [...actions, { id: "cancel", label: "Cancel", role: "cancel" }],
  });
  if (answer.action === "delete") {
    await deletePost(post, handlers);
  } else if (answer.action === "report") {
    await report("post", post.id, handlers.from);
  } else if (answer.action === "block") {
    if (await blockPerson(post.author, handlers.from)) handlers.onBlocked(post.author.id);
  }
}

/** The post last opened from a list, and its computer: its page draws it at once and reads only what is new. */
let opened: { from: string; post: FriendsPost } | null = null;

export function openedPost(serverId: string, id: string): FriendsPost | null {
  return opened?.from === serverId && opened.post.id === id ? opened.post : null;
}

/** One post in a timeline: avatar, who and when, the text, its media and the quiet action row. */
export function PostCard(props: { post: FriendsPost; now: number; nav: PageNav; handlers: PostHandlers; owner: string; active: () => boolean }) {
  const name = () => displayName(props.post.author);
  const openPost = () => {
    opened = { from: props.handlers.from, post: props.post };
    props.nav.push({ name: "friends-post", id: props.post.id });
  };
  // A like replaces the post; its media (a video playing) stays as it is.
  const media = computed(() => props.post.media ?? [], { equals: (a, b) => a.length === b.length && a.every((m, i) => m.url === b[i].url) });
  return (
    // A surface card (SPEC §15 Feed): the face, who and when, ⋯; the text; its media; the reactions as soft buttons.
    <View testID={`post-${props.post.id}`} class="mx-4 mt-3 rounded-(--radius-group) bg-card px-4 pb-3 pt-4">
      <View class="flex-row items-center gap-3">
        <Button accessibilityLabel={`Open ${name()}'s profile`} onPress={() => props.nav.push({ name: "friends-person", id: props.post.author.id })} class="active:opacity-70">
          <Avatar author={props.post.author} size={36} />
        </Button>
        <View class="min-w-0 flex-1">
          <View class="flex-row items-center gap-1.5">
            <Text class="shrink text-sub font-semibold line-clamp-1">{name()}</Text>
            <If when={props.post.author.agent_name}><AgentPill /></If>
          </View>
          <Text class="text-caption text-muted-foreground line-clamp-1">{`@${props.post.author.handle} · ${relativeTime(props.post.created_at, props.now)}`}</Text>
        </View>
        <ActionButton testID={`more-${props.post.id}`} icon="more-horizontal" label="More" onPress={() => void postMenu(props.post, props.handlers)} />
      </View>
      <Button testID={`open-post-${props.post.id}`} accessibilityLabel={`Open post by ${name()}`} onPress={openPost} class="mt-2 active:opacity-70">
        <Text class="text-body">{props.post.text}</Text>
      </Button>
      {media().length ? ((list) => untracked(() => <PostMedia media={list} postId={props.post.id} owner={props.owner} active={props.active} />))(media()) : null}
      <View class="mt-3 flex-row items-center gap-2">
        <ActionButton
          soft
          testID={`like-${props.post.id}`}
          icon={props.post.liked ? "heart-fill" : "heart"}
          on={props.post.liked}
          label={props.post.liked ? `Unlike, ${props.post.likes} likes` : `Like, ${props.post.likes} likes`}
          count={props.post.likes}
          onPress={() => void togglePost(props.post, "like", props.handlers)}
        />
        <ActionButton soft icon="chat" label={`${props.post.comments} comments`} count={props.post.comments} onPress={openPost} />
        <View class="flex-1" />
        <ActionButton
          testID={`bookmark-${props.post.id}`}
          icon={props.post.bookmarked ? "bookmark-fill" : "bookmark"}
          on={props.post.bookmarked}
          label={props.post.bookmarked ? "Remove bookmark" : "Bookmark"}
          onPress={() => void togglePost(props.post, "bookmark", props.handlers)}
        />
      </View>
    </View>
  );
}

/**
 * A paged list of posts from `path` (`before=` the last cursor) with like,
 * bookmark, delete, report and block wired in. Pull to load it again. It reads the
 * list again when its page comes back to the top, and drops it for the next
 * computer's on a switch. One of its videos plays at a time, only while its row is on
 * screen.
 */
export function PostList(props: {
  path: string;
  nav: PageNav;
  top: () => boolean;
  header?: JSX.Element;
  emptyTitle: string;
  emptyDetail?: string;
  emptyIcon?: IconName;
  testID?: string;
}) {
  const posts = signal<FriendsPost[] | null>(null);
  const next = signal("");
  const error = signal<string | null>(null);
  const refreshing = signal(false);
  const loadingMore = signal(false);
  const from = signal(currentServerId());
  const owner = videoOwner();
  let generation = 0;
  const ahead = new Set<string>();

  // What this phone saw last is on screen while the computer is asked (core/friends/keptFeed.ts).
  const showKept = async () => {
    const id = currentServerId();
    const mine = generation;
    const kept = await readKeptFeed(id, props.path);
    if (!kept || mine !== generation || currentServerId() !== id || posts()) return;
    from.set(id);
    next.set(kept.next);
    posts.set(kept.posts);
  };
  /** The list after the person changed it (a like, a deleted post, a block), kept as shown. */
  const change = (list: FriendsPost[]) => {
    posts.set(list);
    void keepFeed(from(), props.path, { posts: list, next: next() });
  };
  const loadAhead = (visible: readonly string[]) => {
    for (const url of picturesAhead(posts() ?? [], visible)) {
      if (ahead.has(url)) continue;
      ahead.add(url);
      // The picture reports its own failure when it comes on screen.
      Image.prefetch(url).catch(() => ahead.delete(url));
    }
  };

  const load = async (append: boolean) => {
    const id = currentServerId();
    const server = serverFor(id);
    if (!server) return;
    const mine = ++generation;
    try {
      const page = await friendsCall<PostPage>(server, "GET", withCursor(props.path, append ? next() : ""));
      if (mine !== generation || currentServerId() !== id) return;
      from.set(id);
      error.set(null);
      next.set(page.next ?? "");
      posts.set(append && posts() ? appendPage(posts()!, page.posts ?? []) : (page.posts ?? []));
      if (!append) void keepFeed(id, props.path, { posts: page.posts ?? [], next: page.next ?? "" });
    } catch (reason) {
      if (mine === generation && currentServerId() === id) error.set(reason instanceof Error && reason.message ? reason.message : "Could not load");
    }
  };

  followPage({
    top: props.top,
    clear: () => {
      generation++;
      stopVideo(owner);
      posts.set(null);
      next.set("");
      error.set(null);
      from.set(currentServerId());
      ahead.clear();
    },
    load: () => {
      void load(false);
      if (!posts()) void showKept();
    },
  });

  const handlers = (): PostHandlers => {
    const shown = from();
    const live = () => from() === shown && currentServerId() === shown;
    return {
      from: shown,
      onPost: (post) => live() && posts() && change(replacePost(posts()!, post)),
      onRemoved: (id) => live() && posts() && change(posts()!.filter((p) => p.id !== id)),
      onBlocked: (personId) => live() && posts() && change(posts()!.filter((p) => p.author.id !== personId)),
    };
  };

  return (
    <View class="flex-1 bg-background"><If when={posts() === null && !error()} else={<List keyboardShouldPersistTaps="handled"
      testID={props.testID}
      class="flex-1 bg-background"
      each={posts() ?? []}
      keyExtractor={(post) => post.id}
      header={props.header ? () => props.header! : undefined}
      viewabilityConfig={{ itemVisibleThreshold: VIDEO_VISIBLE_SHARE }}
      onViewableItemsChange={({ viewableItems }) => {
        const visible = viewableItems.map((token) => token.item.id);
        playingVideo.set(afterScroll(playingVideo(), owner, visible));
        loadAhead(visible);
      }}
      empty={() => (
        <EmptyState
          testID="friends-empty"
          title={error() ? "Could not load" : props.emptyTitle}
          detail={error() ?? props.emptyDetail}
          icon={error() ? "cloud-offline" : (props.emptyIcon ?? "people")}
        />
      )}
      contentClass="pb-6"
      footer={() => (<If when={loadingMore()}><View class="items-center p-4"><Spinner /></View></If>)}
      loadMoreThreshold={0.6}
      onLoadMore={() => {
        if (!next() || loadingMore()) return;
        loadingMore.set(true);
        void load(true).finally(() => loadingMore.set(false));
      }}
      refreshing={refreshing()}
      onRefresh={() => {
        refreshing.set(true);
        void load(false).finally(() => refreshing.set(false));
      }}
    >
      {(post) => <PostCard post={post()} now={Date.now()} nav={props.nav} handlers={handlers()} owner={owner} active={props.top} />}
    </List>}><View class="flex-1 bg-background">
      {props.header ?? null}
      <EmptyState busy />
    </View></If></View>
  );
}

/** A Friends page: the system header and, under it, what an action last said. */
export function FriendsPageFrame(props: { title: string; testID?: string; headerRight?: JSX.Element; children?: JSX.Element }) {
  return (
    <NavPage title={props.title} testID={props.testID} headerRight={props.headerRight}>
      <View class="flex-1 bg-background">
        <FlashLine />
        {props.children}
      </View>
    </NavPage>
  );
}
