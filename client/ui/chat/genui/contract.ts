import { nativeComponent } from "nsh";

/**
 * `mewla.genuiCard`: an agent's UI card running in an NSH engine of its own (client/android GenuiCard.kt,
 * client/macos genui.rs, client/ios GenuiCard.swift; in a browser, a sandboxed frame: client/ui/web/host.js). The card reaches only the host's `genui.*`:
 * its height (`size`, which the component also takes as its own), the person's press (`send`), its state (`state`) and
 * what it threw (`error`). `source` is listed last: the card loads once its other props are there.
 */
export type CardAnswerProp = { label: string; context: Record<string, unknown> } | null;

export const GenuiCardView = nativeComponent<
  {
    scheme: "light" | "dark";
    params: { state: Record<string, unknown>; answered: CardAnswerProp };
    answered: CardAnswerProp;
    source: string;
  },
  {
    size: { height: number };
    send: { label?: string; context?: Record<string, unknown> };
    state: { state?: Record<string, unknown> };
    ready: { ms: number };
    error: { message: string };
  }
>("mewla.genuiCard", { props: ["scheme", "params", "answered", "source"], events: ["size", "send", "state", "ready", "error"] });
