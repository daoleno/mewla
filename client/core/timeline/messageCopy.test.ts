import { describe, expect, test } from "bun:test";
import { messageCopyText } from "./messageCopy";

describe("Copy message: the message's own Markdown", () => {
  test("a list copies back as written, numbers and bullets", () => {
    expect(messageCopyText("1. a\n2. b\n- c")).toBe("1. a\n2. b\n- c");
  });

  test("fences, emphasis, links, a table and a Work's link stay as written", () => {
    const body = "## Check\n\nRun **this**:\n\n```bash\ncd ~/work && go test ./...\n```\n\n3) third\n   - nested\n- [x] done\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\nSee [the notes](https://example.com/n), `x` and [MPF recon](mewla://brain/work/2b0c122b-2406).\n";
    expect(messageCopyText(body)).toBe(body);
  });

  test("Chinese, emoji and line breaks stay", () => {
    expect(messageCopyText("窗口现在按整分钟计算。👍\n下一步\n\n1. 批准\n2. 验证")).toBe("窗口现在按整分钟计算。👍\n下一步\n\n1. 批准\n2. 验证");
  });
});
