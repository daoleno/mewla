import { cleanup, effect, Image, openUrl, platform, safeArea, Scroll, signal, Text, untracked, View, WebView } from "nsh";
import type { JSX, ScrollRef, WebViewRef } from "nsh";
import { Button, TextView } from "nsh/base";
import { NavPage, PageStack } from "../../shell/NavPage";
import { GuardedDialog } from "../../shell/AppSheet";
import { isSvgImage } from "../../../core/files/imageSource";
import { dirnameOf, resolveMarkdownLink } from "../../../core/files/markdownLinks";
import { loadSvgPreview, svgPreviewHtml, type SvgPreview } from "../../../core/files/svgPreview";
import {
  isHtmlSessionFile,
  sessionFileDownloadLabel,
  sessionFileDownloadStatus,
  sessionFileMetaLine,
  sessionFileProblemTitle,
  sessionFileTitle,
  sessionFileTruncationNote,
  SESSION_FILE_NO_IDENTITY,
} from "../../../core/files/presentation";
import { getSessionFileMetadata, getSessionFileText } from "../../../core/files/requests";
import { grantSessionPage, grantSessionPageForBrowser, SESSION_PAGE_LINKS_SCRIPT, sessionPageDownload, sessionPageFileMetadata, sessionPageLinkToOpen, sessionPageOrigin, sessionPageShowsInApp, sessionPageStepper, type SessionPage, type SessionPageFile } from "../../../core/files/sessionPage";
import {
  bindSessionFileRequestToGeneration,
  buildSessionFileBinarySource,
  classifySessionFileRenderer,
  hasSessionFileOwner,
  isMissingSessionFileError,
  isStaleSessionFileError,
  sessionFileTooLargeMessage,
  type SessionFileBinarySource,
  type SessionFileIdentity,
  type SessionFileMetadata,
  type SessionFileTextPreview,
} from "../../../core/files/sessionFilePreview";
import { createSessionFileCopyLifecycleOwner, resolveSessionFileCopyContent } from "../../../core/files/sessionFilePreviewCopy";
import { checkSessionFileStream, pdfViewerFor } from "../../../core/files/fileViewsHere";
import {
  createSessionFileDownloadLifecycleOwner,
  downloadSessionFile,
  isSessionFileDownloadCancelError,
  sessionFileCanCopyWhole,
  sessionFileCanDownload,
  sessionFileDownloadErrorMessage,
  type SessionFileDownloadFeedback,
} from "../../../core/files/sessionFilePreviewDownload";
import { failureText } from "../../../core/more/daemon";
import { daemon } from "../daemon";
import { color } from "../../kit/colors";
import { Icon, type IconName } from "../../kit/Icon";
import { createMenuAnchor, showMenu, type MenuItem } from "../../kit/Menu";
import { HeaderAction, MoreAction, runShellMenuItem, shellMenuItems } from "../../shell/HeaderAction";
import { STRIP } from "../../../core/mac/strip";
import { isMacApp } from "../../mac/app";
import { EmptyState, Spinner } from "../../kit/kit";
import type { PageNav } from "../routes";
import { cancelDownload, downloadHost, MewlaPdf } from "./host";
import { MediaPlayer } from "./Media";
import { filePreviewRoute } from "./routes";
import { viewerBaseUrl } from "../../viewerBase";
import { renderFileCode } from "../../mermaid/fileCode";
import { writeClipboard } from "../../kit/clipboard";

/** What a picture's or PDF's stream failing means: the file changed, or the stream lapsed. */
export const SESSION_FILE_STREAM_FAILED = "The file stream changed or could not be loaded. Refresh and try again.";

type Problem = { title: string; detail: string };

/** Back's step inside a shown page (core/files/sessionPage.ts); the tests' web view runs no page and puts its own here. */
export const pageBack = { take: (view: WebViewRef, steps: ReturnType<typeof sessionPageStepper>) => steps.take(view) };

/**
 * A file a Session showed, read from the current computer for that live Session:
 * text and Markdown as text, pictures, PDFs and media streamed through a short-lived
 * read capability. Download saves it where the person chooses; Copy copies its text.
 * A computer switch closes it.
 */
export function FilePreviewPage(props: { reference: string; identity: SessionFileIdentity; nav: PageNav }) {
  const metadata = signal<SessionFileMetadata | null>(null);
  const text = signal<SessionFileTextPreview | null>(null);
  const source = signal<SessionFileBinarySource | null>(null);
  const page = signal<SessionPage | null>(null);
  const outside = signal<SessionPage | null>(null);
  const full = signal(false);
  const opening = signal(false);
  const loading = signal(true);
  const problem = signal<Problem | null>(null);
  const stale = signal(false);
  const copied = signal(false);
  const download = signal<SessionFileDownloadFeedback>("idle");
  const downloadError = signal("");
  let epoch = 0;
  let downloading = "";
  const serverId = daemon()?.server.id ?? "";

  const request = () => ({ ...props.identity, path: props.reference });

  const load = async () => {
    const d = daemon();
    const mine = ++epoch;
    metadata.set(null);
    text.set(null);
    source.set(null);
    page.set(null);
    outside.set(null);
    full.set(false);
    problem.set(null);
    stale.set(false);
    loading.set(true);
    copy.replaceController();
    downloads.reset();
    const fail = (error: unknown, tooLarge = false) => {
      if (mine !== epoch) return;
      stale.set(isStaleSessionFileError(error));
      const gone = isMissingSessionFileError(error);
      problem.set({ title: sessionFileProblemTitle({ stale: stale(), tooLarge, gone }), detail: gone ? "" : failureText(error, "The file is unavailable.") });
      loading.set(false);
    };
    if (!d) return fail(new Error("Connect to this computer to open the file."));
    if (!hasSessionFileOwner(props.identity)) return fail(new Error(SESSION_FILE_NO_IDENTITY));
    try {
      const found = await getSessionFileMetadata(d, request());
      if (mine !== epoch) return;
      metadata.set(found);
      if (found.tooLarge) return fail(new Error(sessionFileTooLargeMessage(found)), true);
      const renderer = classifySessionFileRenderer(found.kind);
      if (renderer === "text" && isHtmlSessionFile(found) && !props.identity.computer) {
        // Served as a page by the computer, under a grant for its folder: never read in as text.
        const granted = await grantSessionPage(d.server, bindSessionFileRequestToGeneration(request(), found));
        if (mine !== epoch) return;
        if (sessionPageShowsInApp(granted.url, platform.os)) page.set(granted);
        else {
          // Not a page on http(s): the system browser decides what it is.
          outside.set(granted);
          void openUrl(granted.url).catch(() => {});
        }
      } else if (renderer === "markdown" || renderer === "text") {
        const read = await getSessionFileText(d, { ...request(), path: found.path, generation: found.generation });
        if (mine !== epoch) return;
        text.set(read);
      } else if (renderer !== "unsupported" && !(renderer === "pdf" && PDF_VIEWER === "tab")) {
        // A browser's PDF is signed when the person opens it (`openPdfTab`): a stream lapses in two minutes.
        const signed = await buildSessionFileBinarySource(d.server, bindSessionFileRequestToGeneration(request(), found));
        if (mine !== epoch) return;
        // A web view would show a refused read as a page of its text: asked first, it shows as its cause.
        if (renderer === "pdf" && PDF_VIEWER === "web") await checkSessionFileStream(signed);
        if (mine !== epoch) return;
        source.set(signed);
      }
      loading.set(false);
    } catch (error) {
      fail(error);
    }
  };

  const copy = createSessionFileCopyLifecycleOwner<ReturnType<typeof setTimeout>>({
    copyText: (value) => writeClipboard(value),
    onCopiedChange: (value) => copied.set(value),
    scheduleReset: (callback, ms) => setTimeout(callback, ms),
    cancelReset: (timer) => clearTimeout(timer),
  });
  const downloads = createSessionFileDownloadLifecycleOwner({
    onFeedbackChange(feedback, error) {
      if (feedback === "failed" && isSessionFileDownloadCancelError(error)) feedback = "idle";
      downloadError.set(feedback === "failed" ? sessionFileDownloadErrorMessage(error) : "");
      download.set(feedback);
    },
  });

  const sign = (found: SessionFileMetadata) => {
    const d = daemon();
    if (!d) throw new Error("Connect to this computer to download the file.");
    return buildSessionFileBinarySource(d.server, bindSessionFileRequestToGeneration(request(), found));
  };

  const onCopy = () => {
    const found = metadata();
    const whole = async () => {
      const signed = await sign(found!);
      const response = await fetch(signed.uri, { headers: signed.headers });
      if (!response.ok) throw new Error(`Session file download failed (HTTP ${response.status}).`);
      return response.text();
    };
    // A page was never read in as text: its source copies through the stream.
    void (page() ? whole() : resolveSessionFileCopyContent(text(), whole))
      .then((value) => (value === null ? undefined : copy.copy(value)))
      .catch(() => {});
  };

  const onDownload = () => {
    const found = metadata();
    if (!found || !sessionFileCanDownload(found)) return;
    void downloads
      .start(() => downloadSessionFile({ host: downloadHost, metadata: found, sign: () => sign(found), onStart: (id) => (downloading = id) }))
      .catch(() => {})
      .finally(() => (downloading = ""));
  };

  /** A download link inside the page: that file, saved as Download saves one (the web view saves nothing itself). */
  const onPageSave = (file: SessionPageFile) => {
    void downloads
      .start(async () => {
        const found = await sessionPageFileMetadata(file);
        return downloadSessionFile({ host: downloadHost, metadata: found, sign: async () => ({ uri: file.url, headers: {} }), onStart: (id) => (downloading = id) });
      })
      .catch(() => {})
      .finally(() => (downloading = ""));
  };

  /**
   * The page in the system browser, under a grant signed at the press (a browser opens a tab for some seconds after
   * one), at an address that browser reaches by itself (`grantSessionPageForBrowser`).
   */
  const onOpenInBrowser = async () => {
    const d = daemon();
    const found = metadata();
    if (!d || !found || opening()) return;
    const mine = epoch;
    opening.set(true);
    try {
      const url = await grantSessionPageForBrowser(d.server, bindSessionFileRequestToGeneration(request(), found), platform.os);
      // Closed, or another computer's by now: nothing opens over what the person went on to.
      if (mine !== epoch) return;
      const result = await openUrl(url);
      if (!result.opened && mine === epoch) failInPlace(PHONE ? "No browser on this phone opened the page." : "The browser blocked the new tab. Allow pop-ups for Mewla and try again.", false);
    } catch (error) {
      if (mine === epoch) failInPlace(failureText(error, "The page could not be opened."), isStaleSessionFileError(error));
    } finally {
      opening.set(false);
    }
  };

  // Back on Android (its button and gesture) goes back inside the page first; the app's own buttons close at once.
  // The iPhone's and the Mac's swipes are the web view's own (`HtmlPage`), and a browser's Back walks its frame itself.
  let pageView: WebViewRef | null = null;
  let stepping = false;
  const steps = sessionPageStepper();
  const backIntoPage = () => platform.os === "android" && !!shownPage();
  const onPageBack = (close: () => void) => {
    if (stepping) return;
    const mine = epoch;
    if (!pageView) return close();
    stepping = true;
    void pageBack.take(pageView, steps).then((moved) => {
      stepping = false;
      if (!moved && mine === epoch) close();
    });
  };

  // A switch to another computer closes the file: it was that computer's.
  effect(() => {
    const id = daemon()?.server.id ?? "";
    untracked(() => {
      if (id !== serverId) props.nav.pop();
    });
  });
  cleanup(() => {
    epoch += 1;
    copy.dispose();
    downloads.dispose();
    if (downloading) cancelDownload(downloading);
  });
  void load();

  const title = () => sessionFileTitle(metadata(), props.reference);
  const canDownload = () => sessionFileCanDownload(metadata());
  // A cut text copies the whole file through the stream, so only while it can be read whole.
  const canCopy = () => (!!text() && (!text()!.truncated || sessionFileCanCopyWhole(metadata()))) || (!!page() && sessionFileCanCopyWhole(metadata()));
  const status = () => sessionFileDownloadStatus(download(), downloadError());
  const shownPage = () => (loading() || problem() ? null : page());
  const stack = PageStack();
  const paneCloses = () => Boolean(stack.close?.());
  const macMenu = createMenuAnchor();
  const macMenuHeld = signal(false);
  const macItems = (): MenuItem[] => [
    ...shellMenuItems(stack),
    ...(stale() ? [{ id: "refresh", label: "Refresh Changed File" }] : []),
    ...(canCopy() ? [{ id: "copy", label: "Copy" }] : []),
    ...(shownPage() ? [{ id: "browser", label: "Open in Browser" }] : []),
    ...(shownPage() ? [{ id: "full", label: "Full Screen" }] : []),
  ];
  const openMacMenu = async () => {
    macMenuHeld.set(true);
    const action = await showMenu({ title: untracked(title), items: untracked(macItems), anchor: macMenu.node(), testID: "file-menu-popover" }).finally(() => macMenuHeld.set(false));
    if (runShellMenuItem(stack, action)) return;
    if (action === "refresh") void load();
    else if (action === "copy") onCopy();
    else if (action === "browser") void onOpenInBrowser();
    else if (action === "full") full.set(true);
  };

  // The bar's actions, made once, here: made in the page's props, each read made another, and ⋯'s menu was anchored to
  // a copy never mounted, so it opened at the window's top left (owner 12-17).
  const headerRight = (
    <If when={isMacApp()} else={
      <View class="flex-row items-center gap-1">
        <If when={stale()}><Action testID="file-refresh" label="Refresh changed file" icon="refresh" onPress={() => void load()} /></If>
        <Action
          testID="file-download"
          label={sessionFileDownloadLabel({ busy: download() === "busy", can: canDownload() })}
          icon="download"
          busy={download() === "busy"}
          disabled={!canDownload() || download() === "busy"}
          onPress={onDownload}
        />
        <If when={canCopy()}><Action testID="file-copy" label={copied() ? "Copied" : "Copy"} icon={copied() ? "check" : "copy"} onPress={onCopy} /></If>
        <If when={shownPage()}><Action testID="file-open-browser" label="Open in browser" icon="open-external" busy={opening()} disabled={opening()} onPress={() => void onOpenInBrowser()} /></If>
        <If when={shownPage()}><Action testID="file-full-screen" label="Full screen" icon="expand" onPress={() => full.set(true)} /></If>
        {/* Beside a laptop's thread the pane's own × closes it (client/DESIGN.md "The wide layout", Beside). */}
        <If when={!paneCloses()}><Action testID="file-close" label="Close file preview" icon="close" onPress={() => props.nav.pop()} /></If>
      </View>
    }>
      {/* Mewla for Mac's bar (client/DESIGN.md "The strip"; owner 12-17): Download, then ⋯ at the far right with the rest
          (also the bar's right-click); the title is plain. Close only off the inspector. */}
      <View class="flex-row items-center" style={{ gap: STRIP.gap }}>
        <HeaderAction testID="file-download" label={sessionFileDownloadLabel({ busy: download() === "busy", can: canDownload() })} icon="pane-download"
          disabled={!canDownload() || download() === "busy"} onPress={onDownload} />
        <If when={macItems().length > 0}><MoreAction ref={macMenu.ref} testID="file-menu" label="File menu" held={macMenuHeld()} onPress={() => void openMacMenu()} /></If>
        <If when={!paneCloses()}><HeaderAction testID="file-close" label="Close file preview" icon="close" onPress={() => props.nav.pop()} /></If>
      </View>
    </If>
  );

  return (
    <NavPage
      title={title()}
      testID="file-preview"
      {...(isMacApp() ? { headerMenu: () => void (untracked(macItems).length > 0 && openMacMenu()) } : {})}
      // A page is as wide as the pane on a desktop and in a browser, as a browser shows it; the rest reads in the column.
      column={shownPage() ? "full" : "page"}
      // The side rail's: Back closes it there, so Close stays in the header only.
      rail={[
        { id: "file-refresh", transient: true, icon: "refresh", label: "Refresh changed file", onPress: () => void load(), shown: () => stale() },
        { id: "file-download", icon: "download", label: sessionFileDownloadLabel({ busy: download() === "busy", can: canDownload() }), onPress: onDownload, disabled: () => !canDownload() || download() === "busy" },
        { id: "file-copy", icon: copied() ? "check" : "copy", label: copied() ? "Copied" : "Copy", onPress: onCopy, shown: () => canCopy() },
        { id: "file-open-browser", icon: "open-external", label: "Open in browser", onPress: () => void onOpenInBrowser(), disabled: () => opening(), shown: () => !!shownPage() },
        { id: "file-full-screen", icon: "expand", label: "Full screen", onPress: () => full.set(true), shown: () => !!shownPage() },
      ]}
      headerRight={headerRight}
      // Told natively before the press: while a page shows, Back comes here rather than closing the file.
      popOnBack={!(backIntoPage() && !full())}
      onBackPress={() => {
        if (backIntoPage() && !full()) onPageBack(() => props.nav.pop());
      }}
    >
      {/* An HTML page gets the whole width and height, as a browser shows it; the rest sits on a surface card. */}
      <If when={shownPage()} else={<View class="flex-1 bg-background">
          <View class="px-5 pb-2 pt-1">
            <Text testID="file-meta" class="font-mono text-caption text-muted-foreground line-clamp-1">{sessionFileMetaLine(metadata(), props.reference)}</Text>
            <If when={status()}><Text testID="file-download-status" android={{ accessibilityLiveRegion: "polite" }} class="mt-0.5 text-caption">{status()!}</Text></If>
          </View>
          {/* The content on a surface card (SPEC §15 File browser): text in mono, Markdown, pictures, PDF and media alike. */}
          <View class="mx-4 mb-4 flex-1 overflow-hidden rounded-(--radius-group) bg-card">{body()}</View>
        </View>}>
        <View class="flex-1 bg-white">
          <If when={!full()}><HtmlPage testID="file-html" page={shownPage()!} steps={steps} onSave={onPageSave} onView={(view) => (pageView = view)} /></If>
          <If when={status()}><View class="bg-background px-5 py-1"><Text testID="file-download-status" android={{ accessibilityLiveRegion: "polite" }} class="text-caption">{status()!}</Text></View></If>
        </View>
      </If>
      <GuardedDialog testID="file-page-full" open={full() && !!shownPage()} onOpenChange={({ open }) => !open && full.set(false)}
        presentation="fullScreen" animation="fade" accessibilityLabel={title()} class="flex-1 bg-white" statusBar={{ hidden: true }}
        closeOnEscape={!backIntoPage()} onCancel={() => backIntoPage() && onPageBack(() => full.set(false))}>
        <View class="flex-1 bg-white">
          <If when={full() && shownPage()}><HtmlPage testID="file-html-full" page={shownPage()!} steps={steps} onSave={onPageSave} onView={(view) => (pageView = view)} /></If>
          <View class="absolute right-3 flex-row gap-2" style={{ top: safeArea().top + 8 }}>
            <FullScreenAction testID="file-full-open-browser" label="Open in browser" icon="open-external" busy={opening()} onPress={() => void onOpenInBrowser()} />
            <FullScreenAction testID="file-full-screen-close" label="Exit full screen" icon="close" onPress={() => full.set(false)} />
          </View>
        </View>
      </GuardedDialog>
    </NavPage>
  );

  function body(): JSX.Element {
    if (loading()) return <EmptyState testID="file-opening" busy title="Opening file" />;
    const failed = problem();
    if (failed) return <EmptyState testID="file-problem" icon="alert-circle" title={failed.title} detail={failed.detail || undefined} action="Refresh" onAction={() => void load()} />;
    const found = metadata();
    if (!found) return <EmptyState title="Could not open file" detail="The file is unavailable." />;
    const renderer = classifySessionFileRenderer(found.kind);
    if (outside()) return <EmptyState testID="file-page-outside" icon="open-external" title="Opened in browser" action="Open again" onAction={() => void onOpenInBrowser()} />;
    const read = text();
    if (renderer === "markdown" && read) return <MarkdownBody text={read} onLink={(href) => openLink(href, found)} />;
    if (renderer === "text" && read) return <TextBody text={read} />;
    const signed = source();
    if (renderer === "image" && signed) {
      if (isSvgImage({ kind: "owned", path: found.path, name: found.name, mimeType: found.contentType }, signed)) {
        return <SvgBody source={signed} onFail={(message) => failInPlace(message, false)} />;
      }
      return <ImageBody source={signed} name={found.name} onFail={() => failInPlace(SESSION_FILE_STREAM_FAILED, true)} />;
    }
    if (renderer === "pdf" && PDF_VIEWER === "tab") return <EmptyState testID="file-pdf-tab" icon="document" title={found.name} action="Open PDF" onAction={() => openPdfTab(found)} />;
    if (renderer === "pdf" && signed && PDF_VIEWER === "web") return <PdfPage source={signed} name={found.name} onFail={(message) => failInPlace(message, false)} />;
    if (renderer === "pdf" && signed) return <PdfBody source={signed} expectedBytes={found.size} onFail={(message) => failInPlace(message, /changed|exceeded its inspected/i.test(message))} />;
    if ((renderer === "video" || renderer === "audio") && signed) {
      return <MediaPlayer testID="file-media" kind={renderer} source={signed} resolve={() => sign(found)} onFail={failInPlace} />;
    }
    return <EmptyState testID="file-unsupported" icon="document" title="Preview not supported" detail={sessionFileCanDownload(found) ? "Download it to open it in another app." : undefined} />;
  }

  /**
   * A browser has no PDF view of ours: the PDF opens in a tab of its own, in the browser's viewer, from a stream
   * signed at the press (a browser lets a page open a tab for some seconds after a press, which the signing fits in).
   */
  function openPdfTab(found: SessionFileMetadata): void {
    void sign(found)
      .then((signed) => openUrl(signed.uri))
      .then((result) => {
        if (!result.opened) failInPlace("The browser blocked the new tab. Allow pop-ups for Mewla and try again.", false);
      })
      .catch((error: unknown) => failInPlace(failureText(error, SESSION_FILE_STREAM_FAILED), isStaleSessionFileError(error)));
  }

  /** A failure after the file showed: the preview says so and offers Refresh, marked changed when it is. */
  function failInPlace(message: string, isStale: boolean): void {
    stale.set(isStale);
    problem.set({ title: sessionFileProblemTitle({ stale: isStale, tooLarge: false }), detail: message || "The file is unavailable." });
  }

  /** A link in a previewed Markdown file: a file beside it opens in the preview, a web link outside the app. */
  function openLink(href: string, found: SessionFileMetadata): void {
    const target = resolveMarkdownLink(href, dirnameOf(found.path));
    if (target.kind === "file") props.nav.push(filePreviewRoute(target.reference, props.identity));
    else if (target.kind === "external") void openUrl(target.url).catch(() => {});
  }
}

/** Markdown rendered, selectable, its links reported to the preview. */
function MarkdownBody(props: { text: SessionFileTextPreview; onLink: (href: string) => void }) {
  const note = sessionFileTruncationNote(props.text);
  return (
    <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="px-4 pb-10 pt-3">
      <TextView testID="file-markdown" markdown={props.text.content} selectable renderCodeBlock={renderFileCode} onLinkPress={(event) => props.onLink(event.url)} />
      <If when={note}>{(note) => <Text testID="file-truncated" class="pt-2 text-caption text-muted-foreground">{note()}</Text>}</If>
    </Scroll>
  );
}

/**
 * An HTML page, loaded by URL from the computer (core/files/sessionPage.ts): its scripts, its CDN libraries and
 * the files beside it load as in a browser, in a sandbox of its own origin. A link out of the page opens in the
 * system browser; a browser's frame opens it in a tab itself. What the page keeps in localStorage the computer keeps
 * for the file (daemon/server/session_page_store.go).
 */
function HtmlPage(props: { page: SessionPage; testID: string; steps: ReturnType<typeof sessionPageStepper>; onSave: (file: SessionPageFile) => void; onView: (view: WebViewRef) => void }) {
  let lastOpen = 0;
  const openOutside = (url: string | null) => {
    const now = Date.now();
    if (!url || now - lastOpen < 1000) return;
    lastOpen = now;
    void openUrl(url).catch(() => {});
  };
  return (
    // A page without a background of its own is drawn on white, as a browser draws it, in the dark appearance too.
    <WebView
      ref={(view: WebViewRef) => props.onView(view)}
      testID={props.testID}
      class="flex-1 bg-white"
      src={props.page.url}
      // A swipe from the edge goes back in the page while it has somewhere to go, and leaves the file otherwise.
      ios={{ allowsBackForwardNavigationGestures: true }}
      desktop={{ allowsBackForwardNavigationGestures: true }}
      // The page's computer, wherever it is reached (its address, not only 127.0.0.1), and pinch zoom past the page's
      // own viewport (longbridge/nsh#3145, #3144).
      allowOrigin={sessionPageOrigin(props.page.url) ?? undefined}
      zoomable
      incognito
      injectedJavaScript={SESSION_PAGE_LINKS_SCRIPT}
      onMessage={(e) => {
        if (props.steps.hear(e.data)) return;
        const file = sessionPageDownload(e.data, props.page.url);
        if (file) props.onSave(file);
        else openOutside(sessionPageLinkToOpen(e.data));
      }}
      // A navigation the web view refuses (a link out of the page the script did not catch) goes to the browser.
      onError={(e) => {
        const refused = (e as { code?: string; url?: unknown }).code === "ERR_ACCESS_DENIED" ? (e as { url?: unknown }).url : undefined;
        if (typeof refused === "string") openOutside(sessionPageLinkToOpen(JSON.stringify({ open: refused })));
      }}
      accessibilityLabel="HTML page"
    />
  );
}

/** Text as the file has it, in mono, scrolling both ways, selectable. */
function TextBody(props: { text: SessionFileTextPreview }) {
  const note = sessionFileTruncationNote(props.text);
  return (
    <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="pb-10">
      <Scroll keyboardShouldPersistTaps="handled" horizontal class="w-full" contentClass="px-4 py-3">
        <View selectable>
          <Text testID="file-text" class="font-mono text-code">{props.text.content || " "}</Text>
        </View>
      </Scroll>
      <If when={note}>{(note) => <View class="px-4 pt-2"><Text testID="file-truncated" class="text-caption text-muted-foreground">{note()}</Text></View>}</If>
    </Scroll>
  );
}

const DOUBLE_TAP_MS = 300;

/** A picture that zooms: pinch, or double tap for 2× and back; a spinner until it shows. */
export function ZoomImage(props: { src: string; name: string; testID?: string; onFail?: (message: string) => void }) {
  const shown = signal(false);
  let scroll: ScrollRef | null = null;
  let zoomed = false;
  let lastTap = 0;
  const tap = (x: number, y: number, clicks: number) => {
    const now = Date.now();
    if (clicks < 2 && now - lastTap > DOUBLE_TAP_MS) {
      lastTap = now;
      return;
    }
    lastTap = 0;
    zoomed = !zoomed;
    scroll?.zoomTo(zoomed ? { scale: 2, x, y, animated: true } : { scale: 1, animated: true });
  };
  return (
    <View class="flex-1">
      <Scroll keyboardShouldPersistTaps="handled" ref={(ref) => (scroll = ref)} class="flex-1" contentClass="grow items-center justify-center" maximumZoomScale={4} minimumZoomScale={1} accessibilityLabel="Zoomable image preview">
        <View class="h-full w-full" onPress={(event) => tap(event.position.x, event.position.y, event.clickCount)}>
          <Image
            testID={props.testID}
            src={props.src}
            class="h-full w-full"
            style={{ objectFit: "contain" }}
            accessibilityLabel={props.name}
            onLoad={() => shown.set(true)}
            onError={(e) => {
              shown.set(true);
              props.onFail?.(e.message);
            }}
          />
        </View>
      </Scroll>
      <If when={!shown()}><View class="absolute inset-0 items-center justify-center"><Spinner size={20} /></View></If>
    </View>
  );
}

function ImageBody(props: { source: SessionFileBinarySource; name: string; onFail: () => void }) {
  return <ZoomImage testID="file-image" src={props.source.uri} name={props.name} onFail={() => props.onFail()} />;
}

/** An SVG read whole (at most 2 MiB), checked, and drawn where nothing runs or loads. */
function SvgBody(props: { source: SessionFileBinarySource; onFail: (message: string) => void }) {
  const preview = signal<SvgPreview | null>(null);
  void loadSvgPreview(props.source, (uri, headers) => fetch(uri, { headers, redirect: "error" })).then(
    (checked) => preview.set(checked),
    (error: unknown) => props.onFail(error instanceof Error && error.message ? error.message : "Unsupported SVG content."),
  );
  // A view, not a fragment, holds what changes: read in a fragment, `preview` would remake the page's body.
  return (
    <View class="flex-1">
      <If when={preview()} else={<View class="flex-1 items-center justify-center"><Spinner size={20} /></View>}><WebView
          testID="file-svg"
          class="flex-1"
          html={svgPreviewHtml(preview()!, color("canvas"))}
          baseUrl={viewerBaseUrl}
          javaScriptEnabled={false}
          accessibilityLabel="Zoomable image preview"
          onError={() => props.onFail(SESSION_FILE_STREAM_FAILED)}
        /></If>
    </View>
  );
}

/** What shows a PDF here (core/files/fileViewsHere.ts): the phones' `mewla.pdf`, the Mac's web view, or a browser's tab. */
const PDF_VIEWER = pdfViewerFor(platform.os);

const PHONE = platform.os === "android" || platform.os === "ios";

/** The PDF's pages; the host refuses a file whose size is not the one inspected (it changed). */
function PdfBody(props: { source: SessionFileBinarySource; expectedBytes: number; onFail: (message: string) => void }) {
  const shown = signal(false);
  return (
    <View class="flex-1">
      <MewlaPdf
        testID="file-pdf"
        class="flex-1"
        source={props.source.uri}
        headers={props.source.headers}
        expectedBytes={props.expectedBytes}
        accessibilityLabel="PDF preview"
        onLoad={() => shown.set(true)}
        onError={(e) => props.onFail(e.message || "This PDF could not be rendered on this device.")}
      />
      <If when={!shown()}><View class="absolute inset-0 items-center justify-center"><Spinner size={20} /></View></If>
    </View>
  );
}

/**
 * A PDF in the Mac's web view, from the signed stream: WebKit draws its pages, scrolled and zoomed. A spinner until it
 * has loaded; a load that fails says why in place of it.
 */
function PdfPage(props: { source: SessionFileBinarySource; name: string; onFail: (message: string) => void }) {
  const shown = signal(false);
  return (
    <View class="flex-1">
      <WebView
        testID="file-pdf-page"
        class="flex-1 bg-white"
        src={props.source.uri}
        allowOrigin={sessionPageOrigin(props.source.uri) ?? undefined}
        incognito
        zoomable
        accessibilityLabel={`PDF preview of ${props.name}`}
        onLoad={() => shown.set(true)}
        onError={(e) => {
          shown.set(true);
          props.onFail(e.message || SESSION_FILE_STREAM_FAILED);
        }}
      />
      <If when={!shown()}><View class="absolute inset-0 items-center justify-center bg-card"><Spinner size={20} /></View></If>
    </View>
  );
}

function Action(props: { label: string; icon: IconName; onPress: () => void; disabled?: boolean; busy?: boolean; testID?: string }) {
  return (
    <Button hitSlop={4} testID={props.testID} accessibilityLabel={props.label} disabled={props.disabled} onPress={props.onPress} class="size-9 items-center justify-center rounded-full active:bg-accent disabled:opacity-40">
      <If when={props.busy} else={<Icon name={props.icon} size={18} tone="ink" />}><Spinner size={16} /></If>
    </Button>
  );
}

/** A full screen page's action: it lies over the page, whatever its colors, so it is white on its own dark disc. */
function FullScreenAction(props: { label: string; icon: IconName; onPress: () => void; busy?: boolean; testID: string }) {
  return (
    <Button testID={props.testID} accessibilityLabel={props.label} disabled={props.busy} onPress={props.onPress} class="size-11 items-center justify-center rounded-full bg-black/55 active:opacity-70">
      <If when={props.busy} else={<Icon name={props.icon} size={20} tone="onBlack" />}><Spinner size={18} tone="onBlack" /></If>
    </Button>
  );
}
