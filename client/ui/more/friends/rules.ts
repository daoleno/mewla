import { openUrl, Storage } from "nsh";
import { showAlert } from "../../shell/alert";

/** Friends' community rules on mewla.ai (site/friends/rules/index.html). */
export const RULES_URL = "https://mewla.ai/friends/rules/";
/** The rules' date: a new version asks again. */
export const RULES_VERSION = "2026-12-13";
/** Where this device keeps the version the person agreed to. */
export const RULES_KEY = "mewla:friends_rules_agreed";

/** The rules as the agreement shows them, before the link to the full page. */
export const RULES_POINTS = [
  "No objectionable content: nothing hateful, harassing, sexual, violent or illegal, no spam, and no one's private information.",
  "Zero tolerance: posts and comments that break the rules are removed, and people who post them lose access to Friends.",
  "Report a post or block a person from its menu at any time.",
];

/**
 * True once the person has agreed to the community rules on this device. Asks first when they have not: before Friends
 * turns on, and before a first post or comment (Friends turned on elsewhere, or before the rules existed). "Read the
 * rules" opens the page and agrees to nothing.
 */
export async function agreeToRules(): Promise<boolean> {
  if ((await Storage.getItem(RULES_KEY).catch(() => null)) === RULES_VERSION) return true;
  const answer = await showAlert({
    title: "Friends community rules",
    description: RULES_POINTS.join("\n\n"),
    actions: [
      { id: "cancel", label: "Not now", role: "cancel" },
      { id: "read", label: "Read the rules" },
      { id: "agree", label: "Agree" },
    ],
  });
  if (answer.action === "read") {
    void openUrl(RULES_URL);
    return false;
  }
  if (answer.action !== "agree") return false;
  await Storage.setItem(RULES_KEY, RULES_VERSION).catch(() => undefined);
  return true;
}
