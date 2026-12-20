import { cleanup, host, signal, Storage, Text, View } from "nsh";
import { Button } from "nsh/base";
import { NavPage } from "../shell/NavPage";
import { browserEnrollmentServer, EnrollmentClosedError, formatCode, readBrowserEnrollmentStatus, requestBrowserEnrollment, type BrowserEnrollmentPrompt } from "../../core/enrollment";
import { addPairedServer } from "../session";

type JoinState = "idle" | "starting" | "pending" | "closed" | "denied" | "expired" | "error";

/** This browser's request, kept across a reload for as long as it is valid (Expo: sessionStorage). */
const PROMPT_KEY = "mewla:enrollment:v2";

async function savedPrompt(): Promise<BrowserEnrollmentPrompt | null> {
  try {
    const cached = JSON.parse((await Storage.getItem(PROMPT_KEY)) ?? "null") as BrowserEnrollmentPrompt | null;
    return cached?.requestId && cached.secret && /^\d{6}$/.test(cached.code ?? "") && Date.parse(cached.expiresAt) > Date.now() ? cached : null;
  } catch {
    return null;
  }
}

function forgetPrompt(): void {
  void Storage.removeItem(PROMPT_KEY).catch(() => {});
}

/**
 * A browser that isn't paired. Opening the page asks nothing (security report 12-20: a scanner's page load raised a
 * prompt on every paired device): the person presses Pair this browser, which works only while a paired device holds
 * Add a browser open. The browser then shows a code to type there (or `mewla devices approve CODE`), and joins once
 * approved. "Use a pairing link" goes to the pairing page instead.
 */
export function BrowserJoin(props: { onPairingLink: () => void }) {
  const state = signal<JoinState>("idle");
  const prompt = signal<BrowserEnrollmentPrompt | null>(null);
  const problem = signal("");
  let run = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => {
    run++;
    clearTimeout(timer);
  });

  const wait = (mine: number, origin: string, request: BrowserEnrollmentPrompt) => {
    prompt.set(request);
    state.set("pending");
    void poll(mine, origin, request);
  };

  // A reload while a code is up keeps it; nothing new is asked.
  void (async () => {
    const mine = run;
    const saved = await savedPrompt();
    if (!saved || mine !== run || state() !== "idle") return;
    try {
      wait(mine, String(await host.call("app.origin")), saved);
    } catch {
      forgetPrompt();
    }
  })();

  const pair = async () => {
    const mine = ++run;
    clearTimeout(timer);
    state.set("starting");
    prompt.set(null);
    problem.set("");
    forgetPrompt();
    try {
      const origin = String(await host.call("app.origin"));
      const request = await requestBrowserEnrollment(origin);
      if (mine !== run) return;
      void Storage.setItem(PROMPT_KEY, JSON.stringify(request)).catch(() => {});
      wait(mine, origin, request);
    } catch (error) {
      if (mine !== run) return;
      state.set(error instanceof EnrollmentClosedError ? "closed" : "error");
      problem.set(error instanceof Error ? error.message : "Could not ask the computer.");
    }
  };

  const poll = async (mine: number, origin: string, request: BrowserEnrollmentPrompt) => {
    try {
      const status = await readBrowserEnrollmentStatus(origin, request);
      if (mine !== run) return;
      if (status.status === "approved") {
        const input = browserEnrollmentServer(origin, status);
        if (!input) throw new Error("The approval response is incomplete. Please retry.");
        forgetPrompt();
        await addPairedServer(input);
        return;
      }
      problem.set("");
      state.set(status.status);
      if (status.status === "pending") timer = setTimeout(() => void poll(mine, origin, request), 1500);
      else forgetPrompt();
    } catch {
      if (mine !== run) return;
      if (Date.now() >= Date.parse(request.expiresAt)) {
        forgetPrompt();
        return state.set("expired");
      }
      problem.set("Connection interrupted. Retrying…");
      timer = setTimeout(() => void poll(mine, origin, request), 3000);
    }
  };

  const waiting = () => state() === "pending";
  const title = () => ({ idle: "Connect to Mewla", starting: "Connect to Mewla", pending: "Type this code on your paired device", closed: "Add a browser isn't open", denied: "Not paired", expired: "The code expired", error: "Could not connect" })[state()];
  const detail = () => ({
    idle: "First open Add a browser on a paired phone or computer.",
    starting: "First open Add a browser on a paired phone or computer.",
    pending: prompt() ? `Or on the computer: mewla devices approve ${prompt()!.code}` : "",
    closed: "Open Add a browser on a paired phone or computer, then try again.",
    denied: "This browser wasn't let in.",
    expired: "Open Add a browser again, then pair.",
    error: problem(),
  })[state()];

  return (
    <NavPage title="Connect to Mewla">
      <View testID="browser-join" class="flex-1 items-center justify-center bg-background p-6">
        <View class="w-full max-w-[480px] gap-6">
          <Text class="text-center text-title font-semibold">{title()}</Text>
          <If when={waiting() && prompt()}><Text testID="join-code" accessibilityLabel={`Code ${prompt()!.code.split("").join(" ")}`} class="text-center font-mono text-display tracking-[8px]">{formatCode(prompt()!.code)}</Text></If>
          <Text testID="join-detail" class="text-center text-body text-muted-foreground">{detail()}</Text>
          <If when={waiting()} else={<Button testID="join-pair" disabled={state() === "starting"} onPress={() => void pair()} class={state() === "starting" ? "items-center rounded-full bg-primary py-3 opacity-50" : "items-center rounded-full bg-primary py-3 active:opacity-80"}>
              <Text class="text-body font-semibold text-primary-foreground">{state() === "idle" || state() === "starting" ? "Pair this browser" : "Try again"}</Text>
            </Button>}><If when={problem()}><Text class="text-center text-sub text-muted-foreground">{problem()}</Text></If></If>
          <Text class="text-center text-sub text-muted-foreground">First device? Run <Text class="font-mono">mewla pair</Text> on your computer and open its link.</Text>
          <Button testID="join-pairing-link" onPress={props.onPairingLink} class="items-center py-2">
            <Text class="text-body text-primary">Use a pairing link</Text>
          </Button>
        </View>
      </View>
    </NavPage>
  );
}
