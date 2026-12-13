import { Image, openUrl, Scroll, setAccessibilityFocus, signal, Text, View, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { deliverableElsewhere, deliverableName, deliverableType, pullRequestChip, pullRequestRepo, pullRequestState, splitDeliverables, type WorkDeliverable } from "../../core/work/thread";
import { createPicture, type PictureLoader } from "../chat/ChatImage";
import { Icon, type IconName } from "../kit/Icon";

/**
 * The picture a deliverable's chip shows, loaded from this computer: none for a file on another computer (a list is
 * drawn without reading another computer; its glyph shows instead).
 */
export function deliverablePicture(d: WorkDeliverable): string | undefined {
  if (deliverableElsewhere(d)) return undefined;
  return d.kind === "image" ? d.path : d.kind === "folder" && !d.index ? d.images?.[0] : undefined;
}

/** Where a deliverable opens: the picture viewer, a file's preview, a workspace folder, the browser. */
export interface DeliverableOpen {
  picture(path: string): void;
  file(path: string): void;
  folder(workspacePath: string): void;
  url(url: string): void;
  /** A file on another paired computer, by that computer's daemon id and its own path there. */
  remote(computer: string, path: string): void;
  /** A file on another computer the page cannot pin to one (no id kept): said, never read here. */
  unpinned(name: string): void;
}

/** A Work file chip first in the row, when the Work has one. */
export type WorkFileCard = { name: string; at?: string; open: () => void };

/** A file deliverable's glyph where no picture shows it. */
export const FILE_ICON: Partial<Record<WorkDeliverable["kind"], IconName>> = { pdf: "document", html: "browser", page: "browser", document: "document-text", video: "play", folder: "folder" };

/** A chip's 40 pt face: a picture cropped to it, else the thing's glyph. */
function Face(props: { picture?: string; icon: IconName; load: PictureLoader }) {
  return (
    <View class="size-10 items-center justify-center overflow-hidden rounded-lg bg-background">
      <If when={props.picture} else={<Icon name={props.icon} size={20} tone="ink" />}><Thumb path={props.picture!} load={props.load} /></If>
    </View>
  );
}

/** A picture cropped to its box, loaded from the computer. */
export function Thumb(props: { path: string; load: PictureLoader }) {
  const picture = createPicture(() => props.path, props.load);
  return (
    <View class="h-full w-full bg-ph">
      <If when={picture.url()}><Image src={picture.url()!} onError={picture.fail} style={{ width: "100%", height: "100%", objectFit: "cover" }} /></If>
    </View>
  );
}

/** The chip last pressed: the page it opened gives the focus back to it on Back (`returnFocus`). */
let pressedChip: ViewRef | null = null;
/** Gives the focus back to the chip that opened what was just closed, once; for the keyboard and screen readers. */
export function returnFocus(): void {
  const chip = pressedChip;
  pressedChip = null;
  if (chip) setAccessibilityFocus(chip);
}

function Chip(props: { testID: string; label: string; name: string; onPress: () => void; picture?: string; icon: IconName; load: PictureLoader; open?: boolean }) {
  let node: ViewRef | null = null;
  return (
    <Button ref={(ref: ViewRef) => { node = ref; }} testID={props.testID} accessibilityLabel={props.label} onPress={() => { pressedChip = node; props.onPress(); }} class="h-[56px] flex-row items-center gap-2.5 rounded-(--radius-control) bg-card pl-2 pr-3.5 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
      <Face picture={props.picture} icon={props.icon} load={props.load} />
      <View style={{ maxWidth: 180 }}><Text class="text-sub line-clamp-1">{props.name}</Text></View>
      <If when={props.open !== undefined}><Icon name={props.open ? "chevron-up" : "chevron-down"} size={16} tone="faint" /></If>
    </Button>
  );
}

/** Opens a deliverable where it is read: a picture in the viewer, a pull request or page in the browser, a file in its preview. */
export function openDeliverable(d: WorkDeliverable, open: DeliverableOpen): void {
  if (deliverableElsewhere(d)) {
    if (!d.remote_path) return;
    return d.computer ? open.remote(d.computer, d.remote_path) : open.unpinned(d.computer_name ?? "");
  }
  if (d.kind === "image" && d.path) return open.picture(d.path);
  if (d.kind === "pull_request" || d.kind === "page") return void (d.url && open.url(d.url));
  if (d.kind === "folder" && d.path) {
    if (d.index) return open.file(`${d.path}/index.html`);
    if (d.workspace_path) return open.folder(d.workspace_path);
    if (d.images?.[0]) return open.picture(d.images[0]);
  }
  if (d.path) open.file(d.path);
}

/** The pull requests, opened under the row: number, title, repository when it is not the Work's, state. */
function PullRequests(props: { prs: () => WorkDeliverable[]; project: () => string | undefined; open: DeliverableOpen }) {
  return (
    <View testID="work-prs" class="mt-2 overflow-hidden rounded-(--radius-control) bg-card">
      {props.prs().map((pr, index) => {
        const repo = pullRequestRepo(pr, props.prs(), props.project());
        const state = pullRequestState(pr.state);
        return (
          <Button testID="work-pr" accessibilityLabel={[`Pull request #${pr.number ?? ""}`, pr.title, repo, state].filter(Boolean).join(", ")} onPress={() => pr.url && props.open.url(pr.url)}
            class={`min-h-[44px] flex-row items-center gap-3 px-3.5 py-2 active:bg-accent ${index ? "border-t border-border" : ""}`}>
            <Text class="text-sub font-semibold" style={{ minWidth: 44 }}>{`#${pr.number ?? ""}`}</Text>
            <Text class="min-w-0 flex-1 text-sub line-clamp-1">{pr.title || repo || ""}</Text>
            <If when={pr.title && repo}><Text class="text-caption text-muted-foreground line-clamp-1">{repo!}</Text></If>
            <If when={state}><Text class="text-caption text-muted-foreground">{state!}</Text></If>
          </Button>
        );
      })}
    </View>
  );
}

/**
 * What the Work produced (owner 12-08 redo): one slim row under the head that scrolls sideways, hidden when there is
 * nothing. Its Work file, its pull requests as one chip ("5 PRs · merged", which opens the list in place; one pull
 * request opens itself), then each file with a small picture or glyph and a short name. One tap opens each where it
 * is read.
 */
export function DeliverableRow(props: { deliverables: () => WorkDeliverable[]; file: () => WorkFileCard | undefined; project: () => string | undefined; load: PictureLoader; open: DeliverableOpen }) {
  const split = () => splitDeliverables(props.deliverables());
  const prsOpen = signal(false);
  const count = () => props.deliverables().length + (props.file() ? 1 : 0);
  const prs = () => split().prs;
  const pressPRs = () => (prs().length === 1 ? openDeliverable(prs()[0]!, props.open) : prsOpen.set(!prsOpen()));
  return (
    <If when={count()}><View testID="work-deliverables" class="mt-5">
        <Scroll horizontal keyboardShouldPersistTaps="handled" scrollbar={false} testID="work-deliverable-strip" class="-mx-4 grow-0" contentClass="flex-row gap-2 px-4">
          <If when={props.file()}><Chip testID="work-file" label={`Work file, ${props.file()!.name}`} name={props.file()!.name} icon="document-text" load={props.load} onPress={() => props.file()!.open()} /></If>
          <If when={prs().length}>
            <Chip testID={prs().length === 1 ? "work-deliverable-pull_request" : "work-deliverable-prs"} label={pullRequestChip(prs())} name={pullRequestChip(prs())} icon="git-compare" load={props.load}
              open={prs().length > 1 ? prsOpen() : undefined} onPress={pressPRs} />
          </If>
          {split().files.map((d) => {
            const picture = deliverablePicture(d);
            const name = deliverableName(d);
            return <Chip testID={`work-deliverable-${d.kind}`} label={[name, deliverableType(d), d.computer_name ? `on ${d.computer_name}` : ""].filter(Boolean).join(", ")} name={name} picture={picture} icon={FILE_ICON[d.kind] ?? "document"} load={props.load} onPress={() => openDeliverable(d, props.open)} />;
          })}
        </Scroll>
        <If when={prsOpen() && prs().length > 1}><PullRequests prs={prs} project={props.project} open={props.open} /></If>
      </View></If>
  );
}

/** Opens a pull request or page in the browser. */
export function openDeliverableUrl(url: string, failed: () => void): void {
  void openUrl(url).catch(failed);
}
