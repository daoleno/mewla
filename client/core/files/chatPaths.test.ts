import { describe, expect, test } from "bun:test";
import fc from "fast-check";
import { chatFileCandidates, fileKey, linkFilePaths, MAX_CHAT_FILE_CANDIDATES, namedHomeFile } from "./chatPaths";
import { recognizeSessionFileReference } from "./sessionFilePreview";

const PDF = "/home/daoleno/.mewla/brain/workspace/worklog/0g-pay-full-build-1115/0G-Pay-Unifra-Plan-zh.pdf";

/** The destinations of the links a reply's Markdown has, as the chat's link handler receives them. */
function destinations(markdown: string): string[] {
  return [...markdown.matchAll(/\]\(<((?:\\.|[^>\\])*)>\)/g)].map((m) => m[1].replace(/\\(.)/g, "$1"));
}

describe("files a reply names become links (owner 11-15)", () => {
  test("a home path in inline code links to itself, its code look kept", () => {
    const reply = `计划书已生成：\`${PDF}\``;
    expect(linkFilePaths(reply)).toBe(`计划书已生成：[\`${PDF}\`](<${PDF}>)`);
    expect(destinations(linkFilePaths(reply)).map(recognizeSessionFileReference)).toEqual([PDF]);
  });

  test("a home path in running text, Chinese around it with no spaces, trailing punctuation left out", () => {
    expect(destinations(linkFilePaths(`见${PDF}。`))).toEqual([PDF]);
    expect(destinations(linkFilePaths(`文件在${PDF}里面，请看`))).toEqual([PDF]);
    expect(destinations(linkFilePaths(`(see ${PDF}).`))).toEqual([PDF]);
    expect(destinations(linkFilePaths(`- **Plan**: ${PDF}, and ~/notes/todo.md`))).toEqual([PDF, "~/notes/todo.md"]);
    expect(linkFilePaths(`Read ${PDF}.`)).toBe(`Read [${PDF}](<${PDF}>).`);
  });

  test("two paths with only Chinese between them are two links (Brain 11-15)", () => {
    expect(destinations(linkFilePaths("见/home/me/a.pdf和/home/me/b.pdf。"))).toEqual(["/home/me/a.pdf", "/home/me/b.pdf"]);
    expect(destinations(linkFilePaths("~/x/报告.md与~/y/图.png"))).toEqual(["~/x/报告.md", "~/y/图.png"]);
    // A CJK folder or file name inside a path stays one path.
    expect(destinations(linkFilePaths("在 /home/me/文档/季度报告.pdf里"))).toEqual(["/home/me/文档/季度报告.pdf"]);
  });

  test("CJK names, spaces in a code span, line suffixes, macOS and Windows homes", () => {
    expect(destinations(linkFilePaths("报告在 /home/me/文档/季度报告.md 里"))).toEqual(["/home/me/文档/季度报告.md"]);
    expect(destinations(linkFilePaths("`/Users/me/My Files/shot 1.png`"))).toEqual(["/Users/me/My Files/shot 1.png"]);
    expect(destinations(linkFilePaths("at /home/me/src/main.go:42 now"))).toEqual(["/home/me/src/main.go:42"]);
    expect(recognizeSessionFileReference("/home/me/src/main.go:42")).toBe("/home/me/src/main.go");
    const windows = "C:\\Users\\me\\Desktop\\a.png";
    expect(linkFilePaths(`\`${windows}\``)).toBe(`[\`${windows}\`](<C:\\\\Users\\\\me\\\\Desktop\\\\a.png>)`);
    expect(destinations(linkFilePaths(`\`${windows}\``))).toEqual([windows]);
    expect(destinations(linkFilePaths("/root/out/report.html"))).toEqual(["/root/out/report.html"]);
  });

  test("code blocks, links, URLs and paths outside a home stay as they are", () => {
    const untouched = [
      "```\ncat /home/me/a.pdf\n```",
      "~~~sh\nopen /home/me/a.pdf\n~~~",
      "Text\n\n    /home/me/indented-code.pdf",
      `[the plan](${PDF})`,
      `[\`${PDF}\`](${PDF})`,
      "![shot](/home/me/shot.png)",
      "https://example.com/home/me/a.pdf",
      "<https://example.com/home/me/a.pdf>",
      "call /api/v1/users.json, then /tmp/out.pdf and `/etc/hosts.conf`",
      "relative docs/a.md and a/home/me/b.pdf", // not known to be files: see "paths that are not a home's" below
      "the folder `/home/me/workspace` and /home/me/src",
    ];
    for (const reply of untouched) expect(linkFilePaths(reply)).toBe(reply);
  });

  test("a path in a list item's indented continuation still links", () => {
    expect(destinations(linkFilePaths("- Files:\n\n    - `/home/me/a.md`"))).toEqual(["/home/me/a.md"]);
  });

  test("a code span is linked only when it is one path", () => {
    expect(namedHomeFile("/home/me/a.pdf")).toBe("/home/me/a.pdf");
    expect(namedHomeFile(" ~/b.txt ")).toBe("~/b.txt");
    expect(namedHomeFile("open /home/me/a.pdf")).toBeNull();
    expect(namedHomeFile("/home/me/")).toBeNull();
    expect(linkFilePaths("run `open /home/me/a.pdf`")).toBe("run `open /home/me/a.pdf`");
  });

  test("a reply naming no home path is returned as it is, and a long one stays fast", () => {
    const plain = "Nothing to open here.";
    expect(linkFilePaths(plain)).toBe(plain);
    const long = Array.from({ length: 2000 }, (_, i) => `Line ${i}: see \`/home/me/f${i}.md\` and /home/me/g${i}.pdf.`).join("\n");
    const started = performance.now();
    const linked = linkFilePaths(long);
    expect(performance.now() - started).toBeLessThan(100);
    expect(destinations(linked).length).toBe(4000);
  });
});

describe("paths that are not a home's link once the computer said they are files (owner 11-16)", () => {
  // Brain's reply the owner could not open: a path relative to Brain's workspace, in inline code.
  const DESIGN = "worklog/freeride-data-search-1115/DESIGN-v2.md";
  const reply = `After your feedback I rewrote it as v2 (\`${DESIGN}\`):`;

  test("not known, they stay as they are; known, they link to themselves", () => {
    expect(linkFilePaths(reply)).toBe(reply);
    expect(linkFilePaths(reply, new Set(["worklog/other.md"]))).toBe(reply);
    expect(linkFilePaths(reply, new Set([DESIGN]))).toBe(`After your feedback I rewrote it as v2 ([\`${DESIGN}\`](<${DESIGN}>)):`);
    expect(destinations(linkFilePaths(reply, new Set([DESIGN]))).map(recognizeSessionFileReference)).toEqual([DESIGN]);
  });

  test("each form: relative, ./ and ../, a bare name in code, :line and #L, an absolute path outside a home", () => {
    const cases: Array<[string, string, string]> = [
      // [reply, the path asked about, the link's destination]
      ["see worklog/a-1116/RESULT.md.", "worklog/a-1116/RESULT.md", "worklog/a-1116/RESULT.md"],
      ["`app/ui-v2/DESIGN-DIFF.md`", "app/ui-v2/DESIGN-DIFF.md", "app/ui-v2/DESIGN-DIFF.md"],
      ["run ./scripts/run.sh now", "./scripts/run.sh", "./scripts/run.sh"],
      ["`../notes/plan.md`", "../notes/plan.md", "../notes/plan.md"],
      ["the brief in `RESULT.md`", "RESULT.md", "RESULT.md"],
      ["at providers/tushare.ts:4", "providers/tushare.ts", "providers/tushare.ts:4"],
      ["`apps/harness/src/mini-apps.ts:273:9`", "apps/harness/src/mini-apps.ts", "apps/harness/src/mini-apps.ts:273:9"],
      ["`client/core/a.ts#L12`", "client/core/a.ts", "client/core/a.ts#L12"],
      ["截图在/tmp/q-dark.png里", "/tmp/q-dark.png", "/tmp/q-dark.png"],
      ["`/etc/systemd/zram-generator.conf`", "/etc/systemd/zram-generator.conf", "/etc/systemd/zram-generator.conf"],
      ["方案见worklog/x/方案.md，请看", "worklog/x/方案.md", "worklog/x/方案.md"],
      ["**Plan:** worklog/x/a.md和worklog/y/b.md", "worklog/x/a.md", "worklog/x/a.md"],
    ];
    for (const [text, asked, linked] of cases) {
      expect(chatFileCandidates(text)).toContain(asked);
      expect(fileKey(linked)).toBe(asked);
      expect(destinations(linkFilePaths(text, new Set([asked])))).toEqual([linked]);
      expect(recognizeSessionFileReference(linked)).toBe(asked);
    }
    expect(destinations(linkFilePaths("**Plan:** worklog/x/a.md和worklog/y/b.md", new Set(["worklog/x/a.md", "worklog/y/b.md"])))).toEqual(["worklog/x/a.md", "worklog/y/b.md"]);
    // A path not known before a Chinese join does not hide the next one.
    expect(destinations(linkFilePaths("见docs/a.md和/home/me/b.pdf"))).toEqual(["/home/me/b.pdf"]);
  });

  test("code blocks, links, URLs, elided and non-file text are never asked about nor linked", () => {
    const known = new Set(["docs/a.md", "a.md", "RESULT.md", "x/y.md"]);
    const untouched = [
      "```\ncat docs/a.md\n```",
      "Text\n\n    docs/a.md",
      "[the doc](docs/a.md)",
      "[`docs/a.md`](docs/a.md)",
      "https://example.com/docs/a.md and <https://example.com/x/y.md>",
      "`worklog/.../DESIGN-v2.md` and .../RESULT.md",
      "`127.0.0.1:8317`, `v0.3.0`, and/or 11/16",
      "a bare RESULT.md in text",
      "`run docs/a.md`",
    ];
    for (const reply of untouched) {
      expect(linkFilePaths(reply, known)).toBe(reply);
    }
    expect(chatFileCandidates("```\ncat docs/a.md\n```\n[x](docs/a.md) https://e.com/x/y.md `127.0.0.1:8317` `worklog/.../a.md`")).toEqual([]);
    expect(chatFileCandidates("home paths are linked at once: `/home/me/a.md` ~/b.md")).toEqual([]);
  });

  test("candidates are each asked once, at most a reply's share", () => {
    expect(chatFileCandidates("`a/b.md` a/b.md a/b.md:3 `c.md`")).toEqual(["a/b.md", "c.md"]);
    const many = Array.from({ length: 200 }, (_, i) => `docs/f${i}.md`).join(" ");
    expect(chatFileCandidates(many)).toHaveLength(MAX_CHAT_FILE_CANDIDATES);
  });
  test("a folder named in code is asked about with its slash (a folder report opens with its index.html); in text it is not", () => {
    expect(chatFileCandidates("| (c) | `reports/q3-folder/` |\n\nsee reports/q3-folder/ and `./out/` and `a/../b/` and `https://x.example/a/`")).toEqual(["reports/q3-folder/", "./out/"]);
    expect(linkFilePaths("open `reports/q3-folder/`", new Set(["reports/q3-folder/"]))).not.toBe("open `reports/q3-folder/`");
    expect(linkFilePaths("open `reports/q3-folder/`", new Set())).toBe("open `reports/q3-folder/`");
  });

  // 0.4.28 gate (Mac b-mac-chat2, iOS ios-3-chat): Brain named its folder report by its absolute and its ~/ path, in
  // code with the slash; both stayed plain text while the relative one in a Session opened.
  test("an absolute or home folder in code is asked about like a relative one, and opens once the computer has it", () => {
    const reply = "Folder report, two ways:\n- `~/g28/pages/team-report/`\n- `/Users/runner/g28/pages/team-report/`\n\nand `/home/me/.mewla/brain/workspace/worklog/x/`";
    expect(chatFileCandidates(reply)).toEqual(["~/g28/pages/team-report/", "/Users/runner/g28/pages/team-report/", "/home/me/.mewla/brain/workspace/worklog/x/"]);
    const linked = linkFilePaths(reply, new Set(["~/g28/pages/team-report/", "/Users/runner/g28/pages/team-report/"]));
    expect(destinations(linked)).toEqual(["~/g28/pages/team-report/", "/Users/runner/g28/pages/team-report/"]);
    expect(linkFilePaths(reply, new Set())).toBe(reply);
    // Not a folder named by the agent: prose, no closing slash, `..`, an elision, a lone root.
    expect(chatFileCandidates("see /home/me/reports/ and `/home/me/workspace` and `/home/me/../x/` and `~/a/…/b/` and `/` and `~/`")).toEqual([]);
  });
});

// Owner's Windows user, 11-24 18:15 (Android phone, Windows computer): Brain named its report folder and then the page
// in it on its own; neither was a link, and Brain told them to send the file over WeChat.
describe("Windows paths are asked about and link like their / forms", () => {
  const FOLDER = "D:\\Project\\AN\\01_策略研究\\wendao-gold-lab\\outputs\\explainer_20261124\\";
  const PAGE = `${FOLDER}黄金策略图解.html`;
  const reply = `在电脑上打开 \`${FOLDER}\`，把 \`黄金策略图解.html\` 拖进微信的“文件传输助手”。`;

  test("the user's reply: the folder and the bare page name after it are asked about, the page in that folder first", () => {
    expect(chatFileCandidates(reply)).toEqual([FOLDER, PAGE, "黄金策略图解.html"]);
    expect(linkFilePaths(reply)).toBe(reply);
    const linked = linkFilePaths(reply, new Set([PAGE]));
    expect(linked).toBe(`在电脑上打开 \`${FOLDER}\`，把 [\`黄金策略图解.html\`](${"<" + PAGE.replace(/\\/g, "\\\\") + ">"}) 拖进微信的“文件传输助手”。`);
    expect(destinations(linked).map(recognizeSessionFileReference)).toEqual([PAGE]);
    // The folder links too once the computer says it holds an index.html.
    expect(destinations(linkFilePaths(reply, new Set([FOLDER, PAGE])))).toEqual([FOLDER, PAGE]);
    // Not in the folder: the name is the Session's cwd's, as before.
    expect(destinations(linkFilePaths(reply, new Set(["黄金策略图解.html"])))).toEqual(["黄金策略图解.html"]);
  });

  test("a folder named in text, CJK punctuation after it, is the folder a later bare name is in", () => {
    const text = `报告在 ${FOLDER}，打开 \`黄金策略图解.html\`。`;
    expect(chatFileCandidates(text)).toEqual([PAGE, "黄金策略图解.html"]);
    expect(destinations(linkFilePaths(text, new Set([PAGE])))).toEqual([PAGE]);
  });

  test("each Windows form: drive, other drive, backslash and slash relative, .\\, ~\\, folders with a closing backslash", () => {
    const cases: Array<[string, string]> = [
      // [reply, the path asked about and linked]
      [`\`${PAGE}\``, PAGE],
      [`图：${FOLDER}chart.png`, `${FOLDER}chart.png`],
      ["`C:\\proj\\out\\chart.html`", "C:\\proj\\out\\chart.html"],
      ["`D:/Project/AN/01_策略研究/chart.png`", "D:/Project/AN/01_策略研究/chart.png"],
      ["`.\\reports\\q3.html`", ".\\reports\\q3.html"],
      ["见 reports\\q3.html 和别的", "reports\\q3.html"],
      ["`~\\mewla-path-test\\home.html`", "~\\mewla-path-test\\home.html"],
      ["`site\\`", "site\\"],
      ["`.\\reports\\q3\\`", ".\\reports\\q3\\"],
      ["`D:\\Project\\AN\\outputs\\site\\`", "D:\\Project\\AN\\outputs\\site\\"],
      ["`~\\reports\\q3\\`", "~\\reports\\q3\\"],
      ["at src\\main.go:42 now", "src\\main.go"],
    ];
    for (const [text, asked] of cases) {
      expect(chatFileCandidates(text)).toEqual([asked]);
      expect(linkFilePaths(text)).toBe(text);
      const linked = destinations(linkFilePaths(text, new Set([asked])));
      expect(linked.map(fileKey)).toEqual([asked]);
      expect(recognizeSessionFileReference(linked[0])).toBe(asked.endsWith("\\") ? asked : fileKey(asked));
    }
  });

  test("the Windows home still links at once; ~\\ is asked (an older computer cannot open it)", () => {
    expect(destinations(linkFilePaths("`C:\\Users\\tester\\mewla-path-test\\home.html`"))).toEqual(["C:\\Users\\tester\\mewla-path-test\\home.html"]);
    expect(linkFilePaths("`~\\a\\b.html`")).toBe("`~\\a\\b.html`");
  });

  test("a backslash before punctuation in text keeps the raw path as the link's destination", () => {
    const text = "see ..\\..\\out\\a_b.html now";
    expect(chatFileCandidates(text)).toEqual(["..\\..\\out\\a_b.html"]);
    expect(destinations(linkFilePaths(text, new Set(["..\\..\\out\\a_b.html"])))).toEqual(["..\\..\\out\\a_b.html"]);
  });

  test("not Windows paths: drive alone, lone separators, elisions, a bare name with no folder before it in text", () => {
    expect(chatFileCandidates("`D:\\` and `\\` and `C:\\a\\…\\b.html` and a bare a.html in text, a\\b without a name")).toEqual([]);
  });
});

describe("<computer>:<path> in a reply (the Mac's name has spaces, an apostrophe or CJK)", () => {
  const MAC = "daoleno的MacBook Pro";
  const RESULT = `${MAC}:/Users/daoleno/tmp/google-dev-status/RESULT.md`;
  const names = [MAC, "Paul's MacBook Pro", "Mac", "Mac mini", "win"];

  test("in inline code, the whole value is the link", () => {
    expect(linkFilePaths(`结果在 \`${RESULT}\``, undefined, names)).toBe(`结果在 [\`${RESULT}\`](<${RESULT}>)`);
    expect(destinations(linkFilePaths(`\`Paul's MacBook Pro:~/x/RESULT.md\``, undefined, names))).toEqual(["Paul's MacBook Pro:~/x/RESULT.md"]);
    expect(destinations(linkFilePaths("`win:C:\\Users\\me\\out.txt`", undefined, names))).toEqual(["win:C:\\Users\\me\\out.txt"]);
  });

  test("in running text, around Chinese and punctuation, a longer name before a name it starts with", () => {
    expect(destinations(linkFilePaths(`读了${RESULT}。`, undefined, names))).toEqual([RESULT]);
    expect(destinations(linkFilePaths(`See Mac mini:/srv/a.md, and Mac:/srv/b.md.`, undefined, names))).toEqual(["Mac mini:/srv/a.md", "Mac:/srv/b.md"]);
    expect(destinations(linkFilePaths(`(Paul's MacBook Pro:/Users/p/a.pdf)`, undefined, names))).toEqual(["Paul's MacBook Pro:/Users/p/a.pdf"]);
  });

  test("only a known name linking a file: an unknown one, a folder and no names stay text", () => {
    expect(linkFilePaths(`Elsewhere:/Users/me/a.md`, undefined, names)).toBe(`Elsewhere:/Users/me/a.md`);
    expect(linkFilePaths(`${MAC}:/Users/me/folder/`, undefined, names)).toBe(`${MAC}:/Users/me/folder/`);
    expect(linkFilePaths(`\`${RESULT}\``)).toBe(`\`${RESULT}\``);
    // The path half alone is still a home path, as before.
    expect(destinations(linkFilePaths("see /Users/daoleno/a.md", undefined, names))).toEqual(["/Users/daoleno/a.md"]);
  });

  test("a link in a code block or a Markdown link is left alone", () => {
    expect(linkFilePaths(`\`\`\`\n${RESULT}\n\`\`\``, undefined, names)).toBe(`\`\`\`\n${RESULT}\n\`\`\``);
    expect(linkFilePaths(`[the result](${RESULT.replace(/ /g, "%20")})`, undefined, names)).toBe(`[the result](${RESULT.replace(/ /g, "%20")})`);
  });
});

describe("a path right after CJK punctuation (owner 12-03: Brain's “（17:28）：/home/…” was plain text)", () => {
  const DASHBOARD = "/home/daoleno/.mewla/brain/workspace/worklog/mewla-telemetry-1125/dashboard.html";

  test("the owner's exact sentence links the dashboard and nothing else", () => {
    const reply = `看板按新的 24 小时窗口重建好了（17:28）：${DASHBOARD}`;
    expect(destinations(linkFilePaths(reply))).toEqual([DASHBOARD]);
    expect(linkFilePaths(reply)).toBe(`看板按新的 24 小时窗口重建好了（17:28）：[${DASHBOARD}](<${DASHBOARD}>)`);
    expect(chatFileCandidates(reply)).toEqual([]);
  });

  test("a path that is not a home's is asked about as itself, not with the sentence glued on", () => {
    expect(chatFileCandidates("重建好了（17:28）：/srv/out/dashboard.html")).toEqual(["/srv/out/dashboard.html"]);
    expect(chatFileCandidates("结果：reports/q3/summary.md。")).toEqual(["reports/q3/summary.md"]);
    expect(destinations(linkFilePaths("结果（见）：reports/q3/summary.md。", new Set(["reports/q3/summary.md"])))).toEqual(["reports/q3/summary.md"]);
  });

  test("Windows and computer-qualified paths follow CJK punctuation too", () => {
    const win = "C:\\Users\\me\\报告\\a.html";
    expect(destinations(linkFilePaths(`已生成（17:28）：${win}。`))).toEqual([win]);
    const computers = ["MacBook"];
    expect(destinations(linkFilePaths("已生成（17:28）：MacBook:/Users/me/a.html。", NO_FILES, computers))).toEqual(["MacBook:/Users/me/a.html"]);
  });

  test("full-width letters and digits and 々 in a name stay in the path", () => {
    expect(destinations(linkFilePaths("见：/home/me/佐々木Ａ１.pdf。"))).toEqual(["/home/me/佐々木Ａ１.pdf"]);
  });

  const NO_FILES: ReadonlySet<string> = new Set();
  const OPENERS = ["", " ", "见", "重建好了（17:28）：", "：", "，", "。", "、", "；", "（", "「", "『", "【", "《", "“", "‘", "\u3000", "(", "[", "\"", "'", "- ", "完成 ", "done: "];
  const CLOSERS = ["", "。", "，", "、", "；", "：", "！", "？", "）", "」", "』", "】", "》", "”", "’", ".", ",", ";", ":", "!", "?", ")", "]", "\"", "'", "…", "。）", "”。", "），", "。」"];
  const word = fc.stringOf(fc.constantFrom(..."abcdefgz09_-报告图"), { minLength: 1, maxLength: 8 });
  const folder = fc.array(word, { minLength: 1, maxLength: 4 });
  const file = fc.tuple(word, fc.constantFrom("html", "md", "pdf", "png", "txt")).map(([name, ext]) => `${name}.${ext}`);
  const homePath = fc.tuple(fc.constantFrom("/home/me/", "/Users/me/", "/root/", "~/"), folder, file).map(([home, dirs, name]) => `${home}${dirs.join("/")}/${name}`);
  const otherPath = fc.tuple(fc.constantFrom("/srv/", "/data/", "reports/", "./"), folder, file).map(([root, dirs, name]) => `${root}${dirs.join("/")}/${name}`);
  const windowsPath = fc.tuple(folder, file).map(([dirs, name]) => `D:\\Work\\${dirs.join("\\")}\\${name}`);

  test("property: any opener, any home path, any closer: that path is linked, once, and only it", () => {
    fc.assert(
      fc.property(fc.constantFrom(...OPENERS), homePath, fc.constantFrom(...CLOSERS), fc.constantFrom("", "后面还有字"), (before, path, after, tail) => {
        const reply = `${before}${path}${after}${tail}`;
        expect(destinations(linkFilePaths(reply))).toEqual([path]);
        expect(chatFileCandidates(reply)).toEqual([]);
      }),
      { numRuns: 600 },
    );
  });

  test("property: any opener, any other path, any closer: exactly that path is a candidate and, once it exists, linked", () => {
    fc.assert(
      fc.property(fc.constantFrom(...OPENERS), otherPath, fc.constantFrom(...CLOSERS), (before, path, after) => {
        const reply = `${before}${path}${after}`;
        expect(chatFileCandidates(reply)).toEqual([path]);
        expect(destinations(linkFilePaths(reply, new Set([path])))).toEqual([path]);
        expect(destinations(linkFilePaths(reply))).toEqual([]);
      }),
      { numRuns: 600 },
    );
  });

  test("property: a Windows path after CJK punctuation is that path", () => {
    fc.assert(
      fc.property(fc.constantFrom("见：", "（17:28）：", "「", "，", " "), windowsPath, fc.constantFrom("", "。", "）", "，"), (before, path, after) => {
        expect(chatFileCandidates(`${before}${path}${after}`)).toEqual([path]);
      }),
      { numRuns: 300 },
    );
  });
});
