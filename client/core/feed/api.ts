import { answerError, bodyPurpose, signedFetch, signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";
import { readFeed, type Feed, type FeedHourName } from "./feed";

/** The person's feed on their computer (daemon/server/feed.go). */
const POST = bodyPurpose("mewla-feed:post:POST:/feed");

/** The feed; null when the computer runs a Mewla without one: it answers 404, or its web app answers with HTML. It throws when the computer is not reached. */
export async function getFeed(server: StoredServer): Promise<Feed | null> {
  const response = await signedFetch(server, "GET", "/feed", "mewla-feed:get:GET:/feed");
  if (response.status === 404 || (response.ok && !(response.headers.get("content-type") ?? "").includes("application/json"))) return null;
  if (!response.ok) throw await answerError(server, response);
  return readFeed((await response.json()) as Record<string, unknown>);
}

export type FeedAction =
  | { action: "set"; enabled: boolean }
  | { action: "hour"; hour: FeedHourName; enabled: boolean }
  | { action: "again" }
  | { action: "seen"; round: string }
  /** Cards that were before the person long enough to be read. */
  | { action: "read"; cards: string[] }
  | { action: "card"; card: string; did: "open" | "save" | "unsave" | "less" | "more" }
  /** `at`: the wish these words stand for from now on. */
  | { action: "say"; text: string; at?: string }
  | { action: "unsay"; at: string };

/** One thing the person did; the feed as it then is, or null when the computer only took it (a round seen, cards read, a card tapped). */
export async function actOnFeed(server: StoredServer, action: FeedAction): Promise<Feed | null> {
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/feed", POST, { body: action });
  if (answer?.ok !== true) throw new Error(typeof answer?.error === "string" && answer.error ? answer.error : "That didn't finish");
  return "rounds" in answer ? readFeed(answer) : null;
}
