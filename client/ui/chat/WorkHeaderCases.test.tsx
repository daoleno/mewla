import { describe, expect, test } from "nsh/test";
import { TextView } from "nsh/base";
import type { MarkDocument } from "../../core/history/mark";
import { markWorkHeaders, WORK_HEADER, type WorkHeaderNode } from "../../core/timeline/workHeaders";
import cases from "../../core/timeline/workHeaderCases.json";

// The headings the chat draws are where the computer cuts a reply about several Works (daemon/brain/reply_parts.go):
// one set of cases holds both, read here by the app's own Markdown parser.
describe("a reply's Work headings", () => {
  for (const c of cases.cases) {
    test(c.name, () => {
      const document = markWorkHeaders(TextView.parse(c.reply.join("\n"), null) as unknown as MarkDocument);
      const headers = document.blocks
        .map((block) => block as unknown as WorkHeaderNode)
        .filter((block) => block.type === "custom" && block.name === WORK_HEADER)
        .map((block) => block.attributes.id);
      expect(headers).toEqual(c.headers);
    });
  }
});
