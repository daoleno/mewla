import type { LoginStart } from "./requests";

/** A way to sign in to a Mewla account, as the sign-in page and the account service name it. */
export type SignInMethod = "google" | "apple" | "github" | "email";

const ORDER: readonly SignInMethod[] = ["google", "apple", "github", "email"];

const LABELS: Record<SignInMethod, string> = {
  google: "Continue with Google",
  apple: "Continue with Apple",
  github: "Continue with GitHub",
  email: "Continue with email",
};

/** What a method is called on its own, in a list of an account's methods. */
export const METHOD_NAMES: Record<string, string> = { google: "Google", apple: "Apple", github: "GitHub", email: "Email", dev: "Development" };

export interface SignInChoice {
  method: SignInMethod;
  label: string;
}

/**
 * The buttons a sign-in shows, in this order: Google, Apple, GitHub, email. Only the methods the service offers
 * (`methods` from its start); Apple only on Apple's own devices (`appleDevice`), where App Store guideline 4.8 asks
 * for it beside Google and GitHub. An older service names no methods: no buttons, only its page.
 */
export function signInChoices(methods: readonly string[] | undefined, appleDevice: boolean): SignInChoice[] {
  const offered = new Set(methods ?? []);
  return ORDER.filter((method) => offered.has(method) && (method !== "apple" || appleDevice)).map((method) => ({ method, label: LABELS[method] }));
}

/** The sign-in page, opened on one method: the page shows the code and that method's button. */
export function methodPage(start: Pick<LoginStart, "verification_uri" | "verification_uri_complete" | "methods">, method?: SignInMethod): string {
  const page = start.verification_uri_complete || start.verification_uri;
  if (!method || !start.methods?.includes(method) || !page.includes("?")) return page;
  return `${page}&method=${encodeURIComponent(method)}`;
}
