import { cleanup, colorScheme, effect, keyboardFrame, keymap, platform, signal, Text, untracked, View, type InputRef, type Signal } from "nsh";
import { Button, Input } from "nsh/base";
import { Icon } from "../icons/Icon";
import type { Draft } from "../../core/conversation/draft";
import { appendToDraft } from "../../core/conversation/draftText";
import { composerKeyIntent } from "../../core/web/shortcuts";
import { registerComposer } from "../shell/desktop/keys";
import { belowSections, bottomBarInset } from "../shell/below";
import { keyboardLift } from "../../core/shell/belowStack";
import { CAPSULE } from "../../core/shell/capsule";
import { CanvasFade } from "../kit/CanvasFade";
import { composerSize } from "../kit/density";
import { delayed, Spinner } from "../kit/wait";
import { RING } from "../../core/motion/tokens";
import { pasteAttaches, withoutInserted } from "../../core/files/pastedFiles";
import { attachOffer, type AttachOffer, type AttachSource } from "../../core/files/attachSources";
import type { IncomingFiles } from "../more/files/incoming";
import { AttachmentTray } from "../more/files/Attachments";
import { canCapture } from "../more/files/host";
import { AttachButton, AttachSheet, type ComposerAttach } from "./Attach";
import { holdsText } from "../shell/held";

/** The composers that show a chat's draft now, by its cache key: text written from elsewhere goes into them. */
const writers = new Map<string, Set<(text: string) => void>>();

/**
 * Adds `text` to a chat's draft from outside its composer (Work › Ask Brain about this, SPEC §3.4, §3.8):
 * a composer holding that draft shows it at once, below what is typed there; with none, the saved draft
 * takes it, and the composer shows it when it opens.
 */
export function writeIntoDraft(draft: Draft | null, text: string): void {
  if (!draft) return;
  const open = writers.get(draft.cacheKey);
  if (open?.size) return open.forEach((write) => write(text));
  void draft.load().then((saved) => draft.save(appendToDraft(saved, text)));
}

/**
 * A chat's composer text, kept in the chat's `Draft`: the composer is
 * brought to the draft once per chat (typing owns it afterwards), and what was
 * typed before the chat was known becomes its draft. Text written into the
 * draft from elsewhere (`writeIntoDraft`) joins what is typed.
 */
export function createComposerText(draft: () => Draft | null) {
  const text = signal("");
  holdsText(text, { kept: true });
  let shownFor = "";
  // The saved draft read in: text written from elsewhere waits for it, so it is added to the draft, not lost under it.
  let loaded: Promise<unknown> = Promise.resolve();
  effect(() => {
    const current = draft();
    const key = current?.cacheKey ?? "";
    if (shownFor === key) return;
    const typedBefore = shownFor === "" ? untracked(text) : "";
    shownFor = key;
    if (!current) return text.set("");
    if (typedBefore) return current.save(typedBefore);
    text.set("");
    loaded = current.load().then((value) => untracked(draft) === current && !untracked(text) && text.set(value));
  });
  // A page that goes (home is made again when a link replaces the stack) keeps what was just typed: the
  // next composer of the chat reads it back.
  cleanup(() => untracked(draft)?.flush());
  effect(() => {
    const current = draft();
    if (!current) return;
    const write = (added: string) => void loaded.then(() => {
      if (untracked(draft) !== current) return;
      text.set(appendToDraft(untracked(text), added));
      current.save(untracked(text));
    });
    const set = writers.get(current.cacheKey) ?? new Set();
    set.add(write);
    writers.set(current.cacheKey, set);
    cleanup(() => {
      set.delete(write);
      if (!set.size) writers.delete(current.cacheKey);
    });
  });
  return {
    text,
    set(value: string) {
      text.set(value);
      untracked(draft)?.save(value);
    },
    /** Sent: the composer and its draft are empty. */
    clear() {
      text.set("");
      untracked(draft)?.save("");
    },
  };
}
export type ComposerText = ReturnType<typeof createComposerText>;

/** The message edit working on a composer's text (`createMessageEdit` registers it): Escape leaves it. */
export const composerEdits = new WeakMap<ComposerText, { open: () => boolean; cancel: () => void }>();

/**
 * The text field and Send, above the keyboard. While a turn runs and nothing
 * is typed, Send is Stop ("Stopping…" until the turn ends). `children` go
 * above the field (the offline line, a question's card, a notice).
 *
 * With a keyboard and a pointer (`platform.desktop`: the desktops, a desktop
 * browser) Return sends and Shift+Return is a new line; Ctrl/⌘+Return sends
 * too; a Return that commits an input method's text never sends (NSH's
 * `submitBehavior`); Escape leaves the field; `/` on the page focuses the
 * field. ↑ in the empty field edits the last message (`onRecall`) and Escape
 * leaves that edit, on every platform with a hardware keyboard.
 *
 * The next prompt the agent suggests (`suggestion`) is the empty field's
 * placeholder. Tab puts it in the field; on a phone or a tablet a tap does.
 * Nothing is sent, and Send stays off until the field holds it. A long press
 * there puts it aside instead, so the field's own Paste is reachable.
 *
 * "+" (`attach`) puts something from the device into the message: on a phone or a tablet a sheet of Photos, Camera
 * (when the host can take one) and Files, the keyboard going down for it and the field's focus coming back after;
 * on a desktop or in a browser the file dialog at once. A picture or file pasted into the field becomes a chip
 * (`onFiles`); files dropped on the conversation do too (`FileDrop` around it and the composer). The chips
 * (`AttachmentTray`) stand inside the field's card, over the text: one message being written.
 *
 * Text put in from outside (a picked `@agent` or skill, a recalled message) leaves
 * the caret at its end. `disabled` (soft-final/SPEC.md §11): the field and Send at
 * 40 %, nothing sends, and the placeholder says why (`disabledReason`).
 */
export function Composer(props: {
  text: ComposerText;
  placeholder: string | (() => string);
  /** Focus the field when it appears (a just-created Session). */
  autoFocus?: boolean;
  canSend: () => boolean;
  /** Chips ready to go: with them Send sends even with no text (SPEC §1.4). */
  attached?: () => boolean;
  /** Returns false to keep the text (an edit that sends once its rewind is done). */
  onSend: (text: string) => void | false;
  running: () => boolean;
  stopping: () => boolean;
  canStop: () => boolean;
  onStop: () => void;
  /** Whether the page is on screen: only then does it lift for the keyboard. */
  active?: () => boolean;
  /**
   * The composer floats over the thread beside it in a column (owner 12-25): nothing is drawn behind it, the thread
   * runs under it to the bottom of the page, and its height as it now stands (chips, several lines, what sits on it)
   * is kept here, for the thread to end above it (`ChatTimeline`'s `under`). None: it stands under what comes before it.
   */
  over?: Signal<number>;
  /** "+" at the left of the field, in the tools row while the composer is open: what it attaches into. */
  attach?: ComposerAttach;
  /**
   * A control beside Send (a Session's model): it shows only while the composer is open (the field focused,
   * or text or chips in it), when the composer is taller, the field on top and [+] … control, Send below.
   */
  beside?: { shown: () => boolean; render: () => unknown };
  /** A list is open over the field (the `@` agents): Return waits for a pick instead of sending. */
  pickerOpen?: () => boolean;
  /** The next prompt the agent suggests, "" for none; offered only while the field is empty and no turn runs. */
  suggestion?: () => string;
  /** ↑ in the empty field: put the last message in it to edit. */
  onRecall?: () => void;
  /** Nothing can be sent now (Brain's chat is not available, did not load, can't start). */
  disabled?: () => boolean;
  /** The placeholder while disabled: why. */
  disabledReason?: () => string;
  /**
   * Pictures and files pasted into the field (a screenshot, an image copied from a page, a phone keyboard's
   * image, a file copied in Finder): they become chips as picked ones do (`attachIncoming`). Pasted text goes in
   * as typed; what of a paste is attached is `pasteAttaches`'s.
   */
  onFiles?: (incoming: IncomingFiles) => void;
  /** Something that sits on the field's top edge, over it (`ui/season`): it keeps `ledge` points free above the field and is drawn from there down. */
  trim?: { ledge: () => number; render: () => unknown };
  children?: unknown;
}) {
  const value = () => props.text.text();
  const disabled = () => Boolean(props.disabled?.());
  const send = () => {
    const text = value();
    if (disabled() || !props.canSend() || (!text.trim() && !props.attached?.())) return;
    if (props.onSend(text) !== false) props.text.clear();
  };
  const desktop = platform.desktop;
  const context = () => ({ desktop, draftEmpty: !untracked(value), pickerOpen: props.pickerOpen ? untracked(props.pickerOpen) : false });
  const returned = () => {
    if (composerKeyIntent({ key: "Enter" }, context()) === "send") send();
  };
  let input: InputRef | undefined;
  const focused = signal(false);
  // A Finder copy's name, inserted by the field as its file becomes a chip (`onPaste`), and the field's last change:
  // the paste and the insertion arrive in either order (the Mac reports the paste first, a browser after).
  let nameToTakeOut: { text: string; until: number } | null = null;
  let lastChange = { before: "", after: "", at: 0 };
  const takeOut = (before: string, after: string, name: string) => {
    const back = withoutInserted(before, after, name);
    if (!back) return false;
    // Once the field holds what it inserted (its value set to that first, else it would keep showing the name).
    setTimeout(() => {
      if (untracked(value) !== after) return;
      typed = back.value;
      props.text.set(back.value);
      setTimeout(() => input?.setSelection(back.caret), 0);
    }, 0);
    return true;
  };
  // What the field last reported typing: any other value was put in from outside, and the caret goes to its end
  // (it stayed where it was, so a key after a picked "@agent " landed inside it).
  let typed = "";
  effect(() => {
    const next = value();
    if (next === typed) return;
    typed = next;
    setTimeout(() => input?.setSelection(next.length), 0);
  });
  cleanup(registerComposer({ focus: () => input?.focus(), active: () => (props.active ? props.active() : true), focused: () => focused() }));
  // ↑ is the caret's key: bound only while the field has the focus and is empty, so it moves the caret
  // otherwise. Everywhere a key arrives: the desktops, the web, a phone's hardware keyboard.
  effect(() => {
    if (!props.onRecall || !focused() || value()) return;
    keymap.bind("up", () => {
      if (composerKeyIntent({ key: "ArrowUp" }, context()) === "recall") props.onRecall?.();
    }, { when: "always" });
  });
  // A page pushed over this one (the git page from a Session) or another tab: the field lets go, and
  // its keyboard goes down instead of covering a page that has no field (R4#4).
  effect(() => {
    if (!props.active || props.active()) return;
    untracked(() => {
      if (focused()) input?.blur();
    });
  });
  // Escape leaves an open message edit (its chip's Cancel), wherever a hardware keyboard is, while the
  // page is shown (SPEC §1.4); with no edit, it leaves the field on a desktop (the desktop's `/` went
  // into it), so the page's keys work again. A list open over the field keeps it.
  const edit = composerEdits.get(props.text);
  effect(() => {
    const editing = Boolean(edit?.open());
    if (editing ? !(props.active ? props.active() : true) : !(desktop && focused())) return;
    keymap.bind("escape", () => {
      if (props.pickerOpen && untracked(props.pickerOpen)) return;
      if (edit && untracked(edit.open)) edit.cancel();
      else input?.blur();
    }, { when: "always" });
  });
  const empty = () => !value().trim() && !props.attached?.();
  // The suggestion is offered only to a field with nothing in it at all: the first thing typed takes it away.
  // A long press put this one aside: it covers the field, whose Paste menu is under it.
  const setAside = signal("");
  effect(() => { if (!props.suggestion?.()) setAside.set(""); });
  const suggested = () => {
    if (value() || props.attached?.() || disabled() || props.running() || edit?.open()) return "";
    const suggestion = props.suggestion?.() ?? "";
    return suggestion === setAside() ? "" : suggestion;
  };
  const takeSuggestion = () => {
    const suggestion = untracked(suggested);
    if (!suggestion) return;
    props.text.set(suggestion);
    input?.focus();
  };
  effect(() => {
    if (!focused() || !suggested()) return;
    keymap.bind("tab", takeSuggestion, { when: "always" });
  });
  // While a turn runs, an empty composer's button is Stop (SPEC §1.4); with text or chips it sends.
  const stops = () => props.running() && !value().trim() && !props.attached?.();
  const size = composerSize();
  // "+": the sheet on a phone (Camera once the host says it can take one), the file dialog elsewhere.
  const sheetOpen = signal(false);
  const offer = signal<AttachOffer>(attachOffer({ os: platform.os, canCapture: false }));
  if (props.attach && untracked(offer).kind === "sheet") void canCapture().then((yes) => yes && offer.set(attachOffer({ os: platform.os, canCapture: true })));
  // The field had the focus when "+" was pressed: it gets it back once the sheet or the picker is done.
  let refocus = false;
  const focusBack = (back: boolean) => back && setTimeout(() => input?.focus(), 0);
  // A tile opens its picker from the tap, over the sheet, and the sheet closes once the pick is done: iOS presents a
  // picker on the screen's top view, and a sheet already leaving is out of the window, where the picker never shows
  // and never answers (and every later pick found one still going).
  const pick = (source: AttachSource) => {
    const attach = props.attach;
    // Taken here, so the sheet closing after the picker does not bring the keyboard up over a pick still going.
    const back = refocus;
    refocus = false;
    if (!attach) {
      sheetOpen.set(false);
      return;
    }
    void attach.uploads.pickAndUpload(source)
      .catch((error) => attach.onError(error instanceof Error && error.message ? error.message : "Could not attach the file."))
      .finally(() => {
        sheetOpen.set(false);
        focusBack(back);
      });
  };
  const pressPlus = () => {
    if (untracked(offer).kind === "dialog") return pick("files");
    // The keyboard goes down, so the sheet sits at the thumb.
    refocus = untracked(focused);
    if (refocus) input?.blur();
    sheetOpen.set(true);
  };
  // Open from focus until shortly after blur: a tap on the control beside Send blurs the field first, and
  // the control must still be there for the tap to land. The attach sheet keeps it open.
  const opened = signal(false);
  let closing: ReturnType<typeof setTimeout> | undefined;
  effect(() => {
    if (focused() || sheetOpen()) {
      if (closing) clearTimeout(closing);
      closing = undefined;
      opened.set(true);
    } else if (untracked(opened)) {
      closing = setTimeout(() => opened.set(false), 250);
    }
  });
  cleanup(() => closing && clearTimeout(closing));
  // A draft past one line opens it too, beside or not (owner 12-17: Brain's composer has no control beside Send, and
  // its long drafts sat in a column after "+", a wide empty gutter under it): the field takes the whole width, "+"
  // and Send the row under it, as chat apps do. It stays open until the draft is empty, so a draft that fits one
  // line of the wider field never flips back and forth.
  const tall = signal(false);
  let oneLine = 0;
  effect(() => {
    const draft = value();
    if (!draft) tall.set(false);
    else if (draft.includes("\n")) tall.set(true);
  });
  const measured = (height: number) => {
    // The field reports one empty line's height while it is empty, whatever its placeholder; a draft it opened with
    // (kept from before) comes first, measured against a line of the body's type.
    if (!untracked(value)) oneLine = height;
    else if (height > (oneLine || 22) * 1.5) tall.set(true);
  };
  const expanded = () => tall() || (Boolean(props.beside?.shown()) && (opened() || Boolean(value()) || Boolean(props.attached?.())));
  // "+" is made anew where it shows (the field's row, or the tools row while open); the sheet is not, below.
  const leading = () => <If when={props.attach}><AttachButton enabled={() => Boolean(props.attach?.enabled())} onPress={pressPlus} /></If>;
  const stopRing = delayed(() => props.stopping());
  const sendOrStop = () => (
    <If when={stops()} else={<SendButton testID="send" label="Send" onPress={send} disabled={disabled() || !props.canSend() || empty()} ready={!disabled() && props.canSend() && !empty()}>
        <Icon name="arrow-up" size={size.arrow} color={!disabled() && props.canSend() && !empty() ? "card" : "faint"} />
      </SendButton>}><SendButton testID="stop" label={props.stopping() ? "Stopping…" : "Stop"} onPress={props.onStop} disabled={props.stopping() || !props.canStop()} ready={false}>
        {/* Stopping: the press alone under `wait.quiet`, then the square turns to the 20 pt ring until the turn ends
            (craft S04, SPEC §16.2 pattern 5). */}
        <If when={stopRing()} else={<View class="size-3 rounded-sm bg-foreground" />}><Spinner size={RING.button} tone="soft" label="Stopping" /></If>
      </SendButton></If>
  );
  const placeholder = () => (disabled() && props.disabledReason ? props.disabledReason() : suggested() || (typeof props.placeholder === "function" ? props.placeholder() : props.placeholder));
  // Above the keyboard when it is up; else clear of the gesture bar (Android draws edge to edge), which lies under the stack.
  const lift = () => (props.active && !props.active() ? 0 : keyboardLift(keyboardFrame().height, belowSections()));
  const foot = () => 10 + (keyboardFrame().height > 0 ? 0 : bottomBarInset());
  const over = props.over;
  if (over) cleanup(() => over.set(0));
  return (
    <>
    {/* Floating, the keyboard's room is still the column's: the thread ends at the keyboard, and only the composer lies over it. */}
    <If when={over}><View style={{ height: lift() }} /></If>
    {/* The dock (soft-final SPEC §11 Composer): 8 above and 12 at the sides, nothing painted; its own room takes no touch. */}
    <View testID="composer-dock" class={over ? `absolute left-0 right-0 ${size.dock}` : size.dock}
      onLayout={over ? ({ bounds }) => over.set(bounds.size.height) : undefined}
      style={{ ...(over ? { bottom: lift() } : { marginBottom: lift() }), paddingBottom: foot(), pointerEvents: "box-none" }}>
      {/* What passes under the field's foot goes out softly into the canvas, down to the screen's edge; none of it shows above the field. */}
      <If when={over}><CanvasFade testID="composer-fade" edge="bottom" fade={foot() + size.fade} /></If>
      {props.children as never}
      {/* One surface pill, 52 high and growing to 128: attach inside at the left, Send inside at the right. Open (a
          control beside Send, or a draft past one line): the field across the top, a tools row below ([+] … control,
          Send). The field stays where it is in the tree, so it keeps the focus (and an input method's composition) as
          the composer opens. */}
      <View style={{ paddingTop: props.trim?.ledge() ?? 0, pointerEvents: "box-none" }}>
        {/* Disabled, what is in the field dims and its surface stays whole: the thread passes behind it. */}
        <View testID="composer-field" class={`bg-sheet-surface ${size.field}`} style={{ boxShadow: size.ring && colorScheme() !== "dark" ? CAPSULE.lightShadow : undefined }}>
          <If when={props.attach && props.attach.uploads.items().length > 0}><AttachmentTray uploads={props.attach!.uploads} /></If>
          <View class={`flex-row items-end ${disabled() ? "opacity-40" : ""}`}>
            <If when={!expanded()}>{leading() as never}</If>
            <View class="min-w-0 flex-1">
              <Input testID="composer" multiline value={value()} autoFocus={props.autoFocus} ref={(ref) => (input = ref)}
              placeholder={placeholder()}
              disabled={disabled()}
              class={`bg-transparent ${size.input} text-foreground placeholder:text-faint`}
              style={expanded() ? { paddingLeft: 12, paddingBottom: size.openGap, minHeight: size.openInput } : undefined}
              submitBehavior={desktop ? "submit" : undefined} onSubmit={returned}
              onFocus={() => focused.set(true)} onBlur={() => focused.set(false)}
              onContentSizeChange={({ size: content }) => measured(content.height)}
              onPaste={props.onFiles ? ({ text, html, files, uris }) => {
                // Counts only (never what was pasted): the Mac's image input run reads them (macos-image-input.yml).
                console.log(`composer: pasted text ${text.length} html ${html.length} files ${files.length} uris ${uris.length}`);
                // A browser cannot read a file manager's paths: there the copied file's own bytes (`files`) are what to attach.
                const paths = platform.os === "web" ? [] : uris;
                const attaches = pasteAttaches({ text, html, files: files.length, uris: paths });
                if (disabled() || (!attaches.files && !attaches.uris)) return;
                // With Finder's files named, `files` are their contents (the Mac): `attachIncoming` sorts them from icons.
                props.onFiles?.({ files: attaches.files || attaches.uris ? files : [], uris: attaches.uris ? paths : [] });
                // A file copied in Finder carries its name as text, which the field inserts itself: it goes back out.
                if (attaches.uris && text) {
                  if (!(Date.now() - lastChange.at < 500 && takeOut(lastChange.before, lastChange.after, text))) nameToTakeOut = { text, until: Date.now() + 1000 };
                }
              } : undefined}
              onChange={({ value: next }) => {
                const before = untracked(value);
                const name = nameToTakeOut && Date.now() < nameToTakeOut.until ? nameToTakeOut.text : "";
                nameToTakeOut = null;
                lastChange = { before, after: next, at: Date.now() };
                typed = next;
                props.text.set(next);
                if (name) takeOut(before, next, name);
              }} />
              {/* A tap on the empty field takes what it offers; on a desktop a click places the caret and Tab takes it. */}
              <If when={!desktop && suggested()}><View testID="composer-suggestion" role="button" accessibilityLabel={`Use suggestion: ${suggested()}`} onPress={takeSuggestion} onLongPress={() => {
                setAside.set(untracked(suggested));
                input?.focus();
              }} class="absolute inset-0" /></If>
            </View>
            <If when={!expanded()}>{sendOrStop()}</If>
          </View>
          <If when={expanded()}><View testID="composer-tools" class={`flex-row items-center ${disabled() ? "opacity-40" : ""}`}>
              {leading() as never}
              <View class="min-w-0 flex-1 flex-row justify-end pl-2">{props.beside?.render() as never}</View>
              {sendOrStop()}
            </View></If>
          <If when={size.ring}><View class={`absolute inset-0 border border-border ${size.ring}`} style={{ pointerEvents: "none" }} /></If>
        </View>
        {/* As high as the ledge, not 0: Android leaves what stands in a box without height out of the screen reader's tree. */}
        <If when={props.trim}><View class="absolute left-0 right-0" style={{ top: 0, height: props.trim!.ledge(), overflow: "visible", pointerEvents: "box-none" }}>{props.trim!.render() as never}</View></If>
      </View>
      <If when={props.attach && offer().kind === "sheet"}><AttachSheet open={sheetOpen} sources={() => { const current = offer(); return current.kind === "sheet" ? current.sources : []; }}
          onPick={pick} onClose={() => {
            sheetOpen.set(false);
            focusBack(refocus);
            refocus = false;
          }} /></If>
    </View>
    </>
  );
}

/** A line said over the composer (why it can't send, what went wrong): on a surface of its own, as the thread passes behind it. */
export function DockLine(props: { testID?: string; class?: string; onPress?: () => void; children: string }) {
  return (
    <View testID={props.testID} onPress={props.onPress} class="mb-1.5 max-w-full self-center rounded-(--radius-control) border border-border bg-sheet-surface px-3 py-1.5">
      <Text class={`text-center text-sub ${props.class ?? "text-muted-foreground"}`}>{props.children}</Text>
    </View>
  );
}

/** Send (or Stop): a 36 pt circle in a 48 pt hit, canvas when there is nothing to send, ink when ready. */
function SendButton(props: { testID: string; label: string; ready: boolean; disabled: boolean; onPress: () => void; children: unknown }) {
  const size = composerSize();
  return (
    <Button testID={props.testID} accessibilityLabel={props.label} onPress={props.onPress} disabled={props.disabled}
      class={`${size.hit} items-center justify-center active:opacity-70`}>
      <View class={`${size.circle} items-center justify-center rounded-full ${props.ready ? "bg-primary" : "bg-background"}`}>{props.children as never}</View>
    </Button>
  );
}
