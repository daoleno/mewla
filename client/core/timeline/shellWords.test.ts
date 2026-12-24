import { describe, expect, test } from "bun:test";
import { foldedCommand, shellWords } from "./shellWords";

const of = (command: string, kind: string) => shellWords(command).filter((word) => word.kind === kind).map((word) => word.text);

describe("a command's words", () => {
  const COMMANDS = [
    "cat > note.md <<'E'\nIt's \"half open\nE\ngrep -E 'one|two' note.md | head -3",
    "M=~/bin/tool; for i in 1 2; do $M worker send -id \"$W\" # twice\ndone",
    "echo \"unclosed $(date",
    "printf '%s\\n' \\\n  a\\ b && (cd x; ls) || true",
    "",
  ];
  test("joined, they are the command", () => {
    for (const command of COMMANDS) expect(shellWords(command).map((word) => word.text).join("")).toBe(command);
  });

  test("programs, strings, variables and comments are told apart; a heredoc is plain text", () => {
    expect(of(COMMANDS[0]!, "program")).toEqual(["cat", "grep", "head"]);
    expect(of(COMMANDS[0]!, "string")).toEqual(["'E'", "'one|two'"]);
    expect(of(COMMANDS[1]!, "program")).toEqual(["for", "$M", "done"]);
    expect(of(COMMANDS[1]!, "comment")).toEqual(["# twice"]);
    expect(of("gh pr view 12#3 $R", "comment")).toEqual([]);
    expect(of("gh pr view $R", "variable")).toEqual(["$R"]);
  });
});

test("a long command folds after some lines, one long line after some words", () => {
  expect(foldedCommand("ls -la\npwd")).toBeNull();
  const script = Array.from({ length: 30 }, (_, i) => `echo ${i}`).join("\n");
  expect(foldedCommand(script)!.split("\n")).toHaveLength(8);
  expect(foldedCommand("x".repeat(2000))!.length).toBeLessThan(620);
});
