/** A piece of a shell command and what it is, for its colour. */
export type ShellWord = { text: string; kind: "plain" | "program" | "string" | "variable" | "comment" };

/** Words after which another command starts. */
const OPENERS = new Set(["do", "then", "else", "elif", "if", "while", "until", "!", "{", "(", "time", "sudo", "exec", "env"]);
const PIECE = /(#[^\n]*)|('[^']*'?|"(?:\\[\s\S]|[^"\\])*"?)|(\$\{[^}]*\}?|\$[A-Za-z_][A-Za-z0-9_]*|\$[0-9@#?*!$-])|(\n|&&|\|\||[;|&(){}])|([ \t]+|\\\n)|((?:\\.|\$\(|[^\s'"$;|&(){}\\])+|[\s\S])/g;

/**
 * A command in the pieces a reader tells apart: the programs it runs, its strings, variables and comments. A heredoc's
 * text is one plain piece, whatever quotes it holds. Joined, the pieces are the command exactly.
 */
export function shellWords(command: string): ShellWord[] {
  const out: ShellWord[] = [];
  const push = (text: string, kind: ShellWord["kind"]) => {
    const last = out[out.length - 1];
    if (last?.kind === kind && kind !== "program") last.text += text;
    else if (text) out.push({ text, kind });
  };
  let starts = true;
  let heredoc = "";
  PIECE.lastIndex = 0;
  for (let match = PIECE.exec(command); match; match = PIECE.exec(command)) {
    const [piece, comment, quoted, variable, operator, space] = match;
    if (comment !== undefined) {
      // "#" inside a word (a colour, a PR) starts no comment; words take theirs in below, so here it follows a space.
      push(piece, "comment");
    } else if (quoted !== undefined) {
      push(piece, "string");
      starts = false;
    } else if (variable !== undefined) {
      push(piece, starts ? "program" : "variable");
      starts = false;
    } else if (operator !== undefined) {
      push(piece, "plain");
      starts = true;
      if (piece === "\n" && heredoc) {
        const from = PIECE.lastIndex;
        const end = heredocEnd(command, from, heredoc);
        push(command.slice(from, end), "plain");
        PIECE.lastIndex = end;
        heredoc = "";
      }
    } else if (space !== undefined) {
      push(piece, "plain");
    } else {
      const opened = /^<<-?$/.test(piece) || /^<<-?[A-Za-z_]/.test(piece);
      if (opened) heredoc = /<<-?\s*(["']?)([A-Za-z_]\w*)\1/.exec(command.slice(match.index, match.index + 80))?.[2] ?? "";
      const program = starts && !/^[A-Za-z_]\w*=/.test(piece) && !OPENERS.has(piece) && !/^[-<>\d]/.test(piece);
      push(piece, program ? "program" : "plain");
      if (program) starts = false;
    }
  }
  return out;
}

/** Where a heredoc's text ends: past the line that is its word, else the command's end. */
function heredocEnd(command: string, from: number, word: string): number {
  let at = from;
  while (at < command.length) {
    const next = command.indexOf("\n", at);
    const end = next < 0 ? command.length : next;
    if (command.slice(at, end).trim() === word) return end;
    at = end + 1;
  }
  return command.length;
}

const FOLD_LINES = 8;
const FOLD_CHARS = 600;

/** What an opened row shows of a long command until it is asked for all of it; null when that is the whole. */
export function foldedCommand(command: string): string | null {
  const lines = command.split("\n");
  let shown = lines.length > FOLD_LINES + 2 ? lines.slice(0, FOLD_LINES).join("\n") : command;
  if (shown.length > FOLD_CHARS + 100) shown = Array.from(shown.slice(0, FOLD_CHARS)).join("").replace(/[\uD800-\uDBFF]$/, "");
  return shown === command ? null : `${shown.trimEnd()} …`;
}
