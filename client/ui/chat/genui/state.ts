import { effect, signal, Storage, untracked } from "nsh";
import { buildCard, getCardsSwitch, setCardsSwitch, type BuiltCard } from "../../../core/genui/api";
import { failureText } from "../../../core/more/daemon";
import { connected, daemon } from "../../more/daemon";

/**
 * UI cards on the current computer: its Labs switch (Settings → Labs → Interactive cards; the computer holds it, so
 * its agents are told of cards only while it is on), the cards it built (by source, for this run of the app), and each
 * card's state on this device. A switch of computer drops what was known of the last one.
 */
export interface CardsSwitchState {
  /** null until the computer answered, and while it runs a Mewla without cards (the row stays hidden). */
  enabled: boolean | null;
  busy: boolean;
  error: string;
}

const EMPTY: CardsSwitchState = { enabled: null, busy: false, error: "" };
export const cardsSwitch = signal<CardsSwitchState>(EMPTY);
let owner = "";

export const cardsOn = () => cardsSwitch().enabled === true;

export function readCardsSwitch(): void {
  const server = daemon()?.server;
  if (!server) return;
  void getCardsSwitch(server)
    .then((enabled) => daemon()?.server.id === server.id && cardsSwitch.set({ enabled, busy: false, error: "" }))
    // Not reached now (a computer still starting, a link that dropped): what was known stays, and the next connect asks.
    .catch(() => {});
}

export function chooseCards(on: boolean): void {
  const server = daemon()?.server;
  if (!server || cardsSwitch().busy) return;
  cardsSwitch.set({ ...cardsSwitch(), busy: true, error: "" });
  void setCardsSwitch(server, on)
    .then((enabled) => daemon()?.server.id === server.id && cardsSwitch.set({ enabled, busy: false, error: "" }))
    .catch((failure) => daemon()?.server.id === server.id && cardsSwitch.set({ ...cardsSwitch(), busy: false, error: failureText(failure, "That didn't finish") }));
}

/**
 * The switch of whichever computer is current, read again after every switch of computer and each time its connection
 * comes up (a read made while the computer was still starting fails), for as long as the caller's scope lives: the
 * app's (its chats draw cards by it) and Settings' (read again each time it opens).
 */
export function followCardsSwitch(): void {
  effect(() => {
    const id = daemon()?.server.id ?? "";
    const up = connected();
    untracked(() => {
      if (id !== owner) {
        owner = id;
        cardsSwitch.set(EMPTY);
        built.clear();
      }
      if (up) readCardsSwitch();
    });
  });
}

// The cards this run built, by source: a row drawn again (a recycled cell, a thread opened again) does not ask again.
const built = new Map<string, Promise<BuiltCard>>();

export function builtCard(source: string): Promise<BuiltCard> {
  const server = daemon()?.server;
  if (!server) return Promise.reject(new Error("No current server"));
  const key = source.trim();
  let card = built.get(key);
  if (!card) {
    card = buildCard(server, key);
    built.set(key, card);
    // A failure to reach the computer is asked again next time; a card it refused stays refused.
    card.catch(() => built.delete(key));
  }
  return card;
}

/** The heights cards had this run, so a row drawn again opens at its card's height rather than growing into it. */
export const cardHeights = new Map<string, number>();

const stateKey = (card: string) => `mewla:card-state:${card}`;

export async function readCardState(card: string): Promise<Record<string, unknown>> {
  try {
    const raw = await Storage.getItem(stateKey(card));
    const parsed = raw ? (JSON.parse(raw) as unknown) : null;
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};
  } catch {
    return {};
  }
}

export function keepCardState(card: string, state: Record<string, unknown> | undefined): void {
  if (!state || typeof state !== "object") return;
  const text = JSON.stringify(state);
  // A card's state is the card's notes, not its data: a few KB at most.
  if (text.length > 16 << 10) return;
  void Storage.setItem(stateKey(card), text).catch(() => {});
}
