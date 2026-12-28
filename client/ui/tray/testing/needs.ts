import { open } from "nsh/test";
import { answerScene, COPY_ASK, NEMO_ASK } from "../../fixture/answerScene";
import { framesOf, paired, phoneHost } from "../../testing/fixtures";

// The app on a computer that asks every kind of question (fixture/answerScene.ts), for the Needs you tests.
const APP = "../FakeDaemonApp.tsx";
export type State = ReturnType<typeof answerScene>;
export type App = Awaited<ReturnType<typeof start>>;

export async function start(change: (state: State) => void = () => {}, size = { width: 390, height: 844 }, storage: Record<string, string> = paired) {
  const state = answerScene({ brain: { host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: new Date(Date.now() - 7 * 3600_000).toISOString() } } });
  change(state);
  const app = await open(APP, { platform: "android", ...size, storage, host: phoneHost(state as never) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  return app;
}
export async function needs(app: App) {
  await app.waitUntil(() => app.texts().some((text) => /needs? you$/.test(text)));
  await app.press("id:state-control");
  await app.waitFor("id:tray-needs");
}
export const row = (question: string, whose: string) => `id:tray-needs >> label:${question}, ${whose}`;
/** All the words a view shows, joined. */
export const words = (app: App, selector: string) => app.texts(selector).join("\n");
export const NEMO = row(NEMO_ASK, "Little Nemo clip");
export const COPY = row(COPY_ASK, "Brain");
export const LINKS = row("把下面几个页面转给 Nora，请她今天看一遍 Nora 只需要看文案，不用看代码：", "Brain");
export const TRIAL = row("How long is the free trial on the pricing page?", "Pricing page");
export const PORT = row("Which port should the search service listen on in the test setup?", "search-svc");
export const PLAN = row("Shorten the first run to two steps", "onboarding");
export const PUSH = row("Run git push origin billing-retry", "billing");
export const LOGIN = row("Sign in to Claude", "press-kit");
export const count = (app: App) => /^Needs you(\d+)/.exec(words(app, "id:tray-needs"))?.[1];
export const sent = (app: App, type: string) => framesOf(app.host.posts(), type);
export const brainOf = (state: State) => state.brain as { asks: Record<string, unknown>[]; current_work: Record<string, unknown>[] } & Record<string, unknown>;

