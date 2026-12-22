import { effect, signal, untracked } from "nsh";
import { againComic, changeComic, checkComics, deleteComic, draftComic, getComicsSwitch, makeComic, nextComic, setComicsPet, setComicsSwitch, undoComic, type ComicSource } from "../../../core/comics/api";
import type { Comic } from "../../../core/comics/comic";
import { failureText } from "../../../core/more/daemon";
import type { StoredServer } from "../../../core/storedServerContract";
import { connected, daemon } from "../../more/daemon";
import { pet } from "../../pets/pets";
import { showAlert } from "../../shell/alert";

/**
 * Comics on the current computer: its Labs switch (Settings › Labs › Comics), what a comic in the thread can be asked
 * for, and the one whose line is being changed in the composer. A switch of computer drops all of it.
 */
export interface ComicsSwitchState {
  /** null until the computer answered, and while it runs a Mewla without comics (the row stays hidden). */
  enabled: boolean | null;
  /** What is left for the person to do: on, what keeps a comic from being drawn; off, what could not be taken back. */
  say: string;
  /** The pet the computer knows, which a comic Brain is asked for stars. */
  pet: string;
  busy: boolean;
  error: string;
}

const EMPTY: ComicsSwitchState = { enabled: null, say: "", pet: "", busy: false, error: "" };
export const comicsSwitch = signal<ComicsSwitchState>(EMPTY);
export const comicsOn = () => comicsSwitch().enabled === true;

/** The comic whose words the composer changes with the next message. */
export const changingComic = signal<{ comic: Comic; take: number } | null>(null);
/** The comic the share sheet is open for. */
export const sharingComic = signal<{ comic: Comic; take: number } | null>(null);
/** What a comic could not do, said over the composer. */
export const comicNotice = signal("");

const here = (server: StoredServer) => daemon()?.server.id === server.id;

let owner = "";
/** Follows the current computer's switch for as long as the caller's scope lives. */
export function followComicsSwitch(): void {
  effect(() => {
    const id = daemon()?.server.id ?? "";
    const up = connected();
    untracked(() => {
      if (id !== owner) {
        owner = id;
        comicsSwitch.set(EMPTY);
        changingComic.set(null);
        sharingComic.set(null);
        seenSince.clear();
      }
      const server = daemon()?.server;
      if (!up || !server) return;
      void getComicsSwitch(server)
        .then((answer) => here(server) && comicsSwitch.set({ ...untracked(comicsSwitch), ...answer }))
        // Not reached now: what was known stays, and the next connect asks.
        .catch(() => {});
    });
  });
}

/** Tells the computer the pet the person has now, chosen here or on the phone last used: Brain's next comic stars it. */
export function followComicsPet(): void {
  effect(() => {
    const mine = pet().id;
    const known = comicsSwitch().pet;
    if (!comicsOn() || !known || known === mine || !connected()) return;
    untracked(() => {
      const server = daemon()?.server;
      if (server) void setComicsPet(server, mine).then(() => here(server) && comicsSwitch.set({ ...untracked(comicsSwitch), pet: mine }), () => {});
    });
  });
}

/** Comics are on, or going off left something behind: Settings asks how it stands. */
export const comicsToCheck = () => comicsOn() || comicsSwitch().say !== "";

/** Has the computer look again; asked while Settings is in front. */
export function checkComicsReady(): void {
  const server = daemon()?.server;
  if (!server || !untracked(comicsToCheck) || untracked(comicsSwitch).busy) return;
  void checkComics(server).then((answer) => here(server) && comicsSwitch.set({ ...untracked(comicsSwitch), ...answer }), () => {});
}

export function chooseComics(on: boolean): void {
  const server = daemon()?.server;
  if (!server || comicsSwitch().busy) return;
  comicsSwitch.set({ ...comicsSwitch(), busy: true, error: "" });
  const star = untracked(pet).id;
  void setComicsSwitch(server, on, star)
    .then((answer) => here(server) && comicsSwitch.set({ ...answer, pet: star, busy: false, error: "" }))
    .catch((failure) => here(server) && comicsSwitch.set({ ...comicsSwitch(), busy: false, error: failureText(failure, "That didn't finish") }));
}

async function ask(run: (server: StoredServer) => Promise<unknown>): Promise<boolean> {
  const server = daemon()?.server;
  if (!server) return false;
  try {
    await run(server);
    return true;
  } catch (failure) {
    if (here(server)) comicNotice.set(failureText(failure, "That didn't finish"));
    return false;
  }
}

/** Starts a comic; the row comes with the thread's next change. */
export const startComic = (source: ComicSource) => ask((server) => makeComic(server, source, untracked(pet).id));
export const askNext = (comic: Comic) => ask((server) => nextComic(server, comic.id));
export const askChange = (comic: Comic, take: number, words: string) => ask((server) => changeComic(server, comic.id, take, words));
export const askUndo = (comic: Comic, take: number) => ask((server) => undoComic(server, comic.id, take));
export const askAgain = (comic: Comic, take: number) => ask((server) => againComic(server, comic.id, take));
export const askDraft = (comic: Comic, take: number, mark: boolean) => ask((server) => draftComic(server, comic.id, take, mark));

/** Forgets a comic after asking: its moment and its pictures go too. True when it is gone. */
export async function askDelete(comic: Comic): Promise<boolean> {
  const answer = await showAlert({
    title: "Delete this comic?",
    description: "Its pictures and the copy of the moment kept with it go too.",
    actions: [{ id: "cancel", label: "Cancel", role: "cancel" }, { id: "go", label: "Delete", role: "destructive" }],
  });
  if (answer.action !== "go" || !(await ask((server) => deleteComic(server, comic.id)))) return false;
  if (untracked(changingComic)?.comic.id === comic.id) changingComic.set(null);
  return true;
}

/** When this app first saw a comic's page in a state, so its drawing goes on where it was when its row comes back. */
const seenSince = new Map<string, number>();

export function sinceSeen(key: string): number {
  let at = seenSince.get(key);
  if (at === undefined) {
    if (seenSince.size > 200) seenSince.delete(seenSince.keys().next().value!);
    seenSince.set(key, (at = Date.now()));
  }
  return (Date.now() - at) / 1000;
}
