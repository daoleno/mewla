import { cleanup, effect, Image, openUrl, signal, untracked, Text, View } from "nsh";
import { Button, Dialog } from "nsh/base";
import { getFriendsStatus, pollComputerSignIn, startComputerSignIn, turnRemoteAccessOn, type LoginStart } from "../../core/friends/requests";
import { signInComputer } from "../../core/friends/signIn";
import { anywhereState, NOT_RUNNING } from "../../core/mac/thisMac";
import { Icon } from "../kit/Icon";
import { Segmented } from "../kit/Segmented";
import { Spinner } from "../kit/wait";
import mark from "./assets/mark.png";
import { daemonPairing, joinLocalDaemon, localProblem, setMacLAN, shareLink, showMainWindow, thisMacServer, type DaemonPairing } from "./local";
import { writeClipboard } from "../kit/clipboard";

/** Pair a phone (DESIGN-MAC.md §2.4, `w-pair`): a 440 dialog over the window, radius 22, padding 20. */
export const pairPhoneOpen = signal(false);
const SIDE = 200;
const CARD = 220;

type Way = "anywhere" | "wifi";
type Code = NonNullable<DaemonPairing["phone_qr"]>;

/** The QR as the daemon encoded it (level Q): dark modules on white in light and dark alike, the mark in its centre. */
function QrCode(props: { qr: Code }) {
  const module = SIDE / props.qr.size;
  const markSide = Math.round(SIDE * 0.2);
  return (
    <View testID="pair-phone-qr" class="items-center justify-center rounded-(--radius-group) bg-white" style={{ width: CARD, height: CARD }}>
      <View style={{ width: SIDE, height: SIDE }}>
        {props.qr.rows.map((row) => (
          <View style={{ flexDirection: "row", height: module }}>
            {[...row].map((dark) => <View class={dark === "1" ? "bg-black" : "bg-white"} style={{ width: module, height: module }} />)}
          </View>
        ))}
      </View>
      <View class="absolute items-center justify-center rounded-full bg-white" style={{ width: markSide + 6, height: markSide + 6 }}>
        <Image src={mark} style={{ width: markSide, height: markSide }} />
      </View>
    </View>
  );
}

/** "9:41 left" of a code that ends at `expires`. */
function left(expires: string, now: number): string {
  const seconds = Math.max(0, Math.round((Date.parse(expires) - now) / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")} left`;
}

const message = (error: unknown) => (error instanceof Error ? error.message : String(error));

/** The sign-in page's host ("connect.mewla.ai"), where the code is entered. */
const pageHost = (uri: string) => uri.replace(/^https?:\/\//, "").replace(/\/.*$/, "");

const macButton = "h-[30px] flex-row items-center justify-center gap-1.5 rounded-lg px-3 hover:opacity-80 active:opacity-70 disabled:opacity-40";

/**
 * Anywhere is Mewla Relay's code, so a phone on any network reaches this Mac; a Mac that is not signed in signs in
 * here first (the device code `mewla login` shows, with remote access on), then shows it. This Wi‑Fi is the LAN
 * code, after the trusted-LAN consent: it works only on the same network.
 */
function PairPhone() {
  const pairing = signal<DaemonPairing | null>(null);
  const account = signal<{ signed_in: boolean; remote_access?: boolean } | null>(null);
  const problem = signal("");
  const way = signal<Way>("anywhere");
  const now = signal(Date.now());
  const copied = signal(false);
  const changing = signal(false);
  const signIn = signal<LoginStart | null>(null);
  const signingIn = signal(false);
  let alive = true;
  let turn = 0;
  cleanup(() => {
    alive = false;
    turn++;
  });

  // This Mac's own entry: on a first run the app may still be joining its daemon when the dialog opens.
  const ownServer = async () => {
    if (!untracked(thisMacServer)) await joinLocalDaemon().catch(() => {});
    const own = untracked(thisMacServer);
    if (!own) problem.set(untracked(localProblem) || NOT_RUNNING);
    return own;
  };
  const readAccount = async () => {
    const own = untracked(thisMacServer);
    if (!own) return;
    try {
      const status = await getFriendsStatus(own);
      if (alive) account.set({ signed_in: status.signed_in, remote_access: status.remote_access });
    } catch {
      // Not answered: Anywhere offers the sign-in, which says why if it fails.
    }
  };
  let loading = false;
  const load = () => {
    if (loading) return;
    loading = true;
    problem.set("");
    void Promise.all([daemonPairing().then((next) => alive && pairing.set(next)), readAccount()])
      .catch((error) => alive && problem.set(message(error)))
      .finally(() => (loading = false));
  };
  load();
  // Read again once this Mac's entry exists (a first run joins its daemon while the dialog is open).
  effect(() => {
    if (thisMacServer()) untracked(() => void readAccount());
  });
  const anywhere = () => anywhereState(pairing(), account());
  // A code works once until it runs out: a new one then.
  effect(() => {
    const expires = pairing()?.expires_at;
    if (!expires) return;
    const timer = setTimeout(load, Math.max(5_000, Date.parse(expires) - Date.now()));
    cleanup(() => clearTimeout(timer));
  });
  // Remote access on, the relay not up yet: asked again until Mewla Relay's code comes.
  effect(() => {
    if (anywhere() !== "connecting") return;
    pairing();
    const timer = setTimeout(load, 3_000);
    cleanup(() => clearTimeout(timer));
  });
  const tick = setInterval(() => now.set(Date.now()), 1_000);
  cleanup(() => clearInterval(tick));

  const startSignIn = async () => {
    if (untracked(signingIn)) return;
    const mine = ++turn;
    const live = () => alive && turn === mine;
    signingIn.set(true);
    problem.set("");
    try {
      const own = await ownServer();
      if (!own || !live()) return;
      const done = await signInComputer({
        start: () => startComputerSignIn(own, true),
        poll: (id) => pollComputerSignIn(own, id, true),
        now: () => Date.now(),
        wait: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
        show: (start) => live() && signIn.set(start),
        current: live,
      });
      if (done && live()) {
        account.set({ signed_in: true, remote_access: true });
        load();
      }
    } catch (error) {
      if (live()) problem.set(message(error));
    } finally {
      if (live()) signingIn.set(false);
    }
  };
  const turnOn = async () => {
    if (untracked(changing)) return;
    changing.set(true);
    problem.set("");
    try {
      const own = await ownServer();
      if (!own) return;
      const status = await turnRemoteAccessOn(own);
      if (alive) account.set({ signed_in: status.signed_in, remote_access: status.remote_access ?? true });
      load();
    } catch (error) {
      if (alive) problem.set(message(error));
    } finally {
      if (alive) changing.set(false);
    }
  };
  const openSignInPage = () => {
    const start = untracked(signIn);
    const url = start?.verification_uri_complete || start?.verification_uri;
    if (url) void openUrl(url).catch(() => {});
  };
  const allowLAN = async () => {
    if (changing()) return;
    changing.set(true);
    problem.set("");
    try {
      await setMacLAN(true);
      pairing.set(await daemonPairing());
    } catch (error) {
      problem.set(message(error));
    } finally {
      changing.set(false);
    }
  };

  const link = () => (way() === "wifi" ? pairing()?.wifi_link : anywhere() === "code" ? pairing()?.phone_link : "") ?? "";
  const code = () => (way() === "wifi" ? (pairing()?.wifi_link ? pairing()?.wifi_qr : null) : anywhere() === "code" ? pairing()?.phone_qr : null) ?? null;
  const consent = () => way() === "wifi" && pairing()?.mac_lan === false && !pairing()?.wifi_link;
  const ways = [
    { key: "anywhere" as const, label: "Anywhere" },
    { key: "wifi" as const, label: "This Wi‑Fi" },
  ];
  const copy = () => {
    const value = untracked(link);
    if (!value) return;
    void writeClipboard(value).then(() => {
      copied.set(true);
      setTimeout(() => copied.set(false), 1_600);
    });
  };

  const send = () => {
    const value = untracked(link);
    if (value) void shareLink(value).catch((error) => console.warn("send to phone:", error));
  };

  // What Anywhere shows in the code's place before Mewla Relay's code is there.
  const anywhereBody = () => (
    <View class="items-center justify-center gap-3" style={{ minHeight: CARD }}>
      <If when={anywhere() === "connecting"}>
        <View testID="pair-phone-connecting" class="items-center gap-3">
          <Spinner size={20} label="Connecting" />
          <Text class="text-sub text-muted-foreground">Connecting to Mewla Relay…</Text>
        </View>
      </If>
      <If when={anywhere() === "turn_on"}>
        <Button testID="pair-phone-turn-on" disabled={changing()} onPress={() => void turnOn()} class={`${macButton} bg-foreground`}>
          <Text class="text-mac-row font-semibold text-background">{changing() ? "Turning on…" : "Reach this Mac anywhere"}</Text>
        </Button>
      </If>
      <If when={anywhere() === "sign_in" && signIn()} else={<If when={anywhere() === "sign_in"}>
        <Button testID="pair-phone-sign-in" disabled={signingIn()} onPress={() => void startSignIn()} class={`${macButton} bg-foreground`}>
          <Text class="text-mac-row font-semibold text-background">{signingIn() ? "Signing in…" : "Sign in to reach this Mac anywhere"}</Text>
        </Button>
      </If>}>
        <View selectable>
          <Text testID="pair-phone-code" class="font-mono text-display font-semibold tracking-widest select-text" accessibilityLabel={`Code ${(signIn()?.user_code ?? "").split("").join(" ")}`}>{signIn()?.user_code ?? ""}</Text>
        </View>
        <Text class="text-mac-row text-muted-foreground">{`Enter it at ${pageHost(signIn()?.verification_uri ?? "")}`}</Text>
        <Button testID="pair-phone-open-sign-in" onPress={openSignInPage} class={`${macButton} bg-foreground`}>
          <Text class="text-mac-row font-semibold text-background">Open sign-in page</Text>
        </Button>
      </If>
      <If when={problem()}>{(text) => <Text testID="pair-phone-problem" class="text-sub text-muted-foreground">{text()}</Text>}</If>
    </View>
  );

  return (
    <View testID="pair-phone" class="gap-4 bg-sheet-surface text-foreground" style={{ padding: 20 }}>
      <View class="flex-row items-center">
        <Text role="header" class="flex-1 text-body font-bold">Pair a phone</Text>
        <Button testID="pair-phone-close" accessibilityLabel="Close" onPress={() => pairPhoneOpen.set(false)} class="size-7 items-center justify-center rounded-full hover:bg-accent">
          <Icon name="close" size={16} tone="soft" />
        </Button>
      </View>
      <Segmented testID="pair-phone-way" options={ways} value={way()} onChange={(next) => way.set(next)} accessibilityLabel="How the phone reaches this Mac" />
      <If when={code()} else={<If when={consent()} else={<If when={way() === "anywhere"} else={
        <View class="items-center justify-center" style={{ height: CARD }}><Text class="text-sub text-muted-foreground">{problem() || (pairing() ? "Phones can't reach this Mac yet." : "…")}</Text></View>}>
        {anywhereBody()}
      </If>}>
        <View class="justify-center gap-3" style={{ minHeight: CARD }}>
          <Text class="text-sub">Allow phones on the same trusted Wi-Fi to reach this Mac? LAN access stays on after you close this window or restart. Turn it off in Settings › Connections.</Text>
          <If when={problem()}>{(text) => <Text class="text-sub">{text()}</Text>}</If>
          <View class="flex-row justify-end">
            <Button testID="pair-lan-allow" disabled={changing()} onPress={() => void allowLAN()} class="rounded-md bg-foreground px-3 py-2"><Text class="text-background">{changing() ? "Turning on…" : "Allow trusted LAN"}</Text></Button>
          </View>
        </View>
      </If>}>
        <View class="items-center gap-3">
          {/* Made again for each code and way (a component runs once). */}
          <Each of={code() ? [`${pairing()!.expires_at}:${way()}`] : []} key={(key) => key}>{() => <QrCode qr={untracked(code)!} />}</Each>
          <Text testID="pair-phone-left" class="text-mac-row text-muted-foreground">{`Scan with the Mewla app · ${left(pairing()!.expires_at, now())}`}</Text>
        </View>
        <View class="flex-row gap-2">
          <Button testID="pair-phone-copy" onPress={copy} disabled={!link()} class="h-[30px] flex-1 flex-row items-center justify-center gap-1.5 rounded-lg bg-accent hover:opacity-80 active:opacity-70 disabled:opacity-40">
            <Icon name="copy" size={14} />
            <Text class="text-mac-row font-semibold text-foreground">{copied() ? "Copied" : "Copy link"}</Text>
          </Button>
          <Button testID="pair-phone-send" onPress={send} disabled={!link()} class="h-[30px] flex-1 flex-row items-center justify-center gap-1.5 rounded-lg bg-accent hover:opacity-80 active:opacity-70 disabled:opacity-40">
            <Icon name="share" size={14} />
            <Text class="text-mac-row font-semibold text-foreground">Send to phone</Text>
          </Button>
        </View>
      </If>
    </View>
  );
}

/** The dialog, over the window (mounted by the desktop overlays on the Mac). */
export function PairPhoneDialog() {
  return (
    <Dialog testID="pair-phone-dialog" open={pairPhoneOpen()} animation="fade" onOpenChange={({ open }) => pairPhoneOpen.set(open)}
      class="w-[440px] max-w-[92%] self-center my-auto overflow-hidden rounded-(--radius-bubble) shadow-float" backdropClass="bg-scrim">
      {/* Made each time it opens: a fresh code. */}
      <If when={pairPhoneOpen()}><PairPhone /></If>
    </Dialog>
  );
}

/** File › Pair a Phone…, the cat's menu, This Mac: the window comes forward with the dialog over it. */
export function openPairPhone(): void {
  showMainWindow();
  pairPhoneOpen.set(true);
}
