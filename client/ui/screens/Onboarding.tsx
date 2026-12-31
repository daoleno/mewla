import { cleanup, createMotion, effect, host, openUrl, platform, reduceMotion, safeArea, Scroll, signal, Text, untracked, View } from "nsh";
import type { JSX, ScrollRef } from "nsh";
import { Button } from "nsh/base";
import { NavPage } from "../shell/NavPage";
import { BackHandler } from "nsh/mobile";
import {
  COMPUTER_LINK,
  COMPUTER_WAYS,
  COMPUTER_WIDTH,
  COPY_LINK,
  MAC_CODE,
  MAC_INSTALL,
  OTHER_WAYS_URL,
  SEND_LINK,
  START_CODE,
  START_COMMAND,
  STEPS,
  WELCOME_TITLE,
  belowHero,
  catBoxForStep,
  catClipFor,
  computerName,
  connectedCopy,
  headerHeight,
  heroCatBox,
  heroZoneWidth,
  isCompactFrame,
  previousOnboardingStep,
  sealShown,
  type CatBox,
  type ComputerWay,
  type Frame,
  type OnboardingStep,
} from "../../core/onboarding";
import { Icon, type IconName } from "../icons/Icon";
import { Caption, DisplayTitle, Field, Spinner } from "../kit/kit";
import { color } from "../kit/colors";
import { motion } from "../../core/motion/tokens";
import { restorePet } from "../pets/pets";
import { justPaired, pairFromField, pairFromPicture, pairingAsk, pairingBusy, pairingIssue, pairingStatus, pairings, pasteFromClipboard } from "../pairing";
import { PetSprite } from "../pets/PetSprite";
import { connection, problem, resumeConnection, servers } from "../session";
import { probeComputer } from "../more/settings/computers";
import { OnboardingScanner } from "./OnboardingScanner";
import { writeClipboard } from "../kit/clipboard";

/**
 * First run: Welcome (the homepage's three steps) → Scan → Connected. Brain's cat hops between the hero spot and the corner. Also the connected step after any later pairing (Settings, an opened link):
 * `justPaired` holds the computer until the person goes on.
 */
export function Onboarding(props: { onContinue(): void; onSettings(): void }) {
  restorePet();
  const step = signal<OnboardingStep>(justPaired() ? "connected" : "welcome");
  const size = signal<{ width: number; height: number } | null>(null);
  effect(() => {
    if (justPaired()) step.set("connected");
  });
  onBackPress(() => {
    // A code that is pairing is not left half done.
    if (pairingBusy()) return true;
    const previous = previousOnboardingStep(step());
    if (!previous) return false;
    step.set(previous);
    return true;
  });

  const frame = (): Frame | null => {
    const s = size();
    return s ? { ...s, top: safeArea().top, bottom: safeArea().bottom, left: safeArea().left, right: safeArea().right } : null;
  };
  const compact = () => (frame() ? isCompactFrame(frame()!) : false);
  // The computer as saved now: one paired by its address takes the name it reports (asked here, as Settings does).
  const server = () => {
    const paired = justPaired();
    return paired ? servers().find((s) => s.id === paired.id) ?? paired : null;
  };
  effect(() => {
    const paired = justPaired();
    if (paired) untracked(() => void probeComputer(paired).catch(() => {}));
  });
  const name = () => computerName(server()?.name);
  const finish = (then: () => void) => {
    justPaired.set(null);
    then();
  };

  return (
    <View testID="onboarding" class="flex-1 bg-background"
      style={{ paddingTop: safeArea().top, paddingBottom: safeArea().bottom, paddingLeft: safeArea().left, paddingRight: safeArea().right }}
      onLayout={({ bounds }) => {
        const { width, height } = bounds.size;
        const s = size();
        if (s?.width !== width || s?.height !== height) size.set({ width, height });
      }}>
      <If when={step() === "welcome"} else={<If when={step() === "scan"} else={<HeroStep frame={frame()} compact={compact()} live center={
          <>
            <Text testID="connected-title" role="header" class="text-center text-display font-bold tracking-display text-foreground">
              {connectedCopy(connection(), name(), problem()).title}
            </Text>
            {/* The pairing's success is the `ok` dot before "Connected to …" (SPEC §10.4: the scan's success is ok). */}
            <View class="max-w-[320px] flex-row items-center justify-center gap-2">
              <If when={connection() === "connected"}><View testID="connected-ok-dot" class="size-2 rounded-full" style={{ backgroundColor: color("ok") }} /></If>
              <Text class="shrink text-center text-body text-muted-foreground">{connectedCopy(connection(), name(), problem()).lede}</Text>
            </View>
            <If when={connection() === "connecting" || connection() === "idle"}><Spinner /></If>
          </>
        } actions={
          <>
            {/* Open Brain keeps the primary's place of the steps before it, which have a quiet button under theirs. */}
            <If when={connection() === "connected"}><FilledButton testID="open-brain" icon="arrow-forward" label="Open Brain" onPress={() => finish(props.onContinue)} /><View testID="open-brain-room" class="min-h-11" /></If>
            <If when={connection() === "waiting"}><FilledButton testID="retry" icon="refresh" label="Retry connection" onPress={() => resumeConnection()} /></If>
            <If when={connection() !== "connected"}><PlainButton testID="server-settings" icon="settings" label="Server settings" onPress={() => finish(props.onSettings)} /></If>
          </>
        } />}><SplitStep compact={compact()} content={
          <>
            <StepHeader frame={frame()} compact={compact()} number={3} place="On this phone" title={STEPS.code} />
            <OnboardingScanner compact={compact()} />
            <ScanStatus />
          </>
        } actions={<PairAlternatives />} reveal={pairingIssue} /></If>}><HeroStep frame={frame()} compact={compact()} center={
          <>
            <Text role="header" class="text-center text-display font-bold tracking-display text-foreground">{WELCOME_TITLE.replace(". ", ".\n")}</Text>
            <Steps wide={(frame()?.width ?? 0) >= COMPUTER_WIDTH} />
          </>
        } actions={
          <FilledButton testID="scan-now" label={STEPS.code} onPress={() => step.set("scan")} />
        } /></If>
      <If when={frame()}><Cat step={step()} frame={frame()!} /></If>
    </View>
  );
}

/** Settings → "Pair a computer": the scan step on its own page; the connected step follows a pairing. `onScreen`: whether the page is shown (its camera stops when not). */
export function PairPage(props: { onPaired?(): void; onScreen?: () => boolean }) {
  const before = untracked(pairings);
  effect(() => {
    if (pairings() !== before) untracked(() => props.onPaired?.());
  });
  // A code that is pairing is not left half done.
  onBackPress(() => pairingBusy());
  // A browser has no camera reader: it pastes the link.
  const camera = platform.os !== "web";
  const link = signal("");
  const pair = () => void pairFromField(link()).then(() => {
    if (!pairingIssue()) link.set("");
  });
  return (
    <NavPage title="Pair a computer">
      {/* The field keeps its focus after the keyboard goes (Back): a tap on Pair still presses Pair. */}
      {/* The step flow's 480 column: a display title, one sentence, the finder, the field, the buttons ink last, the quiet ways out. */}
      <Scroll class="flex-1 bg-background" contentClass="px-4 pb-8 pt-2" keyboardShouldPersistTaps="handled">
        <View class="w-full max-w-[480px] gap-4 self-center">
          <DisplayTitle title="Pair a computer" />
          <View class="-mt-2 px-1"><Text class="text-body text-muted-foreground">
            {camera ? "On your computer, run mewla pair, then scan the code it shows, or paste the link it prints." : "On your computer, run mewla pair --details, copy the pairing link, then paste it here."}
          </Text></View>
          <If when={camera}><OnboardingScanner onScreen={props.onScreen} /></If>
          <ScanStatus />
          <View class="overflow-hidden rounded-(--radius-group) bg-card">
            <Field testID="pair-link" label="Pairing link" mono multiline keyboardType="url" value={link()} disabled={pairingBusy()}
              placeholder="mewla://settings?p=… or https://…/#pair=…" onChange={(value) => link.set(value)} onSubmit={pair} />
          </View>
          <View class="gap-2">
            <If when={camera}><OutlinedButton testID="pick-qr-image" icon="image" label="Pick QR image" disabled={pairingBusy()} onPress={() => void pairFromPicture()} /></If>
            <FilledButton testID="pair-link-submit" label="Pair" disabled={pairingBusy()} onPress={pair} />
          </View>
          <OtherWays />
        </View>
      </Scroll>
    </NavPage>
  );
}

/**
 * Android's Back while this component lives (iOS has no Back button and accepts the listener).
 * A browser has its own back: NSH's web runtime has no `BackHandler.on`, so nothing listens there.
 */
function onBackPress(listener: () => boolean | void): void {
  if (platform.os === "web") return;
  cleanup(BackHandler.on("press", listener));
}

/** Welcome and connected: the cat above the text, or beside it when the window is short. */
function HeroStep(props: { frame: Frame | null; compact: boolean; center: JSX.Element; actions: JSX.Element; live?: boolean }) {
  const fade = createMotion({ enter: "fadeIn", delay: motion.wait.quiet, duration: motion.dur.base });
  // Components run once: the layout is chosen inside the JSX, so a rotation chooses again.
  return (
    <View class="flex-1">
      <If when={props.compact} else={<View testID="step-tall" class="w-full max-w-[480px] flex-1 self-center px-6 pb-4" style={{ paddingTop: props.frame ? belowHero(props.frame) : 260, ...fade.style }}>
          <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="grow pb-4">
            <View class="items-center gap-3" android={{ accessibilityLiveRegion: props.live ? "polite" : "none" }}>{props.center}</View>
          </Scroll>
          <View class="gap-2 pt-2">{props.actions}</View>
        </View>}><View testID="step-compact" class="flex-1 pb-2 pl-0 pr-6" style={{ marginLeft: props.frame ? heroZoneWidth(props.frame) : 0, ...fade.style }}>
          <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="grow justify-center py-3">
            <View class="items-center gap-3" android={{ accessibilityLiveRegion: props.live ? "polite" : "none" }}>{props.center}</View>
          </Scroll>
          <View class="w-full max-w-[480px] gap-2 self-center pt-2">{props.actions}</View>
        </View></If>
    </View>
  );
}

/**
 * Scan: the content scrolls, the buttons stay in reach (beside it when the window is short). What `reveal`
 * brings (the scan's problem, at the content's end) scrolls into view: it came under the buttons, unseen (11-14).
 */
function SplitStep(props: { compact: boolean; content: JSX.Element; actions: JSX.Element; reveal?: () => unknown }) {
  const fade = createMotion({ enter: "fadeIn", delay: motion.wait.quiet, duration: motion.dur.base });
  let scroll: ScrollRef | null = null;
  effect(() => {
    if (props.reveal?.()) untracked(() => setTimeout(() => scroll?.scrollToEnd({ animated: true }), 0));
  });
  return (
    <View class="flex-1">
      <If when={props.compact} else={<View testID="split-tall" class="w-full max-w-[480px] flex-1 self-center px-6 pb-4" style={fade.style}>
          <Scroll ref={(node) => (scroll = node)} keyboardShouldPersistTaps="handled" class="flex-1" contentClass="gap-4 pb-4">{props.content}</Scroll>
          <View class="gap-2">{props.actions}</View>
        </View>}><View testID="split-compact" class="flex-1 flex-row gap-6 px-6 pb-2" style={fade.style}>
          <Scroll ref={(node) => (scroll = node)} keyboardShouldPersistTaps="handled" class="flex-1" contentClass="gap-4 pb-4">{props.content}</Scroll>
          <View class="w-[220px] justify-end gap-2">{props.actions}</View>
        </View></If>
    </View>
  );
}

function StepHeader(props: { frame: Frame | null; compact: boolean; number: number; place: string; title: string }) {
  return (
    <View class={props.compact ? "gap-2.5 pb-1.5 pt-3" : "justify-end gap-2.5 pb-1.5 pr-[100px] pt-[22px]"}
      style={{ minHeight: props.frame && !props.compact ? headerHeight(props.frame) : undefined }}>
      {/* The eyebrow (SPEC §15 Step flow): which step of the three, and where it happens. */}
      <Caption testID="step-eyebrow" text={`Step ${props.number} of 3 · ${props.place}`} />
      <Text role="header" class="text-display font-bold tracking-display text-foreground">{props.title}</Text>
    </View>
  );
}

/**
 * The homepage's three steps, in its words (site/index.html), for whoever opens the app before the computer has Mewla: the
 * first is done, the second is what to do on the computer, the third is the button below.
 */
function Steps(props: { wide: boolean }) {
  const way = signal<ComputerWay>("mac");
  const command = () => COMPUTER_WAYS.find((w) => w.key === way())?.command;
  return (
    <View testID="steps" class="mt-2 w-full gap-3.5 rounded-(--radius-group) bg-card p-4">
      <View testID="step-app" accessible accessibilityLabel={`${STEPS.app}, done`} class="flex-row items-center gap-3">
        <View class="size-7 items-center justify-center rounded-full bg-muted"><Icon name="check" color="muted-foreground" size={16} /></View>
        <Text class="text-body text-muted-foreground">{STEPS.app}</Text>
      </View>
      <View testID="step-computer" class="gap-2.5">
        <View class="flex-row items-center gap-3">
          <StepNumber number={2} />
          <Text class="text-body font-semibold text-foreground">{STEPS.computer}</Text>
        </View>
        <View role="tablist" class="flex-row flex-wrap rounded-xl bg-background p-[3px]">
          {COMPUTER_WAYS.map((option) => (
            // Each as wide as its words, sharing what is left: the long one is whole on a 360 phone.
            <Button testID={`way-${option.key}`} role="tab" selected={way() === option.key} hitSlop={{ top: 5, bottom: 5 }} onPress={() => way.set(option.key)}
              class={`h-[34px] grow items-center justify-center rounded-lg px-1 ${way() === option.key ? "bg-primary" : "active:opacity-70"}`}>
              <Text class={`line-clamp-1 text-caption font-medium ${way() === option.key ? "text-primary-foreground" : "text-muted-foreground"}`}>{option.label}</Text>
            </Button>
          ))}
        </View>
        <If when={command()} else={<View testID="mac-install" class="gap-1">
            <Text class="text-sub text-muted-foreground">{MAC_INSTALL}</Text>
            <Text class="text-sub text-muted-foreground">{MAC_CODE[0]}<Text class="font-semibold text-foreground">{MAC_CODE[1]}</Text>{MAC_CODE[2]}</Text>
          </View>}>
          <Text class="text-caption text-muted-foreground">{command()!.where}</Text>
          <Command text={command()!.text} />
          <Text class="text-sub text-muted-foreground">Run <Text class="font-mono text-code text-foreground">{START_COMMAND}</Text>{START_CODE}</Text>
        </If>
        <If when={!props.wide}><SendLink /></If>
      </View>
      <View testID="step-code" class="flex-row items-center gap-3">
        <StepNumber number={3} />
        <Text class="text-body font-semibold text-foreground">{STEPS.code}</Text>
      </View>
    </View>
  );
}

function StepNumber(props: { number: number }) {
  return <View class="size-7 items-center justify-center rounded-full bg-primary"><Text class="text-sub font-bold text-primary-foreground">{String(props.number)}</Text></View>;
}

/** The homepage's link, to the computer: the system share sheet, or a copy where there is none. */
function SendLink() {
  const [copied, copy] = copying(COMPUTER_LINK);
  const send = () => (host.available() ? void host.call("app.share", { text: COMPUTER_LINK }).catch(() => {}) : copy());
  return (
    <Button testID="send-link" onPress={send} hitSlop={{ top: 2, bottom: 2 }}
      class="h-10 flex-row items-center justify-center gap-2 self-stretch rounded-full bg-muted px-4 active:opacity-70">
      <Icon name={host.available() ? "share" : copied() ? "check" : "copy"} color="foreground" size={16} />
      <Text class="text-sub font-semibold text-foreground">{host.available() ? SEND_LINK : copied() ? "Link copied" : COPY_LINK}</Text>
    </Button>
  );
}

/** The one command, with Copy. */
function Command(props: { text: string }) {
  const [copied, copy] = copying(() => props.text);
  return (
    <View class="flex-row items-center gap-1 rounded-xl bg-background py-1.5 pl-2.5 pr-1">
      <Text testID="install-command" style={{ userSelect: "text" }} class="min-w-0 flex-1 font-mono text-code text-foreground">{props.text}</Text>
      <Button testID="copy-command" accessibilityLabel={copied() ? "Copied" : "Copy command"} hitSlop={4} onPress={copy} class="size-9 items-center justify-center rounded-full active:opacity-60">
        <Icon name={copied() ? "check" : "copy"} color="muted-foreground" size={18} />
      </Button>
    </View>
  );
}

/** Whether the text was just copied, and the press that copies it. */
function copying(text: string | (() => string)): [() => boolean, () => void] {
  const copied = signal(false);
  return [copied, () => void writeClipboard(typeof text === "string" ? text : text()).then(() => { copied.set(true); setTimeout(() => copied.set(false), 1_600); })];
}

/** Under the finder: what the camera is doing, or why the last code did not pair. */
function ScanStatus() {
  return (
    <View class="gap-2" android={{ accessibilityLiveRegion: "polite" }}>
      {/* SPEC §16.4 Scan and Pair: the finder and its scan line say it is looking (no words); a code found is
          the computer awaited, so the waking cat and its state words, never a spinner beside words. */}
      <View class="min-h-6 flex-row items-center justify-center gap-2">
        <If when={pairingBusy()}>
          <PetSprite testID="pairing-cat" state={() => "waking"} size={40} />
          <Text testID="scan-status" class="text-sub text-muted-foreground">{pairingStatus() || "Connecting…"}</Text>
        </If>
      </View>
      <If when={pairingIssue()}><View testID="pair-issue" class="gap-1 rounded-(--radius-group) bg-card px-4 py-3.5">
          <Text class="text-body font-semibold">{pairingIssue()!.title}</Text>
          <Text style={{ userSelect: "text" }} class="text-sub text-muted-foreground">{pairingIssue()!.detail}</Text>
        </View></If>
    </View>
  );
}

/** Paste and the docs: pairing never depends on the camera. */
function PairAlternatives() {
  return (
    <>
      <PlainButton testID="paste" icon="clipboard" label="Paste a pairing link" disabled={pairingBusy()} onPress={() => void pasteFromClipboard()} />
      <OtherWays />
    </>
  );
}

function OtherWays() {
  return (
    <Button testID="other-ways" role="link" accessibilityLabel="Other ways to connect" onPress={() => void openUrl(OTHER_WAYS_URL)}
      class="min-h-11 flex-row items-center justify-center gap-1.5 active:opacity-70">
      <Text class="text-sub font-semibold text-muted-foreground">Other ways to connect</Text>
      <Icon name="open-external" size={14} />
    </Button>
  );
}

const CAT_BASE = 164;

/** Brain's cat: one image that moves between the hero spot and the corner; the seal stamps in behind it. */
function Cat(props: { step: OnboardingStep; frame: Frame }) {
  const box = (): CatBox => catBoxForStep(props.step, props.frame);
  const hero = () => heroCatBox(props.frame);
  const clip = () => catClipFor(props.step, pairingBusy(), justPaired() ? connection() : undefined);
  const seal = () => sealShown(props.step, justPaired() ? connection() : undefined);
  const move = () => (reduceMotion() ? 0 : 440);
  return (
    <>
      <View
        style={{
          position: "absolute", pointerEvents: "none", left: hero().cx - hero().size / 2, top: hero().cy - hero().size / 2, width: hero().size, height: hero().size,
          opacity: seal() ? 1 : 0, transform: [{ scale: seal() ? 1 : 1.5 }],
          transitionProperty: "opacity, transform", transitionDuration: reduceMotion() ? 0 : 260, transitionDelay: seal() && !reduceMotion() ? 380 : 0,
        }}>
        <PetSprite state={() => "homeless"} size={hero().size} />
      </View>
      {/* Drawn at one size and moved by a transform, so the move between spots runs natively. */}
      <View testID="cat"
        style={{
          position: "absolute", pointerEvents: "none", left: 0, top: 0, width: CAT_BASE, height: CAT_BASE,
          transform: [{ translateX: box().cx - CAT_BASE / 2 }, { translateY: box().cy - CAT_BASE / 2 }, { scale: box().size / CAT_BASE }],
          transitionProperty: "transform", transitionDuration: move(), transitionTimingFunction: "ease-in-out",
        }}>
        <PetSprite state={clip} size={CAT_BASE} />
      </View>
    </>
  );
}

function FilledButton(props: { testID: string; label: string; icon?: IconName; disabled?: boolean; onPress(): void }) {
  return (
    <Button testID={props.testID} onPress={props.onPress} disabled={props.disabled} accessibilityLabel={props.label}
      class="h-[52px] flex-row items-center justify-center gap-2 rounded-2xl bg-primary px-5 active:opacity-70 disabled:opacity-40">
      <Text class="text-body font-semibold text-primary-foreground line-clamp-1">{props.label}</Text>
      <If when={props.icon}>{(icon) => <Icon name={icon()} color="primary-foreground" size={18} />}</If>
    </Button>
  );
}

function OutlinedButton(props: { testID: string; label: string; icon?: IconName; disabled?: boolean; onPress(): void }) {
  return (
    <Button testID={props.testID} onPress={props.onPress} disabled={props.disabled} accessibilityLabel={props.label}
      class="h-[52px] flex-row items-center justify-center gap-2 rounded-2xl bg-card px-5 active:opacity-70 disabled:opacity-40">
      <If when={props.icon}>{(icon) => <Icon name={icon()} color="foreground" size={18} />}</If>
      <Text class="text-body font-semibold text-foreground line-clamp-1">{props.label}</Text>
    </Button>
  );
}

/** A quiet way out (SPEC §15 Step flow): a text button under the actions. */
function PlainButton(props: { testID: string; label: string; icon?: IconName; disabled?: boolean; onPress(): void }) {
  return (
    <Button testID={props.testID} onPress={props.onPress} disabled={props.disabled} accessibilityLabel={props.label}
      class="min-h-11 flex-row items-center justify-center gap-2 px-4 py-2.5 active:opacity-70 disabled:opacity-40">
      <If when={props.icon}>{(icon) => <Icon name={icon()} color="muted-foreground" size={16} />}</If>
      <Text class="text-center text-sub font-semibold text-muted-foreground">{props.label}</Text>
    </Button>
  );
}

/**
 * "Pair this phone?" (SPEC §3.7, craft V18; Brain 12-06: the app's own step, not a system dialog): the title, one plain
 * sentence, then the computer as the step's object, the name its code gives over the host it really talks to (never
 * the name alone: anyone can write it). Pair and grant access is the ink button; Cancel, and Android's Back, change
 * nothing.
 */
export function PairConfirm() {
  const ask = () => pairingAsk();
  onBackPress(() => {
    ask()?.answer(false);
    return true;
  });
  return (
    <View testID="pair-confirm" class="absolute inset-0 bg-background"
      style={{ paddingTop: safeArea().top, paddingBottom: safeArea().bottom, paddingLeft: safeArea().left, paddingRight: safeArea().right }}>
      <View class="w-full max-w-[480px] flex-1 self-center px-6 pb-4">
        <View class="flex-1 justify-center gap-3">
          <Text role="header" class="text-display font-bold tracking-display text-foreground">{ask()?.copy.title ?? ""}</Text>
          <Text class="text-body text-muted-foreground">{ask()?.copy.message ?? ""}</Text>
          <View testID="pair-computer" class="mt-3 flex-row items-center gap-3 rounded-(--radius-group) bg-card px-4 py-3.5">
            <View class="size-10 items-center justify-center rounded-xl bg-background"><Icon name="desktop" color="foreground" size={22} /></View>
            <View class="min-w-0 flex-1 gap-0.5">
              <Text class="text-body font-semibold text-foreground line-clamp-1">{ask()?.copy.name ?? ""}</Text>
              <If when={ask()?.copy.address}><Text testID="pair-address" class="font-mono text-caption text-muted-foreground line-clamp-1">{ask()!.copy.address}</Text></If>
            </View>
          </View>
        </View>
        <View class="gap-2">
          <FilledButton testID="pair-confirm-yes" label={ask()?.copy.confirm ?? "Pair"} onPress={() => ask()?.answer(true)} />
          <PlainButton testID="pair-confirm-cancel" label="Cancel" onPress={() => ask()?.answer(false)} />
        </View>
      </View>
    </View>
  );
}
