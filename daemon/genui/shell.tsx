// The frame around every card (genui.go puts it between setup.js and the card's code): what `mewla/card` gives a card
// (`send`, `state`, `answered` and the parts an answer is made of), and the root that reports the card's height to the
// app, catches what it throws and follows the app's light or dark mode. Its imports are aliased and its compiled
// helpers renamed (genui.go), so no name of a card's can meet one of these: every top-level name here starts `__m`.
//
// The parts look right with no props (guide.md, "PARTS"): a card says what to show, the look is Mewla's. Each takes
// `class` and `style` too, added to its own.
import {
  context as __mContext,
  effect as __mEffect,
  ErrorBoundary as __MBoundary,
  host as __mHost,
  Image as __MImage,
  mount as __mMount,
  platform as __mPlatform,
  Scroll as __MScroll,
  setColorScheme as __mScheme,
  signal as __mSignal,
  Text as __MText,
  untracked as __mUntracked,
  View as __MView,
} from "nsh";
import {
  Button as __MButton,
  DiffView as __MDiffView,
  Input as __MInput,
  Slider as __MSlider,
  Switch as __MSwitch,
  TextView as __MTextView,
} from "nsh/base";
import { Area as __MArea, Bar as __MBar, Dot as __MDot, Grid as __MGrid, Line as __MLine, Plot as __MPlot, PlotAxis as __MAxis } from "nsh/base/plot";

type __MAnswer = { label: string; context?: Record<string, unknown> } | null;
/** A picture the computer found for a card's words: a data URI ("none": nothing found) and who to credit. */
type __MPicture = { src: string; credit?: string };
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type __MProps = Record<string, any>;

const __mParams: { scheme?: string; params?: { state?: Record<string, unknown>; answered?: __MAnswer; images?: Record<string, __MPicture> } } =
  (__mHost.params as never) ?? {};
const __mInput = __mParams.params ?? {};
const __mKept: Record<string, unknown> = { ...(__mInput.state ?? {}) };
const __mAnswered = __mSignal<__MAnswer>(__mInput.answered ?? null);
const __mImages = __mSignal<Record<string, __MPicture>>({ ...(__mInput.images ?? {}) });
const __mMac = __mPlatform.os === "macos";
let __mSaving = false;

__mScheme(__mParams.scheme === "dark" ? "dark" : "light");
__mHost.on("genui.scheme", (scheme) => __mScheme(scheme === "dark" ? "dark" : "light"));
__mHost.on("genui.answered", (answer) => __mAnswered.set((answer as __MAnswer) ?? null));
__mHost.on("genui.images", (images) => __mImages.set({ ...(__mObject(images) as Record<string, __MPicture>) }));

/** Tells the host: a card's engine is granted `genui.*`; elsewhere (the app's tests draw the parts) it is not. */
function __mPost(name: string, data: unknown) {
  try {
    __mHost.post(name, data);
  } catch {
    // Not granted: not a card's engine.
  }
}

function __mObject(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

/** A signal kept for this card: the host has it at once (a new version of a streaming card starts from it) and keeps
 * it on this device. */
function __mState<T>(key: string, initial: T) {
  const value = __mSignal<T>(key in __mKept ? (__mKept[key] as T) : initial);
  __mEffect(() => {
    __mKept[key] = value();
    if (__mSaving) return;
    __mSaving = true;
    // Once per turn of changes, not once per change: a slider's drag sends its last value of each frame.
    queueMicrotask(() => {
      __mSaving = false;
      __mPost("genui.state", { state: __mKept });
    });
  });
  return value;
}

function __mSend(label: string, context?: Record<string, unknown>) {
  let kept: Record<string, unknown> = {};
  try {
    const text = JSON.stringify(context ?? {});
    // What reaches the agent is the person's message: a label and the values it needs, not a card's data.
    kept = text.length <= 4096 ? (JSON.parse(text) as Record<string, unknown>) : { note: "the card's context was over 4 KB and was left out" };
  } catch {
    kept = {};
  }
  __mPost("genui.send", { label: String(label).slice(0, 200), context: kept });
}

/** Whatever a value is, as text in prose: a signal read, a number rounded for reading. */
function __mTextOf(value: unknown): string {
  const v = typeof value === "function" ? (value as () => unknown)() : value;
  if (v === null || v === undefined) return "";
  if (typeof v === "number") return Number.isFinite(v) ? __mNumber(v) : String(v);
  return String(v);
}

function __mNumber(v: number, digits = 2): string {
  return v.toLocaleString("en-US", { maximumFractionDigits: Math.abs(v) >= 100 ? 0 : digits });
}

function __mCompact(v: number): string {
  const a = Math.abs(v);
  if (a >= 1e9) return __mNumber(v / 1e9, 1) + "B";
  if (a >= 1e6) return __mNumber(v / 1e6, 1) + "M";
  if (a >= 1e4) return __mNumber(v / 1e3, 1) + "k";
  return __mNumber(v, a < 10 ? 2 : 1);
}

/** A value that may be a signal: read it. */
function __mRead<T>(value: T | (() => T)): T {
  return typeof value === "function" ? (value as () => T)() : value;
}

/** A value prop that may be a state: the part reads it and, when it is one, sets it. */
function __mBind<T>(props: __MProps, key = "value") {
  return {
    get: (): T => __mRead(props[key]) as T,
    set: (next: T) => {
      const target = props[key];
      if (typeof target === "function" && typeof target.set === "function") target.set(next);
      // As NSH's own controls say it (`e.value`): a module card's `onChange={(e) => x.set(e.value)}` keeps working.
      props.onChange?.({ value: next });
    },
  };
}

/** Whether a part stands in Tiles: there it grows from 8 rem, two to a row on a phone. */
const __mInTiles = __mContext(false);
const __mCls = (own: string, props: __MProps) => `${own}${__mInTiles() ? " grow basis-32" : ""}${props.class ? " " + props.class : ""}`;

// Type ---------------------------------------------------------------------------------------------------------

const __mSizes: Record<string, string> = {
  display: "text-display font-semibold",
  title: "text-title font-semibold",
  body: "text-message",
  sub: "text-sub",
  caption: "text-caption",
  stat: "text-stat font-semibold tabular-nums",
};
const __mTones: Record<string, string> = {
  default: "text-foreground",
  muted: "text-muted-foreground",
  good: "text-ok",
  bad: "text-del",
  warn: "text-warning",
};

function __MTextPart(props: __MProps) {
  const cls = () =>
    [__mSizes[props.size ?? "sub"] ?? __mSizes.sub, __mTones[props.tone ?? "default"] ?? __mTones.default, props.bold ? "font-semibold" : "",
      props.mono ? "font-mono" : "", props.center ? "text-center" : "", props.lines ? `line-clamp-${props.lines}` : "", props.class ?? ""].join(" ");
  return <__MText class={cls()} style={props.style}>{props.children}</__MText>;
}

function __MHeading(props: __MProps) {
  return <__MText class={`text-title font-semibold text-foreground ${props.class ?? ""}`} style={props.style}>{props.children}</__MText>;
}

/** Prose of an answer: Markdown in the reply's own type. */
function __MProse(props: { text: string }) {
  return <__MTextView markdown={props.text} class={`${__mMac ? "text-mac-body" : "text-message"} text-foreground`} />;
}

// Layout -------------------------------------------------------------------------------------------------------

function __MBox(props: __MProps) {
  return (
    <__MView class={__mCls(props.row ? "flex-row flex-wrap items-center gap-2" : "gap-2", props)} style={props.style}>
      {props.children}
    </__MView>
  );
}

function __MRow(props: __MProps) {
  return <__MView class={__mCls("flex-row flex-wrap items-center gap-2", props)} style={props.style}>{props.children}</__MView>;
}

function __MStack(props: __MProps) {
  return <__MView class={__mCls("gap-3", props)} style={props.style}>{props.children}</__MView>;
}

/** Whether a part stands on a Panel: it shares that surface instead of drawing its own. */
const __mOnPanel = __mContext(false);

/** A surface: the reply's own card look. */
function __MPanel(props: __MProps) {
  return (
    <__MView class={__mCls("gap-2 rounded-2xl bg-card p-4", props)} style={props.style}>
      <__mOnPanel.Provider value={true}>{props.children}</__mOnPanel.Provider>
    </__MView>
  );
}

/** Tiles two to a row on a phone, more on a wider screen: each part in it grows from 8 rem. */
function __MTiles(props: __MProps) {
  return (
    <__MView class={`flex-row flex-wrap gap-2 ${props.class ?? ""}`} style={props.style}>
      <__mInTiles.Provider value={true}>{props.children}</__mInTiles.Provider>
    </__MView>
  );
}

function __MDivider(props: __MProps) {
  return <__MView class={`h-px self-stretch bg-border ${props.class ?? ""}`} style={props.style} />;
}

const __mBadgeTones: Record<string, [string, string]> = {
  good: ["bg-ok/15", "text-ok"],
  bad: ["bg-del/15", "text-del"],
  warn: ["bg-warning/15", "text-warning"],
};

function __MBadge(props: __MProps) {
  const tone = () => __mBadgeTones[props.tone] ?? ["bg-tile", "text-muted-foreground"];
  return (
    <__MView class={`self-start rounded-full px-2 py-0.5 ${tone()[0]} ${props.class ?? ""}`} style={props.style}>
      <__MText class={`text-caption font-medium ${tone()[1]}`}>{props.children}</__MText>
    </__MView>
  );
}

// Data ---------------------------------------------------------------------------------------------------------

/** A number with its name: `<Stat label="Users" value={1204} delta={0.12} />`. A delta (a fraction) shows as +12%. */
function __MStat(props: __MProps) {
  const value = () => {
    const v = __mRead(props.value);
    return typeof v === "number" ? (props.format ? props.format(v) : __mCompact(v)) : String(v ?? "");
  };
  const delta = () => __mRead(props.delta) as number | undefined;
  return (
    <__MView class={__mCls(__mOnPanel() ? "min-w-24 gap-1" : "min-w-24 gap-1 rounded-2xl bg-card p-3", props)} style={props.style}>
      <__MText class="text-caption text-muted-foreground line-clamp-1">{props.label}</__MText>
      <__MText class="text-stat font-semibold tabular-nums text-foreground">{value()}</__MText>
      <If when={typeof delta() === "number"}>
        <__MText class={`text-caption tabular-nums ${(delta() ?? 0) >= 0 ? "text-ok" : "text-del"}`}>
          {`${(delta() ?? 0) >= 0 ? "+" : "−"}${__mNumber(Math.abs((delta() ?? 0) * 100), 1)}%${props.note ? " " + props.note : ""}`}
        </__MText>
      </If>
      <If when={typeof delta() !== "number" && props.note}><__MText class="text-caption text-muted-foreground">{props.note}</__MText></If>
    </__MView>
  );
}

function __MProgress(props: __MProps) {
  const share = () => Math.max(0, Math.min(1, Number(__mRead(props.value) ?? 0) / (props.max ?? 1)));
  return (
    <__MView class={__mCls("gap-1", props)} style={props.style}>
      <If when={props.label}>
        <__MView class="flex-row justify-between">
          <__MText class="text-caption text-muted-foreground">{props.label}</__MText>
          <__MText class="text-caption tabular-nums text-muted-foreground">{`${Math.round(share() * 100)}%`}</__MText>
        </__MView>
      </If>
      <__MView class="h-2 overflow-hidden rounded-full bg-track">
        <__MView class="h-2 rounded-full bg-primary" style={{ width: `${share() * 100}%` }} />
      </__MView>
    </__MView>
  );
}

const __mStrokes = ["stroke-chart-1", "stroke-chart-2", "stroke-chart-3", "stroke-chart-4", "stroke-chart-5"];
const __mFills = ["fill-chart-1", "fill-chart-2", "fill-chart-3", "fill-chart-4", "fill-chart-5"];
const __mDots = ["bg-chart-1", "bg-chart-2", "bg-chart-3", "bg-chart-4", "bg-chart-5"];

/**
 * A chart of rows: `<Chart data={rows} x="day" y="users" />`. `y` may name several series (`y={["web", "app"]}`);
 * `kind` is line (the default), area or bar. Axes, grid, colours and a legend come with it. A finger cannot hover a
 * chart, so `pick` adds a slider under it that picks a row, shown above it and marked on it (on the Mac the pointer
 * picks too).
 */
function __MChart(props: __MProps) {
  const rows = () => (__mRead(props.data) as Record<string, unknown>[] | undefined) ?? [];
  const ys = (): string[] => {
    const y = props.y ?? "y";
    return Array.isArray(y) ? y : [y];
  };
  const kind = () => (props.kind ?? "line") as "line" | "area" | "bar";
  const label = (i: number) => {
    const row = rows()[i];
    const v = row && props.x ? row[props.x as string] : i;
    return props.xFormat ? String(props.xFormat(v, i)) : String(v ?? "");
  };
  const value = (key: string) => (d: Record<string, unknown>) => Number(d[key] ?? 0);
  const yFormat = (v: number) => (props.format ? String(props.format(v)) : __mCompact(v));
  const name = (key: string) => String(props.names?.[key] ?? key);
  const picked = __mSignal<number | null>(null);
  const shown = () => {
    const n = rows().length;
    if (n === 0) return 0;
    const at = picked();
    return at === null || at >= n ? n - 1 : at;
  };
  // Each PlotAxis otherwise adds a silent TalkBack stop (longbridge/nsh#8483). Keep the plot and its actions in the tree.
  const android = __mPlatform.os === "android";
  const axes = () => (
    <>
      <__MAxis placement="left" ticks={4} format={(v: number) => yFormat(v)} labelClass="pr-2 text-caption text-muted-foreground" />
      <__MAxis placement="bottom" ticks={Math.min(5, Math.max(1, rows().length))} format={(v: number) => (Number.isInteger(v) ? label(v) : "")}
        labelClass="pt-1 text-caption text-muted-foreground" />
    </>
  );
  return (
    <__MView class={__mCls("gap-2", props)} style={props.style}>
      <If when={props.title}><__MText class="text-sub font-semibold text-foreground">{props.title}</__MText></If>
      <If when={rows().length > 0 && (props.pick || ys().length > 1)}>
        <__MView class="flex-row flex-wrap items-center gap-x-3 gap-y-1">
          <If when={props.pick}><__MText class="text-caption font-medium text-foreground">{label(shown())}</__MText></If>
          <Each of={ys()}>{(key, i) => (
            <__MView class="flex-row items-center gap-1">
              <__MView class={`size-2 rounded-full ${__mDots[i() % 5]}`} />
              <__MText class="text-caption tabular-nums text-muted-foreground">
                {props.pick ? `${name(key())} ${yFormat(Number(rows()[shown()]?.[key()] ?? 0))}` : name(key())}
              </__MText>
            </__MView>
          )}</Each>
        </__MView>
      </If>
      <__MPlot data={rows()} x={(_: unknown, i: number) => i} xScale={kind() === "bar" ? { type: "band" } : undefined}
        accessibilityLabel={android ? props.title || ys().map(name).join(", ") : undefined}
        style={{ height: props.height ?? 180, marginLeft: 40, marginBottom: 20, marginRight: 4 }}
        crossLineClass={__mMac ? "w-px bg-border" : undefined} onHoverChange={(e: { index: number | null }) => __mMac && e.index !== null && picked.set(e.index)}>
        <__MGrid class="stroke-border" />
        <Each of={ys()}>{(key, i) => (
          <>
            <If when={kind() === "bar"}>
              <__MBar value={value(key())} class={__mFills[i() % 5]} stack={props.stacked ? "all" : undefined} />
            </If>
            <If when={kind() === "area"}>
              <__MArea y1={value(key())} class={`${__mFills[i() % 5]} opacity-20`} />
            </If>
            <If when={kind() !== "bar"}>
              <__MLine y={value(key())} class={`${__mStrokes[i() % 5]} stroke-2`} />
            </If>
            <If when={props.pick && kind() !== "bar"}>
              <__MDot value={(d: Record<string, unknown>, at: number) => (at === shown() ? Number(d[key()] ?? 0) : (undefined as unknown as number))} r={4}
                class={__mFills[i() % 5]} />
            </If>
          </>
        )}</Each>
        <If when={android} else={axes()}>
          <__MView class="absolute inset-0" style={{ pointerEvents: "none" }} importantForAccessibility="no-hide-descendants">
            {axes()}
          </__MView>
        </If>
      </__MPlot>
      <If when={props.pick && rows().length > 1}>
        <__MSlide value={shown()} min={0} max={rows().length - 1} step={1} accessibilityLabel={props.title ?? "Pick a point"}
          onChange={(e: { value: number }) => picked.set(Math.round(e.value))} />
      </If>
    </__MView>
  );
}

type __MColumn = { key: string; label: string; format?: (v: unknown) => string };

/**
 * A table of rows: `<Table rows={[{ name: "A", users: 12 }]} />`. `columns` picks and orders keys, or names them
 * (`[{ key: "users", label: "Users", format: (v) => … }]`). Numbers line up on the right.
 */
function __MTable(props: __MProps) {
  const rows = () => (__mRead(props.rows) as unknown[] | undefined) ?? [];
  const cols = (): __MColumn[] => {
    const given = props.columns as (string | { key: string; label?: string; format?: (v: unknown) => string })[] | undefined;
    const first = rows()[0];
    const keys = given ?? (Array.isArray(first) ? first.map((_, i) => String(i)) : Object.keys((first as object) ?? {}));
    return keys.map((c) => (typeof c === "string" ? { key: c, label: c } : { ...c, label: c.label ?? c.key }));
  };
  const cell = (row: unknown, key: string) => (Array.isArray(row) ? row[Number(key)] : (row as Record<string, unknown>)?.[key]);
  const shown = (v: unknown, format?: (v: unknown) => string) => (format ? format(v) : typeof v === "number" ? __mNumber(v) : String(v ?? ""));
  const numeric = (key: string) => rows().length > 0 && rows().every((r) => typeof cell(r, key) === "number" || cell(r, key) === undefined);
  return (
    <__MView class={__mCls("overflow-hidden rounded-2xl bg-card", props)} style={props.style}>
      <If when={!Array.isArray(rows()[0]) || props.columns}>
        <__MView class="flex-row gap-2 px-3 py-2">
          <Each of={cols()}>{(c) => (
            <__MText class={`flex-1 text-caption font-medium text-muted-foreground ${numeric(c().key) ? "text-right" : ""}`}>{c().label}</__MText>
          )}</Each>
        </__MView>
      </If>
      <Each of={rows()}>{(row) => (
        <__MView class="flex-row gap-2 border-t border-border px-3 py-2">
          <Each of={cols()}>{(c) => (
            <__MText class={`flex-1 text-sub text-foreground ${numeric(c().key) ? "text-right tabular-nums" : ""}`}>{shown(cell(row(), c().key), c().format)}</__MText>
          )}</Each>
        </__MView>
      )}</Each>
    </__MView>
  );
}

type __MStep = { title: string; note?: string; done?: boolean };

/** Steps in order: `<Steps items={["Install", { title: "Sign in", note: "…" }]} done={1} />`. */
function __MSteps(props: __MProps) {
  const items = (): __MStep[] => ((__mRead(props.items) as unknown[]) ?? []).map((it) => (typeof it === "string" ? { title: it } : (it as __MStep)));
  const done = (it: __MStep, i: number) => it.done ?? i < Number(__mRead(props.done) ?? 0);
  return (
    <__MView class={__mCls("gap-3", props)} style={props.style}>
      <Each of={items()}>{(it, i) => (
        <__MView class="flex-row gap-3">
          <__MView class={`size-6 items-center justify-center rounded-full ${done(it(), i()) ? "bg-primary" : "border border-border bg-card"}`}>
            <__MText class={`text-caption font-semibold ${done(it(), i()) ? "text-primary-foreground" : "text-muted-foreground"}`}>{done(it(), i()) ? "✓" : String(i() + 1)}</__MText>
          </__MView>
          <__MView class="flex-1 gap-0.5 pt-0.5">
            <__MText class={`text-sub ${done(it(), i()) ? "text-muted-foreground" : "font-medium text-foreground"}`}>{it().title}</__MText>
            <If when={it().note}><__MText class="text-caption text-muted-foreground">{it().note}</__MText></If>
          </__MView>
        </__MView>
      )}</Each>
    </__MView>
  );
}

/** What changed: `<Diff before={a} after={b} />` (or `patch`), one column on a phone. */
function __MDiff(props: __MProps) {
  return (
    <__MView class={__mCls("overflow-hidden rounded-2xl bg-card", props)} style={props.style}>
      <__MDiffView oldValue={(__mRead(props.before) as string | undefined) ?? null} newValue={(__mRead(props.after) as string | undefined) ?? null}
        patch={props.patch ?? null} language={props.language ?? null} layout={__mMac && props.split ? "split" : "unified"} class="text-code" />
    </__MView>
  );
}

const __mAsked = new Set<string>();

/** A picture the computer finds for the words: `<Image query="Kyoto in autumn" />`. Until it comes, its words; under
 * it, whom the picture's license asks to credit. */
function __MImagePart(props: __MProps) {
  const query = () => String(props.query ?? props.alt ?? "").trim();
  const picture = () => __mImages()[query().toLowerCase().split(/\s+/).join(" ")];
  const source = () => picture()?.src ?? "";
  __mEffect(() => {
    const q = query();
    if (!q || __mAsked.has(q) || __mUntracked(source)) return;
    __mAsked.add(q);
    __mPost("genui.image", { query: q });
  });
  return (
    <__MView class={__mCls("gap-1", props)} style={props.style}>
      <__MView class="overflow-hidden rounded-2xl bg-tile" style={{ height: props.height ?? 180 }}>
        <If when={source() && source() !== "none"} else={
          <__MView class="flex-1 items-center justify-center p-3">
            <__MText class="text-caption text-center text-muted-foreground">{String(props.alt ?? query())}</__MText>
          </__MView>
        }>
          <__MImage src={source()} accessibilityLabel={String(props.alt ?? query())} class="flex-1" style={{ objectFit: props.fit ?? "cover" }} />
        </If>
      </__MView>
      <If when={picture()?.credit}><__MText class="text-micro text-muted-foreground line-clamp-1">{picture()?.credit}</__MText></If>
    </__MView>
  );
}

/** Pictures side by side that scroll: `<Gallery queries={["…", "…"]} />`. */
function __MGallery(props: __MProps) {
  const queries = () => (__mRead(props.queries) as string[] | undefined) ?? [];
  return (
    <__MScroll horizontal class={props.class ?? ""} contentClass="flex-row gap-2">
      <Each of={queries()}>{(q) => <__MImagePart query={q()} height={props.height ?? 160} style={{ width: props.width ?? 220 }} />}</Each>
    </__MScroll>
  );
}

// Controls -----------------------------------------------------------------------------------------------------

function __MSlide(props: __MProps) {
  return (
    <__MSlider {...(props as object)} class="h-8 justify-center" trackClass="h-1.5 rounded-full bg-track"
      rangeClass="h-1.5 rounded-full bg-primary" thumbClass="size-6 rounded-full border-2 border-primary bg-card" />
  );
}

/** A slider with its name and value above it. `value` may be a state: it is read and set. */
function __MSliderPart(props: __MProps) {
  const v = __mBind<number>(props);
  const shown = () => (props.format ? String(props.format(v.get())) : __mTextOf(v.get()));
  return (
    <__MView class={__mCls("gap-1", props)} style={props.style}>
      <If when={props.label}>
        <__MView class="flex-row items-baseline justify-between gap-2">
          <__MText class="text-caption text-muted-foreground">{props.label}</__MText>
          <__MText class="text-caption font-medium tabular-nums text-foreground">{shown()}</__MText>
        </__MView>
      </If>
      <__MSlide value={v.get()} min={props.min ?? 0} max={props.max ?? 100} step={props.step ?? 1} disabled={props.disabled}
        accessibilityLabel={props.accessibilityLabel ?? props.label} onChange={(e: { value: number }) => v.set(e.value)} />
    </__MView>
  );
}

function __mChildText(children: unknown): string {
  const c = __mRead(children);
  if (Array.isArray(c)) return c.map(__mChildText).join("");
  return typeof c === "string" || typeof c === "number" ? String(c) : "";
}

/** A pill button: `primary` (the default) or `secondary`; `selected` marks the chosen. `send` makes its press the
 * person's answer: `send` alone sends its words, `send="…"` those, with `context`. */
function __MAction(props: __MProps) {
  const strong = () => props.selected ?? (props.kind ?? "primary") === "primary";
  const sends = () => props.send !== undefined && props.send !== false;
  const press = () => {
    props.onPress?.();
    if (sends()) __mSend(typeof props.send === "string" ? props.send : __mChildText(props.children) || "Done", props.context);
  };
  return (
    <__MButton onPress={press} disabled={props.disabled ?? (sends() && __mAnswered() !== null)} selected={props.selected}
      class={__mCls(`min-h-10 items-center justify-center rounded-full px-4 py-2 active:opacity-80 disabled:opacity-50 ${strong() ? "bg-primary" : "border border-border bg-card"}`, props)}>
      <__MText class={`text-sub font-medium ${strong() ? "text-primary-foreground" : "text-foreground"}`}>{props.children as never}</__MText>
    </__MButton>
  );
}

/** One of several: `<Choice options={["S", "M", "L"]} value={size} />`; with `send`, a pick is the person's answer. */
function __MChoice(props: __MProps) {
  const v = __mBind<unknown>(props);
  const options = () => ((__mRead(props.options) as unknown[]) ?? []).map((o) => (typeof o === "object" && o !== null ? (o as { label: string; value: unknown }) : { label: String(o), value: o }));
  const sends = () => props.send !== undefined && props.send !== false;
  return (
    <__MView class={__mCls("flex-row flex-wrap gap-2", props)} style={props.style}>
      <Each of={options()}>{(o) => (
        <__MAction kind="secondary" selected={v.get() === o().value || (sends() && __mAnswered()?.context?.value === o().value)}
          disabled={sends() && __mAnswered() !== null}
          onPress={() => {
            v.set(o().value);
            if (sends()) __mSend(typeof props.send === "string" ? `${props.send} ${o().label}` : o().label, { ...(props.context ?? {}), value: o().value });
          }}>{o().label}</__MAction>
      )}</Each>
    </__MView>
  );
}

function __MToggle(props: __MProps) {
  const v = __mBind<boolean>(props);
  const track = __mMac ? "h-[22px] w-[36px] rounded-full bg-track checked:bg-primary" : "h-[30px] w-[50px] rounded-full bg-track checked:bg-primary";
  const thumb = __mMac ? "m-[3px] size-4 rounded-full bg-card checked:translate-x-[14px]" : "m-[2px] size-[26px] rounded-full bg-card checked:translate-x-[20px]";
  return (
    <__MView class={__mCls("min-h-11 flex-row items-center justify-between gap-3", props)} style={props.style}>
      <__MText class="flex-1 text-sub text-foreground">{props.label}</__MText>
      <__MSwitch checked={!!v.get()} disabled={props.disabled} accessibilityLabel={props.label} onChange={(e: { checked: boolean }) => v.set(e.checked)}
        trackClass={track} thumbClass={thumb} />
    </__MView>
  );
}

/** A field to type in: `<Field label="Budget" value={budget} number />`. */
function __MField(props: __MProps) {
  const v = __mBind<string | number>(props);
  return (
    <__MView class={__mCls("gap-1", props)} style={props.style}>
      <If when={props.label}><__MText class="text-caption text-muted-foreground">{props.label}</__MText></If>
      <__MInput value={String(v.get() ?? "")} placeholder={props.placeholder} accessibilityLabel={props.label ?? props.placeholder}
        keyboardType={props.number ? "decimal-pad" : undefined}
        class="min-h-11 rounded-(--radius-control) border border-border bg-card px-3 py-2 text-sub text-foreground"
        onChange={(e: { value: string }) => v.set(props.number && e.value.trim() !== "" && !isNaN(Number(e.value)) ? Number(e.value) : e.value)} />
    </__MView>
  );
}

// HTML ---------------------------------------------------------------------------------------------------------

let __mHtmlIds = 0;
type __MPlace = { measure(): Promise<{ bounds: { size: { width: number; height: number } }; pagePosition: { x: number; y: number } } | null> };

/**
 * What the parts cannot draw (3D, sound, a canvas of its own): `<Html height={260}>…</Html>`. The app shows it in a
 * web view of its own over this place: no network, no storage, nothing of the app's; the card's colours and type.
 */
function __MHtml(props: __MProps) {
  const id = `h${++__mHtmlIds}`;
  let place: __MPlace | undefined;
  const tell = () => {
    void place?.measure().then((m) => {
      if (!m) return;
      __mPost("genui.html", { id, html: String(props.html ?? ""), x: m.pagePosition.x, y: m.pagePosition.y, width: m.bounds.size.width, height: m.bounds.size.height });
    });
  };
  return (
    <__MView ref={(r: unknown) => { place = r as __MPlace; }} class={__mCls("overflow-hidden rounded-2xl bg-tile", props)}
      style={{ height: props.height ?? 240, ...(props.style ?? {}) }} onLayout={tell}>
      <If when={__mMac}>
        <__MView class="flex-1 items-center justify-center p-3">
          <__MText class="text-caption text-center text-muted-foreground">This part shows on the phone and in the browser</__MText>
        </__MView>
      </If>
    </__MView>
  );
}

// The card ----------------------------------------------------------------------------------------------------

function __MAnswerRoot(props: { children?: unknown }) {
  return <__MView class="gap-3">{props.children as never}</__MView>;
}

const __mewlaCard = {
  /** Sends `label` to the agent as the person's message, with `context` (up to 4 KB) for it to read. */
  send: __mSend,
  /** A value kept for this card on this device: it is there again after the app restarts. */
  state: __mState,
  /** What the person sent from this card ({label, context}), or null: a card may show it done. */
  answered: () => __mAnswered(),
  Action: __MAction,
  Button: __MAction,
  Slider: __MSliderPart,
  Box: __MBox,
  Row: __MRow,
  Stack: __MStack,
  Panel: __MPanel,
  Tiles: __MTiles,
  Divider: __MDivider,
  Badge: __MBadge,
  Text: __MTextPart,
  Heading: __MHeading,
  Stat: __MStat,
  Progress: __MProgress,
  Chart: __MChart,
  Table: __MTable,
  Steps: __MSteps,
  Diff: __MDiff,
  Image: __MImagePart,
  Gallery: __MGallery,
  Choice: __MChoice,
  Toggle: __MToggle,
  Field: __MField,
  Html: __MHtml,
  __Answer: __MAnswerRoot,
  __Prose: __MProse,
  // An answer's live value in its prose. Only a key here: an answer's `const { …, __mText } = __mewlaCard` runs in the
  // same script as this shell, so a top-level __mText here would be a redefined global (the card would not run).
  __mText: __mTextOf,
};

function __MewlaRoot(props: { card: (props: object) => never; answer: boolean }) {
  return (
    <__MView>
      <__MView class={props.answer ? "gap-3" : "gap-3 p-4"} onLayout={(e) => __mPost("genui.size", { height: e.bounds.size.height })}>
        <__MBoundary
          fallback={(error: unknown) => {
            __mPost("genui.error", { message: String((error as Error)?.stack ?? error) });
            return <__MView />;
          }}>
          <props.card />
        </__MBoundary>
      </__MView>
    </__MView>
  );
}

function __mewlaMount(card: unknown, answer?: boolean) {
  if (typeof card !== "function") {
    __mPost("genui.error", { message: "the card's module has no default export of a component" });
    return;
  }
  __mMount(() => <__MewlaRoot card={card as (props: object) => never} answer={answer === true} />);
}
