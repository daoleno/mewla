import { describe, expect, test } from "bun:test";
import type { Worker } from "../sessions/workers";
import { requestsOf } from "../tray/model";
import { openCardKey, optionParts, promptParts, requestCardsOf, sealAction, stackedSourceFits, type RequestCardsInput } from "./requestCards";

const NOW = Date.parse("2026-11-12T10:00:00Z");

function worker(id: string, patch: Partial<Worker> = {}): Worker {
  return {
    key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: id, status: "blocked",
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW - 60_000, ...patch,
  };
}

const choice = { kind: "ask_user_question", state: "pending", questions: [{ question: "Which branch?", options: [{ label: "main" }, { label: "dev" }] }] } as never;

function cardsInput(patch: Partial<RequestCardsInput> & { workers: Worker[] }): RequestCardsInput {
  const brainHost = patch.brainHost ?? { id: "host" };
  const brainChoice = patch.brainChoice ?? null;
  const requests = requestsOf({
    workers: patch.workers, brainHost, alerts: [], now: NOW,
    brainChoice: brainChoice ? { callId: brainChoice.callId, question: "Which branch?" } : null,
  });
  return { requests, workers: patch.workers, brainHost, brainChoice, transcriptChoice: patch.transcriptChoice };
}

describe("request cards", () => {
  test("Brain's thread: Brain's question, its blocked Session's prompt and a delegated Session's approval, oldest first", () => {
    const input = cardsInput({
      brainChoice: { callId: "c1", choice },
      brainHost: { id: "host", prompt: { id: "hp", kind: "permission", provider: "claude", title: "Allow?", request: "npm test", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } },
      workers: [
        worker("d", { delegated: true, approvals: [{ id: "a1", tool: "Bash", summary: "git push", options: [{ id: "y", label: "Allow", scope: "once" }, { id: "n", label: "Deny", scope: "deny" }] }] }),
        worker("mine", { prompt: { id: "p", kind: "permission", provider: "claude", title: "Allow?", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } }),
      ],
    });
    const cards = requestCardsOf(input, { brain: true });
    expect(cards.map((c) => c.key)).toEqual(["brain-choice:c1", "prompt:host:hp", "approval:d:a1"]);
    expect(cards[0]).toMatchObject({ label: "Brain asks", source: "Brain", body: { kind: "choice", route: { via: "choice", workerId: "host", callId: "c1" } } });
    expect(cards[0]!.sourceWorkerId).toBeUndefined();
    expect(cards[1]).toMatchObject({ label: "Brain asks", terminal: true, sourceWorkerId: "host", body: { kind: "action" } });
    expect(cards[2]).toMatchObject({ label: "Approve", sourceWorkerId: "d", body: { kind: "action", workerId: "d" } });
    // A Session the person started shows its request only in that Session.
    expect(requestCardsOf(input, { workerId: "mine" }).map((c) => c.key)).toEqual(["prompt:mine:p"]);
    expect(requestCardsOf(input, { workerId: "d" }).map((c) => c.key)).toEqual(["approval:d:a1"]);
  });

  test("an agent's own question (agy's) is a Needs you card, answered as a choice", () => {
    const input = cardsInput({
      workers: [worker("agy", { approvals: [{ id: "q-1", kind: "question", tool: "ask_question", summary: "Which fruit?", options: [{ id: "1", label: "Apple" }, { id: "2", label: "Pear" }] }] })],
    });
    const [card] = requestCardsOf(input, { workerId: "agy" });
    expect(card).toMatchObject({ label: "Needs you", body: { kind: "action", workerId: "agy" } });
    expect(sealAction(card!, "Pear", false)).toEqual({ verb: "You chose", answer: "Pear" });
  });

  test("a terminal question, filled from the Session's transcript; without it, the terminal answers", () => {
    const prompt = { id: "q", kind: "choice" as const, provider: "claude", title: "", call_id: "t1", questions: [{ question: "Which branch?", options: [] }] };
    const bare = requestCardsOf(cardsInput({ workers: [worker("s", { prompt })] }), { workerId: "s" });
    expect(bare[0]!.body).toMatchObject({ kind: "attention", workerId: "s" });
    const filled = requestCardsOf(cardsInput({ workers: [worker("s", { prompt })], transcriptChoice: { workerId: "s", callId: "t1", choice } }), { workerId: "s" });
    expect(filled[0]!.body).toMatchObject({ kind: "choice", route: { via: "prompt", workerId: "s", promptId: "q" } });
  });

  test("a folder-trust prompt says so; a blocked Session with no prompt offers the terminal", () => {
    const trust = { id: "t", kind: "startup" as const, provider: "claude", title: "Do you trust the files in this folder?", options: [{ number: 1, label: "Yes, proceed" }, { number: 2, label: "No, exit" }] };
    const cards = requestCardsOf(cardsInput({ workers: [worker("s", { prompt: trust }), worker("x", { needs_attention: true, summary: "Waiting on login" })] }), { workerId: "s" });
    expect(cards[0]!.label).toBe("Trust this folder?");
    // Claude's security notes say "only use it with code you trust": a note, not a folder's trust.
    const notes = { id: "n", kind: "startup" as const, provider: "claude", title: "Security notes", request: "Security notes: 1. Claude can make mistakes. 2. Due to prompt injection risks, only use it with code you trust", options: [{ number: 1, label: "Continue", selected: true }] };
    expect(requestCardsOf(cardsInput({ workers: [worker("s", { prompt: notes })] }), { workerId: "s" })[0]!.label).toBe("Needs you");
    const windowsTrust = { id: "w", kind: "startup" as const, provider: "claude", title: "Waiting for your choice", request: "Accessing workspace: C:\\Users\\mtwo", options: [{ number: 1, label: "No, exit", selected: true }, { number: 2, label: "Yes, I trust this folder" }] };
    expect(requestCardsOf(cardsInput({ workers: [worker("s", { prompt: windowsTrust })] }), { workerId: "s" })[0]!.label).toBe("Trust this folder?");
    const blocked = requestCardsOf(cardsInput({ workers: [worker("x", { needs_attention: true, summary: "Waiting on login" })] }), { workerId: "x" });
    expect(blocked[0]).toMatchObject({ label: "Needs you", body: { kind: "attention", detail: "Waiting on login" } });
  });

  test("the stack opens the oldest, or the one picked while it is open; an approval seals with its command", () => {
    const input = cardsInput({ workers: [
      worker("a", { delegated: true, approvals: [{ id: "1", tool: "Bash", summary: "git push", options: [{ id: "y", label: "Allow", scope: "once" }, { id: "n", label: "Deny", scope: "deny" }] }] }),
      worker("b", { delegated: true, needs_attention: true }),
    ] });
    const cards = requestCardsOf(input, { brain: true });
    expect(openCardKey(cards, null)).toBe("approval:a:1");
    expect(openCardKey(cards, "attention:b")).toBe("attention:b");
    expect(openCardKey(cards, "gone")).toBe("approval:a:1");
    expect(sealAction(cards[0]!, "Allow", false)).toEqual({ verb: "Approved", answer: "git push", mono: true });
    expect(sealAction(cards[0]!, "Deny", true)).toEqual({ verb: "Denied", answer: "git push", mono: true });
  });
});

describe("a terminal prompt's parts", () => {
  test("the command is the line that is not a sentence, wherever Claude prints the description; no approval boilerplate", () => {
    const below = "Fetch HTTP headers from example.edu\ncurl -sI https://example.edu\nThis command requires approval\nDo you want to proceed?";
    expect(promptParts(below)).toEqual({ question: "Do you want to proceed?", command: "curl -sI https://example.edu", notes: "Fetch HTTP headers from example.edu" });
    const above = "git push origin main\nPush the release branch\nDo you want to proceed?";
    expect(promptParts(above)).toEqual({ question: "Do you want to proceed?", command: "git push origin main", notes: "Push the release branch" });
  });
});

test("a prompt the daemon names: the card's command is the call's line, and lines that print it are not the description", () => {
  expect(promptParts("Read file\nRead(/etc/hostname)\nDo you want to proceed?", "/etc/hostname"))
    .toEqual({ question: "Do you want to proceed?", command: "/etc/hostname", notes: "Read file" });
  expect(promptParts("Fetch HTTP headers from example.org\ncurl -sI https://example.org\nThis command requires approval\n\nDo you want to proceed?", "curl -sI https://example.org"))
    .toEqual({ question: "Do you want to proceed?", command: "curl -sI https://example.org", notes: "Fetch HTTP headers from example.org" });
});

test("an older daemon's Tip wrapped by a narrow terminal goes whole, its tail is not taken for the command", () => {
  const request = 'Tip: auto mode handles these prompts for you — choose "switch to auto\nmode" below\nFetch HTTP headers from example.edu\ncurl -sI https://example.edu\nThis command requires approval\n\nDo you want to proceed?';
  expect(promptParts(request)).toEqual({ question: "Do you want to proceed?", command: "curl -sI https://example.edu", notes: "Fetch HTTP headers from example.edu" });
});

test("a Tip the daemon stripped but whose wrapped tail it left first: the tail is not the description", () => {
  expect(promptParts('mode" below\nFetch HTTP headers from example.edu\ncurl -sI https://example.edu\nThis command requires approval\n\nDo you want to proceed?', "curl -sI https://example.edu"))
    .toEqual({ question: "Do you want to proceed?", command: "curl -sI https://example.edu", notes: "Fetch HTTP headers from example.edu" });
});

test("an option row: the label up to the first ' · ', the rest its soft line; the agent's number and › dropped", () => {
  expect(optionParts("Yes, and switch to auto mode · auto mode handles these prompts for")).toEqual({ label: "Yes, and switch to auto mode", detail: "auto mode handles these prompts for", recommended: false });
  expect(optionParts("2. Yes, and don’t ask again for: curl * ›")).toEqual({ label: "Yes, and don’t ask again for: curl *", detail: "", recommended: false });
  expect(optionParts("No", "Tell Claude what to do instead")).toEqual({ label: "No", detail: "Tell Claude what to do instead", recommended: false });
});

test("the option an agent recommends ('(Recommended)' on its label) is a tag on the row, not its text", () => {
  expect(optionParts("14 days, fix billing (Recommended)")).toEqual({ label: "14 days, fix billing", detail: "", recommended: true });
  expect(optionParts("1. Ship it (recommended) · the tests are green")).toEqual({ label: "Ship it (recommended)", detail: "the tests are green", recommended: false });
  expect(optionParts("Ship it · the tests are green (Recommended)")).toEqual({ label: "Ship it", detail: "the tests are green", recommended: true });
});

describe("a stacked request row is cut in one place only (craft V02)", () => {
  test("a short ask keeps its source's name; a long one keeps the logo alone", () => {
    expect(stackedSourceFits(358, "Trust this folder?", "Search service")).toBe(true);
    expect(stackedSourceFits(358, "The pricing copy promises a 14-day trial, keep it?", "Pricing page rewrite")).toBe(false);
    expect(stackedSourceFits(null, "anything at all, however long it is", "Somewhere")).toBe(true);
    expect(stackedSourceFits(358, "Trust this folder?", "")).toBe(true);
  });
});
