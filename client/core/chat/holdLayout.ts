/**
 * Where a held piece, its row of emoji and its menu stand (owner 12-28): the emoji over the piece, the menu under it,
 * near the finger, all of it on screen and none of it over the piece. A piece too tall for that is held to the room
 * there is, showing the lines around the finger. Points in the window.
 */
export interface Box { x: number; y: number; width: number; height: number }

export interface HoldPlaceInput {
  window: { width: number; height: number };
  /** What the system and the keyboard take at the top and the bottom. */
  top: number;
  bottom: number;
  piece: Box;
  press: { x: number; y: number };
  /** The person's own message hangs at the right; everything else at the left. */
  side: "start" | "end";
  rows: number;
}

export interface HoldPlace {
  /** The lifted piece's window, and how far into the piece it starts (0 unless the piece is cut). */
  piece: Box;
  offset: number;
  cut: { above: boolean; below: boolean };
  emoji: Box;
  menu: Box;
}

export const HOLD = { margin: 12, gap: 10, pad: 12, emojiHeight: 52, cell: 44, cells: 7, menuWidth: 224, row: 46, menuPad: 6 } as const;

const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value));

export const menuHeight = (rows: number) => rows * HOLD.row + 2 * HOLD.menuPad;

export function placeHold(input: HoldPlaceInput): HoldPlace {
  const { window, piece, press, side, rows } = input;
  const left = HOLD.margin;
  const right = window.width - HOLD.margin;
  const top = input.top + 8;
  const bottom = window.height - input.bottom - 8;
  const menuH = menuHeight(rows);
  const over = HOLD.emojiHeight + HOLD.gap;
  const under = menuH + HOLD.gap;
  const room = Math.max(HOLD.row, bottom - top - over - under);
  const height = Math.min(piece.height, room);
  const offset = height < piece.height ? clamp(press.y - piece.y - height / 2, 0, piece.height - height) : 0;
  const y = clamp(piece.y + offset, top + over, Math.max(top + over, bottom - under - height));
  // Seven cells of 44 need 320; a narrow screen gives each a little less.
  const emojiWidth = Math.min(HOLD.cells * HOLD.cell + 12, right - left);
  const emojiX = side === "end" ? clamp(piece.x + piece.width - emojiWidth, left, right - emojiWidth) : clamp(piece.x, left, right - emojiWidth);
  // On the piece's own edge, the one nearer the finger: a menu centred on the finger stood on no line at all.
  const atEnd = side === "end" || press.x > piece.x + piece.width * 0.62;
  const menuX = atEnd ? piece.x + piece.width - HOLD.menuWidth : piece.x;
  return {
    piece: { x: piece.x, y, width: piece.width, height },
    offset,
    cut: { above: offset > 0.5, below: offset + height < piece.height - 0.5 },
    emoji: { x: emojiX, y: y - over, width: emojiWidth, height: HOLD.emojiHeight },
    menu: { x: clamp(menuX, left, right - HOLD.menuWidth), y: y + height + HOLD.gap, width: HOLD.menuWidth, height: menuH },
  };
}

/** At the pointer it is a mouse's menu: the same rows, closer together. */
export const POINTER = { emojiHeight: 44, cell: 38, menuWidth: 200, row: 34 } as const;

/** A right click: the same emoji and menu as one block at the pointer, turned up or left where the window ends. */
export function placeAtPointer(input: { window: { width: number; height: number }; at: { x: number; y: number }; rows: number; /** Only the menu: words selected, or a computer that keeps no emoji. */ bare?: boolean }): { emoji: Box; menu: Box } {
  const width = HOLD.cells * POINTER.cell + 12;
  const menu = input.rows * POINTER.row + 2 * HOLD.menuPad;
  const over = input.bare ? 0 : POINTER.emojiHeight + 6;
  const total = over + menu;
  const x = clamp(input.at.x, 8, Math.max(8, input.window.width - 8 - width));
  const y = input.at.y + total + 8 <= input.window.height ? input.at.y : clamp(input.at.y - total, 8, Math.max(8, input.window.height - 8 - total));
  return { emoji: { x, y, width, height: POINTER.emojiHeight }, menu: { x, y: y + over, width: POINTER.menuWidth, height: menu } };
}

/**
 * All the emoji, opened from the row: up from it, off the piece; with no room there, down from where the menu stood; else
 * (a short window) wherever it fits whole.
 */
export function placeMore(place: Pick<HoldPlace, "emoji" | "menu">, room: { top: number; bottom: number }, height: number): { box: Box; from: "above" | "below" } {
  const { emoji, menu } = place;
  const up = emoji.y + emoji.height - height;
  if (up >= room.top) return { box: { ...emoji, y: up, height }, from: "above" };
  const y = clamp(menu.y, room.top, Math.max(room.top, room.bottom - height));
  return { box: { ...emoji, y, height }, from: "below" };
}

/** What the finger is on while it slides from the hold: a cell of the row (0 to 6, the last is "+") or a line of the menu. */
export function holdItemAt(place: Pick<HoldPlace, "emoji" | "menu">, rows: number, at: { x: number; y: number }): { emoji: number } | { row: number } | null {
  const { emoji, menu } = place;
  // The row reaches a little past itself: the finger hides what it is on.
  if (at.y >= emoji.y - 24 && at.y <= emoji.y + emoji.height + 4 && at.x >= emoji.x && at.x <= emoji.x + emoji.width) {
    return { emoji: clamp(Math.floor(((at.x - emoji.x - 6) / (emoji.width - 12)) * HOLD.cells), 0, HOLD.cells - 1) };
  }
  if (at.x >= menu.x && at.x <= menu.x + menu.width && at.y >= menu.y + HOLD.menuPad && at.y < menu.y + menu.height - HOLD.menuPad) {
    return { row: clamp(Math.floor((at.y - menu.y - HOLD.menuPad) / HOLD.row), 0, rows - 1) };
  }
  return null;
}

/** The box a point is on, else the one nearest it, a line above or below counting before one beside; -1 for no box. */
export function nearestBox(boxes: readonly (Box | null)[], at: { x: number; y: number }): number {
  let found = -1;
  let best: [number, number] = [Infinity, Infinity];
  boxes.forEach((box, index) => {
    if (!box || !box.width || !box.height) return;
    const off: [number, number] = [Math.max(box.y - at.y, at.y - box.y - box.height, 0), Math.max(box.x - at.x, at.x - box.x - box.width, 0)];
    if (off[0] < best[0] || (off[0] === best[0] && off[1] < best[1])) {
      found = index;
      best = off;
    }
  });
  return found;
}
