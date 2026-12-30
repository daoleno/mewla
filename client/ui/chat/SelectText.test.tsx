import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

// Select text takes the block the hold was on, not the whole held piece (owner 12-30).
const at = (s: number) => new Date(Date.now() - 600_000 + s * 1000).toISOString();
const beat = () => new Promise((resolve) => setTimeout(resolve, 300));

// One piece: a paragraph with the list, the table and the code under it.
const PLAN = [
  "Here is the plan for tonight.",
  "- buy apples\n- buy pears",
  "| Shop | Opens |\n| --- | --- |\n| Corner | nine |",
  "```\nmake deploy\n```",
].join("\n\n");

describe("Select text on a held piece", () => {
  async function select(markdown: string, held: string) {
    const app = await open("../testing/SelectTextApp.tsx", { platform: "android", width: 390, height: 844, host: { params: { markdown } } });
    await app.longPress(`text:${held}`);
    await app.waitFor("id:hold-select");
    await app.press("id:hold-select");
    await beat();
    return app;
  }
  // The words NSH's own selection holds after it.
  async function selected(markdown: string, held: string): Promise<string> {
    const app = await select(markdown, held);
    await app.press("id:read");
    return app.texts("id:read-words").join("");
  }

  test("a list line alone, with its bullet as NSH copies a whole line", async () => {
    expect(await selected(PLAN, "buy pears")).toBe("• buy pears");
  });

  test("the rest of the piece stays out until an end is drawn: NSH takes what comes back under all there is", async () => {
    const app = await select(PLAN, "buy pears");
    await beat();
    // Holdable's mark (`mark`, hold/blocks): "." while the block is alone. The ends are drawn in flows/copy-word.sh.
    expect(app.texts()).toContain(".");
    await app.press("id:read");
    expect(app.texts("id:read-words")).toEqual(["• buy pears"]);
  });

  test("a paragraph alone", async () => {
    expect(await selected(PLAN, "Here is the plan for tonight.")).toBe("Here is the plan for tonight.");
  });

  test("the code of a code block", async () => {
    expect(await selected(PLAN, "make deploy")).toBe("make deploy");
  });

  test("a table whole, its cells being one view to NSH", async () => {
    const words = await selected(PLAN, "Corner");
    expect(words).toContain("Shop");
    expect(words).toContain("Corner");
    expect(words).not.toContain("pears");
    expect(words).not.toContain("deploy");
  });

  test("a paragraph over a card in the same piece, without the card's words", async () => {
    const piece = "The clip is ready.\n\n```ask\nPost the clip?\n```";
    expect(await selected(piece, "The clip is ready.")).toBe("The clip is ready.");
    expect(await selected(piece, "Post the clip?")).toBe("Post the clip?");
  });

  test("a quoted line, and a heading", async () => {
    expect(await selected("## Tonight\nTwo things.\n\n> said before\n>\n> and again", "and again")).toBe("and again");
    expect(await selected("## Tonight\nTwo things.", "Tonight")).toBe("Tonight");
  });
});

async function brainWith(events: Record<string, unknown>[], work: Record<string, unknown>[] = []) {
  const app = await open("../FakeDaemonApp.tsx", { platform: "android", width: 390, height: 844, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, current_work: work, takes_emoji: true },
    conversations: { "brain-host": events },
  }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.waitFor("id:holdable");
  return app;
}
const row = (id: string, seq: number, role: "user" | "assistant", body: string) => ({ id, seq, timestamp: at(seq), kind: `${role}_message`, role, body });

describe("Select text in Brain's chat", () => {
  // The block it takes on the thread's own rows.
  async function taken(event: Record<string, unknown>, held: string, work: Record<string, unknown>[] = []): Promise<string> {
    const app = await brainWith([event], work);
    await app.longPress(`text:${held}`);
    await app.waitFor("id:hold-select");
    await app.press("id:hold-select");
    await app.waitFor("id:select-target");
    return app.texts("id:select-target").join(" ");
  }

  test("a reply: the list line held", async () => {
    expect(await taken(row("m1", 2, "assistant", PLAN), "buy pears")).toBe("buy pears");
  });

  test("one's own message: the line held", async () => {
    const app = await brainWith([row("u1", 1, "user", "first thing to do\nsecond thing to do\n\nthird thing to do")]);
    await app.longPress("id:user-message");
    await app.waitFor("id:hold-select");
    await app.press("id:hold-select");
    await app.waitFor("id:select-target");
    // The press lands mid-bubble: on the second line or the blank one, whose nearest is taken.
    expect(app.texts("id:select-target").join(" ")).toMatch(/^(second|third) thing to do$/);
  });

  test("a result: its line", async () => {
    const result = { id: "work:r1", seq: 3, timestamp: at(3), kind: "status", source: "work_result", status: "session.done", title: "Pricing page", body: "The preview is up.", work_id: "w-price", work_session_id: "@9", work_review_state: "resolved", work_session_state: "finalized", work_result_current: true };
    const unread = { work_id: "w-price", revision: 1, title: "Pricing page", status: "done", unread_result: true };
    expect(await taken(result, "The preview is up.", [unread])).toBe("The preview is up.");
  });
});
