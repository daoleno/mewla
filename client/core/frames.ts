import { platform } from "./platform";

/**
 * Compressed messages from the computer. NSH's WebSocket cannot negotiate permessage-deflate, so a
 * phone took every message at full size: a Brain thread's first snapshot is some 750 KB of JSON,
 * about 12 s through a tunnel that carries 60 KB/s. Where the platform inflates natively the
 * connection offers this subprotocol beside its auth one; a daemon that knows it then sends each
 * JSON message of 1 KB or more as one binary message of raw DEFLATE (about a third of the size),
 * and smaller ones as text. A daemon from before ignores the offer and sends text, as a browser
 * (which has permessage-deflate) is sent text. The daemon side is `daemon/server/ws_outbox.go`.
 */
export const FRAME_DEFLATE_SUBPROTOCOL = "mewla.frames.deflate-raw";

/**
 * No Session's terminal tail (`last_output_lines`): the app never shows it, and a running Session's tail
 * was most of each `worker_session_updated` (8-16 KB of terminal text every 10 s, per Session, on a link
 * that carries 60 KB/s). A daemon that knows this subprotocol sends the Session list and changes without
 * it; one from before ignores it. The daemon side is `daemon/server/feed_tailless.go`.
 */
export const TAILLESS_SUBPROTOCOL = "mewla.sessions.tailless";

/**
 * This app draws an agent's UI cards (core/genui/card.ts). A daemon sends an app that does not offer it each
 * ```mewla-ui block as the card's title and each press as its label, never a card's code; one from before cards
 * ignores it. The daemon side is `daemon/server/feed_cards.go`.
 */
export const CARDS_SUBPROTOCOL = "mewla.ui.cards";

/**
 * This app draws what Brain asks in a reply (core/timeline/asks.ts). A daemon sends an app that does not offer it each
 * ```mewla-ask block as its question and answers in words; one from before asks ignores it.
 */
export const ASKS_SUBPROTOCOL = "mewla.asks";

/**
 * Which app this is, `mewla.app.<os>.<version>`: the computer keeps it per paired device and
 * `mewla devices list` shows it, so it is known when no phone still runs an app that needs an old
 * path. A daemon from before ignores it. The daemon side is `daemon/server/client_app.go`.
 */
export const APP_SUBPROTOCOL_PREFIX = "mewla.app.";

/** The app subprotocol, or null without a version it can carry. */
export function appSubprotocol(): string | null {
  const { os, appVersion } = platform();
  if (!appVersion || !/^[0-9][0-9A-Za-z.+-]{0,31}$/.test(appVersion)) return null;
  return `${APP_SUBPROTOCOL_PREFIX}${os}.${appVersion}`;
}

/**
 * Which build of the app this is: `mewla.channel.<channel>` (github, play, app-store, testflight), and on Android the
 * kinds of phone data it has, `mewla.phone-data.<kind>.<kind>` or `mewla.phone-data.none`. Apart from the version, which
 * a daemon from before would keep with whatever follows it. The computer then knows what this phone can connect, also
 * when a later build has more. A daemon from before ignores both. The daemon side is `daemon/server/client_app.go`.
 */
export const CHANNEL_SUBPROTOCOL_PREFIX = "mewla.channel.";
export const PHONE_DATA_SUBPROTOCOL_PREFIX = "mewla.phone-data.";

function buildSubprotocols(): string[] {
  const { channel, phoneKinds } = platform().appBuild?.() ?? {};
  return [
    ...(channel ? [`${CHANNEL_SUBPROTOCOL_PREFIX}${channel}`] : []),
    ...(phoneKinds ? [`${PHONE_DATA_SUBPROTOCOL_PREFIX}${phoneKinds.join(".") || "none"}`] : []),
  ];
}

/** The subprotocols to offer after the auth one. */
export function frameSubprotocols(): string[] {
  const app = appSubprotocol();
  return [...(platform().inflateRaw ? [FRAME_DEFLATE_SUBPROTOCOL] : []), TAILLESS_SUBPROTOCOL, CARDS_SUBPROTOCOL, ASKS_SUBPROTOCOL, ...(app ? [app, ...buildSubprotocols()] : [])];
}

const decoder = new TextDecoder();

/**
 * One message's text: a string as it came, a binary message inflated. Null for what is neither (a
 * binary message where nothing inflates, which a daemon sends only after the offer).
 */
export function frameText(data: unknown): string | null {
  if (typeof data === "string") return data;
  const inflate = platform().inflateRaw;
  if (!inflate) return null;
  const bytes = data instanceof Uint8Array ? data : data instanceof ArrayBuffer ? new Uint8Array(data) : ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : null;
  if (!bytes) return null;
  return decoder.decode(inflate(bytes));
}
