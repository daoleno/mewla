/**
 * `<computer>:<path>`: how Brain names a file on another paired computer in a reply
 * (`mewla computers read "daoleno的MacBook Pro:/Users/me/RESULT.md"`). The computer is the longest known
 * name the value starts with, then `:`, then an absolute path there, so a name may hold spaces, an
 * apostrophe, CJK or `:`, and the path may be a Windows drive. The same parse as the daemon's
 * `SplitComputerPath` (daemon/computers/files.go); `daemon/computers/testdata/computer_paths.json` holds
 * the cases both are tested against. Unlike the daemon, which also takes a unique name prefix or an id
 * the person typed, the app links only a known name: nothing ambiguous is guessed.
 */

/** A paired computer as the current computer lists it. */
export interface KnownComputer {
  name: string;
  daemonId?: string;
}

export interface ComputerFile {
  /** The name as written. */
  computer: string;
  path: string;
}

/** A path another computer reads as its own: rooted, in its home, or on a Windows drive. */
export function isAbsoluteRemotePath(path: string): boolean {
  if (path.startsWith("//")) return false;
  if (path.startsWith("/") || path.startsWith("~")) return true;
  return path.length > 2 && path[1] === ":" && path[2] !== ":" && /^[A-Za-z]$/.test(path[0]) && (path[2] === "\\" || path[2] === "/");
}

/** `value` split at the colon after the longest name in `known` that it starts with; null when none. */
export function splitComputerPath(value: string, known: readonly string[]): ComputerFile | null {
  const text = value.trim();
  for (let i = text.length - 1; i > 1; i--) {
    if (text[i] !== ":") continue;
    const rest = text.slice(i + 1);
    if (!isAbsoluteRemotePath(rest)) continue;
    const name = text.slice(0, i).toLowerCase();
    if (known.some((candidate) => candidate.length > 1 && candidate.toLowerCase() === name)) return { computer: text.slice(0, i), path: rest };
  }
  return null;
}

/** The names the app may link: each computer's, unless two computers share it (only an id tells them apart). */
export function linkableComputers(computers: readonly KnownComputer[]): KnownComputer[] {
  const count = new Map<string, number>();
  for (const c of computers) count.set(c.name.toLowerCase(), (count.get(c.name.toLowerCase()) ?? 0) + 1);
  return computers.filter((c) => c.name.length > 1 && c.daemonId && count.get(c.name.toLowerCase()) === 1);
}

/** A link's `<computer>:<path>` as the computer's daemon id and the path there; null when it is none. */
export function resolveComputerPath(value: string, computers: readonly KnownComputer[]): { daemonId: string; name: string; path: string } | null {
  const linkable = linkableComputers(computers);
  const split = splitComputerPath(value, linkable.map((c) => c.name));
  if (!split) return null;
  const found = linkable.find((c) => c.name.toLowerCase() === split.computer.toLowerCase());
  return found?.daemonId ? { daemonId: found.daemonId, name: found.name, path: split.path } : null;
}
