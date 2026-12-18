import { cleanup, signal, Video, View } from "nsh";
import type { VideoRef } from "nsh";
import { fitVideo, type MediaSize } from "../../../core/files/mediaFit";
import { createSessionFileMediaRecovery, type SessionFileMediaKind } from "../../../core/files/sessionFileMedia";
import { isStaleSessionFileError, type SessionFileBinarySource } from "../../../core/files/sessionFilePreview";

/**
 * A Session file's video or audio, streamed through its read capability with the
 * platform's controls. The capability lapses after 2 minutes, so a seek or a resume
 * later fails: the player then signs a fresh one and goes on from where it was
 * (`createSessionFileMediaRecovery`); what it can't recover from is `onFail`'s.
 */
export function MediaPlayer(props: {
  kind: SessionFileMediaKind;
  source: SessionFileBinarySource;
  resolve: () => Promise<SessionFileBinarySource>;
  onFail: (message: string, stale: boolean) => void;
  testID?: string;
}) {
  const src = signal(props.source.uri);
  const paused = signal(true);
  // The viewer's area and the video's own size (from `onLoad`): the player is the picture itself, contained in the area,
  // so its controls lie over the video, not over a 16:9 box around it.
  const area = signal<MediaSize>({ width: 0, height: 0 });
  const natural = signal<MediaSize | null>(null);
  const fit = () => fitVideo(area(), natural());
  let view: VideoRef | null = null;
  let resumeAt = 0;
  const recovery = createSessionFileMediaRecovery({
    kind: props.kind,
    resolve: props.resolve,
    load: (next, at, play) => {
      resumeAt = at;
      src.set(next.uri);
      paused.set(!play);
    },
    fail: (message, stale) => props.onFail(message, stale),
    isStale: isStaleSessionFileError,
  });
  cleanup(() => recovery.dispose());
  const loaded = () => {
    recovery.loaded();
    if (resumeAt > 0) view?.seek(resumeAt);
    resumeAt = 0;
  };
  if (props.kind === "audio") {
    return (
      <View class="flex-1 items-center justify-center bg-background p-4">
        <Video
          testID={props.testID}
          ref={(ref) => (view = ref)}
          src={src()}
          controls
          paused={paused()}
          class="h-16 w-full"
          accessibilityLabel="Audio preview"
          onLoad={loaded}
          onProgress={(event) => recovery.progress(event.currentTime)}
          onEnd={() => recovery.ended()}
          onError={() => recovery.error()}
        />
      </View>
    );
  }
  return (
    <View class="flex-1 bg-background p-4">
      <View class="flex-1 items-center justify-center" onLayout={({ bounds }) => area.set({ width: bounds.size.width, height: bounds.size.height })}>
        <Video
          testID={props.testID}
          ref={(ref) => (view = ref)}
          src={src()}
          controls
          paused={paused()}
          style={{ width: fit().width, height: fit().height }}
          accessibilityLabel="Video preview"
          onLoad={(event) => {
            if (event.size?.width > 0 && event.size?.height > 0) natural.set({ width: event.size.width, height: event.size.height });
            loaded();
          }}
          onProgress={(event) => recovery.progress(event.currentTime)}
          onEnd={() => recovery.ended()}
          onError={() => recovery.error()}
        />
      </View>
    </View>
  );
}
