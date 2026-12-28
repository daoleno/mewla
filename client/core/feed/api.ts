import { bodyPurpose, signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";
import { readFeed, type Feed } from "./feed";

/** The person's feed on their computer (daemon/server/feed.go). */
const POST = bodyPurpose("mewla-feed:post:POST:/feed");

/** The feed; it throws while the computer runs a Mewla without one. */
export const getFeed = async (server: StoredServer): Promise<Feed> => readFeed(await signedJSON<Record<string, unknown>>(server, "GET", "/feed", "mewla-feed:get:GET:/feed"));

export type FeedAction =
  | { action: "set"; enabled: boolean }
  | { action: "again" }
  | { action: "more"; round: string }
  | { action: "seen"; round: string }
  | { action: "card"; card: string; did: "open" | "save" | "unsave" | "less" | "more" }
  | { action: "say"; text: string }
  | { action: "unsay"; at: string };

/** One thing the person did; the feed as it then is. */
export async function actOnFeed(server: StoredServer, action: FeedAction): Promise<Feed> {
  const answer = await signedJSON<Record<string, unknown>>(server, "POST", "/feed", POST, { body: action });
  if (answer?.ok !== true) throw new Error(typeof answer?.error === "string" && answer.error ? answer.error : "That didn't finish");
  return readFeed(answer);
}
