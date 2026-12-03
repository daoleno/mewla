// Bug d47158985: a Worker's own title was thrown away as generic for being tmux, containing "tmux", or looking like a
// tmux target (session:@N, session:%N), so the row showed its folder instead. Property: any such title is the
// Worker's own title (explicit_name), shown as it was named, whatever the agent.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { presentWorker } from "./workerPresentation";

const word = fc.stringMatching(/^[a-z][a-z0-9_-]{0,10}$/);
const title = fc.oneof(
  fc.constantFrom("tmux", "Tmux"),
  fc.tuple(fc.option(word, { nil: "" }), fc.option(word, { nil: "" })).map(([a, b]) => [a, "tmux", b].filter(Boolean).join("-")),
  fc.tuple(word, fc.constantFrom("@", "%"), fc.nat(999)).map(([session, mark, n]) => `${session}:${mark}${n}`),
  fc.tuple(word, word).map(([session, window]) => `${session}:${window}`),
);

test("prop: a tmux-looking title is still the Worker's own title", () => {
  fc.assert(
    fc.property(title, fc.constantFrom(undefined, "claude", "codex", "grok", "pi"), fc.constantFrom("/home/me/mewla", "/srv/app"), (name, provider, cwd) => {
      const presented = presentWorker({ name, provider, cwd, summary: "", last_output_lines: [] });
      expect(presented.titleSource).toBe("explicit_name");
      expect(presented.title).toBe(name);
    }),
  );
});
