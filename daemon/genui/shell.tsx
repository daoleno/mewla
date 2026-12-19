// The frame around every card (genui.go puts it between setup.js and the card's code): what `mewla/card` gives a card
// (`send`, `state`, `answered`), and the root that reports the card's height to the app, catches what it throws and
// follows the app's light or dark mode. Its imports are aliased and its compiled helpers renamed (genui.go), so no
// name of a card's can meet one of these.
import {
  effect as __mEffect,
  ErrorBoundary as __MBoundary,
  host as __mHost,
  mount as __mMount,
  setColorScheme as __mScheme,
  signal as __mSignal,
  Text as __MText,
  View as __MView,
} from "nsh";
import { Button as __MButton, Slider as __MSlider } from "nsh/base";

type __MAnswer = { label: string; context?: Record<string, unknown> } | null;

const __mParams: { scheme?: string; params?: { state?: Record<string, unknown>; answered?: __MAnswer } } =
  (__mHost.params as never) ?? {};
const __mInput = __mParams.params ?? {};
const __mKept: Record<string, unknown> = { ...(__mInput.state ?? {}) };
const __mAnswered = __mSignal<__MAnswer>(__mInput.answered ?? null);
let __mSaving: ReturnType<typeof setTimeout> | undefined;

__mScheme(__mParams.scheme === "dark" ? "dark" : "light");
__mHost.on("genui.scheme", (scheme) => __mScheme(scheme === "dark" ? "dark" : "light"));
__mHost.on("genui.answered", (answer) => __mAnswered.set((answer as __MAnswer) ?? null));

const __mewlaCard = {
  /** Sends `label` to the agent as the person's message, with `context` for it to read. Once per press. */
  send(label: string, context?: Record<string, unknown>) {
    __mHost.post("genui.send", { label: String(label).slice(0, 200), context: context ?? {} });
  },
  /** A value kept for this card on this device: it is there again after the app restarts. */
  state<T>(key: string, initial: T) {
    const value = __mSignal<T>(key in __mKept ? (__mKept[key] as T) : initial);
    __mEffect(() => {
      __mKept[key] = value();
      clearTimeout(__mSaving);
      __mSaving = setTimeout(() => __mHost.post("genui.state", { state: __mKept }), 300);
    });
    return value;
  },
  /** What the person sent from this card ({label, context}), or null: a card may show it done. */
  answered: () => __mAnswered(),
  /** A pill button in Mewla's look: `primary` (the default) is the card's main action, `secondary` the others;
   * `selected` marks the one chosen. Its child is its text. */
  Action: __MAction,
  /** nsh/base's Slider in Mewla's look (the same props: value, min, max, step, onChange). */
  Slider: __MSlide,
};

function __MSlide(props: Record<string, unknown>) {
  return (
    <__MSlider {...(props as object)} class="h-8 justify-center" trackClass="h-1.5 rounded-full bg-muted"
      rangeClass="h-1.5 rounded-full bg-primary" thumbClass="size-6 rounded-full border-2 border-primary bg-card" />
  );
}

function __MAction(props: { children?: unknown; onPress?: () => void; kind?: "primary" | "secondary"; selected?: boolean; disabled?: boolean }) {
  const strong = () => props.selected ?? (props.kind ?? "primary") === "primary";
  return (
    <__MButton onPress={props.onPress} disabled={props.disabled} selected={props.selected}
      class={`min-h-10 items-center justify-center rounded-full px-4 py-2 active:opacity-80 disabled:opacity-50 ${strong() ? "bg-primary" : "bg-muted"}`}>
      <__MText class={`text-sub font-medium ${strong() ? "text-primary-foreground" : "text-foreground"}`}>{props.children as never}</__MText>
    </__MButton>
  );
}

function __MewlaRoot(props: { card: () => unknown }) {
  return (
    <__MView>
      <__MView class="gap-3 p-4" onLayout={(e) => __mHost.post("genui.size", { height: e.bounds.size.height })}>
        <__MBoundary
          fallback={(error: unknown) => {
            __mHost.post("genui.error", { message: String((error as Error)?.stack ?? error) });
            return <__MView />;
          }}>
          <props.card />
        </__MBoundary>
      </__MView>
    </__MView>
  );
}

function __mewlaMount(card: unknown) {
  if (typeof card !== "function") {
    __mHost.post("genui.error", { message: "the card's module has no default export of a component" });
    return;
  }
  __mMount(() => <__MewlaRoot card={card as () => unknown} />);
}
