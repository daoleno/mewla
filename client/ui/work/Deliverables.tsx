import { Image, openUrl, Scroll, Text, View } from "nsh";
import { Button } from "nsh/base";
import { deliverableType, pullRequestState, type WorkDeliverable } from "../../core/work/thread";
import { createPicture, type PictureLoader } from "../chat/ChatImage";
import { Icon, type IconName } from "../kit/Icon";
import { clock } from "../calendar/clock";

/** Where a deliverable opens: the picture viewer, a file's preview, a workspace folder, the browser. */
export interface DeliverableOpen {
  picture(path: string): void;
  file(path: string): void;
  folder(workspacePath: string): void;
  url(url: string): void;
}

/** A Work file card first in the strip, when the Work has one. */
export type WorkFileCard = { name: string; at?: string; open: () => void };

/** "14:05" today, "Dec 7" before. */
function cardTime(at: string | undefined): string {
  const ms = at ? Date.parse(at) : NaN;
  if (!Number.isFinite(ms)) return "";
  const c = clock();
  const zone = c.zones.device;
  return c.zones.dateKey(ms, zone) === c.zones.dateKey(c.now, zone) ? c.format.time(ms, zone) : c.format.shortDate(ms, zone);
}

/** A thumbnail of a picture on Brain's computer, cropped to its box. */
function Thumb(props: { path: string; load: PictureLoader }) {
  const picture = createPicture(() => props.path, props.load);
  return (
    <View class="h-full w-full bg-ph">
      <If when={picture.url()}><Image src={picture.url()!} onError={picture.fail} style={{ width: "100%", height: "100%", objectFit: "cover" }} /></If>
    </View>
  );
}

/** A text card's face: its glyph, its title, its type at the foot. */
function TextFace(props: { icon: IconName; title: string; type?: string; big?: boolean; sub?: string }) {
  return (
    <View class="h-full w-full gap-1.5 overflow-hidden p-2.5">
      <Icon name={props.icon} size={22} tone="ink" />
      <If when={props.big} else={<Text class="text-caption font-semibold line-clamp-3">{props.title}</Text>}><Text class="text-title font-bold">{props.title}</Text></If>
      <If when={props.sub}><Text class="text-caption text-muted-foreground line-clamp-1">{props.sub!}</Text></If>
      <View class="flex-1" />
      <If when={props.type}><Text class="text-caption text-muted-foreground line-clamp-1">{props.type!}</Text></If>
    </View>
  );
}

const FILE_ICON: Partial<Record<WorkDeliverable["kind"], IconName>> = { pdf: "document", html: "browser", document: "document-text", video: "play" };

function urlLabel(url: string): string {
  return url.replace(/^https?:\/\//, "").replace(/\/$/, "");
}

/** One deliverable: its preview, then its name and when. */
function Card(props: { d: WorkDeliverable; width?: number; height: number; load: PictureLoader; open: DeliverableOpen }) {
  const d = props.d;
  const press = () => {
    if (d.kind === "image" && d.path) return props.open.picture(d.path);
    if (d.kind === "pull_request" || d.kind === "page") return d.url && props.open.url(d.url);
    if (d.kind === "folder" && d.path) {
      if (d.index) return props.open.file(`${d.path}/index.html`);
      if (d.workspace_path) return props.open.folder(d.workspace_path);
      if (d.images?.[0]) return props.open.picture(d.images[0]);
    }
    if (d.path) props.open.file(d.path);
  };
  const name = () => (d.kind === "pull_request" ? "Pull request" : d.kind === "page" ? "Web page" : d.name);
  const label = () => [d.kind === "pull_request" ? `Pull request #${d.number}` : d.title || d.name, deliverableType(d), pullRequestState(d.state)].filter(Boolean).join(", ");
  return (
    <Button testID={`work-deliverable-${d.kind}`} accessibilityLabel={label()} onPress={press} class="active:opacity-70" style={{ width: props.width ?? "100%" }}>
      <View class="overflow-hidden rounded-(--radius-control) bg-card" style={{ height: props.height }}>
        <If when={d.kind === "image" && d.path} else={
          <If when={d.kind === "folder" && !d.index && d.images?.length} else={
            <If when={d.kind === "pull_request"} else={
              <If when={d.kind === "page"} else={
                <If when={d.kind === "folder"} else={<TextFace icon={FILE_ICON[d.kind] ?? "document"} title={d.title || d.name} type={deliverableType(d)} />}>
                  <TextFace icon="browser" title={d.title || d.name} type="Page" />
                </If>}>
                <TextFace icon="browser" title={urlLabel(d.url ?? "")} type="Page" />
              </If>}>
              <TextFace icon="git-compare" title={`#${d.number ?? ""}`} big sub={deliverableType(d)} type={pullRequestState(d.state)} />
            </If>}>
            <View class="h-full w-full flex-row flex-wrap gap-0.5">
              {(d.images ?? []).slice(0, 4).map((path) => <View style={{ width: "49%", height: "49%" }}><Thumb path={path} load={props.load} /></View>)}
            </View>
          </If>}>
          <Thumb path={d.path!} load={props.load} />
        </If>
      </View>
      <View class="mt-1 px-0.5"><Text class="text-caption line-clamp-1">{name()}</Text></View>
      <View class="px-0.5"><Text class="text-caption text-muted-foreground line-clamp-1">{d.kind === "folder" && !d.index ? deliverableType(d) : cardTime(d.modified_at || d.at)}</Text></View>
    </Button>
  );
}

function FileCard(props: { file: WorkFileCard; width?: number; height: number }) {
  return (
    <Button testID="work-file" accessibilityLabel={`Work file, ${props.file.name}`} onPress={props.file.open} class="active:opacity-70" style={{ width: props.width ?? "100%" }}>
      <View class="overflow-hidden rounded-(--radius-control) bg-card" style={{ height: props.height }}>
        <TextFace icon="document-text" title={props.file.name} type="Markdown" />
      </View>
      <View class="mt-1 px-0.5"><Text class="text-caption line-clamp-1">Work file</Text></View>
      <View class="px-0.5"><Text class="text-caption text-muted-foreground line-clamp-1">{cardTime(props.file.at)}</Text></View>
    </Button>
  );
}

/**
 * What the Work produced, under its head (owner 12-08, design A): a row of previews that scrolls sideways, newest
 * first, its Work file before them. One tap opens each where it is read.
 */
export function DeliverableStrip(props: { deliverables: () => WorkDeliverable[]; file: () => WorkFileCard | undefined; load: PictureLoader; open: DeliverableOpen }) {
  const count = () => props.deliverables().length + (props.file() ? 1 : 0);
  return (
    <If when={count()}><View testID="work-deliverables" class="mt-5">
        <View class="mb-2 flex-row items-center justify-between px-1">
          <Text class="text-caption font-semibold text-muted-foreground">Deliverables</Text>
          <Text class="text-caption text-muted-foreground">{String(count())}</Text>
        </View>
        <Scroll horizontal keyboardShouldPersistTaps="handled" scrollbar={false} testID="work-deliverable-strip" class="-mx-4 grow-0" contentClass="flex-row gap-2.5 px-4">
          <If when={props.file()}><FileCard file={props.file()!} width={104} height={130} /></If>
          {props.deliverables().map((d) => <Card d={d} width={104} height={130} load={props.load} open={props.open} />)}
        </Scroll>
      </View></If>
  );
}

/** The same beside the thread on a wide page: two columns of larger previews. */
export function DeliverableRail(props: { deliverables: () => WorkDeliverable[]; file: () => WorkFileCard | undefined; load: PictureLoader; open: DeliverableOpen }) {
  const count = () => props.deliverables().length + (props.file() ? 1 : 0);
  const cells = () => [...(props.file() ? [null] : []), ...props.deliverables()];
  return (
    <If when={count()}><View testID="work-deliverables" class="w-[262px] pt-4">
        <View class="mb-2 px-0.5"><Text class="text-caption font-semibold text-muted-foreground">{`Deliverables · ${count()}`}</Text></View>
        <View class="flex-row flex-wrap gap-2.5">
          {cells().map((d) => (
            <View style={{ width: 126 }}>
              <If when={d} else={<FileCard file={props.file()!} height={150} />}><Card d={d!} height={150} load={props.load} open={props.open} /></If>
            </View>
          ))}
        </View>
      </View></If>
  );
}

/** Opens a pull request or page in the browser. */
export function openDeliverableUrl(url: string, failed: () => void): void {
  void openUrl(url).catch(failed);
}
