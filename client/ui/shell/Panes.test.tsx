import { describe, expect, open, test } from "nsh/test";
import { paired, pairedTwo, phoneHost, settle } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

/** The page host of a browser the computer serves (client/ui/web/host.js), as a test plays it. */
function webHost(daemon: Record<string, unknown> = { brain: {} }, initial: { path: string; state: unknown } = { path: "/", state: null }) {
  const secure = new Map<string, string>();
  return {
    params: { daemon },
    handlers: {
      "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
      "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
      "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
      "app.origin": "http://127.0.0.1:1",
      "links.initial": null,
      "app.testFrame": null,
      "web.initialPath": initial,
      "web.setLocation": null,
    },
  };
}

const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const reply = { id: "a1", seq: 1, timestamp: new Date().toISOString(), kind: "assistant_message", role: "assistant", body: "I wrote [the plan](/home/me/worklog/plan.md) and [the notes](/home/me/worklog/notes.md)." };
const brainWithFiles = { brain: { chat_thread_id: "t-now", host_worker }, conversations: { "brain-host": [reply] } };
const laptop = { platform: "web" as const, width: 1512, height: 860, storage: paired };

/** The first computer's agent display (w1, its Session running), up while `up` says. */
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const screenNetwork = (up: () => boolean = () => true) => ({
  "GET http://127.0.0.1:1/display": () => json({ displays: up() ? [{ id: "w1", width: 1600, height: 1000, apps: 0, browser: 1, idle_s: 0 }] : [], available: true, video: "webrtc" }),
  "GET http://127.0.0.1:1/screen?video=webrtc": json({ supported: false, platform: "linux", name: "Desk", ready: false, video: "webrtc" }),
});
const running = { id: "w1", name: "api", status: "running", cwd: "/home/me/api", command: "claude", provider: "claude", started_at: 1, updated_at: Date.now() };

type App = Awaited<ReturnType<typeof open>>;
const right = (app: App) => app.layout("id:right-pane")!;
const overlaps = (a: { x: number; y: number; width: number; height: number }, b: { x: number; y: number; width: number; height: number }) =>
  a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;

describe("hiding the panes on a desktop window (client/DESIGN.md, Hiding the panes)", () => {
  test("the left toggle hides the pane: no room kept, the right pane takes the window; shown again at the width the person dragged", async () => {
    const app = await open(APP, { ...laptop, storage: { ...paired, "mewla.wide.paneWidth": "300" }, host: webHost(brainWithFiles) });
    await app.waitFor("id:pane-toggle-left", { timeout: 10_000 });
    await settle(app);
    expect(Math.round(app.layout("id:left-pane")!.width)).toBe(300);
    // Nothing open beside Brain: nothing for a right toggle.
    expect(app.shows("id:pane-toggle-right")).toBe(false);
    await app.press("id:pane-toggle-left");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    expect(app.storage()["mewla.wide.leftHidden"]).toBe("1");
    await app.waitUntil(() => Math.round(right(app).x) === 0 && Math.round(right(app).width) === 1512);
    // Still findable, where the pane's edge was: at the window's top left, clear of Brain's header.
    expect(app.shows("id:pane-toggle-left")).toBe(true);
    const toggle = app.layout("id:pane-toggle-left")!;
    expect(toggle.x).toBeLessThan(20);
    expect(overlaps(toggle, app.layout("id:home-header >> text:Brain")!)).toBe(false);
    await app.press("id:pane-toggle-left");
    await app.waitFor("id:left-pane");
    expect(app.storage()["mewla.wide.leftHidden"]).toBeUndefined();
    await app.waitUntil(() => Math.round(app.layout("id:left-pane")!.width) === 300);
    expect(app.storage()["mewla.wide.paneWidth"]).toBe("300");
  }, 30_000);

  test("the pane hidden with a preview beside Brain: the toggle stays clear of Brain's title in two columns (1280) and with room to spare (1512)", async () => {
    for (const [width, height] of [[1512, 860], [1280, 800]]) {
      const app = await open(APP, { ...laptop, width, height, host: webHost(brainWithFiles) });
      await app.waitFor("text:the plan", { timeout: 10_000 });
      await settle(app);
      await app.press("id:pane-toggle-left");
      await app.waitUntil(() => !app.shows("id:left-pane"));
      await app.press("text:the plan");
      await app.waitFor("id:beside-pane >> id:file-preview", { timeout: 10_000 });
      await settle(app);
      expect(app.shows("id:home-header >> text:Brain")).toBe(true);
      expect(overlaps(app.layout("id:pane-toggle-left")!, app.layout("id:home-header >> text:Brain")!)).toBe(false);
    }
  }, 40_000);

  test("the left toggle never moves up or down: one centre line with the titles beside it, at 1512 and 1280, one column or two, pressed fast", async () => {
    for (const [width, height] of [[1512, 860], [1280, 800]]) {
      const app = await open(APP, { ...laptop, width, height, host: webHost(brainWithFiles) });
      await app.waitFor("text:the plan", { timeout: 10_000 });
      await settle(app);
      const middle = (selector: string) => {
        const at = app.layout(selector)!;
        return at.y + at.height / 2;
      };
      const line = middle("id:pane-toggle-left");
      // The top bar's centre line (52): the cat row beside the toggle, then Brain's title once the pane goes. Shown,
      // the toggle is at the pane header's far end, clear of the cat and the name (owner 12-17); hidden, at the window's edge.
      expect(line).toBe(26);
      expect(middle("id:pane-header")).toBe(line);
      expect(middle("id:pane-header >> id:home-cat")).toBe(line);
      const pane = app.layout("id:left-pane")!;
      const shownAt = app.layout("id:pane-toggle-left")!;
      expect(shownAt.x).toBe(pane.x + pane.width - 12 - shownAt.width);
      expect(overlaps(shownAt, app.layout("id:pane-header >> id:home-cat")!)).toBe(false);
      expect(shownAt.x).toBeGreaterThanOrEqual(app.layout("id:pane-computer")!.x + app.layout("id:pane-computer")!.width);
      const seen: number[] = [];
      for (let press = 0; press < 6; press += 1) {
        await app.press("id:pane-toggle-left");
        seen.push(app.layout("id:pane-toggle-left")!.y);
      }
      expect(new Set(seen)).toEqual(new Set([8]));
      await app.press("id:pane-toggle-left");
      await app.waitUntil(() => !app.shows("id:left-pane"));
      expect(middle("id:home-header >> text:Brain")).toBe(line);
      // Two columns: Brain's thread and a preview beside it; the right toggle on the same line as the preview's title.
      await app.press("text:the plan");
      await app.waitFor("id:beside-pane >> id:file-preview", { timeout: 10_000 });
      expect(middle("id:pane-toggle-left")).toBe(line);
      expect(middle("id:pane-toggle-right")).toBe(line);
      expect(middle("id:beside-pane >> text:plan.md")).toBe(line);
      await app.press("id:pane-toggle-left");
      await app.waitFor("id:left-pane");
      expect(middle("id:pane-toggle-left")).toBe(line);
      expect(middle("id:pane-header")).toBe(line);
      expect(middle("id:pane-header >> id:home-cat")).toBe(line);
    }
  }, 40_000);

  test("the four combinations, each independent; the preview, its stack and the draft are kept while hidden; × still closes", async () => {
    const app = await open(APP, { ...laptop, host: webHost(brainWithFiles) });
    await app.waitFor("text:the plan", { timeout: 10_000 });
    await app.press("text:the plan");
    await app.waitFor("id:beside-pane >> id:file-preview", { timeout: 10_000 });
    await app.press("text:the notes");
    await app.waitUntil(() => app.shows("id:beside-pane >> id:page-back"));
    await app.type("id:composer", "a draft kept");
    await app.waitFor("id:pane-toggle-right");
    // The right toggle stands at the window's end, clear of the preview's ×.
    expect(overlaps(app.layout("id:pane-toggle-right")!, app.layout("id:beside-pane >> id:page-close")!)).toBe(false);
    const states: [boolean, boolean][] = [];
    for (const press of ["right", "left", "right", "left"] as const) {
      await app.press(`id:pane-toggle-${press}`);
      await app.wait(200);
      states.push([app.shows("id:left-pane"), app.shows("id:beside-pane")]);
    }
    // Right hidden; both hidden; left hidden only; both shown.
    expect(states).toEqual([[true, false], [false, false], [false, true], [true, true]]);
    // What was beside Brain is as it was: the second file over the first, its Back still there; the draft too.
    expect(app.shows("id:beside-pane >> id:page-back")).toBe(true);
    expect(app.shows("text:a draft kept")).toBe(true);
    await app.press("id:beside-pane >> id:page-back");
    await app.waitUntil(() => !app.shows("id:beside-pane >> id:page-back"));
    // Closing is not hiding: × closes the previews, and the right toggle goes with them.
    await app.press("id:beside-pane >> id:page-close");
    await app.waitUntil(() => !app.shows("id:beside-pane") && !app.shows("id:pane-toggle-right"));
  }, 40_000);

  test("a preview the person opens shows a hidden right column; the keys hide and show both panes", async () => {
    const app = await open(APP, { ...laptop, host: webHost(brainWithFiles) });
    await app.waitFor("text:the plan", { timeout: 10_000 });
    await app.press("text:the plan");
    await app.waitFor("id:beside-pane >> id:file-preview", { timeout: 10_000 });
    await app.keyboard.press("mod+shift+\\");
    await app.waitUntil(() => !app.shows("id:beside-pane"));
    expect(app.storage()["mewla.wide.rightHidden"]).toBe("1");
    await app.keyboard.press("mod+\\");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    // Opened by the person: it comes back with what they opened.
    await app.press("text:the notes");
    await app.waitFor("id:beside-pane >> id:file-preview", { timeout: 10_000 });
    expect(app.storage()["mewla.wide.rightHidden"]).toBeUndefined();
    await app.keyboard.press("mod+\\");
    await app.waitFor("id:left-pane");
  }, 30_000);

  test("reopened at a preview's URL with the right column hidden: it stays hidden, the choice kept (a restore is not the person opening it)", async () => {
    const first = await open(APP, { ...laptop, host: webHost(brainWithFiles) });
    await first.waitFor("text:the plan", { timeout: 10_000 });
    await first.press("text:the plan");
    await first.waitFor("id:beside-pane >> id:file-preview", { timeout: 10_000 });
    // A preview has no path of its own: the reload finds it in the history entry's state, as a browser keeps it.
    const located = () => first.host.calls().filter((call) => call.name === "web.setLocation").map((call) => call.data as { path: string; state: unknown });
    await first.waitUntil(() => JSON.stringify(located().at(-1)?.state ?? null).includes("files-preview"));
    const entry = located().at(-1)!;
    const app = await open(APP, { ...laptop, storage: { ...paired, "mewla.wide.rightHidden": "1" }, host: webHost(brainWithFiles, { path: entry.path, state: entry.state }) });
    await app.waitFor("id:pane-toggle-right", { timeout: 10_000 });
    await settle(app);
    expect(app.shows("id:beside-pane")).toBe(false);
    expect(app.storage()["mewla.wide.rightHidden"]).toBe("1");
    await app.press("id:pane-toggle-right");
    await app.waitFor("id:beside-pane >> id:file-preview", { timeout: 10_000 });
  }, 30_000);

  test("the keys work from the message box too, and what is typed stays", async () => {
    const app = await open(APP, { ...laptop, host: webHost(brainWithFiles) });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.type("id:composer", "half a thought");
    await app.keyboard.press("mod+\\");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    expect(app.value("id:composer")).toBe("half a thought");
    await app.keyboard.press("mod+\\");
    await app.waitFor("id:left-pane");
  }, 30_000);

  test("each toggle says what pressing it does, and whether its pane is open; the palette offers the same", async () => {
    const app = await open(APP, { ...laptop, host: webHost(brainWithFiles) });
    await app.waitFor("id:pane-toggle-left", { timeout: 10_000 });
    await settle(app);
    expect(app.accessibility("id:pane-toggle-left")).toMatchObject({ name: "Hide left pane", expanded: true });
    await app.press("id:pane-toggle-left");
    await app.waitUntil(() => app.accessibility("id:pane-toggle-left")?.name.startsWith("Show left pane") === true);
    expect(app.accessibility("id:pane-toggle-left")?.expanded).toBe(false);
    await app.keyboard.press("mod+k");
    await app.waitFor("id:palette");
    await app.type("id:palette-command", "left pane");
    await app.waitFor("text:Show left pane");
    await app.keyboard.press("enter");
    await app.waitFor("id:left-pane");
  }, 30_000);

  test("a narrow window leaves the pane out by itself and never writes the choice; widened, it is as the person left it", async () => {
    const app = await open(APP, { ...laptop, storage: { ...paired, "mewla.wide.leftHidden": "1" }, host: webHost() });
    // Kept from before (a reload, the app opened again): hidden from the start.
    await app.waitFor("id:pane-toggle-left", { timeout: 10_000 });
    await settle(app);
    expect(app.shows("id:left-pane")).toBe(false);
    await app.setViewport(800, 900);
    await app.waitUntil(() => !app.shows("id:pane-toggle-left"));
    // The phone's frame below 1024: the header's own cat and state control, as before.
    expect(app.shows("id:home-cat")).toBe(true);
    expect(app.storage()["mewla.wide.leftHidden"]).toBe("1");
    await app.setViewport(1512, 860);
    await app.waitFor("id:pane-toggle-left");
    expect(app.shows("id:left-pane")).toBe(false);
    await app.press("id:pane-toggle-left");
    await app.waitFor("id:left-pane");
    await app.setViewport(800, 900);
    await app.waitUntil(() => !app.shows("id:left-pane"));
    await app.setViewport(1512, 860);
    await app.waitFor("id:left-pane");
  }, 30_000);

  test("an agent's screen in its strip is the right column's: hidden it is not drawn (not over the thread), shown again in its strip", async () => {
    const app = await open(APP, { ...laptop, storage: { ...paired, "mewla.wide.paneWidth": "280" }, network: screenNetwork(), host: webHost({ ...brainWithFiles, worker_sessions: [running] }) });
    await app.waitFor("id:screen-float", { timeout: 10_000 });
    await app.waitFor("id:pane-toggle-right");
    // The strip leaves the top bar to the toggle.
    expect(overlaps(app.layout("id:pane-toggle-right")!, app.layout("id:screen-float")!)).toBe(false);
    await app.press("id:pane-toggle-right");
    await app.waitUntil(() => !app.shows("id:screen-float"));
    await app.waitUntil(() => !app.shows("id:screen-slot"));
    expect(app.shows("id:pane-toggle-right")).toBe(true);
    await app.waitUntil(() => Math.round(right(app).width) > 1000 && !app.shows("id:screen-handle-x"));
    await app.press("id:pane-toggle-right");
    await app.waitFor("id:screen-float");
    await app.waitFor("id:screen-handle-x");
  }, 30_000);

  test("the pane hidden, nothing beside: Brain's title stays over its content (the toggle's room is only added where it reaches it), at 1512 and 2560", async () => {
    for (const [width, height] of [[1512, 860], [2560, 1440]]) {
      const app = await open(APP, { ...laptop, width, height, host: webHost(brainWithFiles) });
      await app.waitFor("text:the plan", { timeout: 10_000 });
      await settle(app);
      await app.press("id:pane-toggle-left");
      await app.waitUntil(() => !app.shows("id:left-pane"));
      await settle(app);
      const header = app.layout("id:home-header")!;
      expect(app.layout("id:home-header >> text:Brain")!.x).toBe(header.x + 16);
      expect(overlaps(app.layout("id:pane-toggle-left")!, app.layout("id:home-header >> text:Brain")!)).toBe(false);
    }
  }, 40_000);

  test("the pane hidden with an agent's screen in its strip: the toggle stays clear of Brain's title (the strip narrows the thread)", async () => {
    const app = await open(APP, { ...laptop, width: 1280, height: 800, network: screenNetwork(), host: webHost({ ...brainWithFiles, worker_sessions: [running] }) });
    await app.waitFor("id:screen-float", { timeout: 10_000 });
    await settle(app);
    await app.press("id:pane-toggle-left");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    await settle(app);
    expect(overlaps(app.layout("id:pane-toggle-left")!, app.layout("id:home-header >> text:Brain")!)).toBe(false);
  }, 30_000);

  test("the focus in the screen in the right column goes to the right toggle when the column hides; the message box keeps its own", async () => {
    const app = await open(APP, { ...laptop, network: screenNetwork(), host: webHost({ ...brainWithFiles, worker_sessions: [running] }) });
    await app.waitFor("id:screen-float", { timeout: 10_000 });
    // Backwards from the top: the right toggle, the left toggle, the window's Open, then a control of the window
    // that a Space leaves as it is (its title).
    await app.waitFor("id:screen-float-title");
    for (let step = 0; step < 4; step += 1) await app.keyboard.press("shift+tab");
    await app.keyboard.press("space");
    expect(app.shows("id:screen-float") && !app.shows("id:screen") && app.storage()["mewla.wide.rightHidden"] === undefined && app.shows("id:left-pane")).toBe(true);
    await app.keyboard.press("mod+shift+\\");
    await app.waitUntil(() => !app.shows("id:screen-float"));
    // Not lost with the window: on the toggle, whose Space brings the column back as it was.
    await app.keyboard.press("space");
    await app.waitFor("id:screen-float");
    expect(app.storage()["mewla.wide.rightHidden"]).toBeUndefined();
    // Typing in the message box: hiding and showing the column leaves the focus there, and nothing typed is lost.
    await app.type("id:composer", "one");
    await app.keyboard.press("mod+shift+\\");
    await app.waitUntil(() => !app.shows("id:screen-float"));
    await app.keyboard.press("x");
    await app.keyboard.press("mod+shift+\\");
    await app.waitFor("id:screen-float");
    await app.keyboard.press("y");
    expect(app.value("id:composer")).toBe("onexy");
  }, 30_000);

  test("a screen that comes up while the right column is hidden stays in it: no column, no focus taken, the choice kept", async () => {
    let up = false;
    const app = await open(APP, { ...laptop, storage: { ...paired, "mewla.wide.rightHidden": "1" }, network: screenNetwork(() => up), host: webHost({ ...brainWithFiles, worker_sessions: [running] }) });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await settle(app);
    expect(app.shows("id:pane-toggle-right")).toBe(false);
    await app.type("id:composer", "half");
    // The agent opens its display (the next read finds it): its toggle comes, the column does not.
    up = true;
    await app.waitFor("id:pane-toggle-right", { timeout: 8_000 });
    await app.wait(500);
    expect(app.shows("id:screen-float")).toBe(false);
    expect(app.storage()["mewla.wide.rightHidden"]).toBe("1");
    await app.keyboard.press("z");
    expect(app.value("id:composer")).toBe("halfz");
    // It goes again (the agent closed it): so does its toggle; the column stays hidden for the next one.
    up = false;
    await app.waitUntil(() => !app.shows("id:pane-toggle-right"), { timeout: 8_000 });
    expect(app.storage()["mewla.wide.rightHidden"]).toBe("1");
  }, 30_000);

  test("another computer: the hidden column's screen is the first computer's, never the second's; back, it is there again", async () => {
    const app = await open(APP, { ...laptop, storage: { ...pairedTwo, "mewla.wide.rightHidden": "1" }, network: screenNetwork(), host: webHost({ ...brainWithFiles, worker_sessions: [running] }) });
    await app.waitFor("id:pane-toggle-right", { timeout: 10_000 });
    expect(app.shows("id:screen-float")).toBe(false);
    await app.press("id:pane-header >> id:home-cat");
    await app.waitFor("id:computer-s2", { timeout: 10_000 });
    await app.press("id:computer-s2");
    await app.waitFor("id:computer-detail-switch", { timeout: 10_000 });
    await app.press("id:computer-detail-switch");
    // Lab's agent runs too (the same scripted daemon) but Lab has no display up: nothing of Desk's is in its column.
    await app.waitFor("id:pane-header >> text:Lab");
    await app.waitUntil(() => !app.shows("id:pane-toggle-right"), { timeout: 8_000 });
    await app.wait(3_500);
    expect(app.shows("id:pane-toggle-right")).toBe(false);
    expect(app.shows("id:screen-float")).toBe(false);
    await app.press("id:pane-header >> id:home-cat");
    await app.waitFor("id:computer-s1", { timeout: 10_000 });
    await app.press("id:computer-s1");
    await app.waitFor("id:computer-detail-switch", { timeout: 10_000 });
    await app.press("id:computer-detail-switch");
    await app.waitFor("id:pane-toggle-right", { timeout: 8_000 });
    expect(app.shows("id:screen-float")).toBe(false);
    expect(app.storage()["mewla.wide.rightHidden"]).toBe("1");
  }, 40_000);

  test("a terminal on screen keeps Ctrl+\\ (its quit key) on a desktop app: the pane stays, its toggle still works", async () => {
    const shell = { id: "w2", name: "shell", cwd: "/home/me", status: "running", command: "bash", provider: "", started_at: 2, updated_at: 20 };
    const app = await open(APP, { platform: "linux", width: 1512, height: 860, storage: paired, host: webHost({ brain: {}, worker_sessions: [shell] }) });
    await app.waitFor("id:left-pane", { timeout: 10_000 });
    await app.press("id:mac-place-all");
    await app.waitFor("id:session-row");
    await app.press("id:session-row");
    await app.waitFor("id:terminal-group", { timeout: 10_000 });
    await settle(app);
    await app.keyboard.press("mod+\\");
    await app.wait(300);
    expect(app.shows("id:left-pane")).toBe(true);
    await app.press("id:pane-toggle-left");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    expect(app.shows("id:terminal-group")).toBe(true);
  }, 30_000);

  test("a tablet and a phone keep their navigation: no toggles, and a kept choice hides nothing", async () => {
    const hidden = { ...paired, "mewla.wide.leftHidden": "1", "mewla.wide.rightHidden": "1" };
    const tablet = await open(APP, { platform: "android", width: 1440, height: 900, storage: hidden, host: phoneHost({ brain: {} }) });
    await tablet.waitFor("id:left-pane", { timeout: 10_000 });
    await tablet.wait(300);
    expect(tablet.shows("id:pane-toggle-left")).toBe(false);
    const phone = await open(APP, { platform: "ios", width: 390, height: 844, storage: hidden, host: phoneHost({ brain: {} }) });
    await phone.waitFor("id:home-header", { timeout: 10_000 });
    await phone.wait(300);
    expect(phone.shows("id:pane-toggle-left")).toBe(false);
  }, 30_000);
});
