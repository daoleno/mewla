import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, pairedTwo, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

describe("home's header", () => {
  test("one computer: the capsule says \"Brain\" alone, the cat its own button to the computer page; the composer says \"Tell Brain\", no ellipsis", async () => {
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost({ brain: {} }) });
    await app.waitFor("id:capsule", { timeout: 10_000 });
    await app.waitFor("text:Starting…", { timeout: 10_000 });
    // SPEC §11: the computer's name only with two or more computers.
    expect(app.shows("id:home-title")).toBe(true);
    expect(app.shows("id:home-computer")).toBe(false);
    expect(app.count("id:home-cat")).toBe(1);
    expect(app.shows("id:home-cat-sprite")).toBe(true);
    expect(app.shows("text:Tell Brain")).toBe(true);
    expect(app.shows("text:Tell Brain…")).toBe(false);
    // The cat is the door to the computer page, whose capsule is Back alone while its own title shows.
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page");
    await app.waitFor("id:capsule-collapsed");
    expect(app.shows("id:page-back")).toBe(true);
    expect(app.shows("id:page-title")).toBe(false);
  }, 20_000);

  test("two computers: the current one's name under \"Brain\" (SPEC §11 Home header)", async () => {
    const app = await open(APP, { platform: "android", storage: pairedTwo, network: expoTokenService, host: phoneHost({ brain: {} }) });
    await app.waitFor("id:home-computer", { timeout: 10_000 });
    expect(app.texts()).toContain("Desk");
  }, 20_000);
});

describe("Brain can't start", () => {
  // A Windows user's Brain ended at start and Chat said only "Brain can't start": the
  // computer's reason (how the agent ended, what it printed) is in Chat itself.
  test("Chat shows the computer's reason under the title", async () => {
    const detail = "Brain could not start on claude: claude exited less than a second after it started (exit code 127). It printed: mewla sh: claude: argument 4 holds a character.";
    const brain = { host_worker: null, host_problem: { code: "start_failed", executor: "claude", detail } };
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost({ brain }) });
    await app.waitFor("text:Brain can't start", { timeout: 10_000 });
    expect(app.texts()).toContain(detail);
  }, 20_000);

  // 12-12 fresh-install walk: Claude installed but never signed in. For a minute Brain's thread showed Claude's own
  // "Select login method" card; then the whole thread gave way to "Brain can't start" with no button, the person's
  // first message ("Not sent") and the card went with it, and the tray's Answer led back to that page.
  test("open but not ready: the thread stays (the agent's own question) with the reason and Open terminal under it", async () => {
    const detail = "Brain's claude session is open but not ready; Brain continues once it is. It shows: Select login method: / › 1. Claude account with subscription";
    const host = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-12-12T07:00:00.000Z" };
    const login = { id: "p-login", kind: "permission", provider: "claude", title: "Claude Code can be used with your Claude subscription or billed based on API usage through your Console account.",
      options: [{ number: 1, label: "Claude account with subscription", selected: true }, { number: 2, label: "Anthropic Console account" }] };
    const brain = { chat_thread_id: "t-now", host_worker: { ...host, prompt: login }, host_problem: { code: "not_ready", executor: "claude", detail, installed_executors: [] } };
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost({ brain }) });
    await app.waitFor("id:brain-cant-start-terminal", { timeout: 10_000 });
    expect(app.texts()).toContain("Brain can't start");
    expect(app.texts()).toContain(detail);
    // The agent's own question is still answerable in the thread.
    await app.waitFor("text:Claude account with subscription");
    expect(app.texts()).toContain("Brain asks");
    // No Use/Switch: nothing else is installed.
    expect(app.shows("id:brain-switch-executor")).toBe(false);
    await app.press("id:brain-cant-start-terminal");
    // Brain's terminal, where Claude's own sign-in (its link, its code) is answered.
    await app.waitFor("text:^C", { timeout: 10_000 });
  }, 20_000);

  // Owner 12-12: what is missing, one next step, the agent's own sign-in. Its sign-in screen (the computer says
  // sign_in) reads "Sign in to Claude Code" with one Sign in that opens Brain's terminal, where Claude's own login is.
  test("not signed in: \"Sign in to {agent}\" and one Sign in, no screen quote", async () => {
    const detail = "Brain's claude session is open but not ready; Brain continues once it is. It shows: Select login method:";
    const host = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-12-12T07:00:00.000Z" };
    const brain = { chat_thread_id: "t-now", host_worker: host, host_executor: { id: "claude", name: "claude" },
      host_problem: { code: "not_ready", executor: "claude", detail, installed_executors: [], sign_in: true } };
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost({ brain }) });
    await app.waitFor("id:brain-cant-start-terminal", { timeout: 10_000 });
    expect(app.texts()).toContain("Sign in to Claude Code");
    expect(app.texts()).toContain("Sign in");
    expect(app.texts()).not.toContain("Brain can't start");
    expect(app.texts()).not.toContain(detail);
    await app.press("id:brain-cant-start-terminal");
    await app.waitFor("text:^C", { timeout: 10_000 });
  }, 20_000);

  // The phone showed "Run mewla deps there" while the Mac app had install buttons: the phone gets the same buttons,
  // each the agent's own installer run on the computer.
  test("no agent on the computer: the phone offers the agents' own installers, as the Mac does", async () => {
    const detail = "Brain is set to run on claude, but claude is not installed on this computer. Run mewla deps there to install an agent; Brain starts by itself.";
    const brain = {
      host_worker: null, host_executor: { id: "claude", name: "claude" }, executors: [{ id: "claude", name: "claude" }], executor_states: {},
      host_problem: { code: "not_installed", executor: "claude", detail, installed_executors: [] },
      agent_installs: [{ id: "claude", name: "Claude Code", command: "mewla deps -agent claude" }, { id: "codex", name: "Codex", command: "mewla deps -agent codex" }],
    };
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost({ brain }) });
    await app.waitFor("id:mac-no-agent", { timeout: 10_000 });
    expect(app.texts()).toContain("No agent on this computer");
    expect(app.shows("id:mac-install-claude")).toBe(true);
    expect(app.shows("id:mac-install-codex")).toBe(true);
  }, 20_000);

  test("not installed with another agent here: the reason and its ways out (Use Codex, Switch executor), never the reason alone", async () => {
    const detail = "Brain is set to run on claude, but claude is not installed on this computer. Run mewla deps there to install an agent; Brain starts by itself.";
    const brain = {
      host_worker: null, host_executor: { id: "claude", name: "claude" },
      executors: [{ id: "claude", name: "claude" }, { id: "codex", name: "codex" }], executor_states: { claude: { installed: false }, codex: { installed: true } },
      host_problem: { code: "not_installed", executor: "claude", detail, suggest_executor: "codex", installed_executors: ["codex"] },
    };
    const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost({ brain }) });
    await app.waitFor("id:brain-use-suggested", { timeout: 10_000 });
    expect(app.texts()).toContain(detail);
    expect(app.shows("id:brain-switch-executor")).toBe(true);
    expect(app.shows("id:brain-cant-start-terminal")).toBe(false);
  }, 20_000);
});
