import { describe, expect, test } from "bun:test";
import type { MarkDocument } from "../history/mark";
import type { TrayRequest, TrayRow } from "../tray/model";
import { markWorkHeaders, mayNameWork, WORK_HEADER, workHeaderRow, workLinkId, worksOnScreen } from "./workHeaders";

const A = "2b0c122b-2406-479f-afcf-55643ed2a68f";
const B = "9d41f7a0-11aa-4c3e-8f0e-7b2d5c6e9a10";
const url = (id: string) => `mewla://brain/work/${id}`;
const text = (t: string) => ({ type: "text", text: t });
const link = (id: string, words: string) => ({ type: "link", url: url(id), content: [text(words)] });
const para = (...content: Record<string, unknown>[]) => ({ type: "paragraph", content });
const header = (id: string, label: string) => ({ type: "custom", name: WORK_HEADER, attributes: { id, label } });
const doc = (...blocks: Record<string, unknown>[]) => ({ blocks }) as MarkDocument;

describe("a Work's link", () => {
  test("names the Work by its id; any other link names none", () => {
    expect(workLinkId(url(A))).toBe(A);
    expect(workLinkId(`${url(A)}/`)).toBe(A);
    expect(workLinkId("https://example.com/brain/work/x")).toBeNull();
    expect(workLinkId("mewla://brain/work/")).toBeNull();
    expect(workLinkId("mewla://brain/work/a b")).toBeNull();
    expect(mayNameWork(`see [x](${url(A)})`)).toBe(true);
    expect(mayNameWork("no work here")).toBe(false);
  });
});

describe("a reply about two Works (owner 12-04: 根本看不出是两个work的回复)", () => {
  test("each line holding only a Work's link is that Work's header; the parts between stay as written", () => {
    const steps = { type: "list", ordered: true, items: [{ children: [para(text("Email the bank"))] }] };
    const got = markWorkHeaders(doc(para(link(A, "MPF recon")), steps, para(link(B, "Onboarding check")), para(text("Two steps left."))));
    expect(got.blocks).toEqual([header(A, "MPF recon"), steps, header(B, "Onboarding check"), para(text("Two steps left."))]);
  });

  test("a heading, bold or a closing colon around the link is still its header", () => {
    const got = markWorkHeaders(doc(
      { type: "heading", level: 3, content: [link(A, "MPF recon")] },
      para({ type: "strong", content: [link(B, "Onboarding")] }, text("：")),
    ));
    expect(got.blocks).toEqual([header(A, "MPF recon"), header(B, "Onboarding")]);
  });

  test("a link that heads its part's first line is its header, the rest of the line under it (Claude, 12-04)", () => {
    const got = markWorkHeaders(doc(
      para(link(A, "Sign-up acceptance"), text(" 下一步要你来做。")),
      para({ type: "strong", content: [link(B, "Deposit refund")] }, text("：在等中介回复。")),
    ));
    expect(got.blocks).toEqual([header(A, "Sign-up acceptance"), para(text("下一步要你来做。")), header(B, "Deposit refund"), para(text("在等中介回复。"))]);
    expect(markWorkHeaders(doc(para(link(A, "Deposit refund"), text(" This waits on the agent.")))).blocks)
      .toEqual([header(A, "Deposit refund"), para(text("This waits on the agent."))]);
    expect(markWorkHeaders(doc(para(link(A, "Deposit refund"), text(": waiting on the agent.")))).blocks)
      .toEqual([header(A, "Deposit refund"), para(text("waiting on the agent."))]);
  });

  test("a link that begins a sentence it carries on stays a link", () => {
    const given = doc(para(link(A, "Deposit refund"), text(" is waiting on the agent.")), para(link(B, "Docs"), text(", then the release.")));
    expect(markWorkHeaders(given)).toBe(given);
    const heading = doc({ type: "heading", level: 3, content: [link(A, "Deposit refund"), text(" and more")] });
    expect(markWorkHeaders(heading)).toBe(heading);
  });

  test("a link inside a sentence stays a link; code and other links stay as they are", () => {
    const sentence = para(text("Waiting on "), link(A, "MPF recon"), text(" to finish."));
    const code = { type: "codeBlock", language: "", code: `[x](${url(A)})` };
    const web = para({ type: "link", url: "https://example.com", content: [text("site")] });
    const given = doc(sentence, code, web);
    expect(markWorkHeaders(given)).toBe(given);
  });

  test("a label's marks are read as its words", () => {
    const got = markWorkHeaders(doc(para({ type: "link", url: url(A), content: [text("MPF "), { type: "code", code: "recon" }] })));
    expect(got.blocks).toEqual([header(A, "MPF recon")]);
  });
});

describe("while the reply streams", () => {
  test("a link whose address has not closed yet stays a link, so no header shows a cut id", () => {
    const cut = A.slice(0, 8);
    const partial = doc(para(link(cut, "MPF recon")));
    expect(markWorkHeaders(partial, `[MPF recon](${url(cut)}`)).toBe(partial);
    const whole = doc(para(link(A, "MPF recon")));
    expect(markWorkHeaders(whole, `[MPF recon](${url(A)})\n`).blocks).toEqual([header(A, "MPF recon")]);
  });

  test("a link that is the newest words so far waits for its line to end: what follows may carry its sentence on", () => {
    const tail = doc(para(text("Two Works.")), para(link(A, "Deposit refund")));
    expect(markWorkHeaders(tail, `Two Works.\n\n[Deposit refund](${url(A)})`)).toBe(tail);
    expect(markWorkHeaders(tail, `Two Works.\n\n[Deposit refund](${url(A)})\n`).blocks).toEqual([para(text("Two Works.")), header(A, "Deposit refund")]);
    expect(markWorkHeaders(tail).blocks).toEqual([para(text("Two Works.")), header(A, "Deposit refund")]);
  });

  test("the header comes once its line closed, and the next part streams under it", () => {
    const source = `[MPF recon](${url(A)})\n\nEmail the ba`;
    const got = markWorkHeaders(doc(para(link(A, "MPF recon")), para(text("Email the ba"))), source);
    expect(got.blocks).toEqual([header(A, "MPF recon"), para(text("Email the ba"))]);
  });
});

describe("a header shows its Work", () => {
  const row = (id: string, title: string): TrayRow => ({ key: `work:${id}`, title, line: "Waiting on the agent", end: "", quiet: true, tile: { kind: "brain" }, target: { open: "work", workId: id } });
  test("as the tray has it: the judge's title and line, not Brain's words", () => {
    const rows = [row(B, "Sign-up check"), row(A, "押金退还")];
    expect(workHeaderRow(rows, [], A, "Deposit refund")).toBe(rows[1]);
  });
  test("one the tray no longer lists is Brain's words for it, and still opens it", () => {
    expect(workHeaderRow([row(B, "x")], [], A, "Deposit refund")).toEqual({ key: `work:${A}`, title: "Deposit refund", line: "", end: "", tile: { kind: "brain" }, target: { open: "work", workId: A } });
  });
  test("one that waits on you says what it asks, with the red dot", () => {
    const asks = { key: "work:a", kind: "work", where: "brain", title: "Approve the production redirect?", source: "Sign-up check", ask: "Approve the redirect", workId: A } as unknown as TrayRequest;
    expect(workHeaderRow([row(A, "Sign-up check")], [asks], A, "Sign-up")).toEqual({ key: `work:${A}`, title: "Sign-up check", line: "Approve the redirect", end: "Needs you", needs: true, tile: { kind: "brain" }, target: { open: "work", workId: A } });
  });
});

test("a long reply tells of the Works whose parts are on screen, and of one its opening lines name while those are", () => {
  const places = [{ work: "0467588c", top: -900 }, { work: "w-two", top: -300 }, { work: "w-three", top: 500 }, { work: "w-four", top: 690 }];
  const works = ["0467588c-52f1-4c58", "w-two", "w-three", "w-four", "w-opening"];
  const down = (by: number) => places.map((place) => ({ ...place, top: place.top + by }));
  expect(worksOnScreen(works, places, 700)).toEqual(["w-two", "w-three"]);
  expect(worksOnScreen(works, down(900), 700)).toEqual(["0467588c-52f1-4c58", "w-two"]);
  expect(worksOnScreen(works, down(1000), 700)).toEqual(["0467588c-52f1-4c58", "w-opening"]);
  expect(worksOnScreen(["w-four"], [{ work: "w-four", top: -4000 }], 700)).toEqual(["w-four"]);
});

test("a reply without parts tells of what it links while it is on screen", () => {
  expect(worksOnScreen(["w-linked"], [], 700)).toEqual(["w-linked"]);
});
