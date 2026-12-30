import { pixelRatio, safeArea, windowSize } from "nsh";
import { CAPSULE } from "../../core/shell/capsule";
import { onPhoneLayout, wide } from "../shell/layout";

/** Between a phone's capsule header and the picture under it. */
const UNDER_CAPSULE = 6;

/** Where the full view's picture starts on a phone: under the two-line capsule. */
export function phoneViewTop(): number {
  return safeArea().top + CAPSULE.top + CAPSULE.heightTwoLines + UNDER_CAPSULE;
}

/**
 * The full view's shape on a phone, as a chat's card asks the computer to lay the page out ("390x760@3"): the card's
 * picture can be read, and the view opens on the page as it is. None on a wide window, whose card is as readable as it is.
 */
export function phoneViewShape(): string | undefined {
  if (!onPhoneLayout() || wide()) return undefined;
  const { width, height } = windowSize();
  if (width > height) return undefined;
  // Rounded up, as a web view counts its own size: a point of difference would lay the page out again as the view opens.
  return `${Math.ceil(width - safeArea().left - safeArea().right)}x${Math.ceil(height - phoneViewTop())}@${pixelRatio()}`;
}
