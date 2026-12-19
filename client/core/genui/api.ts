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

/** A card the computer built: the bundle the app runs, or why it could not, in the words its agent fixes it by. */
export type BuiltCard =
  | { ok: true; bundle: string; digest: string; title: string }
  | { ok: false; kind: "compile" | "refused"; error: string; title: string };

export async function buildCard(server: StoredServer, source: string): Promise<BuiltCard> {
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/genui", bodyPurpose("mewla-genui:post:POST:/genui"), { body: { action: "build", source } });
  const title = typeof answer?.title === "string" ? answer.title : "";
  if (answer?.ok === true && typeof answer.bundle === "string") return { ok: true, bundle: answer.bundle, digest: String(answer.digest ?? ""), title };
  return { ok: false, kind: answer?.kind === "refused" ? "refused" : "compile", error: typeof answer?.error === "string" ? answer.error : "the card was not built", title };
}
