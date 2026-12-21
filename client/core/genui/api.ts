import { bodyPurpose, signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";

/** The computer's Labs switch for UI cards (daemon/server/genui.go): null while it runs a Mewla without cards. */
export async function getCardsSwitch(server: StoredServer): Promise<boolean> {
  const answer = await signedJSON<{ enabled?: unknown }>(server, "GET", "/genui", "mewla-genui:get:GET:/genui");
  return answer?.enabled === true;
}

export async function setCardsSwitch(server: StoredServer, enabled: boolean): Promise<boolean> {
  const answer = await signedJSON<{ enabled?: unknown }>(server, "POST", "/genui", bodyPurpose("mewla-genui:post:POST:/genui"), { body: { action: "set", enabled } });
  return answer?.enabled === true;
}

/** A card the computer built: the bundle the app runs, or why it could not, in the words its agent fixes it by. `answer`:
 * a card in the answer format, drawn in the reply's flow rather than on a card of its own. */
export type BuiltCard =
  | { ok: true; bundle: string; digest: string; title: string; answer: boolean }
  | { ok: false; kind: "compile" | "refused"; error: string; title: string };

// The head every card's bundle starts with (theme and frame), by computer: a streaming card sends a version a few
// times a second, and each needs only its own code.
const heads = new Map<string, { digest: string; head: string }>();

/** Builds a card's source; `partial` while its block is still being written (what came so far, open markup closed). */
export async function buildCard(server: StoredServer, source: string, partial = false): Promise<BuiltCard> {
  const held = heads.get(server.id);
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/genui", bodyPurpose("mewla-genui:post:POST:/genui"), {
    body: { action: "build", source, ...(partial ? { partial: true } : {}), head: held?.digest ?? "none" },
  });
  const title = typeof answer?.title === "string" ? answer.title : "";
  if (answer?.ok === true) {
    let bundle = typeof answer.bundle === "string" ? answer.bundle : "";
    if (!bundle && typeof answer.code === "string") {
      if (typeof answer.head === "string" && typeof answer.head_digest === "string") heads.set(server.id, { digest: answer.head_digest, head: answer.head });
      const head = heads.get(server.id);
      // A computer that answers with code but no head this app holds: a Mewla that changed under it; ask whole.
      if (!head || head.digest !== answer.head_digest) {
        heads.delete(server.id);
        return buildCard(server, source, partial);
      }
      bundle = head.head + answer.code;
    }
    if (bundle) return { ok: true, bundle, digest: String(answer.digest ?? ""), title, answer: answer.answer === true };
  }
  return { ok: false, kind: answer?.kind === "refused" ? "refused" : "compile", error: typeof answer?.error === "string" ? answer.error : "the card was not built", title };
}

/** A picture the computer found for a card's words (daemon server/genui_images.go): `src` a data URI, or "none". */
export interface CardPicture {
  src: string;
  credit?: string;
}

export async function cardPicture(server: StoredServer, query: string): Promise<CardPicture | null> {
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/genui", bodyPurpose("mewla-genui:post:POST:/genui"), { body: { action: "image", query } });
  if (answer?.ok !== true || typeof answer.src !== "string") return null;
  return { src: answer.src, ...(typeof answer.credit === "string" && answer.credit ? { credit: answer.credit } : {}) };
}

/** The key a card's picture goes by: its words, lower case, single spaced (the frame looks it up so). */
export const pictureKey = (query: string) => query.trim().toLowerCase().split(/\s+/).join(" ");

/** What a browser, which runs no card engine, shows of an answer (daemon/genui answer.go `Pieces`). */
export type CardPiece = { kind: "prose"; text: string } | { kind: "html"; html: string; height: number } | { kind: "part" };

export async function cardPieces(server: StoredServer, source: string): Promise<CardPiece[] | null> {
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/genui", bodyPurpose("mewla-genui:post:POST:/genui"), { body: { action: "pieces", source } });
  return answer?.ok === true && Array.isArray(answer.pieces) ? (answer.pieces as CardPiece[]) : null;
}
