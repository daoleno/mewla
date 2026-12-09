/**
 * Where an agent's screen stands on a wide window (client/DESIGN.md "The wide layout", Screen beside the page), so it
 * covers nothing and the person can give it more or less room (owner 12-09: a preview and Screen open together left
 * the preview a 272-point column and the screen a small box over empty space).
 *
 * - A preview open (beside Brain's thread, or the page itself): the screen stands below the preview, as wide as it,
 *   so the preview keeps the width it reads at and the screen is landscape, the shape a desktop page lays out for.
 * - Otherwise a strip at the right of the right pane, full height, beside a page of at least 480.
 * - Neither on a window that is not wide, or with no room for the strip: the screen floats in a corner, as on a phone.
 *
 * A handle sits between the screen and what it stands beside: dragged, or stepped with the arrow keys, it moves the
 * line, and the width or share is kept on this device. Pure, so the shell, the window and the tests agree.
 */
import { DOCK, screenDockWidth } from "./float";

export const SCREEN_SLOT = {
  /** The handle between the screen and the page or preview. */
  handle: 8,
  /** The least a page keeps beside the strip: Brain's thread's column. */
  pageMin: 480,
  /** The strip's least width, its gaps included. */
  stripMin: DOCK.min + 2 * DOCK.gap,
  /** Below a preview: the screen's least height, and the least the preview keeps above it. */
  belowMin: 200,
  previewMin: 240,
  /** The share of the column's height the screen takes below a preview, until the person moves the line. */
  share: 0.5,
  /** A step of the handle with an arrow key. */
  step: 16,
} as const;

/** Where the strip's width and the share below a preview are kept on this device. */
export const SCREEN_WIDTH_KEY = "mewla.wide.screenWidth";
export const SCREEN_SHARE_KEY = "mewla.wide.screenShare";

/** The screen's place: a strip of `width` at the right of the right pane, or `height` below the preview. */
export type ScreenSlot = { kind: "strip"; width: number } | { kind: "below"; height: number };

export interface ScreenSlotInput {
  /** The wide layout (a left pane beside the stack). */
  wide: boolean;
  /** A screen is up. */
  shown: boolean;
  /** A preview is the page the person sees: beside Brain's thread, or on the stack. */
  preview: boolean;
  /** The right pane's width and height. */
  pane: number;
  height: number;
  /** The strip's width the person chose, or null: the default. */
  width: number | null;
  /** The share of the height below a preview. */
  share: number;
}

/** The screen's slot on this window, or null: it floats. */
export function screenSlot(input: ScreenSlotInput): ScreenSlot | null {
  if (!input.wide || !input.shown || !(input.pane > 0)) return null;
  if (input.preview) {
    const height = belowHeight(input.height, input.share);
    return height > 0 ? { kind: "below", height } : null;
  }
  const width = stripWidth(input.pane, input.width);
  return width > 0 ? { kind: "strip", width } : null;
}

/** The most the strip may take: what leaves the page its 480 beside the handle. */
export function stripMost(pane: number): number {
  return Math.max(0, pane - SCREEN_SLOT.handle - SCREEN_SLOT.pageMin);
}

/**
 * The strip's width in a right pane of `pane`: the one chosen, held between its least and what leaves the page 480;
 * else the default (a thread's 760 column kept, the strip up to 480 with its gaps; at least its least while the page
 * keeps 480, so a 1280 Mac window has the strip too). 0 where no strip fits: the screen floats.
 */
export function stripWidth(pane: number, chosen: number | null): number {
  const most = stripMost(pane);
  if (most < SCREEN_SLOT.stripMin) return 0;
  const width = chosen == null || !Number.isFinite(chosen) ? Math.max(SCREEN_SLOT.stripMin, screenDockWidth(pane)) : chosen;
  return Math.round(Math.min(most, Math.max(SCREEN_SLOT.stripMin, width)));
}

/** A strip width kept or dragged to, as a number, or null (nothing kept: the default). */
export function storedWidth(raw: string | null | undefined): number | null {
  const value = raw == null || raw.trim() === "" ? NaN : Number(raw);
  return Number.isFinite(value) && value > 0 ? Math.round(value) : null;
}

/** The screen's height below a preview in a column `height` tall: the share, the screen and the preview each kept to their least. */
export function belowHeight(height: number, share: number): number {
  const most = height - SCREEN_SLOT.handle - SCREEN_SLOT.previewMin;
  if (most < SCREEN_SLOT.belowMin) return 0;
  return Math.round(Math.min(most, Math.max(SCREEN_SLOT.belowMin, height * clampScreenShare(share))));
}

/** A share kept or dragged to: between 10 % and 90 %; the default when it is not a number. */
export function clampScreenShare(share: number): number {
  if (!Number.isFinite(share)) return SCREEN_SLOT.share;
  return Math.min(0.9, Math.max(0.1, share));
}

/** The share a kept value gives: the default when nothing (or nothing numeric) was kept. */
export function storedScreenShare(raw: string | null | undefined): number {
  return clampScreenShare(raw == null || raw.trim() === "" ? NaN : Number(raw));
}

/** The share a screen `screen` points tall makes of a column `height` tall, held to the heights the slot allows. */
export function screenShareOf(height: number, screen: number): number {
  if (!(height > 0)) return SCREEN_SLOT.share;
  const most = Math.max(SCREEN_SLOT.belowMin, height - SCREEN_SLOT.handle - SCREEN_SLOT.previewMin);
  const held = Math.min(most, Math.max(SCREEN_SLOT.belowMin, screen));
  return clampScreenShare(Math.round((held / height) * 1000) / 1000);
}

/** The rectangle the screen's window takes in its slot (`gap` from each side), in the slot's own coordinates. */
export interface SlotFrame {
  x: number;
  y: number;
  width: number;
  height: number;
}

/**
 * The window in a slot of `slot` (width x height): a screen that is laid out for its view (an agent's display) fills
 * it; one of a fixed shape (the Mac's own screen, a phone) is as large as the slot holds at that shape, at the top,
 * centred across.
 */
export function slotFrame(slot: { width: number; height: number }, gap: number, fills: boolean, ratio: number): SlotFrame {
  const room = { width: Math.max(0, slot.width - 2 * gap), height: Math.max(0, slot.height - 2 * gap) };
  if (fills || !(ratio > 0)) return { x: gap, y: gap, ...room };
  const width = Math.min(room.width, room.height * ratio);
  return { x: gap + (room.width - width) / 2, y: gap, width, height: width / ratio };
}
