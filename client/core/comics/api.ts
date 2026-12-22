import { bodyPurpose, signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";

/** The computer's comics (daemon/server/comics.go). */
const POST = bodyPurpose("mewla-comics:post:POST:/comics");

/** The Labs switch; it throws while the computer runs a Mewla without comics. */
export async function getComicsSwitch(server: StoredServer): Promise<boolean> {
  const answer = await signedJSON<{ enabled?: unknown }>(server, "GET", "/comics", "mewla-comics:get:GET:/comics");
  return answer?.enabled === true;
}

export type ComicsSwitch = { enabled: boolean; ready: boolean };

async function act(server: StoredServer, body: Record<string, unknown>, timeoutMs?: number): Promise<Record<string, unknown>> {
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/comics", POST, { body, ...(timeoutMs ? { timeoutMs } : {}) });
  if (answer?.ok !== true) throw new Error(typeof answer?.error === "string" && answer.error ? answer.error : "That didn't finish");
  return answer;
}

/** Turns comics on (starring `pet`) or off. `ready`: a connected Onlora account can draw them. */
export async function setComicsSwitch(server: StoredServer, enabled: boolean, pet: string): Promise<ComicsSwitch> {
  const answer = await act(server, { action: "set", enabled, pet }, 60_000);
  return { enabled: answer.enabled === true, ready: answer.ready === true };
}

export async function checkComics(server: StoredServer): Promise<ComicsSwitch> {
  const answer = await act(server, { action: "check" }, 60_000);
  return { enabled: answer.enabled === true, ready: answer.ready === true };
}

/** What a comic is made of: a message's words, a picture on the computer, or both. */
export type ComicSource = { text?: string; picture?: string };

export const makeComic = (server: StoredServer, source: ComicSource, pet: string) => act(server, { action: "make", ...source, pet });
export const nextComic = (server: StoredServer, id: string) => act(server, { action: "next", id });
export const changeComic = (server: StoredServer, id: string, take: number, text: string) => act(server, { action: "change", id, take, text });
export const undoComic = (server: StoredServer, id: string, take: number) => act(server, { action: "undo", id, take });
export const againComic = (server: StoredServer, id: string, take: number) => act(server, { action: "again", id, take });
/** Keeps it as a Friends draft on the computer; only the person posts it. */
export const draftComic = (server: StoredServer, id: string, take: number, mark: boolean) => act(server, { action: "friends", id, take, mark }, 60_000);
