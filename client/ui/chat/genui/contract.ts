import { nativeComponent } from "nsh";
import type { CardPicture } from "../../../core/genui/api";

/**
 * `mewla.genuiCard`: an agent's UI card running in an NSH engine of its own (client/android GenuiCard.kt,
 * client/macos genui.rs, client/ios GenuiCard.swift; in a browser, a sandboxed frame: client/ui/web/host.js). The card reaches only the host's `genui.*`:
 * its height (`size`, which the component also takes as its own), the person's press (`send`), its state (`state`), a
 * picture it wants for its words (`image`) and what it threw (`error`). `source` is listed last: the card loads once its
 * other props are there. A new `source` for the same `slot` is a newer version of a card still being written: the host
 * loads it behind the one shown, hands it the state the person left (`params.state`, merged with the latest the engine
 * told it) and swaps them once it has laid out, not while a finger is on the card. `pictures` are sent on as
 * `genui.images`. An `<Html>` part is drawn by the host itself in a web view of its own (`genui.html`).
 */
export type CardAnswerProp = { label: string; context: Record<string, unknown> } | null;

export const GenuiCardView = nativeComponent<
  {
    scheme: "light" | "dark";
    params: { state: Record<string, unknown>; answered: CardAnswerProp; images: Record<string, CardPicture> };
    answered: CardAnswerProp;
    pictures: Record<string, CardPicture>;
    /** The Mac window's zoom (ui/mac/zoom.ts): the card's engine draws at it, `size` staying in the card's own points. */
    zoom?: number;
    /** The page an `<Html>` part runs in (core/genui/htmlPage.ts), its HTML put in place of its mark by the host. */
    htmlPage: string;
    slot: string;
    source: string;
  },
  {
    size: { height: number };
    send: { label?: string; context?: Record<string, unknown> };
    state: { state?: Record<string, unknown> };
    ready: { ms: number };
    image: { query?: string };
    /**
     * `host`: the engine itself would not start (a browser's), not the card: the agent is not told. `stopped`: the
     * browser had to stop the card (it never showed, or it stopped answering): it is not run again on this device.
     */
    error: { message: string; host?: boolean; stopped?: boolean };
  }
>("mewla.genuiCard", { props: ["scheme", "params", "answered", "pictures", "zoom", "htmlPage", "slot", "source"], events: ["size", "send", "state", "ready", "image", "error"] });

/**
 * `mewla.cardHtml`: an answer's `<Html>` part where no card engine runs (a browser: client/ui/web/host.js
 * `makeCardHtml`), in the app's page for HTML (`htmlPage`, core/genui/htmlPage.ts) inside a sandboxed frame. `error
 * {stopped}`: it kept its thread and was removed.
 */
export const CardHtmlView = nativeComponent<
  { html: string; htmlPage: string; height: number },
  { error: { message: string; stopped?: boolean } }
>("mewla.cardHtml", { props: ["height", "htmlPage", "html"], events: ["error"] });
