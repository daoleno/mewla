import { effect, Image, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { comicAlt } from "../../../core/comics/comic";
import { Icon, type IconName } from "../../icons/Icon";
import { Row, Section, SwitchRow } from "../../kit/kit";
import { Sheet } from "../../kit/Sheet";
import { friendsEnabled, refreshFriends } from "../../more/friends/state";
import { openPage } from "../../shell/nav";
import { createPicture, type PictureLoader } from "../ChatImage";
import { askPictureSupport, copyPicture, pictureCan, PictureNote, picturesSupported, savePicture, saveLabel, sharePicture } from "../pictureActions";
import { PAPER } from "./Paper";
import { askDelete, askDraft, changingComic, sharingComic } from "./state";

/**
 * A comic on its way out: the picture as it will be seen, Share, Save, Copy and Friends, the cat under it (or not), and
 * what was left out of it. Friends keeps a draft and opens it: nothing is posted from here.
 */
export function ComicShareSheet(props: { load?: PictureLoader }) {
  // What it showed stays while it closes.
  let last = untracked(sharingComic);
  const shown = () => (last = sharingComic() ?? last);
  const take = () => shown()?.comic.takes[shown()!.take];
  const mark = signal(true);
  const leftOpen = signal(false);
  const busy = signal("");
  const src = () => (mark() ? take()?.marked : take()?.picture) ?? "";
  const close = () => sharingComic.set(null);
  effect(() => {
    if (!sharingComic()) return;
    void askPictureSupport();
    untracked(() => { leftOpen.set(false); busy.set(""); });
  });
  const run = async (name: string) => {
    const now = untracked(take);
    if (!now || untracked(busy)) return;
    busy.set(name);
    const picture = { src: untracked(src), alt: comicAlt(now) };
    let worked = false;
    if (name === "share") worked = await sharePicture(picture, props.load);
    else if (name === "save") worked = await savePicture(picture, props.load);
    else if (name === "copy") worked = await copyPicture(picture, props.load);
    else {
      const at = untracked(shown)!;
      worked = await askDraft(at.comic, at.take, untracked(mark));
      if (worked) {
        await refreshFriends();
        openPage({ name: "friends-drafts" });
      }
    }
    busy.set("");
    // The system's share sheet stands over this one; on an iPhone closing this one would take it away too.
    if ((worked && name !== "share") || name === "friends") close();
  };
  const Act = (a: { id: string; icon: IconName; label: string; first?: boolean }) => (
    <Button testID={`comic-share-${a.id}`} accessibilityLabel={a.label} disabled={busy() !== ""} onPress={() => void run(a.id)} class="group min-w-[64px] items-center gap-1.5 p-0 active:opacity-70 disabled:opacity-50">
      <View class={`size-14 items-center justify-center rounded-full ${a.first ? "bg-primary" : "bg-sheet-surface"}`}><Icon name={a.icon} size={22} color={a.first ? "primary-foreground" : "foreground"} /></View>
      <Text class="text-caption text-foreground">{a.label}</Text>
    </Button>
  );
  const left = () => shown()?.comic.left ?? [];
  return (
    <Sheet testID="comic-share-sheet" open={() => sharingComic() !== null} onClose={close}>
      <View class="gap-5 px-4 pb-2">
        <View class="items-center"><Preview src={src} load={props.load} alt={() => (take() ? comicAlt(take()!) : "Comic")} /></View>
        <View class="flex-row items-start justify-center gap-4">
          <If when={picturesSupported()}>
            <If when={pictureCan.share}><Act id="share" icon="share" label="Share" first /></If>
            <Act id="save" icon="download" label={saveLabel} first={!pictureCan.share} />
          </If>
          <If when={pictureCan.copy}><Act id="copy" icon="copy" label="Copy" /></If>
          <If when={friendsEnabled()}><Act id="friends" icon="people" label="Friends" /></If>
        </View>
        <Section sheet>
          <SwitchRow testID="comic-mark" title="Cat mark" checked={mark()} onChange={(on) => mark.set(on)} />
          <If when={left().length > 0}>
            <Button testID="comic-left" accessibilityLabel={`Left out, ${left().length}`} aria-expanded={leftOpen()} onPress={() => leftOpen.set(!untracked(leftOpen))} class="min-h-[52px] flex-row items-center gap-2 px-4 active:opacity-70">
              <Text class="flex-1 text-body text-foreground">Left out</Text>
              <Text class="text-body text-muted-foreground">{left().length}</Text>
              <Icon name={leftOpen() ? "chevron-up" : "chevron-down"} size={16} color="faint" />
            </Button>
            <If when={leftOpen()}>
              <View testID="comic-left-list" class="flex-row flex-wrap gap-x-3 gap-y-1 px-4 pb-3.5">
                <Each of={left()} key={(name) => name}>{(name) => <Text class="text-sub text-muted-foreground" style={{ textDecorationLine: "line-through" }}>{name()}</Text>}</Each>
              </View>
            </If>
          </If>
          <Row testID="comic-sheet-delete" title="Delete comic" destructive onPress={() => { const now = untracked(shown); if (now) void askDelete(now.comic).then((gone) => gone && close()); }} />
        </Section>
        <PictureNote testID="comic-share-note" class="absolute bottom-2 left-4 right-4" />
      </View>
    </Sheet>
  );
}

/** The comic small, as it will be seen: a preview keeps the last one while the next is read. */
function Preview(props: { src: () => string; load?: PictureLoader; alt: () => string }) {
  const picture = createPicture(props.src, props.load);
  const url = signal<string | null>(null);
  effect(() => { const now = picture.url(); if (now) url.set(now); });
  return (
    <View class="overflow-hidden rounded-lg shadow-[0_6px_24px_rgb(0_0_0_/_0.14)]" style={{ width: 178, height: 285, backgroundColor: PAPER }}>
      <If when={url()}><Image testID="comic-preview" src={url()!} accessibilityLabel={props.alt()} style={{ width: "100%", height: "100%", objectFit: "contain" }} /></If>
    </View>
  );
}

/** Over the composer's field: the next message changes this comic instead of going to Brain. */
export function ChangeComicChip(props: { load?: PictureLoader; /** The field's width: the cat lies on it (ui/home/BoxCat.tsx). */ wide?: boolean }) {
  const take = () => changingComic()?.comic.takes[changingComic()!.take];
  const picture = createPicture(() => take()?.picture ?? "", (path) => (path ? props.load?.(path) ?? Promise.resolve(null) : Promise.resolve(null)));
  return (
    <View class="mb-2">
      <View testID="comic-change-chip" class={`h-14 max-w-full flex-row items-center gap-2.5 rounded-(--radius-control) border border-border bg-sheet-surface pl-2 ${props.wide ? "" : "self-start"}`}>
        <View class="overflow-hidden rounded" style={{ width: 28, height: 42, backgroundColor: PAPER }}>
          <If when={picture.url()}><Image src={picture.url()!} style={{ width: "100%", height: "100%", objectFit: "cover" }} /></If>
        </View>
        <Text class={`min-w-0 text-sub font-semibold text-foreground line-clamp-1 ${props.wide ? "flex-1" : "shrink"}`}>Changing this comic</Text>
        <Button testID="comic-change-cancel" accessibilityLabel="Stop changing" onPress={() => changingComic.set(null)} class="size-11 items-center justify-center">
          <Icon name="close" size={16} />
        </Button>
      </View>
    </View>
  );
}
