// A clipboard on the Screen view's "input" data channel, both ways: Mewla's own client message 248, beside the RFB
// messages (daemon/screencast/clipboard.go is the other end). It goes peer to peer, encrypted end to end, and in order
// with the keys, so the paste key that follows finds what was sent. Each piece is
//
//   248, flags (1: the first piece, 2: the last), kind, 0, length (uint32, big-endian), bytes
//
// Kind 0, with no bytes, is a viewer saying it takes the computer's clipboard. A viewer sends any of it only when the
// computer's offer says `clipboard`.

export const CLIPBOARD_MESSAGE = 248;
const FIRST = 1;
const LAST = 2;
const HELLO = 0;
const TEXT = 1;
const PNG = 2;
const HEAD = 8;
/** Every WebRTC stack takes a message this long. */
const PIECE = 16 * 1024;
/** The most one clipboard holds (a full-screen picture of a big display is about half of it). */
export const CLIPBOARD_MAX = 16 * 1024 * 1024;

export type ClipboardContent = { text: string } | { png: Uint8Array };

function piece(flags: number, kind: number, bytes: Uint8Array): Uint8Array {
  const out = new Uint8Array(HEAD + bytes.length);
  out[0] = CLIPBOARD_MESSAGE;
  out[1] = flags;
  out[2] = kind;
  new DataView(out.buffer).setUint32(4, bytes.length);
  out.set(bytes, HEAD);
  return out;
}

/** The viewer takes the computer's clipboard. */
export function clipboardHello(): Uint8Array {
  return piece(FIRST | LAST, HELLO, new Uint8Array(0));
}

/** One clipboard as messages, or none when it holds more than a clipboard may. */
export function clipboardPieces(content: ClipboardContent): Uint8Array[] {
  const [kind, bytes] = "text" in content ? [TEXT, new TextEncoder().encode(content.text)] : [PNG, content.png];
  if (!bytes.length || bytes.length > CLIPBOARD_MAX) return [];
  const out: Uint8Array[] = [];
  for (let at = 0; at < bytes.length; at += PIECE) {
    const end = Math.min(bytes.length, at + PIECE);
    out.push(piece((at === 0 ? FIRST : 0) | (end === bytes.length ? LAST : 0), kind, bytes.subarray(at, end)));
  }
  return out;
}

/** Puts the computer's pieces together. */
export class ClipboardReader {
  private kind = 0;
  private parts: Uint8Array[] = [];
  private size = 0;

  /** One message; the clipboard once its last piece is here. */
  take(message: Uint8Array): ClipboardContent | null {
    if (message.length < HEAD || message[0] !== CLIPBOARD_MESSAGE) return null;
    const length = new DataView(message.buffer, message.byteOffset, message.byteLength).getUint32(4);
    if (length !== message.length - HEAD) return this.drop();
    if (message[1] & FIRST) {
      this.drop();
      this.kind = message[2];
    } else if (!this.parts.length || message[2] !== this.kind) return this.drop();
    this.size += length;
    if (this.size > CLIPBOARD_MAX) return this.drop();
    this.parts.push(message.slice(HEAD));
    if (!(message[1] & LAST)) return null;
    const bytes = new Uint8Array(this.size);
    let at = 0;
    for (const part of this.parts) {
      bytes.set(part, at);
      at += part.length;
    }
    const kind = this.kind;
    this.drop();
    if (!bytes.length) return null;
    return kind === TEXT ? { text: new TextDecoder().decode(bytes) } : kind === PNG ? { png: bytes } : null;
  }

  private drop(): null {
    this.kind = 0;
    this.parts = [];
    this.size = 0;
    return null;
  }
}
