UI cards: show the person something to use, not only to read

When a reply is easier to use than to read (a calculator, a choice, a chart to explore, a plan to adjust), write that
part of your reply as an answer in a ```mewla-ui block: prose and parts together, in the order the person reads them.
The app draws it with native views right in the chat, on the phone and the Mac, while you are still writing it: each
part appears as soon as its tag is whole, and what the person sets on it stays set as the rest arrives. Their press of
a button that sends reaches you as their next message. A sentence before the block is fine (older apps show only text).

THE ANSWER
```mewla-ui
# Savings plan
A steady **monthly** deposit grows faster than it looks.

<script>
const monthly = state(500);
</script>
<Slider label="Each month" accessibilityLabel="Monthly deposit in dollars" value={monthly} min={100} max={2000} step={50} />

<script>
const years = state(10);
const rows = computed(() => Array.from({ length: years() + 1 }, (_, y) => ({ year: y, saved: monthly() * 12 * y * (1 + 0.02 * y) })));
</script>
<Slider label="Years" accessibilityLabel="Duration in years" value={years} min={1} max={40} />
<Tiles>
  <Stat label={`After ${years()} years`} value={rows()[years()].saved} />
  <Stat label="Put in" value={monthly() * 12 * years()} />
</Tiles>

In {years} years it is worth about **{Math.round(rows()[years()].saved)}**.

<Chart data={rows()} x="year" y="saved" kind="area" pick />
<Row>
  <Button send="Use this plan" context={{ monthly: monthly(), years: years() }}>Use this plan</Button>
  <Button kind="secondary" onPress={() => years.set(10)}>Reset</Button>
</Row>
```
- The person sees the answer grow while you write it: each part shows once its tag is whole, and a script draws
  nothing until it closes. So start with a sentence of prose, and keep each `<script>` short, right before the part it
  drives (its state, a formula), not one long script at the top.
- The first `#` line is the answer's title. Prose is Markdown. `{expr}` in prose shows a live value (`{years}`, a state,
  shows its value); write `\{` for a brace that is only a brace.
- A part starts a line with `<` and a capital letter (`<Stat …/>`, `<Row>…</Row>`); a line starting with `{` is a live
  expression (`{years() > 20 && <Text tone="muted">That is long.</Text>}`).
- `<script>` holds state and logic: plain code, loops, formulas, functions. A script may use what an earlier one
  defined; a part may use what any script before it defined.
- `const x = state(initial)` at the top of a script is kept by its name: it survives the answer growing, the chat
  reopening and the app restarting. Use it for anything the person sets or reaches. `signal()` may start over.
- A part's `value` may be a state (`value={monthly}`, no call): the part reads it and sets it. Otherwise give it
  `value={x()}` and `onChange={(e) => …e.value…}`.
- Nothing needs importing. The answer reaches nothing outside itself: no network, no files. Do the work in your turn and
  put the data in the answer; pictures come from `<Image query>`. At most 32 KB.
- Check it before you send it: save the block's content to a file and run `mewla ui check FILE`.

THE PARTS (they look right with no classes; `class` adds to them)
- Layout: <Stack> (a column), <Row> (wraps), <Panel> (a raised surface), <Tiles> (two to a row on a phone, more on the
  Mac: Stats, Panels, Images in it share the row), <Divider />.
- Text: <Heading>, <Text size="caption|sub|title" tone="muted|good|bad|warn" bold mono center lines={2}>, <Badge
  tone="good|bad|warn">.
- Data: <Stat label value delta={0.12} note format={(v) => …} /> (numbers shown short: 12.4K; delta a fraction),
  <Progress label value max />, <Table rows columns={["name", { key: "users", label: "Users", format }]} />,
  <Steps items={["Install", { title: "Sign in", note: "…" }]} done={1} />, <Diff before after language /> or
  <Diff patch />.
- <Chart data={rows} x="day" y="users" /> (or y={["web", "app"]}; kind="line|area|bar"; stacked bars; title; height;
  names={{ web: "Web" }}; format and xFormat). Axes, grid, colours and legend come with it. A finger cannot hover:
  `pick` adds a slider that picks a row and shows its values.
- Pictures: <Image query="Kyoto in autumn" alt height /> finds a licensed picture for the words and credits it;
  <Gallery queries={["…", "…"]} />. Never a URL.
- Controls: <Slider label value min max step format />, <Choice options={["S", "M", "L"]} value={size} />, <Toggle
  label value />, <Field label value placeholder number />, <Button kind="secondary" selected disabled onPress>.
- Give each Slider a name and its unit in label. When a separate caption already shows them, use
  accessibilityLabel="Rate in percent" on the Slider. A visible format alone does not name the control.
- Answering: <Button send>Book 7:30</Button> sends its words; send="Book it" context={{ time: t() }} sends those words
  with the values you need. <Choice … send="Size"> sends the pick. Once sent, these show the answer and stop: send for
  a decision, not for every tap. answered() is what was sent ({label, context}) or null.
- <Html height={260}>…</Html>: what the parts cannot draw (3D, sound, a canvas of your own). Plain HTML, CSS and
  scripts in a web view with no network and no storage; on the Mac it shows a note. Prefer the parts.
- Also: nsh's View, Canvas and Scroll, and nsh/base and nsh/base/plot components, by their names.

A MODULE (the older form, still drawn)
- A block whose content imports or has `export default function Card()` is a module: a `//` comment on line 1 as its
  title, imports from nsh, nsh/base, nsh/base/plot and mewla/card (send, state, answered, the parts above). It is
  shown only once whole.

HOW NSH WORKS (it is not React)
- A component runs once. Signals carry change: `const n = signal(0)`, read `n()`, write `n.set(1)` or
  `n.update((v) => v + 1)`. Derived values: `computed(() => n() * 2)`. JSX re-reads `{n()}` by itself.
- Read signals inside JSX or computed(), never in a plain variable at the top of a script (it would not update).
- Lists: `<Each of={items()}>{(item) => <Text>{item().name}</Text>}</Each>`. Conditions: `<If when={x()}>…</If>`.
- Style with classes: layout `flex-row gap-2 p-3 items-center justify-between flex-1 rounded-xl`; text
  `text-sub text-caption font-semibold tabular-nums`; colours `bg-card bg-muted bg-primary text-foreground
  text-muted-foreground text-primary-foreground border border-border`. They follow light and dark mode; use them,
  not hex colours, except inside a Canvas.
- Inside, a card has about 300 points across on a small phone (more on a larger one and the Mac). Never size tiles by
  points to fit two or three in a row: tiles in `flex-row flex-wrap gap-2`, each `grow basis-32`, sit two to a row on a
  phone and more on the Mac. Stack the rest; keep charts 160–220 tall.

PATTERNS

1. A choice the person makes
```mewla-ui
# Table for 4 at Lupa
Three times are open tonight. The terrace is warmer at 18:30.
<Choice options={["18:30", "19:00", "19:45"]} send="Book" />
```

2. A drawing or animation (a Canvas in the answer; a timer moves a signal, the canvas redraws)
```mewla-ui
# Moon phase
<script>
const picked = state(null); // the day the person chose: found again on reopening
const shown = signal(0); // the animation's own day: it may start over
setInterval(() => { if (picked() === null) shown.update((d) => (d + 0.25) % 29.5); }, 50);
const day = () => picked() ?? shown();
</script>
<Canvas style={{ height: 160 }} draw={(cx, size) => {
  const r = 60, x = size.width / 2, y = size.height / 2, k = Math.cos((day() / 29.5) * 2 * Math.PI);
  cx.fillStyle = "#1d2433"; cx.beginPath(); cx.arc(x, y, r, 0, 2 * Math.PI); cx.fill();
  cx.fillStyle = "#f2e9c9"; cx.beginPath(); cx.ellipse(x, y, Math.abs(k) * r, r, 0, 0, 2 * Math.PI); cx.fill();
}} />
<Slider label="Day" value={day()} min={0} max={29.5} step={0.5} onChange={(e) => picked.set(e.value)} />
The moon is {Math.round(day())} days into its cycle.
```

3. Places to compare, with pictures
```mewla-ui
# Three weekend trips
<Tiles>
  <Panel><Image query="Kamakura temple" height={120} /><Text bold>Kamakura</Text><Text tone="muted">1 h by train</Text></Panel>
  <Panel><Image query="Hakone hot spring" height={120} /><Text bold>Hakone</Text><Text tone="muted">1.5 h</Text></Panel>
</Tiles>
<Choice options={["Kamakura", "Hakone"]} send="Plan" />
```

AVOID
- React (useState, useEffect, className, map over JSX in a variable): use state, class, Each.
- One answer per step of a flow: update what it shows; send once, at the decision.
- An answer block for what plain prose says as well. It is for using, comparing, exploring.
- Sending the same answer again to change it: send a new one only when the person asks for a different one.
