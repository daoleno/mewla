// Bug 8b0910f01: any startup screen with the word "trust" read as "Trust this folder?" (Claude's security notes say
// "only use it with code you trust"). Property: a startup prompt asks "Trust this folder?" exactly when it asks to
// trust this/the folder, files, contents, directory or workspace; the word alone, anywhere in its text, never does.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { WorkerPrompt } from "./workers";
import { promptAsk } from "./activity";

const words = fc.array(fc.stringMatching(/^[a-z]{2,8}$/).filter((word) => !["this", "the", "trust"].includes(word)), { maxLength: 5 }).map((list) => list.join(" "));
const asksTrust = fc.tuple(fc.constantFrom("Trust", "trust"), fc.constantFrom("this", "the"), fc.constantFrom("folder", "files", "contents", "directory", "workspace"));
const mentionsTrust = fc.tuple(fc.constantFrom("trust", "Trust"), fc.constantFrom("", " it", " code", " anyone", " only", "?", "."));

test("prop: only a folder-trust ask reads as Trust this folder?", () => {
  fc.assert(
    fc.property(words, words, fc.boolean(), asksTrust, mentionsTrust, fc.boolean(), (before, after, folder, [t, which, what], [m, next], inRequest) => {
      const phrase = folder ? `${t} ${which} ${what}` : `${m}${next}`;
      const text = [before, phrase, after].filter(Boolean).join(" ");
      const prompt: WorkerPrompt = inRequest
        ? { id: "p1", kind: "startup", provider: "claude", title: "Security notes", request: text }
        : { id: "p1", kind: "startup", provider: "claude", title: text };
      const ask = promptAsk(prompt);
      if (folder) expect(ask).toBe("Trust this folder?");
      else expect(ask).not.toBe("Trust this folder?");
    }),
  );
});
