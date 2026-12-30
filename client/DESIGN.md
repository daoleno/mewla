# Mewla design language (app)

The look is soft-final's (the owner's pick, 11-12; its SPEC lives in the Brain worklog
`mewla-uiux-1112/site/v/soft-final/SPEC.md`). This file does not define tokens: the numbers live
in code, one place each, and a lint keeps the pages on them (`scripts/ui-tokens.sh`).

| What | The one source | Notes |
| --- | --- | --- |
| Colour | `ui/theme.json` (light and dark) | Pages use the classes (`bg-card`, `text-muted-foreground`, `bg-seal`); a colour outside classes goes through `ui/kit/colors.ts` `color(name)`. Red is only "your move" and "work stopped"; failure is ink. |
| Type | `ui/nsh.json` `tailwind.fontSize` | Six steps and mono: `text-display` 32, `text-title` 20, `text-body` / `text-message` 17, `text-sub` 15, `text-caption` 13, `text-code` 13 and `text-term` 12. 400 and 600 in body copy, 700 for titles. Numbers take `tabular-nums`, not mono. Also `text-stat` 28 (a figure), `text-micro` 11 and the Mac's `text-mac-body|row|sub|small`. The Mac's build lays `macos/density.json` over this table name for name; a size named only here keeps this value. A build fails on a class its table lacks (`scripts/nsh-strict.py`). |
| Radius | `ui/theme.json` `radius-*` | `rounded-(--radius-control)` 14, `rounded-(--radius-group)` 20, `rounded-(--radius-bubble)` 22, `rounded-(--radius-sheet)` 28, `rounded-full`. |
| Waiting and motion | `core/motion/tokens.ts` (`motion.*`), `core/motion/transitions.ts` (`moves.*`) | `dur.fast` 120, `dur.base` 200, `dur.move` 300; `ease.enter`, `ease.exit`, `ease.move`; the spring 380/39. In the UI: `ui/kit/press.ts` (the press), `ui/kit/moves.ts` (`curve`, `animateLayout`), `ui/kit/Toast.tsx`, `ui/kit/CanvasFade.tsx`. |
| Spinner | `RING` in `core/motion/tokens.ts` | 16 in a value's place, 20 in a pressed button; never for a whole page. |
| Touch | SPEC §10.3 | 44 × 44; a smaller visual (a 30 pill, a 32 chip) takes `hitSlop` up to 44. |

Every pressable has the pressed state at touch-down and fades back over `dur.fast` (`PRESS`, `PRESSED`),
a hover well with a pointer and a focus ring with a keyboard. A wait follows SPEC §16.2: nothing under
`wait.quiet`, then a placeholder, a value spinner or a button spinner; named states for failed, away and empty.

## Chat

Your messages sit in a surface bubble (`bg-card`, `radius-bubble`); Brain's replies sit on the canvas. Links are
ink and underlined. A thread is capped at a reading width of 760, centred, at every width.

Brain and a Session draw the same rows (`ui/chat`, soft-final SPEC §1.7):

- **Links** open: a web page in the browser, a file path in the file preview
  pushed over the chat (`ui/chat/links.ts`). A page without its own handler
  is Brain's, so its files are read through Brain's host Session; the Work
  file page uses the same function.
- **Code blocks** carry NSH's built-in Copy (`codeBlockActions`), which shows
  a check for a moment once copied.
- **Edited files** list each file once, from its project down, with +/− in
  `add` and `del` (a Codex patch's counts, or a Claude Edit's or Write's that
  the daemon reads from its recorded hunks); a rename shows and opens its new
  path, and a folded run lists its steps' files
  (`core/timeline/activityFiles.ts`).
- **Pictures**: sent ones above the bubble, framed by a hairline, one alone by
  its shape (200 tall, or 232 wide), several as 120 squares in rows of two; a
  sent file is the composer's tile above the bubble, 240 wide and 64 tall (its
  kind's glyph, its name on one line, nothing else), that opens it. A tool call's as
  thumbnails under its row (96 × 170 tall, 200 × 125 wide; radius 16 on the
  canvas, no fill or padding behind), a reply's at the
  text's width. A failed one keeps its frame with a refresh glyph and loads
  again on a tap. A tap opens the viewer (`PictureViewer`): black in both
  themes, ×, "2 of 3", previous and next, arrow keys and swipe, double tap
  and pinch to zoom, through every picture of the thread in order
  (`core/timeline/threadPictures.ts`).
- **A held piece** (`ui/chat/hold`, owner 12-28; Brain's live chat only). A
  finger resting 360 ms on one piece (a Work's part with its card, a paragraph
  with its list or table, a result, the person's own message;
  `core/timeline/pieces.ts` cuts a reply) lifts it as one with a light haptic,
  the rest dims, six emoji and "+" stand over it and Reply, Copy, Select text
  under it. The finger slides onto one and lets go to pick it. Never the
  system's selection bar, and nothing of this stands on the thread before the
  hold. Places are `core/chat/holdLayout.ts`: near the finger, on screen,
  never over the piece; a piece too tall is held to the room there is. With a
  mouse a right click opens the same menu at the pointer and nothing lifts;
  over dragged words it is Reply and Copy of just those, one drag runs over the
  pieces of a reply, and Copy message and Make a comic are there as before.
  Select text starts the system's selection in place on the block the finger
  was on (a paragraph, a list line, a heading, code, a table, a line of the
  person's own message; the nearest for padding or a picture), with Reply first
  in its menu; the handles draw it into the rest of the piece. Reply: the
  piece flies into the composer as its quote (Work's title, one line of words,
  ×) with the keyboard; the sent bubble carries it and a tap on it goes back to
  the piece, tinted for a moment. An emoji is a badge on the piece's corner; a
  tap changes it or takes it back. Reduce Motion fades. A piece with an ask
  in it is held too, and the ask's buttons keep their taps; the card of a Work
  that waits for an answer is not held. The quote is kept as the draft is; a new
  chat and Ask Brain on a Work's page drop it. A quote of a message that moved
  to its Work's page leads there.
- **An answered question** (owner 12-28: "I can't see which is the question
  and which the answer"): the person's message that answers an ask, picked,
  typed or Done, or a Work's own question, is the answer alone. Over it in the
  bubble stands the question as a reply's quote (`BubbleQuote`, the one
  component: whose it is, the Work's title or Brain, and at most two lines); a
  tap goes to where it was asked. Copy, Reply and an emoji take the answer, and
  an answer edited and sent again quotes the same question, and the ask's card
  then says the new answer. `(ask …)` and
  `Re:` are Brain's framing and never show.
- **Composer's files** (`AttachmentTray`, owner 12-24: show, don't write):
  one row that scrolls sideways inside the composer's card, over the text. A
  picture or video is only its 64 pt thumbnail (radius 16; a video has a play
  mark); any other file is a tile of the same height, its kind's glyph and its
  name on one line. No state word, no size. Uploading: the picture dimmed
  under a ring that fills (it turns where no fraction is known); ready:
  nothing; failed: a retry mark, a tap tries again and says why under the
  row. A 20 pt × sits in the corner, 44 pt to the finger. A screen reader
  hears the name and the state. The terminal's Attach uses the same tiles.
- **The composer floats** (owner 12-25): nothing is painted behind it. The
  thread runs under it to the bottom of the page, in full, and what stands on
  it (chips, a line said over it) has a surface of its own. The page hands one height signal to the composer
  (`over`) and the thread (`under`): the newest row, the jump control and a card
  brought into view all stand above the composer's real height.
- **Composer**: a pasted picture or file is attached (`onFiles`); Esc
  leaves an open message edit on every hardware keyboard; text written into
  a draft from elsewhere (Ask Brain about this) joins what is typed, below
  it (`writeIntoDraft`). What another app shares to Mewla (Android) comes
  into Brain's composer the same way: files that upload at once,
  text below the draft, nothing sent by itself (`ui/more/files/shareIn.ts`).

## Navigation

- **Phone.** The app bar has the menu (☰), the Brain · Sessions switch (text
  tabs with an ink underline; a seal dot on Brain when its Work needs you,
  on Sessions when a Session needs you) and one ⋮ page action. The menu
  slides over the page. Nothing else is pinned under the app bar: no status
  strip, no goal line, no connection banner.
- **Two panes from 1024 pt, or 760 on its side.** A window with at least 1024 pt
  of usable width, or 760 when it is wider than tall and at least 480 high (an
  open foldable held like a book: the iPhone Duo's inner screen on its side, a
  Android 7.6" Fold-in's), on any device, gets the wide layout (see The wide layout): the
  tray as a left pane beside the one stack. It follows the window's shape
  alone, never the device, and crossing the gate only adds or removes the
  pane: the page keeps its state.
- **Side insets.** Every page sits inside the left and right safe areas (a
  foldable's rail, a landscape notch): one frame around each screen in the root
  Stack (`HorizontalSafeAreaFrame`), and floating layers (toasts, sheets, the
  phone float) add the insets themselves.
- **Brain and Sessions have one home per layout.** On phone it is the app
  bar's switch, so the menu does not list them. On wide the left pane holds
  the Brain row and the tray's Sessions (see The wide layout). Never both on
  one screen.
- **Menu.** One ordered list without captions or cards: Calendar, Plugins,
  Skills, Stats, Resources. Settings sits apart at the
  bottom, and under it one quiet line names the current server and its
  state. Rows are a soft-ink glyph and a label, no tiles.
- **Connection state lives in the header** (SPEC §1.3): the cat and the state
  control on home (`core/tray/model.ts`), the pane's state line on wide. On
  every pushed page, while the computer is offline, connecting or must be
  paired again, Back carries the mark: an 8 pt dot at its top-right (grey; red
  for Pair again) and the label "Back · Offline" (`backMark`, `ui/shell/NavPage.tsx`;
  on iOS and Android the page's own Back stands in for the system's while the
  mark shows). No page, chat or list carries a connection banner. A page that
  can't work at all says so in its empty state.
- **An update waits** (owner, 2026-11-14, changed 2026-11-28 and 2026-12-01;
  `core/update/hint.ts`, `ui/update/hint.ts`). On a phone the cat carries a
  12 pt ink dot (`primary`) on its top-right while this app's update waits and
  has not been looked at, and a tap on the cat then opens Settings (the
  computer page under it, one Back away), where the update's row sits first
  instead of in About. The cat's dot goes once that row has been shown and
  comes back with the next version; the computer page's Settings row keeps a
  10 pt ink dot until the update is installed. Red stays "your move": the red
  dot wins over the ink one, and the cat then opens the computer page. The
  computer's own update has no dot on the cat: it is its page's row and Brain's
  chat row. Mewla for Mac downloads its update on its own and shows one
  **Update** button (`ui/update/UpdateButton.tsx`, About's action style, no
  words around it) once it is ready: in the strip at the left pane's right (12 in),
  in Home's and every page's header when the window is one column, at the pane
  header in full screen, whichever computer is current. One click installs and
  restarts into the new app; while it does, the button stays, busy ("Updating",
  the download's share, a 12 pt ring), so the click is seen; a failure turns it
  back to Update and Settings' version row says why. Unclicked, the update is
  put in place when the app quits (or by This Mac's daemon at a quiet moment).
- **The capsule header** (SPEC §11; `ui/shell/Capsule.tsx`, every value and the
  collapse rule in `core/shell/capsule.ts`). On a phone (the app, or a phone's
  browser: `phoneLayout`, NSH's phone idiom) no page has a bar: one
  opaque shape floats 6 below the status bar and 8 from the sides, over a canvas
  strip. Brain: the cat, "Brain" (the computer's name under it with two or more),
  the state control without its pill, ⋯. A Session: Back, the agent's mark (a red
  dot while it needs you), the name, the view button, ⋯. Both collapse while the
  person reads (moved 24 from where the content last rested, away from the newest
  end) and expand at the newest end, on a tap, or when something needs the person;
  Brain's collapsed keeps the cat and a short state ("● 3"), a Session's Back, the
  mark and the name. The terminal starts collapsed. Every other pushed page
  (`NavPage`) has the compact capsule, as wide as what it holds and never a
  hollow middle: Back, the title once the page's own title has scrolled under
  it, then the page's actions right after; Back alone (a 44 circle) on a page
  with no actions while its title shows. It never collapses. Every capsule
  screen stands on the app's canvas (`CapsulePage`): the screen view behind a
  page is painted in the system's theme. Screen keeps its black system header,
  wide keeps its own header. With the side rail up (see The side rail) Back and
  the page's controls are the rail's, and the capsule keeps what is left.
- **Home's tray** (SPEC §1.2, §3.2, §11; `ui/tray/Tray.tsx`, `core/tray/model.ts`)
  rises from the bottom, its top hanging just under home's header and filling
  to the screen's bottom whatever it lists; the header and the page dim under
  it. Its title row is "Work", then the options glyph (Services) and +,
  on the phone, the wide pane and the Mac's pane alike. The counts are on the
  section labels, a quiet number at the right ("Needs you 1", "New 1",
  "In progress 22"); the state control above keeps "1 needs you". Owner
  2026-12-11: the title used to be the sentence "22 running, 1 needs you",
  which wrapped at large text and only repeated the sections and the state
  control, and before that a measured form of it (`core/tray/counts.ts`,
  gone). A count is not a filter; the project chips are the tray's one
  filter: names only, no numbers.
- **The sections** (owner 2026-12-24, layout B with the project tabs). Where a
  Work stands is the computer's to say: `daemon/brain/work_list.go` puts every
  open thing in one section, in order (several Works for one thing are one row that opens their list,
  `ui/work/ThingPage.tsx`; each Work's page names the thing above its title and leads there), and sends it as
  `brain_snapshot.work_list`; the app (`core/work/list.ts`) only draws and
  counts it, and the widget counts the same list. The rules are cases in
  `core/tray/testdata/work-list.json`, which the daemon's and the app's tests
  both read. In order: Needs you, New, In progress, Waiting while it is three
  or fewer, Today, then one group of folded rows: Stuck, a longer Waiting,
  Done, All Sessions. "N in progress" is that section's rows: the state
  control and the cat read it, so what waits or is stuck leaves the cat
  napping, and the control says "N waiting", soft. An In progress row is one
  line, its end where it stands in a word or two ("Drafting", "等审核"), which
  the progress judge writes (`WorkShown.State`); no clock and no live dot, as
  its section says it runs. Several Works in one are a row with how many after
  the name. New is what Brain told the person in Chat and they have not seen
  (`daemon/brain/told.go`): five rows, then "N more"; a row holds its place
  while the list is in front and leaves New when the person leaves it
  (`core/tray/news.ts`, `ui/tray/news.ts`); a thing's page does the same with
  its own New. When unsure whether the person saw something, it stays New: only
  a row wholly on screen, at rest, with nothing over the list, counts
  (`ui/tray/rowsSeen.tsx`), a Work's page only while it is on top, and a reply
  in Chat only once it was on screen (`ui/chat/toldSeen.ts`). Session rows elsewhere say what the Session does: never the
  terminal's footer (`isTerminalFooter`), never its "(mh-…)" id; with nothing
  reported, the agent and project ("Claude Code · mewla"), and end in "● 12m"
  while live. Work detail's Workers are the same rows (`workerRow`).
- **A question is answered in its Needs you row** (owner 2026-12-24;
  `ui/tray/NeedsYou.tsx`, `core/tray/leaving.ts`). A row's title is the
  question, two lines at most, with a hand for something only the person can
  do; whose it is is on the opened question. A tap or Answer opens it in
  place, one at a time, with the card Chat has: Brain's ask and a Work's
  question are `QuestionBody` (`ui/chat/AskCard.tsx`), a Worker's question,
  approval, plan or sign-in its request card (`OpenCard`). Answered, the row
  says so for a moment and leaves; the count goes down at once. Settled
  elsewhere while open, it says how, and words typed for it go to Brain's
  message box. Before, Answer closed the tray and scrolled the chat to the top
  of the reply, so a card at the end of a long one was screens away: nothing
  in Needs you goes to the chat to be answered. "Show in chat" is for the
  context and lands on the card itself: the thread measures it where it came
  to be and corrects until it is in view, then rings it
  (`core/timeline/landing.ts`). Rows with nothing to answer end in Open. A
  notification opens its question the same way (`mewla://sessions?ask=<key>`).
- **Failures show at the action.** Send stays pressable while offline: the
  composer says "Not sent: Mewla can't reach your computer. Your message is
  still here." and keeps the draft; the note clears on reconnect. Drafts also survive a reload
  and an app restart (`services/draftStore.ts`, 14 days, cleared on send). A sent
  message waits in the queue and goes out by itself; one that could not be
  delivered shows a "!" you tap to send it again.
  Other actions (New chat, a Work action) fail with a toast.
- **Design says it, not a sentence** (owner 12-30: 「用文字来表达功能，而不是良好设计」). A row is one line: its name, and one
  value or one control at the right. A second line is only for a state the person must act on (an error, "No current
  server"), never for how something works, what it costs, where it is kept or which build runs. An amount is a figure at the
  right, or a figure with a picture on the row's own page; a time or a choice is a thing one touches; a control that
  cannot be used is not shown. What only support needs is copied from the thing itself (held down, right click). Words are
  deleted, not moved into a tooltip; an accessibility label may say more than the eye sees. The parts hold it: a
  `SwitchRow` has no second line for what it does, only `value`, `fact` and `trouble`; an empty page is its glyph and its
  title, with a button or a command to copy where there is a way on; a rename field's placeholder says what empty gives; a
  stored key shows in its own field; a figure that is not of now carries its time. A fixed text as a `Section`'s `footer`,
  a `Row`'s `subtitle` or an `EmptyState`'s `detail` fails `core/sentences.test.ts`. What stays in words: what the person
  must know before they let someone or something in, delete, or make public, and what went wrong.
- Settings (owner 12-17) is four groups a person can name, the most used
  first, none of one row where it can be helped: **Agents** (Permissions,
  Model Providers: the computer's), **General** (Appearance, Pet, Strong
  calendar alerts off the web, Feed, Friends), **Privacy** (usage
  counts, but not where the computer never sends any; Privacy Policy) and
  **About** (`ui/update/AboutRow.tsx`: the app's mark, name and version with
  the one state of its update in the same row, "0.5.46 → 0.5.47" and a button
  while one waits; What's new, Support, licenses). There is no Virtual screen
  switch: agents always get a screen of their own where the computer can give
  one. Browser stays hidden from the menu.
- **Mewla for Mac's places** (owner 12-16, the Mac redesign's option 1): Brain,
  All Sessions, Calendar, Screen and Settings are the dock under the left pane
  (`ui/shell/MacRail.tsx` `MacDock`) and the foot of the rail when the pane is
  folded, each with the soft well (a 12 % wash of ink, the glyph in ink, no solid block; owner 12-18) while its page shows (Brain also while
  its terminal is in front). That is their one home on the Mac, not the
  computer page behind the cat. Settings is the computer page, the cat's
  (owner 12-17: the button a desktop person sees goes where the cat does,
  the page with Computers, whichever computer is in use; nothing lives only
  behind the cat): the dock's and rail's Settings, G then , and the palette
  open it, and its well is lit there. Settings itself is the one Settings of
  every Mewla, in the main window (owner 12-17: no Settings window): ⌘,, the
  Mewla menu's and the cat menu's Settings… open it over the computer page,
  as the page's own Settings row does, so the gear stays lit and Back lands
  there. The Mac adds its own rows to the groups
  (`ui/mac/MacSettingsRows.tsx`): Start at login, Quick chat and Screen in
  Quick Chat in General, Watch in Agents, Connections (where phones reach
  this Mac, Turn off LAN) while This Mac is in use.
- **A row's label never breaks inside a word** (owner 12-17, "Appeara / nce" on a 363-point phone). A choice among a few
  words is a value row ("Appearance  Auto ›") whose sheet lists the choices, never a segmented control beside the label;
  a control after a title (`Row` `trailing`: a button, a switch, a state) goes under the title, at the right, when the title
  could not keep its longest word beside it (`longestWordWidth`, `kit/kit.tsx`); a state is a subtitle in its tone, not a word
  that takes the title's room. No line explains why a switch is off, and one that can never be used here is not shown. A headless test holds it:
  `ui/more/settings/SettingsWrap.test.tsx` measures every text of Settings and its pages at the owner's 363 points and at
  large text, against the width each word needs alone (`ui/testing/WordProbeApp.tsx`).
- **A short name with a chip stays one line** (owner 12-29: of two agent rows, one had its chip underneath). Where the
  title is the app's own short name and the chip cuts its own text (Model Providers' agents and Fallback), `Row`
  `titleWhole` keeps the name whole at the left and gives the chip the rest of the row, a long Provider name cut inside
  it. The app's own word is never cut: the chip says "Official" (the menu says "Official login") and goes under where
  that does not fit beside the name (a 320-point phone, large text). A Provider's second line gives up its
  address before its model count (`Row` `subtitleTail`). Held by `ui/more/settings/ProvidersRows.test.tsx`.
  A row's tile or glyph never leaves its title's line (owner 12-22: a folder of screenshots at three lines a file): only
  what follows the title goes under, and a word wider than the whole line beside the tile is cut there with "…". A list
  of files draws one row each: the name on one line cut in the middle (`Row` `fileName`, `kit/FileName.tsx`), so its end
  and extension stay, over the size; a picture has its own glyph.
  The same holds for every `Row` with a control, a state or a `value` after its title: `ui/testing/RowWrap.test.tsx`
  measures the title's frame beside a button, a switch-sized state, a meter and a short and a long value, at 363 points and
  text 1.3, and at 320 and 1.15 (a long `value` used to leave a model id 60 points).
- **One home per destination.** Every screen you can go to (Calendar,
  Plugins, Skills, Stats, Resources, Settings) has exactly one entry point:
  its menu row. A ⋮ menu, a header title tap or a page button never repeats
  a menu destination. A ⋮ menu holds only actions on the current screen:
  Brain's is Work (phone only: the Work sheet, with the count line as its
  detail), New chat, Switch executor, Open terminal, Browse workspace; a
  Session's is New terminal, Rename, Model, Open Web, Open Brain (its linked
  Work), Terminate. Sessions' ⋮ holds New session and Services. Contextual
  recovery links ("Open Settings" in a no-server empty state) are fine: they
  fix the screen you are on rather than navigate elsewhere.
  So are links to one item, which is not the destination itself: a
  Calendar run's Work and Session name their schedule (calendar glyph,
  "运营：挖稿 · Oct 27") on the Work rail slip, the Work page, the Session
  row and the Session header, and tapping it (the header's title, on a
  Session) opens that item at that run, like Open Brain opens a Session's
  Work.
- **⋮ is a page's menu; ⋯ is an item's.** The header action of a page or
  sheet (Brain, Sessions, a Session, Screen, Browser, a Work, a diff) draws
  `more-vertical`. A menu on one thing in a list or under a reply (a message,
  a post, a provider row) draws `more-horizontal`.

### The side rail

An iPhone that keeps a vertical bar at one side (the iPhone Duo: its cover screen either way up, its inner
screen on its side, the outer edge of either app in Split View) gets Mewla's buttons in that bar
(`ui/shell/Rail.tsx`; the gate, every number and the fit rule in `core/shell/rail.ts`). The gate is one value,
`rail` (`ui/shell/layout.ts`): iOS, the phone idiom, a side safe-area inset of at least 80 on one side and none
on the other. A phone's cutout on its side (about 62, both sides), Android, the web and the inner screen
upright never have it.

- **What it holds.** Icons only, 44 pt targets, the 22 glyph, English accessibility labels, no text. The system's
  own items (the Island and the status items, which open Control Center) sit at the camera's end of the bar:
  its top on the cover screen upright (174) and the inner screen on its side (124), its foot on the cover
  screen on its side (82), each measured with the bar on the right. The rail keeps clear of them
  (`railEnds`); a bar on the left (the other rotation, Split View's left app) keeps both ends clear, since its
  camera's end is not known. The rail's foot rises above the keyboard while it is up, and More puts the keyboard away before its sheet opens (the phone's action sheet does not keep clear of it). From the rail's top down: the page's controls, moved out of its header, never duplicated: Back (with the
  connection mark) when there is a page to go back to, then the page's actions (a Session's Git, view and ⋯;
  Brain's ⋯; Git review's ⋯; a file's Download, Copy), then what comes and goes while the page is shown: Stop
  while a turn runs, a changed file's Refresh (`railPageOrder`). A control that appears never moves another
  under a finger: a Stop appearing above Brain's ⋯ once took a tap meant for the menu.
  At the bar's foot, the app's places (`RAIL_PLACES`, a table the owner may change): Brain (home, the accent
  well while on it, a dot while its turn runs), the state (its dot, and the count while something needs you;
  it opens the tray over Brain; gone while the left pane holds the tray), Search or run, Screen, New session.
- **Not a tab bar.** The places are shortcuts to pages that already exist: the stack and its routes stay as
  they are, Brain stays home, and nothing is selected but Brain.
- **What does not fit** goes, from the end of the order up (the last place first), into one More at the foot,
  whose menu keeps that order (Apple's rule for the bar).
- **The header keeps the rest.** On a page that keeps the system's header (Screen), the header's Back
  stands down for the rail's (swipe back stays: NSH's own pop delegate allows it). A page gives the rail its controls (`NavPage`'s `rail`); a page whose
  controls are not icons (a switch, Calendar's Today | Month) keeps them in its capsule, as a `Segmented inCapsule`: no track of its own (no box inside the capsule), the chosen word on a soft pill of the capsule's own material (`accent`, 36 high, 15/600) that slides with the pages. Brain's capsule keeps
  the cat alone (a 44 circle), and on the inner screen beside the pane Brain has no header at all. A Session's
  keeps its mark and name on one line (44, never two lines). A pushed page's capsule has the title once it has
  scrolled away, and nothing (not drawn) at rest, so its content starts 6 under the top.
- **A press is never lost.** Each button is made once per id and kept while it stays in the rail; the
  state, labels and the tray change it in place. Remaking the rail on every change dropped one press in five
  on the device (round 4, 11-19).
- **No scroll-to-top under the rail.** With the rail up the window has no status bar, yet UIKit still takes a
  tap at the window's top (the cat) for a status-bar tap and scrolls the list to its top. The message list
  turns scroll-to-top off while the rail is up.
- **Not followed yet.** NSH reports neither the bar's edge nor where the system's items end: the edge comes
  from the safe area and the system's end from measured constants per screen and posture, so a Live Activity growing the Island down the bar
  can cover the first button.

### One control per concept

Screens compose the kit in `components/ui`; they do not restyle it, and a
second copy of a control is a bug. A small exclusive choice is
`SegmentedControl`; a filter with many, variable or multiple options is
`ChipGroup` (`multiple` for toggles, which also draw a check). Buttons are
`Button` (capsule) and `IconButton`; either shows its own busy state with
`loading`. A single-line text field is `MobileSingleLineInput`, with `framed`
for the field box. Status tags are `StatusPill`, centred waits are
`EmptyState busy`, in-line busy marks are `Spinner`, a switch whose change
needs the computer's answer is `PendingSwitch` (a spinner from the tap until
the answer, then the confirmed state), errors beside a form are
`InlineNotice`, bottom sheets are `BottomSheetFrame` and centred cards
`RisingSheet`, and an irreversible confirmation is `confirmDestructive`.
A chat's running turn ("Working · 1:05") is `Shimmer` (kit/Shimmer): a soft light through the words, the platform's own animation, still with reduced motion. A phone's multi-line input sets its own line height (22 in the composer): NSH's Android input draws its lines at the font's pitch, so a leading above it leaves a blank strip under the text. A multi-line field is `MultilineField`, a list row is `ListRow` in a
`ListSection`, and a failure with nothing to decide is a persistent error
`Toast` (stays until tapped or swiped; anything tied to a visible form or
sheet is an `InlineNotice` there, because a Toast sits under a Modal). Only a
decision is an `Alert`.

Terminal and Brain surfaces wear the terminal theme through the same
tokens: wrap them in `TerminalThemeScope chrome={…}` (`theme/provider.tsx`)
and the kit reads `TerminalThemeChrome` as `useAppColors()`. Never add a
palette prop to a component.

### Moving between computers

Owner, 12-23: six computers, and going back and forth took the cat's page, a row, a wait and a walk back to where he
was. One model (`core/computer/quickSwitch.ts`, `core/shell/computerPlaces.ts`), one way in per hand, nothing new on
screen at rest, no setting and no words that explain.

- **A phone: hold the header's leading control** (the cat on Brain, ‹ on a pushed page) for 300 ms. The computers come up
  with the first row under the finger; it slides to one and lets go. The first is the one used last, so hold and let go
  goes back. A slide off the list lets go of nothing. A tap does what it did.
- **A desktop window: the computer's name** in the left pane's header is the menu of the others (a chevron only under the
  pointer); a right-click on the cat opens it too. With the pane hidden the name stands beside "Brain", with the menu.
- **Keys.** ⌃` (Ctrl+`) goes to the last computer; held, a small switcher in the middle walks on with each press and
  goes when Ctrl comes up (Shift walks back, Esc stays). ⌥⌘1…9 go to a computer by the order of pairing, never by use, so
  the hand learns it: ⌘1…5 are the Go menu's places, and Ctrl+Alt types characters elsewhere, so only Apple's keyboards
  have them. ⌘K finds a computer by its name. The Mac's Window menu lists them all. What had the keyboard (the message box,
  a terminal, Screen's picture) has it again after Esc, and on coming back to its computer.
- **The list.** By use, the ones that are away last and dim, the red dot where something waits for the person. Its rows
  do not move while it is up. No row for the one in use.
- **The place stays.** The same kind of page there (Screen, Files, Sessions, Work, Calendar, Settings…), as the person
  last left it on that computer; its first page when never opened there. A Session or a folder is never carried over.
  Only a switch the person makes from where they are does this: a notification, a pairing and **Use** on a computer's
  page go where they say (`quickSwitch`, never `switchTo`).
- **At once.** What each computer last showed (Brain's thread, Sessions) is there in the same frame, as after a dropped
  connection, until its news is in. The connection is made anew: one kept open would carry everything a busy computer says.
- **Which one.** Its name shows for 0.9 s in the upper middle, over whatever page it is.
- **Screen.** Its title is held as the cat is, and a tap or a click on it opens the same list; the agent's chip and ‹ are
  held too. On its side the bar is gone and nothing is drawn over the picture: the rail's ⋯ is held. The remote gives up
  only ⌃`, ⌃⇧` and ⌥⌘1…9 (`switchesComputer`), and only while there is another computer; what was held for them is let go
  there. Every view tells the app what it shows, every 4 s while it changes, small and kept in memory for the last three
  computers (`more/screen/lastPicture.ts`): coming back, that picture stands still until the new stream's first frame, and
  dims under a spinner after 1.5 s. The agent picked and the computer's own screen are remembered per computer. The view
  that had the keyboard hands it to the next one.
- **A browser's page** reaches only the computer that served it, so it has one computer: the name is plain, no keys.

`scripts/shots/quick-switch.sh` plays every way in a browser with real touches and keys, and films the phone's.

### Gestures

- **Peer pages swipe; filters tap.** Pages that are peers under one header
  sit in a native pager (react-native-tab-view on react-native-pager-view),
  and the indicator follows the finger through the swipe rather than jumping
  on release: Brain · Sessions (`app/(primary)/_layout.tsx`), Stats' ranges
  and Plugins · Skills on an agent's page (`SegmentedPager`, which feeds the
  pager position to `SegmentedControl`). A control that filters, picks or
  steps through one list stays tap-only, because a swipe on its content
  already belongs to that content: Friends' All · Following (it narrows one
  feed and looks like tabs), the diff scope, the provider agent selector,
  Appearance, and a Claude question's option stepper. One exception, by the
  owner (12-17): Work's project chips (All · each project) are tabs on a phone,
  and a swipe on the tray's list moves between them (see Brain's sideways
  swipes).
- **Brain's sideways swipes.** Each page comes from its own side, where its
  control is, and goes back the way it came (owner 12-17). On a phone,
  anywhere on Brain's thread (not only from an edge), a finger moving right
  brings the cat's page (the computer page) in from the left, where the cat
  is; a finger moving left brings Work (the tray) in from the right, where its
  state control is. The taps on the cat and on the state control bring them
  the same way. Both are Home's own overlays (`ui/home/CatPanel.tsx`, the
  tray), not stack pushes: the pages they open (Settings, a Session…) push
  over Brain, and Back from them lands on the open overlay again. Back closes
  an overlay: Android's Back, its own ‹, the scrim, and the reverse swipe (a
  finger moving left closes the cat's page, one moving right closes Work;
  `ui/home/SideDismiss.tsx`). iOS has no system Back for them (Brain is the root
  there): the reverse swipe and the scrim are its ways. The thread follows the
  finger on a rubber band and uncovers, on the side it leaves, the page's own
  face, still: the cat's face tilting upright, Work's state dot and count (owner
  12-17: no layered-sheet glyph for Work), at full size where a release opens
  it: no hint text. A release past 72 pt, or a flick (600 pt/s the same way)
  past 32, opens; anything less goes back. Numbers in `core/shell/sideSwipe.ts`,
  drawn by `ui/home/SidePull.tsx`.
  A phone's browser (NSH's phone idiom) has the taps and the panel's own ‹, not the swipe (a browser has edge
  gestures of its own): the cat's tap brings the computer page there too (12-18; the panel was drawn on the native
  apps alone, and the cat did nothing in a browser). `scripts/shots/permissions-phone.sh` and `stats-phone.sh` go through it.
- **The cat on the box** (while the Feed is on, as it is by default since 12-30; owner 12-28; `ui/home/BoxCat.tsx`, `core/pets/lying.ts`).
  While the Feed is on, Brain's cat lies on the top edge of Brain's message box, chin and two short paws over the edge, tail
  hanging down, and is not in the header: never two. A tap opens the Feed, whatever it does. No press-and-hold, nothing else
  to learn. It stands in a row of its own, 37 high, first in the dock, so the thread ends above it and whatever lies on the
  box (a chip, an edit) lifts it; its target is 56 × 44 over the edge (up into the dock's own 8) and takes no tap of the box,
  50 from the box's end, clear of Send and of a chip's ×.
  **Nothing full-width stands behind the box or the cat**, no fill and no fade (owner 12-25, again 12-29): read back, the thread
  passes behind them to the bottom of the page, and only the cat's own drawing covers any of it (`ComposerFloats.test.tsx`).
  **Small** (owner 12-29: "too large, it steals the show"): 0.65 of its drawings' points, the sleeping body 56 wide and its head
  about a line of text over the box.
  **Six poses**, the first that holds: the person reads back, it is *down* behind the edge to its eyes and paws; Brain asks, it
  is up, looks at the person and pats the edge twice with one paw; something in the Feed is unread, it went down, fetched a
  paper and reads it, spread on the edge (owner 12-30); Brain or a Worker works, it is up and watches the thread; the person
  types, it opens one eye; else it sleeps. Offline it sleeps, faded. With the paper it reads on whatever Brain does, the
  person types or lies on the box, and goes back to it after its two pats; read, the paper is taken back.
  **Drawn for that edge** (owner 12-28: the first one, cut from the header's drawings, looked "stuck on"; 12-29: drawn, not
  felt). Every picture is a whole drawing with the edge in it, on one canvas (96 × 80 of the drawings' points, the edge at 56)
  and at one scale for all six pets. Nothing is cut, moved or laid over it in the app, and no limb is longer than
  it is asleep. Between two poses it takes the drawn way, `<from>-<to>.webp`, to its end, through sleep or from behind the box
  where there is no direct one (`lyingWays`). Asleep it breathes four times and lies still; it turns the page four times and holds it; at work it goes on breathing and
  blinks. The next picture is laid over the last one until it is there, so nothing blinks. Reduced motion, the app or the page
  away, the keyboard up, or anything over the page: the pose's still, no clip. While the
  thread moves it lies still and sinks or gets up only once it is quiet: Android draws what arrives during a scroll late, and
  the cat would be gone meanwhile; for the same reason a still has what was there under it for half a second.
  What the header's cat did is on the name in its place: "Brain" in the capsule opens the computer page, held it lists the
  computers, and the red and ink dots stand after it; Brain's ⋯ has a Computer row; the swipe is as it was, its mark the
  computer's icon. On wide the computer's name opens the page and the chevron after it the list of the others.
  Off, all of it is as it was.
- **The Feed** (`ui/feed/FeedPage.tsx`) is an ordinary pushed page: `NavPage` with its capsule and `EmptyState`. Pictures in
  columns (owner 12-30): two on a phone, more by the room (`feedColumns`: a card of about 232, never under 138 at the default text
  size, so very large text has one), 5 between them and at the sides. A day's cards stand under its name, across all columns, and
  every card in the column that is shortest there. Only covers of words stand apart: one takes the next column, or lets up to three
  pictures go first, rather than stand under or beside another. **A good wide picture stands across two columns** with its title at 19
  semibold (owner 12-30): the first of a day, then one after every five cards or a few more, never two in a row (`SPREAD`). It is
  a photograph while there is one near, not a plain drawing or a logo. The two columns end level at
  it: one of the next few cards goes first where that makes them so, and what is still missing the cards over it share out. `core/feed/columns.ts` gives each its exact
  place before anything is drawn: the picture's size comes with the card, the words are counted into lines. Nothing moves while
  pictures load, a turned phone finds the card that was on top, and what comes meanwhile waits behind "3 new"; a round that came while
  the page is open stands in a block of its own, so the others keep their columns. Only the cards near the screen are drawn. (NSH's
  `List` measures its rows as they come in: two side by side stood 425 pt apart after a turn.)
  **While it looks** only the refresh icon in the page's head turns (`TurningIcon`; owner 12-30: a round takes minutes, so no line and
  no row says "looking"). The pull springs back at once. Nothing found, or it failed: one toast, which goes away.
  **A card** (`ui/feed/Tile.tsx`; owner 12-30, beside Xiaohongshu's): its cover, and under it the title alone, in regular
  weight; no description, no site. **A title is never cut** (owner 12-30): all of it stands there in the lines it takes, here, on its own page and
  over a card's menu. Rounds write titles that need two; `textLines` counts the lines before anything is drawn, and where a system's font breaks one
  otherwise the drawn title says so and the column makes room. The cover is a picture in its own shape, whole (owner 12-30: four of five are wide, and cut they looked
  strange). Only one more upright than 2:3 loses something above and below, around what matters in it, which the computer saw in its pixels
  (`daemon/feed/look.go`, no model); one wider than 2.2 stands on its own ground, and a page of text or a bare mark is no
  cover. No two cards of a day show the same picture, or a cut from it (`daemon/feed/same.go`): one shows another of its own, else its words. Video, saved and talked about are small marks in the cover's corner. Read before the page was opened, the title is a shade
  softer and nothing else changes. Asked for less like, it keeps its place and size, with Undo.
  **Without a picture the cover is words** (`ui/feed/Cover.tsx`, `core/feed/cover.ts`): a hook of two to four short lines that the round
  writes with the card, one word stressed, one emoji. Five designs (paper, tint, poster, ruled paper, one large word) in the
  colours of ten subjects; a subject has its favourites, and none is like one of the two before it. They look the same in light and dark, as a photograph does, in the
  system's own type: a Chinese display face is megabytes for a handful of words. Every line stays one line, the type as large as the
  longest allows. A card from before rounds wrote hooks gets one out of its headline; a clause too long for a hook stands there whole, in up to six smaller lines, never with "…".
  **A press opens the card's page** (`ui/feed/CardPage.tsx`): the picture grows out of its place in the stream and goes back into it
  (`sharedElement`), all of them whole, to swipe at the first one's height, the video with sound, all the words, the source, Save, Share and
  Less in the header, what was said about it, and Brain's box at the foot. **A long press** (a right click) offers Save, Share, Open its
  page, Less. What it took this week is the value of its row in Settings, General; its page there (`ui/more/settings/FeedSettings.tsx`) has the switch, the week as a figure over its days (none before the first that cost something), the agent that pays, and the three rounds of a day as tiles, each with its price and turned off by a press ("≈" for every figure that is not exact).
  In a wide window the Feed is a place in the bar at the left pane's foot, after Brain (`ui/shell/MacRail.tsx`; owner 12-30), only while it is on: marked
  while it or a card's page shows, with Brain's own ink dot while something is unread. The phone has the cat.
- **Work's chips swipe with the list.** On the open tray's list a finger moving
  left shows the next project chip and one moving right the previous, the list
  following the finger and the next one coming in from the other side; the chip
  row scrolls to keep the picked chip in view. At the first chip (All) a finger
  moving right is the way back and closes Work instead; at the last chip a
  finger moving on gives a little and goes back. The chip row itself scrolls on
  its own and the header has no pan.
- **Reading never swipes.** The pan is decided natively, once per touch: it
  activates after 16 pt sideways only if the finger has not gone 10 pt up or
  down first (within about 32° of level), and a touch that moved vertically
  first stays the thread's scroll however it drifts. A touch that starts
  within 24 pt of a screen edge is the system's (Android's Back on both
  edges, iOS's edge swipe). The composer and the header have no pan. Off on
  the web, wide and the Mac (their panes are the way there), and while the
  tray, Find, a pushed page or a held piece is up. No view on the thread
  listens to touches for it: a view that hears touches takes a long press, and
  that is a held piece's.
- **Nested horizontal scrollers win.** A drag that begins on a code block,
  or on a reply that holds a table, is never Brain's swipe, even at the
  scroller's start or end where it has nothing left to scroll: NSH hands
  such a drag to the pan around it (`Box.scrollTakes`), and every code
  block and table rests at its start. They register their views
  (`ui/kit/sideways.tsx`; a table's is an empty mark at its top through
  the TextView's `renderTableActions`, its height its rows at their
  tallest, as the TextView tells no table's height) and the swipe measures
  them where its pan began. The terminal owns all its touches.
- **Platforms.** The gestures are shared code. The differences are the
  system's: Android's Back gesture keeps both screen edges, and on iOS a
  pager that is not on its first page (Skills, a later Stats range) takes a
  rightward swipe as paging, so the stack's back swipe works from the first
  page. Web is outside this rule: Brain does not swipe there, and
  Plugins · Skills stays a tap-only switch on web.

## The wide layout

From 1024 pt of usable width, or 760 on its side, the app has two panes
(soft-final SPEC §14). It is the same app, the same routes and the same stack
as on the phone; only the frame changes. `wide` (`ui/shell/layout.ts`, from
`isWide` in `core/web/places.ts`) is the one gate, whatever the device:
- the usable width (the window less what the system draws at its sides: the
  iPhone Duo's 84 pt side bar, a phone's cutout) is at least 1024, or
- it is at least 760, wider than the window is tall, and the window at least
  480 high.

So an open iPhone Duo on its side (867 usable) and the Android SDK's 7.6" Fold-in on its
side (841 x 674 dp, less a side cutout) have the pane; at Material's 840 that
fold would have missed it by its cutout. Upright, folded shut, or a
phone held sideways (under 480 high), they keep the phone layout, as Apple's
split view tiles only on its side. Touch (a tablet, an open foldable) and a
pointer with a keyboard (a browser, a desktop) get the same frame.

On an iPhone (the Duo opened) the right pane's pages keep their phone
headers: Brain's header loses its cat and state control to the pane, and a
pushed page keeps its capsule. Its side bar holds the side rail, and with it
Brain's header goes and Back is the rail's (see The side rail). A half-open fold is not yet followed: NSH 0.5.1
reports no fold, so nothing snaps to it.

Two things keep the right pane whole at every size. A tablet's column (760 for a thread, 680 for a list page) sits on the
page's own paper (`page-paper` in `NavPage`), never the native screen's window colour, so the pane has no grey bands at its
sides. And a page whose content runs under the phone capsule (`capsuleUnder`) insets its scroll for it; a column beside
that scroll (Providers' detail, a file or a diff beside its list) takes the same top inset (`capsuleBesideTop`), or a phone held
wide (an open foldable, a 1280 dp phone on its side) draws the detail's title under the status bar.

1. **One tree.** `Shell` (`ui/shell/Shell.tsx`) is one row at every width: the
   left pane and its handle come and go beside the right pane, which holds the
   one stack and is never made again. Crossing the gate (a resized window, a
   rotated tablet, folding or unfolding) keeps the stack, the pages, their scroll and what
   is typed. Narrow to wide, an open tray becomes the left pane; wide to
   narrow, the pane goes and Brain's header gets back its cat and state
   control. Anything that differs by width changes a leaf or a style, never
   wraps a page in a conditional.
2. **The left pane is the tray, open until the person hides it** (`ui/shell/LeftPane.tsx`; on a desktop window,
   see 14). The
   pane header (68): the cat (the computer page), the computer's name and its
   state line ("Online", "Connecting…", "Offline · Relay unreachable", "Pair
   again", "Brain is starting", "Brain can't start"); "Search or run" with the
   palette's key cap; the Brain row (the last thing Brain said, a live dot
   while its turn runs); then the tray itself (`TrayBody`, the phone's overlay
   shows the same), its title "Work" and its counts on the section labels ("In progress 12").
   The row whose page is in the right pane has the pressed well. The pure
   parts (state line, title, selected row, Brain's line) are
   `core/tray/pane.ts`. Its width, until the person drags its handle, follows
   the window (`defaultPaneWidth`, craft V09, 12-06, in place of SPEC §14.1's
   fixed 320): 320, plus what the right pane holds over the widest split it
   already makes (the preview beside the thread on a desktop window, list and
   detail at 880, else the thread's column), up to 400. A 1280 window gets 392,
   so "Rate-limit window fix" reads whole beside Approve. A double click on the
   handle goes back to that default; the Mac keeps its 280.
3. **A left-pane row replaces the page above Brain.** The stack is never
   deeper than Brain › that page › what it pushed, and Back always leads to
   Brain. A link inside the right pane pushes, as on the phone. A request row
   whose card is in Brain's thread returns the right pane to Brain and scrolls
   to the card. The palette's picks follow the same rule.
4. **The handle** between the panes: drag (280–420), double-click or
   double-tap to reset to 320, ← and → in steps of 16 while it has the focus.
   The width is kept on the device (`mewla.wide.paneWidth`).
5. **Brain's header on wide** is "Brain" and ⋯ only: the cat, the computer's
   name and the state control live in the pane.
6. **Reading columns.** On wide a page's content sits in its column
   (`NavPage` `column`, `PAGE_COLUMN_WIDTH`): list pages 680 (`page`), threads
   and their composer 760 (`reading`), and the whole pane (`full`) for the
   terminal, a diff and Screen. A Session switches between `reading` (chat)
   and `full` (terminal) without making its content again. Off wide pages
   take the window, as on a phone.
7. **Sheets become dialogs; menus become popovers.** Both in the
   primitives. `AppSheet` (and so `kit/Sheet`) is a 480 pt dialog on wide,
   centred, radius 28, over the scrim, without the grabber; Esc and the scrim
   close it (iOS shows it as its own form sheet). With the software keyboard
   up (an open foldable, a tablet) the dialog sits in what the keyboard
   leaves (`dialogFrame` in `core/shell/sheet.ts`), and its body's room
   (`SheetRoom`) follows, so New session's Start stays reachable. An action menu is
   `showMenu` (`ui/kit/Menu.tsx`): the platform's action sheet off wide, a
   288 pt popover with 48 pt rows and radius 18 at its button on wide (the
   button hands it `createMenuAnchor().node()`); Esc and a press outside
   close it, and a row that cannot run now stays in place at 40 %. Brain's
   ⋯, a Session's ⋯, the tray's options glyph and Git ⋯ use it; Screen ⋯ is NSH's
   `Menu`, a popup at its button on a pointer device.
8. **List and detail side by side** when the right pane is 880 or wider
   (`listDetail`: a 1280 window with the default pane): Git review › diff,
   Git's files › file, Brain's workspace › file. Below that the item pushes,
   as on the phone. It follows the pane's width live, the handle included.
9. **Beside** (`core/web/beside.ts`, 11-27: on a laptop a preview covered
   the thread it came from). On a desktop or browser window (never iOS or
   Android, whose stack is the system's) from a right pane of 1028 (the
   thread's 480, the handle's 8, the preview's 540: a 1366 browser window with
   the 320 pane; the Mac at 1440, 1512 and 1728 with its 280) the right pane
   splits while a preview is open (`beside` in `ui/shell/layout.ts`). Brain's
   thread has the pane until a preview opens: a file a chat names (an HTML
   page, a picture, a PDF, a text, a folder's index.html), a Work file, or one
   file of Brain's workspace (a Work result's file). The preview then stands at
   the right and the thread keeps reading and typing at the left. A new split
   gives the preview 55 % of the room; the handle between them
   (`ui/shell/SplitHandle.tsx`) drags it within the two minimums, ← and → step
   16 while it has the focus, a double-click resets it, and the share is kept on
   the device (`mewla.wide.previewShare`), so the next preview opens as wide in
   a window of any size. A second preview goes over the first: its Back returns
   to it, and the same file again changes nothing. × at the header's end closes
   the pane and gives the thread its width back (a page's own close stands down
   there). A link inside a preview opens a file in the pane; anything else (a
   Session, a Work, Settings, Calendar) covers both, and Back finds the pane as
   it was (kept, `display: none`). On a Mac window the split is the
   inspector's, with its own minimums and float (15). Its own stack (`besideNav` in `ui/shell/nav.ts`) has an empty root
   that is never drawn. Narrowing below 1028 puts a preview on the stack over
   Brain, still open; widening moves previews over Brain beside it again
   (`crossBeside`). URLs, the tab title and the left pane's selection read
   Brain › what stands beside it (`shown` in `ui/shell/nav.ts`).
   **There is no board and no wider-than-a-laptop layout** (owner, 12-04: the
   11-26 Work board and the Session's chat-and-terminal split were the wrong
   direction): a big window is the same app, larger (Scale, next).
   **Scale** (`pageScale` in `ui/web/host.js`, the web only). Above a 1440
   window the page's root is zoomed by one number: 1 up to 1440, growing
   linearly to 1.5 at 3440 and held there, bounded by the window's height so the
   scaled layout keeps 720 of it, in steps of 0.05, never under 1. It is the
   window's own CSS pixels, so the browser's zoom is counted (a 3440 screen at
   125 % is a 2752 window and scales 1.3). One scale for everything: type,
   spacing, icons, radii and hit targets keep their proportions, and the layout
   gates (1024, 1028, 880) read the zoomed width, so a 1920 window (scale 1.1) is
   the 1745 layout. The mechanism is CSS `zoom` on the `#app` root, set before
   the app starts and kept on `resize`: NSH undoes a CSS zoom in every pointer
   position it reads and keeps the root's own size, and text stays crisp (it is
   DOM text). On `<html>` or `<body>` it would break: NSH measures its text on
   a hidden span in `<body>` and reads that rect as it is, so every word would
   measure at the zoomed width and boxes with their own width (buttons, key
   caps) would be too wide. A phone, a tablet and a laptop (≤ 1440) never get a
   zoom: the root is untouched. A browser without `currentCSSZoom` (an older Safari) keeps
   the app at its size: its legacy `zoom` was not proven here. The Mac window and the apps are native hosts
   that never load the page host, so they keep their sizes.
10. **What else moves.** An agent's screen on wide has a slot of its own
   (`core/screen/dock.ts`, `ui/shell/screenSlot.ts`; owner 12-09: a preview
   and Screen together left the preview 272 beside the strip, and the screen a
   small box over empty space). With a preview showing (beside the thread or
   on the stack) it stands below the preview, as wide as it (half the height
   until moved, each keeping 200 and 240): the preview keeps its split of the
   whole pane, and the screen is landscape, the shape a desktop page lays out
   for. Otherwise it is a strip at the right of the right pane, the window's
   full height (a thread's 760 kept, up to 480 with its gaps, at least 272,
   until moved; the page keeps 480, so a 1280 Mac window has it too). A
   tablet's keyboard takes the strip's bottom. An agent's display fills its slot (its view's shape,
   laid out again on any settled change, shorter included); a fixed-shape
   screen (the Mac's own, a phone) fits at the top, centred. A handle
   (`ui/shell/ScreenHandle.tsx`) between it and the page or preview drags it,
   the arrows step 16, a double-click resets, and the width
   (`mewla.wide.screenWidth`) or share (`mewla.wide.screenShare`) is kept on
   the device. Docked, the window does not move; with no room for a slot (a
   right pane under 760) it floats in the right pane's bottom-right corner
   (`leftInset`), as on a phone. A page's toast belongs to its page, so
   it is centred in the right pane. First run and pairing have no left pane
   (they are not the shell).
11. **Keys at any width** with a hardware keyboard (`ui/shell/desktop/`):
    Ctrl/⌘ K the palette (from a field too, not from a focused terminal), `?`
    the shortcuts sheet, `N` New session, `/` the message box, `G` then B · S
    · C · M · X · E · T · R · , for Brain · All Sessions · Calendar · the
    computer page · Screen · Extensions · Stats · Resources · Settings, and
    Esc closes the top dialog, popover or palette. The palette is a 620
    dialog 12 % from the top, opening with the focus in its field: Actions
    (New session, New chat, Open Brain's terminal, Browse workspace, Switch
    executor, Keyboard shortcuts), Go to, Work, Sessions. A focused terminal
    owns its keys; one on screen but not focused does not (parity #27).
12. **Pointer.** Rows and icon buttons show the pressed well on hover; a
    right-click on a row in All Sessions starts selecting (parity #28); what a
    key can reach has a 2 pt ring.
13. **URLs and titles (web).** Every place has a URL (parity #47); Back,
    Forward and reload return to it, and the tab reads "{page} · Mewla"
    (`core/web/places.ts`, `ui/shell/webLocation.ts`).
14. **Hiding the panes** (owner 12-16; `core/shell/panes.ts`, `ui/shell/panes.ts`,
    `ui/shell/PaneToggles.tsx`). On a desktop window or a desktop browser in the
    wide layout (never a phone or a tablet, whose navigation stays as it is) the
    person hides and shows each side on its own: the left pane, and the right
    column, which is what stands right of the thread (the previews beside Brain,
    and an agent's screen in its slot, below a preview or in its strip).
    - **The toggles** are the toolbar's sidebar button, one per side, drawn once
      over the window so they never move across and keep the keyboard focus while
      their pane comes and goes. The left one stands after the Mac's traffic lights
      (92 in the 52 strip, Finder's and Notes' place: "The strip" below). Where there
      are no lights (a desktop browser, the Mac's full screen) it stands at the far end
      of the pane header's row, 12 from the pane's edge, on the top bar's centre line
      (owner 12-17: in front of the cat it read as part of the computer's identity, and
      a bar of its own above pushed the cat down): the cat and the name stay at the
      very top, as in a Notion or Linear sidebar. The pane hidden, it is at the window's
      left edge (12) in the main stack's header, where "Brain" or the page's ‹ Back
      starts after it. Up and down it never moves (both toggles are centred on the top
      bar's line, 52, where the pages' titles and ‹ Back sit). The header leaves its
      end clear of it; the Update button and a test copy's mark wait before it. The
      right one is at the
      window's top right, after the preview's ×, and is there only while the right
      column has something (shown or hidden): a dead control is never drawn. A
      strip leaves the top bar to it (the screen starts below the bar). Each says
      what pressing does ("Hide left pane", "Show right pane"), with its key in the
      tooltip and `expanded` for a screen reader; the hidden pane's glyph is ink,
      the shown one's soft. Hidden with something waiting, the left toggle carries
      the seal dot the tray's count would have; the right one does while a screen
      it holds hidden asks for the person (Phone use's hand-off).
    - **Keys**: Ctrl+\ the left pane, Ctrl+Shift+\ the right column, from a field
      too (never Ctrl+Alt: AltGr on Windows). On the Mac, View › Hide/Show Left
      Pane is ⌃⌘S (the Mac's own, DESIGN-MAC §2.3; ⌘\ works too) and Right Pane
      ⇧⌘\, from a focused terminal too. The palette offers "Hide/Show left pane"
      and "… right pane"; the shortcuts sheet and the tooltips name the keys.
    - **Hiding is not closing.** The pane stays made (`display: none`): the tray's
      scroll and sections, the previews and their stack (a second file over the
      first keeps its Back), a draft, the thread's scroll are as they were when it
      shows again. × still closes the previews (and their toggle goes). A screen in
      a hidden column is not drawn and not floated over the thread; it comes back
      in its slot. The widths the person dragged (pane, split, strip) are untouched,
      so a pane comes back as wide as it was.
    - **Nothing takes the room.** A hidden pane leaves no strip: the right pane, the
      thread or the split takes the width at once. Hiding the left pane can make
      room for the split (a 1280 Mac window then shows a preview beside the thread).
    - **The person's choice, apart from the window's.** Each choice is kept on the
      device (`mewla.wide.leftHidden`, `mewla.wide.rightHidden`) and survives a
      reload and the app opened again. A window too narrow for a pane leaves it out
      by itself and never writes the choice; widened, the pane is as the person
      left it. A preview the person opens (a link, the palette) shows a hidden
      right column; Back, Forward and a reload never do (`asRestore`); nothing that happens by itself (a screen coming up, a reply)
      shows a pane or takes the focus. A pane hidden with the focus in it gives the
      focus to its toggle, the screen in the right column's slot included (its
      title, Hide, Open); a screen floating in a corner stays, and so does the
      focus in it. Anywhere else (the message box, the thread) the focus stays.
      A focused terminal keeps Ctrl+\ (its quit key): the desktop app binds the
      keys only while no terminal is on screen, and a browser's terminal frame
      never passes them to the page.
    - **No motion.** A pane comes and goes at once, every time: it is pressed and
      keyed many times a day (no width animation reflowing every line of text, no
      flash), which also leaves nothing for reduced motion to change.
    - With the left pane hidden, its title-bar Update button waits in the page's
      header, and a page the pane opened (a Session, Calendar on the Mac) keeps its
      ‹ Back.
15. **Mewla for Mac: chat and inspector** (owner 12-16, option 1 of
    `worklog/mewla-mac-redesign-1216/options/index.html`; `core/web/beside.ts`
    `INSPECTOR_SPLIT`, `ui/shell/layout.ts` `inspector`, `ui/shell/nav.ts`). The
    thread stays in the middle and is never replaced by what the person opens.
    - **The inspector.** On a Mac window in the wide layout a Work or a Session
      (never Brain's own terminal: its chat is the thread) opens beside the
      thread as a preview does, from a left-pane row, a Work card, the palette or
      a link. Its minimums are the thread's 480 and the inspector's 440, so a
      1280 window with the 280 pane has three columns (thread 480, inspector
      504); the handle between them and the kept share are the preview's. Under
      928 of right pane (a 1024–1200 window) the inspector floats over the
      thread's right side, 440 wide with the float shadow, and the thread keeps
      the whole pane. Opened from a Work, a Worker's Session pushes in the
      inspector and its Back returns to the Work. The right toggle, ⇧⌘\ and
      ⌥⌘0 (Xcode's) hide and show it ("Hide inspector"): it is the inspector's
      one close, with no × in its pages' headers (hidden, its pages are kept).
    - **Whole window.** ⤢ (`expand`) in the inspector's header, or View › Show
      on Whole Window (⌥⌘↩), puts its pages over Brain; `contract` in that page's
      header, Esc outside a field or View › Back to Inspector puts them back.
      The Session chat and terminal side by side stays rejected (12-04): the
      inspector holds a Worker beside Brain's thread, not two views of one Session.
    - **The left pane** (one pane everywhere, owner 12-17: a desktop browser's wide layout draws
      the Mac's, `denseSidebar`; only a touch screen's pane keeps the phone's tray and its Brain row;
      the lights' strip above it is the Mac window's alone: a browser's cat row is the pane's top,
      the toggle at its end) has the cat and the state line, Search or run, then the
      tray at the Mac's rules: no Brain row (Brain is the dock's), Needs you and
      New as on the phone, In progress with every row (never "N more"), Today,
      then Stuck, Waiting and Done folded as on the phone (what opens is not
      kept open). All Sessions leaves the pane: it is the dock's. A row
      has one target: it opens its Work or Session in the inspector; a Work's
      Sessions are its Workers there. The dock (44 tall) is at its foot.
    - **The rail** (`MacRail`, 52 wide, the sidebar material) stands where the
      pane would when the person hides it or the window is under 1024 (720 to
      1024 keeps the frame; under 720 is the one column). It keeps Needs you
      (seal, only while something does), In progress (`running`, turning while
      something is) and Waiting with their counts at its top, and the places
      at its foot. A count opens the pane over the page (the float shadow, a
      scrim behind it); opening anything from it, a press outside or Esc
      closes it. The window too narrow for the pane never writes the person's
      choice, and draws no left toggle.
    - **The strip** (owner 12-17, "就不能设计个好的吗": `worklog/mewla-mac-redesign-1216/
      CHROME-SPEC.md` and `chrome-sheet.html`, variant A "One bar"; `core/mac/strip.ts`).
      The window's top is one 52 bar across every pane, as in Finder, Notes and
      Xcode, and every place in it comes from four numbers on the 4 pt grid: the
      height 52, the well 28 (a control's hover and press fill and its hit box,
      its glyph 16), 4 between the controls of a group and 16 between groups.
      The rest is derived, never tuned: everything is centred on the middle line
      (26); a control in a corner is as far from the side as from the top (12),
      as the traffic lights are at their size (19 and 19, `controlsOffset`, the
      host's first frame too); the first thing after the lights starts at 92.
      Each pane's title stands over its own content's edge: a page's at 16,
      "Brain" on the thread column's cards, wherever the column is centred; only
      the lights, the left toggle and the Dev mark push it right. One 0.5 hairline
      runs under the strip from the left pane's edge to the window's, unbroken
      over the split's handle; the line between the thread and the inspector
      starts under it; the left pane is its own material, its edge line full
      height. A test copy's mark ("Mewla Dev", caption semibold in the warning tint, no
      fill) is the window's, a group after the left toggle (136), whatever the
      panes show.
    - **The bar** (owner 12-16, then 12-17: `worklog/mewla-mac-redesign-1216/header-sheet.html`
      H1b and C1; `ui/shell/HeaderAction.tsx`; its places are the strip's). Every
      pane's header in the Mac shell (a page in the inspector or on the whole
      window, Brain's, Git's, a diff's, Screen's): Back when the stack holds more,
      then the title with the room (one "…" at most). The title is a plain
      title, never a menu (owner 12-17, after living with title menus for a
      morning: "a menu on the title is not what people expect; it belongs at the
      far right"). The pane's menu is ⋯ (`MoreAction`, a 28 well), the last of
      the page's actions at the bar's right, its menu under it and right-aligned
      (`MenuPopover`); a right-click anywhere on the bar (`headerMenu`) opens the
      same, anchored to ⋯. The phone and the web keep the same ⋯ at the end of
      their header or capsule: one pattern everywhere. An inspector page's menu
      starts with Show on Whole Window (⌥⌘↩), or on the whole window Back to
      Inspector (Esc): no expand button (`shellMenuItems`). On the right at most
      one content action (a Session's chat or terminal, a file's Download; a Work
      has none), then ⋯, each a 28 well; then the group gap (16) and the pane
      toggle in the window's corner, 12 from its right edge as from its top. The action and the
      toggle are one family (`pane-terminal`, `pane-chat`, `pane-download`,
      `sidebar-right`; `pane-expand`/`pane-contract` for a page without a menu):
      the toggle's box (18.5 × 15.5, radius 3.5, stroke 1.5) with the mark inside,
      16, in soft.
      - A Session: the title alone (12-17: the state mark before it is gone;
        the left pane's row shows the state). Its state, who runs it and where
        ("Running · Claude Code · atlas-api") are the title's label and the ⋯
        menu's first line. Its action is the view (chat
        or terminal); its menu's first rows are Attach File… on the terminal and
        Git ("Git · changes" when the tree changed). The row is the pane's whole
        width in chat and terminal alike, so the view button never moves.
      - A Work: its title always in the bar, ⋯ with the Work menu while it has
        one (waiting on the person, or closed).
      - A file: Download, then ⋯ with Refresh Changed File, Copy, Open
        in Browser and Full Screen; its own expand is gone (the shell's puts it on
        the whole window), and Close only off the inspector.

## Brain and its Work

Brain has one Work surface, built from the daemon's `current_work`, then its
`open_work` (unfinished Work outside the current window: no Worker yet, or
waiting on something not live) (`components/brain/brainWorkSurface.ts`, pure
and tested):

- **Wide (≥ 1024 pt).** A 360 pt Work column to the right of the conversation
  (`BrainWorkColumn`): "Work", the goal line when there is one, a count
  line, then slips grouped Needs you ·
  Running · Back · Waiting · Queued. Queued and Waiting slips carry no
  buttons: nothing there needs you. Empty is "No open Work", nothing more.
  The count line is the only count: the group
  captions are bare ("Running", never "Running · 6"). The cat sits on the
  first Needs-you slip there,
  and the conversation drops its between-turn tail row. While Brain's turn
  runs, the cat is in the Working row and the column has none.
- **Phone.** The chat gets the whole screen. The same grouped list is a
  sheet, opened from the hint beside the cat at the end of the conversation
  ("Waiting on 3 Workers", "Brought 2 things back", "2 need you") or from
  ⋮ → Work. The hint is a button, not a line of text: Work that needs you is
  the seal pill with a chevron (the screen's one focal point), counted Work a
  tinted paper pill with a chevron, and every other state ("All quiet") plain
  muted words. It is drawn 32 pt tall with a 46 pt press target. Touching it
  darkens it (a 22% shade on the seal, 12% on a tint) and squeezes it to 96%
  on the UI thread (a gesture's worklets that never activates, so the Pressable keeps the press), so it answers on the frame the
  finger lands even while the JS thread draws the chat; the Pressable still
  owns the press (the list opens on release)
  and the accessibility action. The sheet is not an RN Modal: it is mounted
  once at the root over the tab bar and header (BrainWorkOverlayHost), and it
  stays mounted with its slips drawn while shut (Brain publishes the Work, the
  host draws it at low priority, memoised, and not again for the same Work). A
  shut sheet waits below the screen, so opening is one shared value moving on
  the UI thread, the card rising into view; no React commit of the sheet sits
  between the press and the sheet. What a Modal did for free is done by hand:
  Android's back button closes it (Esc on web), the keyboard is dismissed, the
  rest of the app is hidden from screen readers while it is open and focus
  lands on its title. It takes touches at once; dragging the grabber down
  closes it. The sheet shows
  "Work", the goal line and the count line, and keeps the captions bare. Work that needs you also puts a seal dot on
  "Brain" and perches the cat on its slip in the conversation.
- **Loading is not empty.** "Ready when you are" appears only once the
  conversation has loaded and has nothing in it. Until then (connecting,
  waiting for Brain's first snapshot, loading or syncing history) the chat
  shows the chosen pet in the middle, at the empty state's seal size,
  hopping out of its seal and standing, over one line, "Waking up". No
  skeleton bubbles and no spinner. A load under 250 ms shows nothing;
  once the cat shows it stays at least 600 ms and then fades out over
  whatever loaded, so history or "Ready when you are" fades in where it
  stood (`loadingVeilPhase`, the same timing for App start and "Loading
  sessions"). Under reduced motion the cat is the pet's still portrait.
  The composer is there from the start; it says "Connecting…" until Brain
  can take a message. `interfaceTimelinePhase` and `brainScreenSurface`
  decide this, and both are pure and tested.
  Brain's chat never goes back to that screen over messages it has
  already shown: when it remounts or its thread key flaps (a reconnect after
  a daemon restart) it starts from the messages it last showed, without
  Activity, and the next snapshot replaces them in place.
  The cat's tail row says "Waking up" only while Brain is not hydrated; a
  Brain already known that is reconnecting keeps its state until the
  reconnect stalls, then reads "Reconnecting".
- A slip in the column opens its live Session, or a small detail sheet when
  the Session is gone. Calendar occurrences that have not run and Brain's
  resource telemetry are not shown; closed Work leaves as soon as the daemon
  stops listing it.
- The state on every slip comes from `brainCurrentWorkLifecycle`, so a Work
  reads the same in the column and in the conversation. A `user_input` wake
  (Brain parked the Work on you) is Needs you.

### Moving Work forward

Every slip carries its next step (`components/brain/brainWorkActions.ts`,
one table for the slip and its sheet; pure and tested). On the slip:
Brain's choices as compact buttons (ink primary, outlined rest), or the one
primary action. In the detail sheet: every action, plus a reply box with
the vermilion Send. Destructive actions confirm first.

| Slip | Actions |
| --- | --- |
| Needs you, with Brain's question | each choice · Something else… · Snooze · Not needed anymore |
| Needs you | Reply · Snooze · Not needed anymore; waiting over a day, the line starts "Waiting 6 days" and the slip offers Not needed anymore beside Reply |
| Outcome unknown (Session ended without a result) | Ask Brain to check · Close it · Not needed anymore |
| Back, or No decision (back over a day) | Accept · Ask Brain about this · Not needed anymore |
| Failed | Retry with Brain · Dismiss |
| Running | Open Worker · Ask Brain about this · Stop (confirm) |
| With Brain (you replied) | the Worker, or Ask Brain about this; nothing back after a day, it is No decision again |
| Closed, unread | Mark reviewed · Ask Brain about this |

**Decision: the user may close Work directly.** Accept closes the Work as
done and Not needed anymore closes it as cancelled, both through the daemon's
audited close with the user as actor. Brain treats a user close as final. The
alternative, Accept as a message for Brain to record, would leave the slip open
until Brain's next turn, which is the dead end this replaces. "Ask Brain"
never sends by itself: it puts `Re: <title> (work <id>)` and the slip's line in
the composer. A reply is a real Brain message bound to the Work. The toast
says "Brain has your answer", or that it may not have arrived when the
admission is uncertain. The reply box takes files like a chat does: the attach
button, and on the web paste or drop, with the same previews and upload queue.
A reply can be words, files or both; it waits while a file uploads, and a
failed send keeps the words and the uploaded files in the box.

**Stuck and stale.** Outcome unknown and No decision are the Warning state
(triangle) under Needs you; a snoozed slip waits under Waiting with
"Snoozed" for the hour Snooze asked. A running slip leads its line with the
Worker's reported phase ("Verifying · Running go test"). These are app
derivations from `attention_since`, `attention_reason` and `snoozed_until`;
the daemon writes nothing on a timer.

A Work result in the conversation carries that Work's inline actions while
the Work is current; a tap still opens the result itself, so you read what
came back before you accept it.

Where a Worker stands is no row of Brain's chat (owner 12-28): the daemon marks
those rows (`aside`, `daemon/brain/aside.go`), and `createChatTimeline` leaves
them out, with "Working" while Brain is only on a Work's event. Only a message
that itself ends with Brain's progress line leaves, and the tool steps of a turn
none of whose messages stays, a Trigger's turn and what Brain goes on with after
one among them. The daemon decides it from the stored chat and the
records, so a row has one place on every device and page; a turn's rows wait until
its end is stored, for 10 s at most, so none is drawn and then taken away. The
header's state control (on wide, the pane's Work list) says what runs; the Work's page
has Brain's words in Process. A marked message still stays when the person wrote in its turn, when
a Work was closed in it, on a failure, with no Worker left on the Work, with no
recorded end, and when the Work's page does not list it. Asks, files, pictures and
links never leave. Find draws a match the chat leaves out, in its place.

A Work's card is news, not a log of hand-overs (owner 12-29: 35 Workers' turns in
a night, settled without a word, were 35 cards). A Work has one card in the chat
or none, where it last was news (`daemon/brain/chat_cards.go`): right after the
words about it that Brain wrote on its event, where the person wrote about it in
that turn, where it was completed or cancelled, where it asked the person. Words
that open with the Work's link draw its card themselves (`WorkHeader`), so there is
no second one. A result Brain was never handed, or settled without a word, neither
adds a card nor moves one; the Work's page has it, and Find finds it. The card comes
when the turn is over and moves only to newer news, so none is drawn and then taken
away. A card whose Work is gone or has no page, or from before turns were recorded,
stays. No line counts what ran quietly: the state control says what runs and opens
it, a finished Work has its card, and a count of steps asks nothing of anyone.

The card says the executor · project · time, the state, the title and one line. A
turn's tool rows fold
into one row that says what they did ("Ran 1 command, edited 1 file") with
its kind's icon, and opens onto the real rows; Brain and
a Session fold alike (`core/timeline/foldToolRuns.ts`). Calls at work fold
too (owner 12-24): the row names the newest one, with the spinner and how many
run ("Compare loss… · 4 running"), and is the same row when they are done. Turns that
ended without words share that row (owner 12-25: Brain's background events each
left a row a message's gap apart): such a turn is a reply that is only Brain's
`<!--needs nothing-->`, which the app never draws (`core/timeline/quietTurns.ts`).
The person's message, words, an ask, a card or a new day ends the row, and a
turn at work stands apart until it ends without words. On Mewla for Mac
Brain's turn keeps its tool rows at its end (owner 12-16: "Ran 2 commands"
sat between almost every paragraph): `gatherTurnTools` moves a turn's
calls and the thoughts between them after its words and cards, so
they fold into one row under the reply.
The phone keeps them in place (`ChatTimelineOptions.turnEnd`). The composer says "Tell Brain", with no ellipsis.

## Iconography

One vocabulary, one component: `ui/kit/Icon.tsx` (drawn on a Canvas) with
named glyphs (`IconName`), and `ui/icons/Icon.tsx` for the same glyphs as
template images. Every glyph is an original Mewla drawing in
`ui/icons/glyphs.ts` (copied as is to `ui/kit/glyphs.ts`; `bun
client/scripts/gen-icons.ts` writes the SVGs and `ui/icons/assets.ts`), in
the spirit of Hugeicons' Stroke Rounded set but never copied or traced from
it. The grammar:

- **Grid.** A 24 px artboard. Live shapes sit inside 2–22 (circles r 9.25,
  boxes about 18), and nothing, stroke included, crosses 0.75 from the edge.
- **Stroke.** 1.5 on the grid, so about 1.25 pt at 20 pt. Caps and joins
  are round, and the stroke is `currentColor` (the `color` prop).
- **Corners.** Soft and generous. Boxes take radius 3–5 at full size (about
  a quarter of the side), and every bend in a line is eased (`soft()`), so
  even chevrons and arrowheads have no hard point.
- **Geometry.** Open and friendly: outline only, few strokes, dots for
  detail (r 1), and no hairline inner detail that vanishes at 16 px.
- **Mewla touches.** Brain is a round chat bubble with two soft cat ears,
  and the menu is two lines. Skills is a recipe card: a soft card with three
  steps, the first one ticked. A Skill is a written procedure an agent
  follows, so the glyph shows one, not sparkles, stars or a wand.

Add a glyph by drawing it in `ui/icons/glyphs.ts` with the same helpers
(`box`, `circle`, `soft`, `dot`), copying it to `ui/kit/glyphs.ts` and
running `gen-icons.ts`, never by importing an icon font or pasting another
set's paths. `ui/kit/glyphs.test.ts` checks the number format, that every
glyph stays inside the grid (its line 1.5 from the edge, a fill 0.75), and
that the two copies draw the same.

**The owner's picks (12-16, the Mac icon sheet,
`worklog/mewla-mac-redesign-1216/icons-sheet.html`).** Settings is a soft
gear: a circle whose rim swells into six round lobes, never a toothed cog
(`softGear`). Waiting, nothing for the person to do, is `waiting`: eight dots
round, the running ring before it turns (the hourglass is gone). Work in
flight is `running`: the tray row's progress ring, three quarters round, its
head a dot. `expand`'s mirror `contract` puts a whole-window page back in
the Mac's inspector. A Work's outcomes are one family (`ui/work/Outcomes.tsx`):
a faint `circle` not started, a short `inner-arc` turning slowly inside the
faint ring under way (the half-filled disc read as a theme switch), and
`check-circle` done.

**Motion** (`IconMotion`, both Icon components). Small and quick, eased,
150–400 ms; reduced motion holds every one still (NSH's `createMotion`
follows it, and a drawn tick is whole at once).
- Inside a pressable marked `group` every glyph lifts 0.5 on hover and gives
  to 92 % pressed over 150 ms (`ICON_LIFT`): the dock and rail, the page
  header's buttons, the pane toggles, the Waiting row.
- `spin`: one turn every 2.4 s, linear, the one loop there is, and only for
  work in flight (the rail's In progress while something is); `spin-slow`
  (3.2 s) turns an outcome's inner arc.
- `breathe`: once, as it appears (Waiting): 1 → 1.07 → 1, 0.65 → 1, 400 ms.
- `draw`: a `check-circle` or `check` that has just come true draws its ring
  from the top and then its tick, 360 ms (an outcome done while the page is
  open; one already done when the page opens is drawn still).
- A chevron that opens a group turns 90° over 200 ms rather than swapping
  glyphs (the Mac pane's Waiting row).

- Glyphs are ink (`textSecondary` at rest, `textPrimary` when selected),
  never vermilion; Send and the seal keep their own colours. The Brain
  glyph's ears are the cat's name in the icon set, not a second cat: the
  one-cat rule counts the vermilion seal and its poses.
- `*-fill` variants exist only where a filled shape carries state (notices,
  toasts, selection checks, an expanded calendar, the selected radio, the
  active step dot). Their marks are cut out with the even-odd rule, so they
  work on any ground. The one other fill is `contrast`'s half disc, which is
  what the glyph means. Everything else is outline.
- Glyphs are decorative; the control around them carries the label. Sizes
  and hit targets are the control's, unchanged by the set.
- Real product marks (Claude, Codex, GitHub, Slack, Google and the agent
  logos) keep their own logos, as on the landing; `iconVocabulary.test.ts`
  keeps icon fonts to those two places. The seal is the brand mark.
- Service logos in Plugins (GitHub, Slack, Google, Notion, Linear) are all
  monochrome in the text colour, on the same tint tile. A logo identifies the
  service; whether it is connected is the status pill's job, so no logo takes
  its brand colour, on or off.

### Brand assets

Every brand asset is the default pet (`p05`, Dango) in the vermilion seal. The art
is generated (provenance in `docs/third-party-assets.md`) and committed as
PNGs in `assets/branding/mewla-*`; `mewlaBrandAssets.test.ts` checks their
sizes, that App Store icons carry no alpha, and that the config points at
them in the theme's colours.

| Surface | Drawing |
| --- | --- |
| iOS icon | The pet's face in the seal on paper `#F6F1E8` |
| iOS dark / tinted | The same on warm ink / a white silhouette for the system tint |
| Android adaptive | Paper `#F6F1E8` background colour; the seal and face fitted to the safe circle |
| Android themed | The silhouette, for the system tint |
| Splash | The seal at 128 pt on paper `#FBFAF7` / ink `#141210` (fits Android 12's 192 dp circle mask) |
| Notification | The white silhouette, tinted vermilion |
| Favicon | The seal and face at 48 px |
| Drawer and About | `MewlaMark`, `assets/branding/mewla-mark.webp` |

The mark is the logo, not Brain: it never moves, changes with state or
follows the chosen pet. The drawer, the About row and Onboarding's brand row
all show `MewlaMark`. Small inline waits (composer send, upload chip, sheets)
use the platform activity indicator in ink, never a brand mark.

## Connecting a service

Plugins is one list with one row per service, and connecting is one action
(`connect` in `components/plugins/PluginsFlow.tsx`). The row's Connect, the
service page's Connect and Add another account, Reconnect, and allowing
changes that the service must approve all call it.

- **The target is three steps:** tap Connect on the list, approve on the
  service's page, and land back on the list with the service Connected. Read
  and search is on by default. Making changes is a follow-up, offered once on
  the result card and kept as a switch on the service page, never a gate
  before connecting.
- **A row's trailing control is its one action:** a small tinted Connect, or
  Reconnect when an account needs sign-in again. Otherwise it shows a status
  pill and a chevron, and the row opens the service page. The service page
  lists every account as a card: status, Read and search, Make changes when
  asked, Tools & activity, then Disconnect, which confirms inline on the card.
- **One card at the top of every Plugins page** follows the sign-in in
  progress: Waiting for the service (Open again, Cancel), a GitHub device code
  in large type, Checking, then Connected or Couldn't connect with Start
  again. Nothing waits silently.
- **Progress sits on the control that started it.** `running` names the
  request in flight, so only that button or switch spins; the rest are
  disabled against double taps.
- **Status words** are Connected, Needs sign-in again, Off and Last call
  failed. Recovery copy says what to do: Reconnect, Turn on, Check again.
- **Web and phone share the model.** The web UI's sign-in returns its tab to
  `/plugins` through the daemon's callback; the phone returns through
  `mewla://plugins`. Neither changes the UI.

## Sessions and Worker chat

- **Sessions.** Plain rows on the paper, grouped by directory with a quiet
  caption when there is more than one; no cards and no separators. A row's
  only fill is the selection tint, and in selection mode the check takes its
  own leading column. New session is the page's one ink action: a round
  plus with no words on it, floating at the bottom right
  (`components/workers/SessionsListView.tsx`), never a full-width bar. Its
  name lives in the accessibility label and the tooltip ("New session (N)" with
  a keyboard). Nothing sits
  above the list unless the server is unreachable.
- **Worker chat.** On wide the conversation and its composer sit in the
  760 pt reading column and the terminal takes the whole pane, the same
  content in either (see The wide layout). The header avatar carries the Session's
  StatusMark (Running, Blocked, Failed only).
- **Tool rows' measure** (owner 12-24: they took over the screen). A row is 30 pt in the small type (`tool` in
  `ui/kit/density.ts`) and the secondary ink; its hit slop keeps the 44 pt touch. Rows next to each other stand
  close, and a message's gap is only before and after them (`core/timeline/toolGroups.ts`). A call is one row, where
  it was started, whatever it goes on to do: a background command, a monitor or a subagent runs and ends there, and
  the agent's note that it ended is never shown. Opened, a command is whole, in monospace with its programs, strings
  and variables in colour (`core/timeline/shellWords.ts`), folded after eight lines, its output under it. A phone's
  row has the agent's words only; the command beside them is for a wide one.
- **Tool rows.** A bare soft-ink tool glyph, the title, then the StatusMark
  in place of the old mono status word: Running and Waiting spin the arc,
  Succeeded and Passed are the Ready check, Failed is the crossed box with its
  cause ("exit 1"), Blocked is the dashed ring. "Done" and "Finished" only
  say the call returned, so they show nothing. A failed call is an ordinary
  row: it starts collapsed and folds into its run of finished calls, and the
  fold row's detail counts it ("5 steps · 1 failed"). Its output sits in
  the same neutral well as any other, in full ink
  (`splitActivityStatusDetail` in `InterfaceTimelineActivityModel.ts`).
  Agent status rows (Failed, Blocked) follow the same rule: they start
  collapsed with their normal mark; only a running one opens by itself.
- **Git.** Added is green, deleted is the terminal's crimson, modified is
  amber (`warning`) and renamed is ink. Amber here is the same word it is
  everywhere: this is unsettled, look before it goes on. Blue stays Running
  only, so Git never uses it. A Session's Git button is the branch mark
  (`git-branch`), the same on the phone, the rail, the Mac and the web. It is
  ink in a clean repository and the same amber as the modified tile when the
  folder has anything the Git page would list (changed, staged, untracked); its
  label says it ("Git, changes"), there is no count. It reads the status the
  app already holds for the folder, read once when the Session shows and again
  when a turn ends. A commit's refs in History sit on a line of their own under the
  text (`RefChips`): HEAD a small ink marker, branches and tags chips, remote
  branches outlined and quieter, a long name cut in the middle, never beside
  the title.

## Terminal

The grid sits in the terminal group on the card (`card`: `#FFFFFF` light, `#1C1D20` dark; Mewla for Mac on
`background`), ink text, an ink cursor and an ink wash at 20 % for selection (`ui/terminal/TerminalPane.tsx`).
The 16 ANSI colours are warm-tuned for TUIs; light "white" is a stone grey and light bright black (8) is the
`faint` grey `#A6A9B0`, a light panel where a program asks for a band in it (Codex's message).

Light is a page to read for hours, and many programs pick their colours for a dark terminal (Claude Code's dark
theme: a pick at 1.9:1 on white, notes at 2.9:1). So on a light background the cell packer
(`client/native/terminal/TerminalVt.cpp`) draws any text under 4.5:1 against its cell darker in OKLab, its hue and
colourfulness kept, only as far as 4.5:1: a pale pick becomes a clear blue, grey notes and faint text a readable grey
(still lighter than ink), ink on a dark band light. Box drawing and braille are held to 3:1 (graphics, not text);
fills keep their colour, since it is their shape (blocks and shades, Powerline caps, legacy-computing pixels: a prompt's
segments and half-block pictures stay as drawn). Backgrounds stay the program's, text a program hid in its own
background stays hidden, and a dark theme draws every colour as given (`scripts/tests/terminal_vt_contrast.cpp`).

Every renderer (libghostty-vt on Android, iOS and the Mac, and as WebAssembly on the web) packs cells with the same
code and reads the same palette.

## The pet

Brain is a pet the user picks in Settings › Pet (soft-final SPEC §5, §15 Picker grid): six pets, each in
its own medium — Dango (`p05`, the default), Ash (`p11`), Kami (`p12`), Bit (`p13`), Doodle (`p14`) and
Riso (`p15`) — one per device, stored under `mewla:pet_preference`. A stored pet that is no longer in the
table (the ten of 0.3.x) falls back to Dango for everyone; a friend's avatar on such a pet shows Dango's
portrait.

The table is `client/core/pets/manifest.json` (the pets pack's manifest as delivered, without its file
lists): per pet its name, frame (256 px for Dango, 192 for the others), `hopBleed` and, per clip, the
canvas size, frames, delays, loop and bleed. `core/pets/manifest.ts` types it; `ui/pets/assets.ts`
imports each pet's files from `client/ui/assets/pets/<id>/`: the clips `idle`, `waking`, `going_back`,
`working`, `delegating`, `attention`, `delivered`, `offline`, `laptop`; a still per state (`<state>-still.webp`,
the cat's larger side at 90 % of the frame); `portrait`; and `homeless`, the empty bed drawn once at
each pet's frame size. `laptop` is not in the pack: `client/scripts/pet-laptop.py` draws it from the pack's
`delegating` frames, framed as the stills are, with one small laptop in each pet's own place, and slowed to
about four seconds round (it looks up once and blinks once). Adding a pet is its folder, its manifest entry,
its place in that script and its imports.

The cat on the message box has drawings of its own, `client/ui/assets/pets-lying/<id>/` (twelve ways, four loops, six stills),
named in `ui/pets/lying.ts`; `core/pets/lying.json` has their canvas and lengths. A new pet needs these too.

**One drawing path.** Every cat is drawn by `ui/pets/PetSprite.tsx`. The hops, `attention` and
`delivered` sit on a square canvas `1 + 2 × hopBleed` the frame, centred on it, so the sprite draws them
larger than the box with negative offsets (`clipFrame`) and the cat keeps its size; nothing around it
clips them. Moving between the nap and its feet plays the hop first (`petTransition`): `waking` on the
way out, `going_back` on the way in. Modes: `loop` (the state's clip keeps playing: Sessions' empty
state, the computer page, Onboarding), `once` (the header cat: a change of state or the app coming to
the front plays the clip for whole passes of at least 2 s, then the state's still holds; a Work coming
back done plays `delivered` once; at its laptop it goes on moving) and `still` (the picker's poses). Reduced motion, the app in the
background, a scroll, the keyboard up or a page pushed over home hold the still.

### State map (the header cat)

Highest first (`core/pets/cat.ts`): no computer `homeless` (the empty bed) · offline, pair again or
Brain can't start `offline` (the nap, grey, at 72 %) · connecting or Brain starting `waking` · something
needs you `attention` · Brain's turn `working` · Workers running `delegating` · quiet `idle` (the nap).
`delivered` plays once over whatever follows. Tapping the cat opens the computer page.

**The phone's header** (owner 12-28: the cat shows the state, the state control is unchanged). The
capsule's cat is 36 and shows Brain's turn and Workers running as one pose, `laptop` (`atLaptop`), collapsed too:
something runs. Paws up wins over it, as in the map. It moves on only while it can be seen: the tray, the
computer page, a sheet or a dialog (a picture shown full screen) over home hold its still as well.

## Rollout

Stage A (branch `mewla-seal-slip`) shipped the tokens and contrast tests,
StatusMark and StatusPill, list rows, empty states and notices, Send, the
navigation shell (menu, switch, sidebar), the Brain slips and the cat's
perch, Settings, Plugins, Onboarding and the Session
row marks. Still to get a dedicated pass:

1. ~~Sessions list and Worker chat chrome~~: done (see Sessions and Worker
   chat above).
2. ~~**Calendar, Skills, Stats, Resources, Model Providers, Browser,
   Work**~~: done in the tools pass (see below).
3. **Brand wordmark (with the rename)**: the app icon, adaptive and
   monochrome icons, splash, favicon, notification icon and the drawer,
   About and Onboarding marks are done (see Brand assets); the wordmark
   itself and the display name change with the rename.

**Tools pass.** Calendar rows have a neutral hairline rail and the state's
mark (`calendarStatusMark`): a due reminder or deadline is Needs you,
Scheduled has no mark. The Providers radio is an ink ring and dot, never the
Ready check; the gateway reads Ready. Status colours are never decoration:
Stats bars and the Activity curve, folder icons, inline code and PSI charts
are ink until a state calls for colour. Row Delete actions are soft ink; only the confirmation is
oxblood. Offline is a Warning, not a failure. Resources keeps Critical on the
Failed mark because processes are about to be killed.

**Calendar item.** A Calendar item opens as a sheet (a 760 pt column on wide
screens): the title, then its schedule in words ("Every day at 8:30 PM ·
Next: tomorrow 8:30 PM", the zone only when it is not the device's), the
one-line summary, a collapsed **Instructions**, and its runs newest first
(date, state mark and word, the result's first line; five, then "Show all").
A run opens in the same sheet: its full result, or its failure on the run,
never on the item; a running run opens its Session. No ids anywhere: the
thread, the Work and the run are taps. An agenda row reads "Running ·
summary" on one line, and a running row opens the live Session.

**Stats** has three ranges, 7 / 14 / 30 days (the daemon's `week`,
`fortnight`, `month`), and opens on 14; a computer whose daemon has no
`fortnight` shows 7 and 30 and opens on 7. The title is the range's total
spend under the eyebrow "Last 14 days". The one chart is spend by day: ink
bars, a tooltip over the day ("Today · $5.20"), moved by hovering, dragging
or ← →, and a tap opens the day. When no day in the range has a known cost
it draws activity instead (tokens, or sessions when tokens are unknown),
titled Activity rather than Spend. Four tiles carry the range's cost, tokens,
agent time ("4.5× at once") and the person's time. **Where it went** is one
card with a fit Segmented in its header (Projects, Kinds, Works): a stacked
share bar of the first five slices in steps of the meter hue over the track,
then ranked rows whose second line starts with the share; Works open their
detail, Brain's sessions and those in no Work are listed under projects and
kinds only. **When** is the second chart (owner, 12-06: "时间热力"): weekday
rows by hour cells, the meter hue in four steps of the busiest hour, Spend or
Time in its header, the busiest hour named in an ink pill over it. One column
at every width: the page column is 680. A daemon without the insight keeps the
old page (Sessions tile, per-folder projects).

A ranked row (Models, Projects, Where it went, Skills, Tools: `RankedRow`) reads
its own width (owner 12-18, 363 points: a model id broke letter by letter into
two lines and its details into three between a fixed bar and the amount).
Under 460 it gives the text the whole width: the name on one line, cut with an
ellipsis, the detail on one line, and under them the meter as wide as the text
with the amount at its end, the chevron at the row's right. From 460 (the
wide layout's 680 column) the meter and the amount sit beside the text as
before. It is a layout the row chooses from its own width, not a wrap left to the
engine (`Stats.test.tsx`, "ranked rows on a phone", measures the name's frame at 363
points and at text 1.3). A model the price list lacks reads "No price", never a
bare dash: its tokens and sessions still count, its cost is not known.

**Resources** answers "what is using my machine, and is anything wrong". It
leads with the pressure state (mark and word) and its freshness, never the
server's name; threshold signals follow, then four compact tiles (label and
value on one line). Refresh and machine details are icon buttons, the
consumer sort is two icon toggles (memory, CPU), filters are one-line chips
with an owner glyph, and a row's owner is a glyph rather than a repeated
word. Only an orphaned Worker keeps words ("Residual") and warning ink. Rows
expand on a chevron, and more rows load from a chevron "N more". Icon-only
controls carry an accessibility label, which `IconButton` also shows as the
web tooltip.

Risky areas to watch:

- **Terminal.** The palette is checked on web with a git diff,
  ls, htop and vim sample (`screenshot-demo?state=chat&fixture=terminal`).
  The native ghostty grid still needs a device check.
- **Markdown.** Chat messages (Brain, Sessions, Work) are one marked parse
  (`InterfaceMessageMarkdownModel`) drawn by `InterfaceMessageBlock`; the
  mermaid theme reads `surfaceMuted` and the accent (ink). The Brain
  workspace and Skills file viewers use the same reader. Check tables and
  code in sent messages.
- **Native modules and fonts.** Font registration differs per platform. Check
  CJK fallback on real iOS and Android devices.
- **Android elevation and translucency.** Keep in-flow cards flat.
