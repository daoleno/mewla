import { cleanup, effect, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { AppSheet } from "../shell/AppSheet";
import { Field } from "../kit/kit";
import { approveEnrollment, readEnrollmentWindow, setEnrollmentWindow, type EnrollmentWindow } from "../../core/enrollment";
import { formatTime } from "../../core/more/dates";
import type { StoredServer } from "../../core/storedServerContract";
import { current } from "../session";
import { settleDevice } from "./newDevices";
import { addBrowserOpen } from "./state";

/** The address a new browser opens: the current computer's own, as https (or http on this computer). */
function pageAddress(server: StoredServer | null): string {
  try {
    const url = new URL(server?.url ?? "");
    const scheme = url.protocol === "wss:" || url.protocol === "https:" ? "https" : url.protocol === "ws:" || url.protocol === "http:" ? "http" : "";
    return scheme ? `${scheme}://${url.host}` : "";
  } catch {
    return "";
  }
}

function hostOf(origin: string): string {
  try {
    return new URL(origin).host;
  } catch {
    return origin;
  }
}

/**
 * "Add a browser" (security report 12-20): open, the current computer takes a request from a browser for a few
 * minutes; the person types the code that browser shows, and that is the approval. Closing the sheet, or Deny, closes
 * the window and refuses whoever waits. Nothing here is ever raised by a browser: the person opens it.
 */
export function AddBrowser() {
  const window = signal<EnrollmentWindow | null>(null);
  const code = signal("");
  const busy = signal(false);
  const problem = signal("");
  const added = signal("");
  let openedOn: StoredServer | null = null;
  let timer: ReturnType<typeof setInterval> | undefined;

  const stop = () => {
    clearInterval(timer);
    timer = undefined;
  };
  const poll = (server: StoredServer) => {
    stop();
    timer = setInterval(() => {
      void readEnrollmentWindow(server).then((next) => untracked(current)?.id === server.id && window.set(next)).catch(() => {});
    }, 2000);
  };
  const open = async () => {
    const server = untracked(current);
    if (!server) return addBrowserOpen.set(false);
    openedOn = server;
    window.set(null);
    code.set("");
    problem.set("");
    added.set("");
    try {
      window.set(await setEnrollmentWindow(server, true));
      poll(server);
    } catch (error) {
      problem.set(error instanceof Error ? error.message : "Could not open Add a browser.");
    }
  };
  // Closed undecided (or on Deny): whoever waits is refused, on the computer it was opened on.
  const close = () => {
    stop();
    const server = openedOn;
    openedOn = null;
    if (server && !untracked(added)) void setEnrollmentWindow(server, false).catch(() => {});
  };
  effect(() => {
    if (addBrowserOpen()) untracked(() => void open());
    else untracked(close);
  });
  // Another computer became current: this one's window closes with the sheet.
  effect(() => {
    const server = current();
    if (openedOn && server?.id !== openedOn.id) untracked(() => addBrowserOpen.set(false));
  });
  cleanup(close);

  const approve = async () => {
    const server = openedOn;
    if (!server || untracked(busy) || untracked(code).replace(/\D/g, "").length !== 6) return;
    busy.set(true);
    problem.set("");
    try {
      const { deviceId, deviceName } = await approveEnrollment(server, untracked(code));
      // This device let it in: no "New device paired" here.
      if (deviceId) settleDevice(deviceId);
      stop();
      added.set(deviceName);
      setTimeout(() => addBrowserOpen.set(false), 1200);
    } catch (error) {
      problem.set(error instanceof Error ? error.message : "Could not reach the computer.");
      code.set("");
    } finally {
      busy.set(false);
    }
  };
  const deny = () => {
    if (untracked(busy)) return;
    addBrowserOpen.set(false);
  };

  const closed = () => window() !== null && !window()!.open && !added();
  const address = () => pageAddress(current());

  return (
    <AppSheet open={addBrowserOpen()} onOpenChange={({ open }) => !open && addBrowserOpen.set(false)} popupClass="rounded-t-(--radius-sheet) bg-background pt-5" sidePadding={20} backdropClass="bg-black/40">
      <View testID="add-browser" class="gap-4 pb-8">
        <Text class="text-title font-semibold">Add a browser</Text>
        <If when={added()} else={<>
          <Text testID="add-browser-where" class="text-body">{address() ? `In the new browser, open ${address()} and tap Pair this browser.` : "In the new browser, open this computer's address and tap Pair this browser."}</Text>
          <If when={window()?.requests.length} else={<Text class="text-sub text-muted-foreground">{closed() ? "Closed." : "Waiting for a browser…"}</Text>}>
            <View testID="add-browser-asking" class="gap-1 rounded-xl border border-border bg-card px-3 py-2.5">
              {(window()?.requests ?? []).map((request) => (
                <View class="gap-0.5">
                  <Text class="text-sub font-semibold">{request.deviceName}</Text>
                  <Text class="text-sub text-muted-foreground">{[request.ip, request.via || hostOf(request.origin), request.createdAt ? `asked ${formatTime(request.createdAt)}` : ""].filter(Boolean).join(" · ")}</Text>
                </View>
              ))}
            </View>
          </If>
          <View class="rounded-xl border border-border bg-card">
            <Field testID="add-browser-code" label="Code shown in the browser" accessibilityLabel="Browser code" value={code()} placeholder="123 456" keyboardType="number-pad" fixed autoFocus disabled={busy() || closed()}
              onChange={(value) => code.set(value.replace(/[^\d ]/g, "").slice(0, 7))} onSubmit={() => void approve()} />
          </View>
          <If when={problem()}><Text testID="add-browser-problem" class="text-sub text-destructive">{problem()}</Text></If>
          <If when={closed()} else={<Button testID="add-browser-approve" disabled={busy() || code().replace(/\D/g, "").length !== 6} onPress={() => void approve()}
              class={busy() || code().replace(/\D/g, "").length !== 6 ? "items-center rounded-full bg-primary py-3 opacity-50" : "items-center rounded-full bg-primary py-3 active:opacity-80"}>
              <Text class="text-body font-semibold text-primary-foreground">{busy() ? "Approving…" : "Approve"}</Text>
            </Button>}>
            <Button testID="add-browser-reopen" onPress={() => void open()} class="items-center rounded-full bg-primary py-3 active:opacity-80">
              <Text class="text-body font-semibold text-primary-foreground">Open again</Text>
            </Button>
          </If>
          <Text class="text-sub text-muted-foreground">{`Approving gives it full use of ${current()?.name || "this computer"}: Sessions, terminal and files. If you didn't just open Mewla in a new browser, tap Deny.`}</Text>
          <Button testID="add-browser-deny" disabled={busy()} onPress={deny} class="items-center rounded-full border border-border py-3 active:bg-accent">
            <Text class="text-body font-semibold text-destructive">Deny</Text>
          </Button>
          <If when={window()?.open && window()?.expiresAt}><Text class="text-center text-sub text-muted-foreground">{`Closes at ${formatTime(window()!.expiresAt!)}`}</Text></If>
        </>}>
          <Text testID="add-browser-added" class="text-body">{`${added()} is paired.`}</Text>
        </If>
      </View>
    </AppSheet>
  );
}
