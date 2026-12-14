import { signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";

/**
 * What a grant request card asks of its computer: Not now. Its other button, Open Permissions, is the app's own
 * (Settings › Permissions at that grant), and the card seals when the computer reads the grant in effect.
 */
export type GrantRequestAction = "not_now";

/** The card's button, on the computer that asked (this Mac's daemon): its answer is the card's new state, which the thread also pushes. */
export function grantRequestAction(server: StoredServer, id: string, action: GrantRequestAction): Promise<unknown> {
  return signedJSON(server, "POST", "/brain/grant-request", (bodySha256) => `mewla-grant-request:POST:/brain/grant-request:sha256=${bodySha256}`, {
    body: { id, action },
    timeoutMs: 15_000,
  });
}
