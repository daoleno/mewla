import { computed, effect, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { displays, Window } from "nsh/desktop";
import { outlineFrame, type OutlineFrame } from "../../core/mac/outline";
import { HomeCat } from "../home/Cat";
import { connection, current } from "../session";
import { isThisMac } from "./local";
import { quickRun, readQuickScreenState, stopBrainOnScreen } from "./glance";
import { PERCH } from "./Perch";

/** The run card's id among the app's windows. */
export const RUN_CARD = "quick-run";
/** The outline's, round what Brain acts on. */
export const OUTLINE = "quick-outline";
const SIZE = { width: 300, height: 58 };
/** The step bar's segments at most; more steps fill it. */
const STEPS_SHOWN = 12;
/** The outline's blue (the system's accent blue). */
const OUTLINE_BLUE = "#0A84FF";

/**
 * While Brain uses the person's screen (Screen in Quick Chat, DIRECTIONS A · Glance): Quick Chat shrinks to this
 * card at the top right, over every app, that never takes the focus: the ask in one line, a bar of the steps taken,
 * and ■ Stop. Their own keys and clicks never stop Brain; this does.
 */
function RunCard() {
  const stopping = signal(false);
  const steps = () => quickRun()?.steps ?? 0;
  return (
    <View testID="run-card" class="flex-1 flex-row items-center overflow-hidden bg-background" style={{ borderRadius: 14, paddingLeft: 8, paddingRight: 8, gap: 8 }}
      macos={{ backdrop: { material: "popover", blending: "behindWindow" } }}>
      <HomeCat size={28} box={28} />
      <View class="min-w-0 flex-1" style={{ gap: 5 }}>
        <Text testID="run-card-task" class="text-foreground line-clamp-1" style={{ fontSize: 13, fontWeight: "600" }}>{quickRun()?.task || "Brain is on your screen"}</Text>
        <View testID="run-card-steps" accessibilityLabel={`${steps()} ${steps() === 1 ? "step" : "steps"}`} class="flex-row items-center" style={{ gap: 3 }}>
          {Array.from({ length: STEPS_SHOWN }, (_, i) =>
            <View style={{ flex: 1, height: 3, borderRadius: 1.5, backgroundColor: i < Math.min(steps(), STEPS_SHOWN) ? OUTLINE_BLUE : "rgba(127,127,127,0.25)" }} />)}
        </View>
      </View>
      <Button testID="run-card-stop" accessibilityLabel="Stop Brain on your screen" disabled={stopping()}
        onPress={() => { stopping.set(true); void stopBrainOnScreen().catch((error) => console.warn("stop:", error)).finally(() => stopping.set(false)); }}
        class="items-center justify-center rounded-full bg-muted hover:bg-accent active:bg-accent" style={{ width: 30, height: 30 }}>
        <View class="bg-foreground" style={{ width: 11, height: 11, borderRadius: 2 }} />
      </Button>
    </View>
  );
}

/** Where the outline is now; null while Brain acts on nothing it named. */
const outline = signal<OutlineFrame | null>(null);

/** The blue frame round what Brain acts on, with its "Brain" tag: drawn over the app, every click goes through it. */
function Outline() {
  const frame = () => outline();
  return (
    <View testID="quick-outline" class="flex-1" style={{ pointerEvents: "none" }}>
      <View class="absolute flex-row" style={{ left: 0, top: frame()?.boxTop ? 0 : 2, paddingLeft: frame()?.boxTop ? 0 : 2 }}>
        <View class="items-center justify-center" style={{ height: 18, paddingLeft: 7, paddingRight: 7, borderRadius: 5, backgroundColor: OUTLINE_BLUE }}>
          <Text style={{ fontSize: 11, fontWeight: "600", color: "#ffffff" }}>Brain</Text>
        </View>
      </View>
      <View class="absolute" style={{ left: 0, right: 0, bottom: 0, top: frame()?.boxTop ?? 0, borderWidth: 2, borderRadius: 6, borderColor: OUTLINE_BLUE }} />
    </View>
  );
}

function corner(): { x: number; y: number } | "center" {
  const screens = displays();
  const display = screens.find((d) => d.primary) ?? screens[0];
  if (!display) return "center";
  const area = display.visibleBounds;
  return { x: Math.round(area.origin.x + area.size.width - SIZE.width - 12), y: Math.round(area.origin.y + 8) };
}

/** The least y a window starts at on the display holding a point: under its menu bar. */
function topAt(x: number, y: number): number {
  const screens = displays();
  const display = screens.find((d) => x >= d.bounds.origin.x && x < d.bounds.origin.x + d.bounds.size.width && y >= d.bounds.origin.y && y < d.bounds.origin.y + d.bounds.size.height)
    ?? screens.find((d) => d.primary) ?? screens[0];
  return display ? display.visibleBounds.origin.y : 0;
}

/**
 * Follows This Mac's Screen in Quick Chat (its switch, read on connecting, then the daemon's pushes): while Brain is
 * on the screen, the perch gives way to the run card and what Brain acts on is outlined; both go the moment its run
 * ends.
 */
export function startRunCard(): void {
  effect(() => {
    const server = current();
    if (!server || !isThisMac(server) || connection() !== "connected") return;
    untracked(() => void readQuickScreenState());
  });
  const acting = computed(() => quickRun() !== null);
  let wasActing = false;
  effect(() => {
    const show = acting();
    untracked(() => {
      const open = Window.get(RUN_CARD);
      // The run starts: Quick Chat shrinks to the card (what was asked is sent, so nothing is lost).
      if (show && !wasActing) Window.get(PERCH)?.close();
      if (show !== wasActing) console.log(`quick chat: run ${show ? "started" : "ended"}`);
      wasActing = show;
      if (show && !open) {
        Window.open(RunCard, {
          id: RUN_CARD, kind: "popup", activate: false, focusable: false, title: "Brain", defaultSize: SIZE, defaultPosition: corner(),
          resizable: false, workspaces: "all", level: "floating", closeOnBlur: false, closeOnEscape: false, transparent: true, shadow: true,
        });
      } else if (!show && open) {
        open.close();
      }
    });
  });
  const target = computed(() => {
    const box = quickRun()?.target;
    return box ? `${box.x},${box.y},${box.width},${box.height}` : "";
  });
  effect(() => {
    const key = target();
    untracked(() => {
      const box = quickRun()?.target;
      const open = Window.get(OUTLINE);
      if (!key || !box) {
        outline.set(null);
        open?.close();
        return;
      }
      const frame = outlineFrame(box, topAt(box.x, box.y));
      outline.set(frame);
      console.log(`quick chat: outline ${box.x},${box.y} ${box.width}x${box.height}`);
      if (open) {
        open.setBounds({ origin: { x: frame.x, y: frame.y }, size: { width: frame.width, height: frame.height } });
        return;
      }
      Window.open(Outline, {
        id: OUTLINE, kind: "overlay", activate: false, focusable: false, pointerEvents: "none", title: "Brain",
        defaultSize: { width: frame.width, height: frame.height }, defaultPosition: { x: frame.x, y: frame.y },
        resizable: false, movable: false, workspaces: "all", level: "floating", closeOnBlur: false, closeOnEscape: false, transparent: true, shadow: false,
        frame: "none",
      });
    });
  });
}
