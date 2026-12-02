import { cleanup, computed, effect, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { displays, Window } from "nsh/desktop";
import { HomeCat } from "../home/Cat";
import { connection, current } from "../session";
import { isThisMac } from "./local";
import { quickScreen, readQuickScreenState, stopBrainOnScreen } from "./glance";

/** The run card's id among the app's windows. */
export const RUN_CARD = "quick-run";
const SIZE = { width: 232, height: 52 };

/**
 * While Brain uses the person's screen (Screen in Quick Chat): a small card at the top right, over every app, that
 * never takes the focus, with Stop. Their own keys and clicks never stop Brain; this does.
 */
function RunCard() {
  const stopping = signal(false);
  return (
    <View testID="run-card" class="flex-1 flex-row items-center overflow-hidden bg-background" style={{ borderRadius: 14, paddingLeft: 8, paddingRight: 8, gap: 8 }}
      macos={{ backdrop: { material: "popover", blending: "behindWindow" } }}>
      <HomeCat size={30} box={30} />
      <Text class="min-w-0 flex-1 text-foreground line-clamp-1" style={{ fontSize: 13, fontWeight: "600" }}>Brain is on your screen</Text>
      <Button testID="run-card-stop" accessibilityLabel="Stop Brain on your screen" disabled={stopping()}
        onPress={() => { stopping.set(true); void stopBrainOnScreen().catch((error) => console.warn("stop:", error)).finally(() => stopping.set(false)); }}
        class="items-center justify-center rounded-full bg-muted hover:bg-accent active:bg-accent" style={{ width: 30, height: 30 }}>
        <View class="bg-foreground" style={{ width: 11, height: 11, borderRadius: 2 }} />
      </Button>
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

/**
 * Follows This Mac's Screen in Quick Chat: its switch once connected, then every 2 s while it is on (whether Brain
 * is on the screen), and shows the run card while Brain is.
 */
export function startRunCard(): void {
  // Only the switch: each read sets quickScreen anew, which must not read again at once.
  const on = computed(() => quickScreen()?.enabled === true);
  effect(() => {
    const server = current();
    if (!server || !isThisMac(server) || connection() !== "connected") return;
    untracked(() => void readQuickScreenState());
    if (!on()) return;
    const timer = setInterval(() => void readQuickScreenState(), 2_000);
    cleanup(() => clearInterval(timer));
  });
  const acting = computed(() => Boolean(quickScreen()?.acting) && isThisMac(current()));
  effect(() => {
    const show = acting();
    untracked(() => {
      const open = Window.get(RUN_CARD);
      if (show && !open) {
        Window.open(RunCard, {
          id: RUN_CARD, kind: "popup", activate: false, title: "Brain", defaultSize: SIZE, defaultPosition: corner(),
          resizable: false, workspaces: "all", level: "floating", closeOnBlur: false, closeOnEscape: false, transparent: true, shadow: true,
        });
      } else if (!show && open) {
        open.close();
      }
    });
  });
}
