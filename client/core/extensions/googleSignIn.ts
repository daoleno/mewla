/** gws owns the Desktop client and the listener on the computer. The phone reserves
 * that same port locally, adding a fresh state only to the system browser request. */
export type GoogleSession = { id: string; url: string; port: number; localhost: boolean };
export interface GoogleBrowser {
  /** null = could not reserve the return, "" = cancelled. */
  open(session: GoogleSession): Promise<string | null>;
  stop(id: string): void;
}

export function googleSession(id: string, url: string): GoogleSession | null {
  try {
    if (!/^https:\/\/accounts\.google\.com\/o\/oauth2\/(?:v2\/)?auth\?[^#\s]+$/.test(url)) return null;
    const query = new URL(url).searchParams;
    if (query.getAll("redirect_uri").length !== 1 || query.has("state") || !query.get("client_id") || query.get("response_type") !== "code") return null;
    const redirect = /^http:\/\/(localhost|127\.0\.0\.1):(\d{4,5})\/?$/.exec(query.get("redirect_uri") ?? "");
    if (!redirect || Number(redirect[2]) < 1024 || Number(redirect[2]) > 65535) return null;
    return { id, url, port: Number(redirect[2]), localhost: redirect[1] === "localhost" };
  } catch { return null; }
}

/** Only the current gws listener, even when the link came from the clipboard.
 * Pass just the two fields gws consumes, never the phone's state. */
export function googleCallback(session: GoogleSession, text: string): string {
  const link = text.trim();
  if (link.length > 4096 || /[\s#]/.test(link)) return "";
  const host = session.localhost ? "localhost" : "127.0.0.1";
  const prefix = `http://${host}:${session.port}`;
  if (!link.startsWith(prefix + "/?") && !link.startsWith(prefix + "?")) return "";
  try {
    const query = new URL(link).searchParams;
    const code = query.get("code") ?? "";
    const scope = query.get("scope") ?? "";
    if (query.has("error") || query.getAll("code").length !== 1 || !/^[A-Za-z0-9/_.~-]{8,1000}$/.test(code) || scope.length > 2048) return "";
    return prefix + "/?code=" + encodeURIComponent(code) + (scope ? "&scope=" + encodeURIComponent(scope) : "");
  } catch { return ""; }
}

export function googleClientJSON(text: string) {
  const bad = "Paste the downloaded Desktop app JSON with its client ID and secret.";
  let file;
  try { file = JSON.parse(text); } catch { throw new Error(bad); }
  if (file?.web) throw new Error("That’s a web client. Create a Desktop app client instead.");
  const client = file?.installed;
  if (typeof client?.client_id !== "string" || !client.client_id.trim() ||
      typeof client.client_secret !== "string" || !client.client_secret.trim() ||
      (client.project_id !== undefined && typeof client.project_id !== "string")) throw new Error(bad);
  return { id: client.client_id.trim() as string, secret: client.client_secret.trim() as string, project: (client.project_id ?? "") as string };
}
