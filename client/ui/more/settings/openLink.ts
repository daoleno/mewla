import { settingsLinkRoutes } from "../../../core/settings/settingsLink";
import { openPage } from "../../shell/nav";
import { showBand } from "./band";

/** `mewla://settings…` (not a pairing link): the Settings page it names, under the computer page. True when it was one. */
export function openSettingsLink(url: string): boolean {
  const routes = settingsLinkRoutes(url);
  if (!routes) return false;
  if (/^mewla:\/\/settings\/band\b/i.test(url)) showBand();
  // `addServer`: Pair a computer, which lives on the computer page.
  if (routes.at(-1)?.name === "pair") openPage({ name: "computer" }, { name: "pair" });
  else openPage({ name: "computer" }, ...routes);
  return true;
}
