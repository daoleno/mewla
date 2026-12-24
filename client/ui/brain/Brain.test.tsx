import { describe, expect, open, test } from "nsh/test";
import { answering, pressUntil, pressWhenEnabled, typeUntil } from "../testing/fixtures";

// Brain's own things as components (soft-final/SPEC.md §1.3, §1.4, §1.6), driven on their own: the
// ⋯ menu and its pages, the can't-start notice, the thread states, and what the composer hosts.
const HARNESS = "./testing/Harness.tsx";

const claude = { id: "claude", name: "claude", provider: "claude", capabilities: { interactive_tty: true, structured_events: true } };
const codex = { id: "codex", name: "codex", provider: "codex", capabilities: { interactive_tty: true, structured_events: true } };
const pi = { id: "pi", name: "pi", provider: "pi", capabilities: { interactive_tty: true, structured_events: true } };
const grok = { id: "grok", name: "grok", provider: "grok", capabilities: { interactive_tty: true, structured_events: true } };
const switchable = { structured_events: true, model_profile_managed: true, model_profile_active_switch: true };
const hostWorker = { id: "brain-host", name: "Brain", status: "running", provider: "claude", cwd: "/home/me/brain", command: "claude", process_id: 42, started_at: 1_700_000_000_000, capabilities: switchable };
const brain = {
  chat_thread_id: "t-now",
  host_worker: hostWorker,
  host_executor: claude,
  executors: [claude, codex, pi, grok],
  executor_states: {
    claude: { installed: true },
    codex: { installed: true },
    pi: { installed: true },
    grok: { installed: false },
  },
};
const runtime = { session_id: "brain-host", client: "claude", connection_id: "c1", connection_name: "Anthropic", model_id: "claude-sonnet-5-6", reasoning_effort: "high", reasoning_efforts: ["low", "high"], credential_ready: true, hot_switchable: true };
const catalog = { revision: 1, connections: [{ id: "c1", name: "Anthropic", clients: ["claude"], credential_ready: true, advanced: false }], defaults: { claude: { connection_id: "c1" } }, presets: [], models: { c1: [{ id: "claude-sonnet-5-6", available: true, source: "catalog" }] } };

type Answer = (body: Record<string, unknown>) => unknown;

function computer(params: Record<string, unknown>, answers: Record<string, Answer> = {}, handlers: Record<string, (data: any) => unknown> = {}) {
  const asked: { type: string; body: Record<string, unknown> }[] = [];
  const all: Record<string, Answer> = { get_thread_runtime: () => ({ runtime }), list_providers: () => catalog, ...answers };
  return {
    asked,
    of: (type: string) => asked.filter((entry) => entry.type === type).map((entry) => entry.body),
    host: {
      params: { brain, ...params },
      handlers: {
        "app.daemon": ({ type, body }: { type: string; body: Record<string, unknown> }) => {
          asked.push({ type, body });
          const answer = all[type];
          return answer ? answer(body) : { error: `unexpected ${type}` };
        },
        ...handlers,
      },
    },
  };
}

/** What the callbacks heard, in order (`harness-out`). */
const said = (app: { texts(): string[] }) => (app.texts().find((text) => text.startsWith("out:")) ?? "out:").slice(4);

async function menu(c: ReturnType<typeof computer>) {
  const app = await open(HARNESS, { platform: "android", host: c.host });
  await app.press("id:harness-open");
  await app.waitFor("id:brain-menu-sheet");
  return app;
}

describe("Brain's menu (§1.6)", () => {
  test("its rows in order, Model showing the model and effort; a row it cannot do is not drawn", async () => {
    const c = computer({ threadLoaded: false });
    const app = await menu(c);
    // Brain's thread has not loaded: no New chat row yet.
    expect(app.texts().filter((text) => ["Open terminal", "Browse workspace", "Switch executor", "Model", "New chat"].includes(text)))
      .toEqual(["Open terminal", "Browse workspace", "Switch executor", "Model"]);
    await app.waitFor("text:claude-sonnet-5-6 · High");
    expect(app.shows("id:brain-menu-new-chat")).toBe(false);
    expect(app.enabled("id:brain-menu-model")).toBe(true);
  }, 20_000);

  test("Open terminal and Browse workspace close the menu and go where the host says", async () => {
    const app = await menu(computer({}));
    await app.press("id:brain-menu-terminal");
    await app.waitFor("text:closed");
    expect(said(app)).toBe("terminal:brain-host");
    await app.press("id:harness-open");
    await app.press("id:brain-menu-workspace");
    await app.waitUntil(() => said(app) === "terminal:brain-host | workspace");
  }, 20_000);

  test("Switch executor: the installed agents with the install line; a refusal says the computer's words", async () => {
    const c = computer({}, { brain_set_executor: () => ({ error: "brain host executor is locked by environment override" }) });
    const app = await menu(c);
    await app.press("id:brain-menu-executor");
    await app.waitFor("id:brain-host-panel");
    expect(app.texts()).toContain("Brain host");
    expect(app.shows("id:brain-executor-claude")).toBe(true);
    expect(app.shows("id:brain-executor-codex")).toBe(true);
    expect(app.shows("id:brain-executor-pi")).toBe(true);
    expect(app.shows("id:brain-executor-grok")).toBe(false);
    expect(app.shows("id:brain-executor-install")).toBe(true);
    // One line per agent, by product name; nothing about its sign-in.
    for (const text of ["Claude Code", "Codex", "Pi"]) expect(app.texts()).toContain(text);
    expect(app.texts().some((t) => /sign/i.test(t))).toBe(false);
    await app.press("id:brain-executor-codex");
    await app.waitFor("id:brain-executor-error");
    expect(app.texts()).toContain("brain host executor is locked by environment override");
    expect(c.of("brain_set_executor").at(-1)).toMatchObject({ executor_id: "codex" });
    // Back returns to the menu.
    await app.press("id:brain-menu-back");
    await app.waitFor("id:brain-menu-terminal");
  }, 20_000);

  test("a switch the computer keeps is done when the new host shows up: the menu closes", async () => {
    const c = computer({}, { brain_set_executor: () => ({ brain }) });
    const app = await menu(c);
    await app.press("id:brain-menu-executor");
    await app.press("id:brain-executor-codex");
    await app.waitFor("text:Switching…");
    await app.host.send("app.snapshot", { ...brain, host_executor: codex, host_worker: { ...hostWorker, provider: "codex" } });
    await app.waitFor("text:closed");
    await app.waitUntil(() => said(app) === "switched");
  }, 20_000);

  test("Model opens the Model & Effort panel for Brain's own Session, in the same sheet", async () => {
    const c = computer({});
    const app = await menu(c);
    await app.press("id:brain-menu-model");
    await app.waitFor("id:model-row-claude-sonnet-5-6");
    expect(c.of("get_thread_runtime").at(-1)).toMatchObject({ worker_id: "brain-host" });
  }, 20_000);

  test("Codex host switched from Claude reveals Model once ready, holds a working switch, and surfaces errors", async () => {
    const codexNativeModels = [
      { id: "gpt-6.2-sol", display_name: "GPT-6.2-Sol", available: true, source: "codex_native", reasoning_efforts: ["low", "medium", "high"], reasoning_effort_default: "low" },
      { id: "gpt-6.3-astra", display_name: "GPT-6.3-Astra", available: true, source: "codex_native", reasoning_efforts: ["low", "medium", "high"], reasoning_effort_default: "low" },
    ];
    let currentRuntime: Record<string, unknown> = {
      session_id: "brain-codex",
      client: "codex",
      connection_id: "codex",
      connection_name: "Codex",
      provider_label: "Codex",
      model_id: "gpt-6.2-sol",
      reasoning_effort: "low",
      reasoning_effort_default: "low",
      reasoning_efforts: ["low", "medium", "high"],
      credential_ready: true,
      hot_switchable: true,
      native_models: codexNativeModels,
    };
    let rejectNextSwitch = false;
    const c = computer({}, {
      brain_set_executor: () => ({ brain }),
      get_thread_runtime: ({ worker_id }) => ({ runtime: worker_id === "brain-codex" ? currentRuntime : runtime }),
      set_thread_runtime: ({ runtime: picked }) => {
        if (rejectNextSwitch) return { error: 'Codex has no model "gpt-6.3-astra"' };
        const req = picked as { model_id: string; effect?: string };
        currentRuntime = { ...currentRuntime, pending_model_id: req.model_id, pending_reasoning_effort: req.effect };
        return { runtime: currentRuntime, persistence_outcome: "applied", persistence_durable: true };
      },
    });
    const app = await menu(c);
    // Switch from Claude to Codex; Codex initially appears before app-server announces its thread (active_switch=false).
    await app.press("id:brain-menu-executor");
    await app.press("id:brain-executor-codex");
    await app.host.send("app.snapshot", {
      ...brain,
      host_executor: codex,
      host_worker: { ...hostWorker, id: "brain-codex", provider: "codex", command: "codex --model gpt-6.2-sol", capabilities: { structured_events: true, model_profile_managed: true, model_profile_active_switch: false } },
    });
    await app.waitFor("text:closed");

    // Reopen Brain menu before app-server is ready: Model is hidden.
    await app.press("id:harness-open");
    await app.waitFor("id:brain-menu-sheet");
    expect(app.shows("id:brain-menu-model")).toBe(false);

    // Daemon pushes refreshed brain_snapshot once Codex app-server connects and announces its thread.
    await app.host.send("app.snapshot", {
      ...brain,
      host_executor: codex,
      host_worker: { ...hostWorker, id: "brain-codex", provider: "codex", command: "codex --model gpt-6.2-sol", capabilities: switchable },
    });
    await app.waitFor("id:brain-menu-model");
    await app.waitFor("text:GPT-6.2-Sol · Low");

    // Open Model panel, pick GPT-6.3-Astra -> High while Codex is working (held until turn ends).
    await app.press("id:brain-menu-model");
    await app.waitFor("id:model-row-gpt-6.3-astra");
    await app.press("id:model-row-gpt-6.3-astra");
    await app.waitFor("id:effect-row-high");
    await app.press("id:effect-row-high");
    await app.waitFor("id:model-switch-note");
    expect(app.texts().some((text) => text.includes("after this turn"))).toBe(true);

    // Refused switch surfaces a visible problem instead of silently failing.
    rejectNextSwitch = true;
    await app.press("id:model-row-gpt-6.3-astra");
    await app.waitFor("id:effect-row-medium");
    await app.press("id:effect-row-medium");
    await app.waitFor("id:model-problem");
    expect(app.texts()).toContain('Codex has no model "gpt-6.3-astra"');
  }, 25_000);

  test("New chat asks first; a refused one says it could not start one", async () => {
    const c = computer({}, { brain_chat_new: () => ({ error: "Brain is busy" }) });
    const app = await menu(c);
    app.onDialog(() => "Cancel");
    await answering(app, () => app.press("id:brain-menu-new-chat"));
    expect(app.dialogs().at(-1)?.title).toBe("Start a new chat?");
    expect(c.of("brain_chat_new")).toHaveLength(0);
    await app.press("id:harness-open");
    app.onDialog(() => "New chat");
    await answering(app, () => app.press("id:brain-menu-new-chat"));
    await app.waitUntil(() => said(app) === "notice:Couldn't start a new chat");
    expect(c.of("brain_chat_new")).toHaveLength(1);
  }, 20_000);
});

describe("Brain's states (§1.3)", () => {
  const problem = { code: "not_ready", executor: "pi", detail: "Brain's agent session is open but not ready; Brain continues once it is. It shows: Please log in / Press Enter to open the browser", installed_executors: ["claude", "codex"] };
  const cantStart = { ...brain, host_worker: null, host_executor: pi, host_problem: { ...problem, suggest_executor: "claude" } };

  test("Brain can't start: the computer's reason, Use {suggested} switches to it, and Switch executor is there too", async () => {
    const c = computer({ view: "cant-start", brain: cantStart }, { brain_set_executor: () => ({ brain: cantStart }) });
    const app = await open(HARNESS, { platform: "android", host: c.host });
    await app.waitFor("text:Brain can't start");
    expect(app.texts()).toContain(problem.detail);
    expect(app.texts()).toContain("Use Claude Code");
    await app.press("id:brain-switch-executor");
    await app.waitUntil(() => said(app) === "switch-executor");
    await app.press("id:brain-use-suggested");
    await app.waitFor("text:Switching…");
    expect(c.of("brain_set_executor").at(-1)).toMatchObject({ executor_id: "claude" });
    await app.host.send("app.snapshot", brain);
    await app.waitFor("id:brain-cant-start", { state: "gone" });
    await app.waitUntil(() => said(app) === "switch-executor | switched");
  }, 20_000);

  test("a test copy's Brain is off: it says so, and offers no agent to switch to", async () => {
    const off = { ...brain, host_worker: null, host_executor: { id: "none", name: "none" }, host_problem: { code: "off", executor: "none", detail: "Brain is off in this test copy: it has no agent and answers nothing.", installed_executors: [] } };
    const c = computer({ view: "cant-start", brain: off });
    const app = await open(HARNESS, { platform: "android", host: c.host });
    await app.waitFor("text:Brain is off");
    expect(app.texts()).toContain(off.host_problem.detail);
    expect(app.texts()).not.toContain("Brain can't start");
    expect(app.shows("id:brain-switch-executor")).toBe(false);
    expect(app.shows("id:brain-use-suggested")).toBe(false);
  }, 20_000);

  test("Brain can't start, a refused switch: the computer's words under the buttons", async () => {
    const c = computer({ view: "cant-start", brain: cantStart }, { brain_set_executor: () => ({ error: "claude is not installed" }) });
    const app = await open(HARNESS, { platform: "android", host: c.host });
    await app.press("id:brain-use-suggested");
    await app.waitFor("id:brain-cant-start-error");
    expect(app.texts()).toContain("claude is not installed");
  }, 20_000);

  test("chat isn't available for an agent without chat events: Open terminal, Switch executor", async () => {
    const plain = { id: "plain", name: "plain", provider: "custom", capabilities: { interactive_tty: true, structured_events: false } };
    const c = computer({ view: "unavailable", brain: { ...brain, host_executor: plain } });
    const app = await open(HARNESS, { platform: "android", host: c.host });
    await app.waitFor("text:Chat isn't available for plain");
    await app.press("id:brain-open-terminal");
    await app.press("id:brain-switch-executor");
    await app.waitUntil(() => said(app) === "terminal:brain-host | switch-executor");
  }, 20_000);

  test("a chat that did not load: Try again, Open terminal", async () => {
    const app = await open(HARNESS, { platform: "android", host: computer({ view: "failed" }).host });
    await app.waitFor("text:Couldn't load the chat");
    await app.press("id:brain-chat-try-again");
    await app.press("id:brain-chat-open-terminal");
    await app.waitUntil(() => said(app) === "reload | terminal:brain-host");
  }, 20_000);
});

describe("Brain's composer (§1.4)", () => {
  test("+ › Files: the picked file goes with the message", async () => {
    const c = computer({ view: "composer" }, {}, {
      "secure.get": () => null,
      "secure.set": () => undefined,
      "secure.remove": () => undefined,
      "files.pick": () => [{ uri: "content://picker/shot.png", name: "shot.png", mimeType: "image/png", size: 2048 }],
      "files.upload": () => Promise.resolve().then(() => ({ status: 200, body: JSON.stringify({ path: "/state/uploads/shot.png", name: "shot.png" }) })),
      "files.cancel": () => null,
    });
    const app = await open(HARNESS, { platform: "android", host: c.host });
    await pressUntil(app, "id:composer-plus", "id:attach-files");
    // Under a full suite's load a press or the first keys after a sheet closes can be lost: each step waits for what it does.
    await pressUntil(app, "id:attach-files", "id:attachment-state-ready");
    await typeUntil(app, "id:composer", "What is on this screen?", "id:send");
    await pressWhenEnabled(app, "id:send");
    await app.waitUntil(() => said(app) === "send:What is on this screen? +/state/uploads/shot.png");
  }, 20_000);

  test("typing @ lists the installed agents; a pick puts its handle in the message and the next key goes after it", async () => {
    const app = await open(HARNESS, { platform: "android", host: computer({ view: "composer" }).host });
    await app.type("id:composer", "Ask @");
    await app.waitFor("id:brain-mention-panel");
    expect(app.shows("id:brain-mention-claude")).toBe(true);
    expect(app.shows("id:brain-mention-codex")).toBe(true);
    expect(app.shows("id:brain-mention-pi")).toBe(true);
    expect(app.shows("id:brain-mention-grok")).toBe(false);
    expect(app.texts()).toContain("@codex");
    await app.type("id:composer", "co");
    await app.waitUntil(() => !app.shows("id:brain-mention-claude"));
    await app.press("id:brain-mention-codex");
    await app.waitUntil(() => app.value("id:composer") === "Ask @codex ");
    expect(app.shows("id:brain-mention-panel")).toBe(false);
    await app.type("id:composer", "now");
    await app.waitUntil(() => app.value("id:composer") === "Ask @codex now");
  }, 20_000);

  test("on Codex, a typed / is plain text: no list, and /status goes out as typed", async () => {
    const c = computer({ view: "composer", brain: { ...brain, host_worker: { ...hostWorker, provider: "codex" }, host_executor: codex } }, {});
    const app = await open(HARNESS, { platform: "android", host: c.host });
    await typeUntil(app, "id:composer", "/status", "id:send");
    expect(app.texts()).not.toContain("Search commands");
    await pressWhenEnabled(app, "id:send");
    await app.waitUntil(() => said(app) === "send:/status");
    expect(c.of("codex_slash_commands")).toHaveLength(0);
    expect(c.of("codex_status")).toHaveLength(0);
  }, 20_000);

  // Owner 12-17 (composer.png): a long draft sat in a column after "+", every line ~100 px in from the pill's edge.
  for (const platform of ["android", "macos"] as const) {
    test(`${platform}: a draft past one line takes the whole width, "+" and Send on the row under it; empty, one row again`, async () => {
      const app = await open(HARNESS, { platform, width: platform === "macos" ? 1280 : 390, height: 800, host: computer({ view: "composer" }).host });
      await app.waitFor("id:composer");
      await app.type("id:composer", "One line");
      await app.wait(200);
      // One line: "+", the field and Send in one row.
      expect(app.count("id:composer-tools")).toBe(0);
      const row = app.layout("id:composer")!;
      expect(app.layout("id:composer-plus")!.x + app.layout("id:composer-plus")!.width).toBeLessThanOrEqual(row.x);
      await app.type("id:composer", "\nand a second");
      await app.waitFor("id:composer-tools");
      const pill = app.layout("id:composer-field")!;
      const field = app.layout("id:composer")!;
      const plus = app.layout("id:composer-plus")!;
      const send = app.layout("id:send")!;
      // The text starts at the pill's own inset, not after "+"; "+" and Send sit under the text, at its two ends.
      expect(field.x - pill.x).toBeLessThanOrEqual(16);
      expect(field.width).toBeGreaterThan(pill.width - 24);
      expect(plus.y).toBeGreaterThanOrEqual(field.y + field.height - 1);
      expect(send.y).toBeGreaterThanOrEqual(field.y + field.height - 1);
      expect(plus.x).toBeLessThan(send.x);
      await app.clear("id:composer");
      await app.waitUntil(() => app.count("id:composer-tools") === 0);
      // A long paragraph that wraps opens it as well, with no newline in it.
      await app.type("id:composer", "word ".repeat(platform === "macos" ? 120 : 30).trim());
      await app.waitFor("id:composer-tools");
    }, 20_000);
  }

  // Owner 12-17 23:59 (Android, a 3-line Chinese draft): a blank line under the text. The phone's input draws its lines at the
  // font's own pitch (NSH's Android InputBox sets a size only, never a line height), while the frame is sized at the style's
  // leading: at `text-body`'s 24 every line left 4 pt blank, 16 pt under four lines. The frame now counts 22 a line (the pitch
  // of the phone fonts on the lane phone and the owner's), and the open field keeps 6 pt under its last line, not 14.
  test("android: an open draft's box is its lines at 22 plus 14 above and 6 below", async () => {
    const app = await open(HARNESS, { platform: "android", width: 390, height: 800, host: computer({ view: "composer" }).host });
    await app.waitFor("id:composer");
    await app.type("id:composer", "one\ntwo\nthree");
    await app.waitFor("id:composer-tools");
    await app.wait(200);
    expect(app.layout("id:composer")!.height).toBe(3 * 22 + 14 + 6);
    await app.type("id:composer", "\nfour");
    await app.wait(200);
    expect(app.layout("id:composer")!.height).toBe(4 * 22 + 14 + 6);
  }, 20_000);

  test("a composer that cannot send says why and sends nothing", async () => {
    const app = await open(HARNESS, { platform: "android", host: computer({ view: "composer", blocked: "Chat isn't available" }).host });
    await app.waitFor("text:Chat isn't available");
    expect(app.enabled("id:send")).toBe(false);
  }, 20_000);
});
