import { bodyPurpose, signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";

/** The computer's comics (daemon/server/comics.go). */
const POST = bodyPurpose("mewla-comics:post:POST:/comics");

/** The switch, and what is left for the person to do about it (empty: nothing). */
export type ComicsSwitch = { enabled: boolean; say: string };

const switchOf = (answer: Record<string, unknown> | null | undefined): ComicsSwitch => ({ enabled: answer?.enabled === true, say: typeof answer?.say === "string" ? answer.say : "" });

/** The Labs switch and the pet a comic Brain is asked for stars; it throws while the computer runs a Mewla without comics. */
export async function getComicsSwitch(server: StoredServer): Promise<ComicsSwitch & { pet: string }> {
  const answer = await signedJSON<Record<string, unknown>>(server, "GET", "/comics", "mewla-comics:get:GET:/comics");
  return { ...switchOf(answer), pet: typeof answer?.pet === "string" ? answer.pet : "" };
}

async function act(server: StoredServer, body: Record<string, unknown>, timeoutMs?: number): Promise<Record<string, unknown>> {
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/comics", POST, { body, ...(timeoutMs ? { timeoutMs } : {}) });
  if (answer?.ok !== true) throw new Error(typeof answer?.error === "string" && answer.error ? answer.error : "That didn't finish");
  return answer;
}

/** Turns comics on (starring `pet`) or off. */
export const setComicsSwitch = async (server: StoredServer, enabled: boolean, pet: string): Promise<ComicsSwitch> => switchOf(await act(server, { action: "set", enabled, pet }, 60_000));
/** Has the computer see to its Onlora accounts again: one connected since, or one that did not answer. */
export const checkComics = async (server: StoredServer): Promise<ComicsSwitch> => switchOf(await act(server, { action: "check" }, 60_000));
export const setComicsPet = (server: StoredServer, pet: string) => act(server, { action: "pet", pet });

/** What a comic is made of: a message's words, a picture on the computer, or both. */
export type ComicSource = { text?: string; picture?: string };

export const makeComic = (server: StoredServer, source: ComicSource, pet: string) => act(server, { action: "make", ...source, pet });
export const nextComic = (server: StoredServer, id: string) => act(server, { action: "next", id });
export const changeComic = (server: StoredServer, id: string, take: number, text: string) => act(server, { action: "change", id, take, text });
export const undoComic = (server: StoredServer, id: string, take: number) => act(server, { action: "undo", id, take });
export const againComic = (server: StoredServer, id: string, take: number) => act(server, { action: "again", id, take });
/** Forgets a comic, the moment it was made of and its pictures; its row leaves the thread. */
export const deleteComic = (server: StoredServer, id: string) => act(server, { action: "delete", id });
/** Keeps it as a Friends draft on the computer; only the person posts it. */
export const draftComic = (server: StoredServer, id: string, take: number, mark: boolean) => act(server, { action: "friends", id, take, mark }, 60_000);
