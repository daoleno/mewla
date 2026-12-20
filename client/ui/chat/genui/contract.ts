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
    /**
     * `host`: the engine itself would not start (a browser's), not the card: the agent is not told. `stopped`: the
     * browser had to stop the card (it never showed, or it stopped answering): it is not run again on this device.
     */
    error: { message: string; host?: boolean; stopped?: boolean };
  }
>("mewla.genuiCard", { props: ["scheme", "params", "answered", "source"], events: ["size", "send", "state", "ready", "error"] });
