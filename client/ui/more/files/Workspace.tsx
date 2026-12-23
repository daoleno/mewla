import { cleanup, effect, List, Scroll, signal, Text, untracked, View } from "nsh";
import type { JSX } from "nsh";
import { keptList } from "../../kit/keptScroll";
import { Button, TextView } from "nsh/base";
import { listDetail } from "../../shell/layout";
import { capsuleBesideTop, capsuleScrollTop, NavPage } from "../../shell/NavPage";
import { bottomBarInset } from "../../shell/below";
import { getBrainWorkspaceFile, getBrainWorkspaceTree, getSessionFileMetadata } from "../../../core/files/requests";
import {
  bindSessionFileRequestToGeneration,
  buildSessionFileBinarySource,
  sessionFileTooLargeMessage,
  type SessionFileBinarySource,
  type SessionFileIdentity,
} from "../../../core/files/sessionFilePreview";
import { sessionFileMediaKindForPath } from "../../../core/files/sessionFileMedia";
import {
  appendWorkspacePage,
  brainWorkspaceEntryAccessibilityLabel,
  brainWorkspaceMarkdownPath,
  WORKSPACE_PAGE,
  workspaceFolderKey,
  workspaceLinkPath,
  workspaceListing,
  workspaceRows,
  type BrainWorkspaceFile,
  type WorkspaceListing,
  type WorkspaceRow,
} from "../../../core/files/workspace";
import { failureText } from "../../../core/more/daemon";
import { daemon } from "../daemon";
import { Icon } from "../../kit/Icon";
import { Caption, DisplayTitle, EmptyState, Row, SearchField, Spinner } from "../../kit/kit";
import { dense } from "../../kit/density";
import { fileLead } from "../../../core/files/fileLead";
import { formatBytes } from "../../../core/resources/resourceTelemetry";
import type { PageNav } from "../routes";
import { ZoomImage } from "./FilePreview";
import { MediaPlayer } from "./Media";
import { renderFileCode } from "../../mermaid/fileCode";
import { writeClipboard } from "../../kit/clipboard";

// Each folder the workspace showed, per (computer, folder), as far as it was read, while the app runs: going back into one reads nothing.
const folders = new Map<string, WorkspaceListing>();
// A folder holding more than this offers a filter by name.
const FILTER_FROM = 30;
// Each computer's workspace folder, for the media its Brain Session plays.
const roots = new Map<string, string>();

/** The workspace folder with `~` for the home folder. */
function compact(path: string): string {
  return path.replace(/^\/(Users|home)\/[^/]+/, "~");
}

/** Where a page of the workspace is, as the old viewer's subtitle said: the workspace path, then the folder or file in it. */
export function workspaceLocation(root: string | undefined, path: string): string {
  const base = root ? compact(root).replace(/\/$/, "") : "";
  if (!path) return base;
  return base ? `${base}/${path}` : path;
}

/** Brain's workspace on the current computer: folders, then a file. A computer switch closes it. */
export function WorkspacePage(props: { trail?: string[]; file?: string; hostSession?: SessionFileIdentity; nav: PageNav }) {
  const serverId = daemon()?.server.id ?? "";
  effect(() => {
    const id = daemon()?.server.id ?? "";
    untracked(() => {
      if (id !== serverId) props.nav.pop();
    });
  });
  const name = props.file ? props.file.split("/").at(-1)! : props.trail?.length ? props.trail.at(-1)!.split("/").at(-1)! : "Workspace";
  // A folder's display title is its name, under its path; the nav bar names it once that has scrolled away.
  const titleAway = signal(Boolean(props.file));
  // On wide with room (SPEC §14.2) a file opens beside its folder; else on its own page.
  const chosen = signal<string | null>(null);
  const openFile = (path: string) => {
    if (listDetail()) return chosen.set(path);
    props.nav.push({ name: "files-workspace", file: path, hostSession: props.hostSession });
  };
  if (props.file) {
    return (
      <NavPage title={titleAway() ? name : ""} testID="workspace">
        <WorkspaceFile path={props.file} hostSession={props.hostSession} nav={props.nav} />
      </NavPage>
    );
  }
  return (
    <NavPage title={titleAway() ? name : ""} testID="workspace" column={listDetail() ? "full" : "page"} capsuleUnder>
      <View class="flex-1 flex-row bg-background">
        <View testID="workspace-list" class={listDetail() ? "w-[380px] border-r border-border" : "flex-1"}>
          <WorkspaceFolder trail={props.trail ?? []} name={name} hostSession={props.hostSession} nav={props.nav} onOpenFile={openFile} selected={() => (listDetail() ? chosen() : null)} onTitleAway={(away) => titleAway.set(away)} />
        </View>
        <If when={listDetail()}><View testID="workspace-reader" class="flex-1 bg-background pt-2" style={{ paddingTop: capsuleBesideTop() }}>
            <If when={chosen()} else={<View class="flex-1 px-4"><EmptyState testID="workspace-no-file" icon="document" title="No file selected" /></View>}><Each of={chosen() ? [chosen()!] : []} key={(path) => path}>{(path) => <WorkspaceFile path={path()} hostSession={props.hostSession} nav={props.nav} />}</Each></If>
          </View></If>
      </View>
    </NavPage>
  );
}

/** Where this folder or file is: the path, as the eyebrow over its name. */
function location(path: string): string {
  return workspaceLocation(roots.get(daemon()?.server.id ?? ""), path);
}

function WorkspaceFolder(props: { trail: string[]; name: string; hostSession?: SessionFileIdentity; nav: PageNav; onOpenFile: (path: string) => void; selected: () => string | null; onTitleAway: (away: boolean) => void }) {
  const id = daemon()?.server.id ?? "";
  const path = props.trail.at(-1) ?? "";
  const key = workspaceFolderKey(id, path);
  const place = keptList(`files:${path}`, () => (untracked(listing) ? workspaceRows(untracked(listing)!).length : 0));
  // What the folder shows: the whole folder's pages read so far, or those of the names matching the filter.
  const listing = signal<WorkspaceListing | null>(folders.get(key) ?? null);
  // How many the whole folder holds: a big one offers the filter.
  const held = signal(folders.get(key)?.total ?? 0);
  const query = signal("");
  const error = signal("");
  const busy = signal(false);
  // The list was pulled down: its spinner shows for that read, not for a filter's.
  const pulled = signal(false);
  const more = signal<"" | "reading" | "failed">("");
  const moreError = signal("");
  // A newer read (a refresh, another filter) makes an older reply moot.
  let epoch = 0;
  let typing: ReturnType<typeof setTimeout> | null = null;
  cleanup(() => typing && clearTimeout(typing));
  // Each folder is its own `brain_workspace_tree {path}`, a page at a time: the daemon lists one level, and only the page's sizes.
  const read = async () => {
    const d = daemon();
    if (!d) return error.set("Connect to this computer to browse Brain's workspace.");
    const mine = ++epoch;
    const filter = query().trim();
    busy.set(true);
    try {
      const first = await getBrainWorkspaceTree(d, path, { limit: WORKSPACE_PAGE, query: filter });
      if (mine !== epoch) return;
      const next = workspaceListing(first);
      if (first.workspace) roots.set(d.server.id, first.workspace);
      if (!filter) {
        folders.set(workspaceFolderKey(d.server.id, path), next);
        held.set(next.total);
      }
      listing.set(next);
      error.set("");
      more.set("");
    } catch (failure) {
      if (mine === epoch) error.set(failureText(failure, props.trail.length ? "Failed to load Brain workspace folder." : "Failed to load Brain workspace."));
    } finally {
      if (mine === epoch) busy.set(false);
    }
  };
  // The next page, when the list nears its end; a failed one keeps what is shown and offers Try again at the end.
  const readMore = async () => {
    const d = daemon();
    const shown = listing();
    if (!d || !shown?.next || more() === "reading") return;
    const mine = epoch;
    more.set("reading");
    try {
      const page = await getBrainWorkspaceTree(d, path, { limit: WORKSPACE_PAGE, after: shown.next, query: query().trim() });
      if (mine !== epoch || listing() !== shown) return;
      const next = appendWorkspacePage(shown, page);
      if (!query().trim()) folders.set(workspaceFolderKey(d.server.id, path), next);
      listing.set(next);
      more.set("");
    } catch (failure) {
      if (mine !== epoch) return;
      moreError.set(failureText(failure, "Failed to load more of this folder."));
      more.set("failed");
    }
  };
  const filter = (value: string) => {
    query.set(value);
    if (typing) clearTimeout(typing);
    typing = setTimeout(() => void read(), 250);
  };
  if (!listing()) void read();

  // Section's card (kit.tsx): the group's radius on a phone, the control's in a window.
  const size = dense({ phone: { top: "rounded-t-(--radius-group)", bottom: "rounded-b-(--radius-group)" }, window: { top: "rounded-t-(--radius-control)", bottom: "rounded-b-(--radius-control)" } });
  const row = (item: WorkspaceRow): JSX.Element => {
    if (item.kind === "heading") {
      return (
        <View class="mb-2 mt-6 min-h-[18px] flex-row items-center justify-between px-4">
          <Caption role="header" inRow text={item.title} />
          <Text testID={`workspace-count-${item.title.toLowerCase()}`} class="text-caption text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{item.count.toLocaleString("en-US")}</Text>
        </View>
      );
    }
    const entry = item.entry;
    // A group of rows on one card: the first rounds its top, the last its bottom and hides its hairline.
    return (
      <View class={`overflow-hidden bg-card ${item.first ? size.top : ""} ${item.last ? size.bottom : ""}`}>
        <View class={item.last ? "-mb-px" : ""}>
          <Row
            testID={`workspace-${entry.path}`}
            title={entry.name}
            fileName
            lead={fileLead(entry.kind, entry.path)}
            subtitle={entry.kind === "directory" || entry.size === undefined ? undefined : formatBytes(entry.size)}
            chevron={entry.kind === "directory"}
            accessibilityLabel={brainWorkspaceEntryAccessibilityLabel(entry.kind, entry.name)}
            selected={entry.kind !== "directory" && props.selected() === entry.path}
            onPress={() =>
              entry.kind === "directory"
                ? props.nav.push({ name: "files-workspace", trail: [...props.trail, entry.path], hostSession: props.hostSession })
                : props.onOpenFile(entry.path)
            }
          />
        </View>
      </View>
    );
  };

  return (
    <List keyboardShouldPersistTaps="handled" testID="workspace-rows" class="flex-1 bg-background" each={listing() ? workspaceRows(listing()!) : []} keyExtractor={(item) => item.key}
      contentStyle={{ paddingHorizontal: 16, paddingTop: capsuleScrollTop() ? capsuleScrollTop() + 8 : 8, paddingBottom: 40 + bottomBarInset() }}
      refreshing={pulled() && busy()} onRefresh={() => { pulled.set(true); void read().finally(() => pulled.set(false)); }} onLoadMore={() => void readMore()}
      ref={place.ref} onScroll={(e) => {
        place.moved();
        props.onTitleAway(e.offset.y > 56);
      }} scrollEventThrottle={64}
      header={<View class="w-full max-w-[680px] self-center">
          {/* Read with the folder: the workspace's own folder comes with its first answer. */}
          <DisplayTitle testID="workspace-location" eyebrow={(listing() ? location(path) : "") || undefined} title={props.name} />
          <If when={held() > FILTER_FROM || query()}><View class="pt-2"><SearchField testID="workspace-filter" placeholder="Filter by name" value={query()} onChange={filter} /></View></If>
        </View>}
      empty={<View class="w-full max-w-[680px] self-center">{state()}</View>}
      footer={<View class="w-full max-w-[680px] self-center">
          <If when={more() === "reading"}><View testID="workspace-more" class="items-center py-4"><Spinner size={16} tone="soft" label="Loading more" /></View></If>
          <If when={more() === "failed"}><EmptyState testID="workspace-more-error" icon="alert-circle" title="Couldn't load more of this folder" detail={moreError()} action="Try again" onAction={() => void readMore()} /></If>
        </View>}>
      {/* Cells are recycled: the row is read in the JSX, so a cell rebuilds for the row it holds now. */}
      {(item) => <View class="w-full max-w-[680px] self-center">{row(item())}</View>}
    </List>
  );

  // Before the first page, after a failed one, or with nothing in it.
  function state(): JSX.Element {
    if (error()) return <EmptyState testID="workspace-error" icon="alert-circle" title={props.trail.length ? "Couldn't open this folder" : "Couldn't open Brain's workspace"} detail={error()} action="Try again" onAction={() => void read()} />;
    if (!listing()) return <EmptyState testID="workspace-loading" busy title="Loading workspace" />;
    if (query().trim()) return <EmptyState testID="workspace-no-match" icon="search" title="No names match" />;
    return <EmptyState testID="workspace-empty" icon="folder-open" title="This folder is empty." />;
  }
}

function WorkspaceFile(props: { path: string; hostSession?: SessionFileIdentity; nav: PageNav }) {
  const media = sessionFileMediaKindForPath(props.path);
  const file = signal<BrainWorkspaceFile | null>(null);
  const stream = signal<SessionFileBinarySource | null>(null);
  const error = signal("");
  const copied = signal(false);
  let copiedTimer: ReturnType<typeof setTimeout> | null = null;
  let sign: (() => Promise<SessionFileBinarySource>) | null = null;
  cleanup(() => copiedTimer && clearTimeout(copiedTimer));
  const read = async () => {
    const d = daemon();
    if (!d) return error.set("Connect to this computer to open the file.");
    error.set("");
    stream.set(null);
    try {
      if (media) {
        if (!props.hostSession) throw new Error("Brain isn't running, so this file can't be played yet.");
        const root = roots.get(d.server.id);
        const request = { ...props.hostSession, path: root ? `${root.replace(/\/$/, "")}/${props.path}` : props.path };
        const metadata = await getSessionFileMetadata(d, request);
        if (metadata.kind !== "video" && metadata.kind !== "audio") throw new Error("This file isn't a video or audio file Mewla can play.");
        if (metadata.tooLarge) throw new Error(sessionFileTooLargeMessage(metadata));
        const server = d.server;
        sign = () => buildSessionFileBinarySource(server, bindSessionFileRequestToGeneration(request, metadata));
        stream.set(await sign());
      } else {
        file.set(await getBrainWorkspaceFile(d, props.path));
      }
    } catch (failure) {
      error.set(failureText(failure, "Failed to load Brain workspace file."));
    }
  };
  void read();

  const copy = () => {
    const f = file();
    if (!f?.content) return;
    void writeClipboard(f.content).then(
      () => {
        copied.set(true);
        if (copiedTimer) clearTimeout(copiedTimer);
        copiedTimer = setTimeout(() => copied.set(false), 1_600);
      },
      () => {},
    );
  };

  // A link in a note opens the workspace file it names; links that leave the workspace do nothing.
  const openLink = (href: string) => {
    const next = workspaceLinkPath(props.path, href);
    if (next) props.nav.push({ name: "files-workspace", file: next, hostSession: props.hostSession });
  };

  return (
    <View class="flex-1 bg-background">
      {/* The file's name over its path, Copy as an icon button, then the content on a surface card. */}
      <View class="min-h-[60px] flex-row items-center gap-2 px-4">
        <View class="min-w-0 flex-1">
          <Text testID="workspace-file-title" class="text-title font-bold line-clamp-1" role="header">{props.path.split("/").at(-1)!}</Text>
          <If when={location(props.path)}><Text testID="workspace-location" class="font-mono text-caption text-muted-foreground line-clamp-1">{location(props.path)}</Text></If>
        </View>
        <If when={file()?.content && !file()?.data_url}><Button testID="workspace-copy" accessibilityLabel={copied() ? "Copied" : "Copy"} onPress={copy} class="size-11 items-center justify-center rounded-full active:bg-accent">
            <Icon name={copied() ? "check" : "copy"} size={20} tone="ink" />
          </Button></If>
      </View>
      <View class="mx-4 mb-4 flex-1 overflow-hidden rounded-(--radius-group) bg-card">{content()}</View>
    </View>
  );

  function content(): JSX.Element {
    if (error()) return <EmptyState testID="workspace-file-error" icon="alert-circle" title={error()} action="Try again" onAction={() => void read()} />;
    const signed = stream();
    if (signed && media) {
      return <MediaPlayer testID="workspace-media" kind={media} source={signed} resolve={() => (sign ? sign() : Promise.reject(new Error("Could not authorize the stream again.")))} onFail={(message) => error.set(message)} />;
    }
    const f = file();
    if (!f) return <EmptyState testID="workspace-file-loading" busy title="Loading file" />;
    if (f.data_url) return <ZoomImage testID="workspace-image" src={f.data_url} name={f.name} />;
    if (!f.content) return <EmptyState testID="workspace-file-empty" icon="document" title="Empty file." />;
    if (brainWorkspaceMarkdownPath(f.path || props.path)) {
      return (
        <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="px-4 pb-10 pt-3">
          <TextView testID="workspace-markdown" markdown={f.content} selectable renderCodeBlock={renderFileCode} onLinkPress={(event) => openLink(event.url)} />
        </Scroll>
      );
    }
    return (
      <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="pb-10">
        <Scroll keyboardShouldPersistTaps="handled" horizontal class="w-full" contentClass="px-4 py-3">
          <View selectable>
            <Text testID="workspace-text" class="font-mono text-code">{f.content}</Text>
          </View>
        </Scroll>
      </Scroll>
    );
  }
}
