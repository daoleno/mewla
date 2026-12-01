import type { ConnectionRequest, ConnectionResponse } from "./connections";

/**
 * Mail: addresses of their own for the current computer's agents, on the Mail
 * Extension. The computer holds the mailboxes and the mail; the app reads them
 * with the Extension's own tools and shows them on its page.
 */

export interface MailMailbox {
  address: string;
  purpose?: string;
  owner?: string;
  created_at_ms: number;
  expires_at_ms: number;
  released_at_ms?: number;
  messages: number;
  unread: number;
}

export interface MailSummary {
  id: string;
  address: string;
  received_at_ms: number;
  from: string;
  subject: string;
  size: number;
  codes?: string[];
  seen: boolean;
}

export interface MailAttachment {
  index: number;
  filename: string;
  content_type: string;
  size: number;
}

export interface MailMessage extends MailSummary {
  notice: string;
  to?: string;
  text: string;
  has_html: boolean;
  links?: string[];
  attachments?: MailAttachment[];
  raw_path: string;
}

/** Sends one request to the current computer's Extensions. */
export type MailRequest = (request: ConnectionRequest) => Promise<ConnectionResponse>;

/** The computer refused because it is not signed in to a Mewla account. */
export function needsSignIn(reason: unknown): boolean {
  const message = reason instanceof Error ? reason.message : String(reason ?? "");
  return message.startsWith("mail_signin_required");
}

async function invoke<T>(request: MailRequest, accountId: string, tool: string, args: Record<string, unknown> = {}): Promise<T> {
  const response = await request({ action: "invoke", id: accountId, tool, arguments: args });
  const result = response.result;
  if (result === undefined || result === null) throw new Error("Agent Mail sent no answer");
  return (typeof result === "string" ? JSON.parse(result) : result) as T;
}

/** How the computer's fetching goes: it keeps trying by itself. */
export interface MailStatus {
  fetching?: boolean;
  last_error?: string;
  last_ok_at_ms?: number;
  /** The computer is not signed in to its Mewla account (or the service no longer knows it): no mail until it signs in. */
  signed_out?: boolean;
}

export interface MailboxList {
  mailboxes: MailMailbox[];
  status: MailStatus;
}

export async function listMailboxes(request: MailRequest, accountId: string): Promise<MailboxList> {
  const result = await invoke<{ mailboxes?: MailMailbox[]; status?: MailStatus }>(request, accountId, "list_mailboxes");
  return { mailboxes: result.mailboxes ?? [], status: result.status ?? {} };
}

/**
 * What stands between Agent Mail and new mail, if anything: the computer must sign in (one action), or the service
 * is out of reach (nothing to do; the computer keeps trying and the page updates when it gets through).
 */
export function mailTrouble(status: MailStatus): "signed_out" | "unreachable" | null {
  if (status.signed_out) return "signed_out";
  if (status.last_error) return "unreachable";
  return null;
}

export async function listMail(request: MailRequest, accountId: string, address: string): Promise<MailSummary[]> {
  const result = await invoke<{ messages?: MailSummary[] }>(request, accountId, "list_mail", { address, limit: 50 });
  return result.messages ?? [];
}

export function readMail(request: MailRequest, accountId: string, id: string): Promise<MailMessage> {
  return invoke<MailMessage>(request, accountId, "read_mail", { id });
}

export function keepMailbox(request: MailRequest, accountId: string, address: string, days: number): Promise<MailMailbox> {
  return invoke<MailMailbox>(request, accountId, "keep_mailbox", { address, days });
}

export async function releaseMailbox(request: MailRequest, accountId: string, address: string): Promise<void> {
  await invoke(request, accountId, "release_mailbox", { address });
}

/** What turning Mail on needs: the computer's Extensions and its Mewla sign-in. */
export interface TurnOnDeps {
  request: MailRequest;
  /** Signs the computer in to its Mewla account (the code flow Friends uses); false when cancelled. */
  signIn(): Promise<boolean>;
}

/**
 * Turns Mail on with one tap: the computer adds the Mail account, and when it is
 * not signed in to a Mewla account yet, it signs in first and tries again. With
 * `signInFirst` (the service no longer knows the computer) it signs in, then turns
 * on again. Returns the account id, or null when the sign-in was cancelled.
 */
export async function turnOnMail(deps: TurnOnDeps, signInFirst = false): Promise<string | null> {
  const add = async () => {
    const response = await deps.request({ action: "add", input: { integration: "mail" } });
    const id = response.account?.id;
    if (!id) throw new Error("Agent Mail did not turn on");
    return id;
  };
  if (!signInFirst) {
    try {
      return await add();
    } catch (reason) {
      if (!needsSignIn(reason)) throw reason;
    }
  }
  if (!(await deps.signIn())) return null;
  return add();
}

/** "3 days left", "Closes today", "Closed" for a mailbox's expiry, from now. */
export function mailboxTerm(mailbox: Pick<MailMailbox, "expires_at_ms" | "released_at_ms">, now: number): string {
  if (mailbox.released_at_ms) return "Released";
  const left = mailbox.expires_at_ms - now;
  if (left <= 0) return "Closed";
  if (left < 86_400_000) return "Closes today";
  // Rounded: an address just made for 7 days reads 7, not 6.
  const days = Math.round(left / 86_400_000);
  return days === 1 ? "1 day left" : `${days} days left`;
}

/** A mailbox's row subtitle: what it is for, then its mail. */
export function mailboxSubtitle(mailbox: MailMailbox, now: number): string {
  const parts = [mailbox.purpose?.trim() || "No purpose given", mailboxTerm(mailbox, now)];
  if (mailbox.messages > 0) parts.push(mailbox.unread > 0 ? `${mailbox.unread} unread of ${mailbox.messages}` : `${mailbox.messages} received`);
  return parts.join(" · ");
}

/** Unread mail across the computer's addresses: when it rises, mail has come (Agent Mail's mark shows it). */
export function unreadMail(list: MailboxList | null): number {
  return list?.mailboxes.reduce((sum, mailbox) => sum + (mailbox.released_at_ms ? 0 : Math.max(0, mailbox.unread)), 0) ?? 0;
}

/** A message's row subtitle: sender, then its codes when it has any. */
export function mailSubtitle(message: MailSummary): string {
  const codes = message.codes?.length ? ` · code ${message.codes[0]}` : "";
  return `${message.from}${codes}`;
}
