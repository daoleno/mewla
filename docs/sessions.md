# Sessions

Start agents such as Claude Code and Codex, or shells, on your computer, then
read and drive them from your phone, review their Git changes and reach the
services they run.

A **Session** is one agent or shell on your computer. It keeps running while
Mewla restarts or updates, and [`mewla attach`](#at-the-desk-mewla-attach)
opens it at the desk. It comes back after a restart as it was: its state and
line, the agent's last report and when it said it would check in next.

From the moment Mewla is asked to stop or restart until it is back, it closes
no Session whose program still runs: a close asked for meanwhile (by Brain, a
cleanup or a tap) is refused with "Mewla is restarting" and can be asked again
once Mewla is back. Every Session Mewla closes is in its log as
`closed a Session` with `asked_by`, the code that asked for it.

## Start a Session

Tap **+** in the tray (on the web, press N), pick a folder and tap what to run:

| Choice | Runs |
| --- | --- |
| Shell | Your login shell |
| Claude, Codex, Grok, Pi, OpenCode, Antigravity | That agent CLI, with the command from [Agents and models](executors.md) |
| DSH | The DSH harness, opened as a web page rather than a terminal |

For an agent, **Task** ("What should it do?") becomes the Session's first
message. Then tap **Start**.

**Custom command** runs any command you type (for example
`claude --model opus`), with an optional window title.

The agent must already be installed and signed in on the computer; Mewla never
signs in for you. Agents the computer does not have are dimmed, and starting
one is refused with one sentence saying so. A Shell and a custom command are
never refused.

Anything you send before the agent is ready waits and goes in order. A first
message that cannot be delivered comes back as the draft; Mewla never resends
it by itself.

## Find a Session

Tap the state control next to **Brain** to open the tray. Sessions sit in it
by what they need (**Needs you**, **In progress**, **Done**), together
with Brain's Work ([the tray](brain-and-work.md#follow-the-work)). The tray's
**⋯** has **Services**. Back from a Session returns to the tray,
so hopping between Sessions is Back, then a row.

A Worker's Session that has said it is done may still be ending its turn, and
its agent queues what it is sent until then. The Session says **Waiting** from
the moment you send until the agent reads it, then that it works, then **Done**
again. If the agent stops or ends without reading it, the Session says **Not
sent**, as does the message, with **Try again**; so does the Worker's line on
its Work's card.

**All Sessions**, at the bottom of the tray, lists every Session, those at rest too, grouped by
folder; tap a folder's name to fold it. Long-press a row (right-click on the
web) to select several and terminate them together.

A Session you end yourself (`exit`, Ctrl-D, Ctrl-C, or its program
finishing) leaves the list on every phone and computer at once. One whose
program ended unexpectedly (an agent that exited with an error, a program
killed or crashed) stays as **Failed**, saying how it ended, until you close
it: **Close** in its terminal's notice, **Terminate** in its **⋯** menu, or
after 7 days.
Brain's Workers follow their Work instead: closing the Work closes them.

Brain's Workers are ordinary Sessions; a Work with several Workers is one row,
"N Workers".

## Chat and Terminal

The header's Chat/Terminal button switches between the two views, remembered
per Session. What you type in either goes to the same terminal. A Session
blocked on a prompt the chat cannot answer opens on the Terminal by itself.

- **Chat** is the conversation: messages, tool calls, plans and pictures. A
  run of finished calls folds into one line ("Ran 4 commands, read 1 file"),
  with how many failed; tap it for the steps. Each step says what it did to
  what ("Read README.md", "Edit src/cart.ts +2 −1"); the same step repeated
  shows once with a count ("Run code ×2"). Codex's steps are what Codex
  recorded it ran, including the commands a stored helper ran; code it ran
  without a recorded command is "Run code", and its source is never shown.
  Keys and passwords in a Codex step's command, arguments or output show
  as •••.
  On Claude, tap a subagent to see its calls. Chat is
  available for Claude, Codex, Grok, Pi and OpenCode. A Codex or Pi reply
  appears while it is written, and a Claude reply does too while Interactive
  cards are on (Labs); a Codex you started yourself in a shell shows
  each reply once it is finished (start it from Mewla for the live text).
- **Terminal** is the live terminal, for any command. Tap a link to open it in
  the browser, or a file path to preview the file. In light mode, text a
  program coloured for a dark terminal (pale picks, grey notes, faint hints) is
  drawn just dark enough to read; in dark mode colours are as the program gave them.

A Session that ends while you are in it keeps its chat and your unsent draft;
the header reads **Ended**.

### Terminal on a phone

- **Key bar**: Attach, Esc, Tab, Ctrl (armed for one key), ⌃C, ⌃D, ⌃B and
  arrows that repeat while held. Alt from the bar, or a hardware Alt, reaches
  the program as Alt, so Alt+b and Alt+f move by words in a shell.
- **Keyboard** (Android 11 and later): while the keyboard opens or closes, the
  terminal keeps its size and resizes the program once, when the keyboard is in
  place. On Android, a program that redraws its screen as one update (Codex) is
  shown only once the update is complete.
- **Text size**: pinch, between 8 and 14 (10 by default). On Mewla for Mac,
  **View › Bigger Terminal Text** (⌘+) and **Smaller Terminal Text** (⌘−),
  between 9 and 24 (13 by default). The device remembers it.
- **Scroll**: drag one finger to scroll back, flick to keep going. Scroll up
  for **Search history**, **Previous prompt**, **Next prompt** and **Scroll to
  bottom**. In a full-screen program (Claude Code, Codex, `less`) the drag
  scrolls that program instead, as a mouse wheel would, and a tap is a click
  where the program reads the mouse.
- **Copy and paste**: press and hold a word to select it, then drag either
  handle; the history above scrolls as you reach an edge. The menu offers
  **Copy**, **Paste** and **Select All**. A wrapped row copies as one line.
  Pasted text never runs before you press Return. On Android with a hardware
  keyboard, Ctrl+Shift+C and Ctrl+Shift+V copy and paste.

### Terminal in a browser

Select with the mouse and press **Cmd+C** on a Mac, or **Ctrl+C** or
**Ctrl+Shift+C** on Windows and Linux. With nothing selected, Ctrl+C
interrupts the program (on a Mac it always does). In a program that uses the
mouse, such as `vim` or an agent's interface, hold **Shift** (**Option** on a
Mac) while you drag to select. A program's own clipboard copies (OSC 52) reach
the browser's clipboard on `localhost` or an HTTPS address. No program can read
your clipboard.

### When an agent is waiting for you

A prompt the agent stops on becomes a **request**: a card in the chat, a
**Needs you** row in the tray and a notification. Answer in any of them and
all close at once (see [Brain and Work](brain-and-work.md#follow-the-work)). A prompt Mewla
cannot turn into a card leaves the Session on its Terminal, to answer there.

- **Claude's questions** come one at a time. Tap an option to move on; with
  **Choose any**, tick several and tap **Next**. **Other…** takes your own
  words, then **Next** (or **Review**, on the last question). **Review** lists every answer; tap one to change it, then **Submit**.
  Mewla answers by pressing keys in the terminal, so it must see the whole
  question: if sending says the window is too short, close the keyboard or
  make the window taller and send again.
- **Permission, plan, startup and approval prompts** (run this command, accept
  this plan, trust this folder, a Codex approval) show one choice per option,
  labelled as the agent labels it. For a Worker Mewla started, Claude, Codex
  and OpenCode approvals name the command and offer the agent's own options
  (Allow, Deny; OpenCode also Always allow).

If Mewla cannot send your answer, it says so and the card stays.

While a prompt is open, a message you type in the chat is not sent: in the
terminal it would land in the prompt and answer it. It shows **Not sent**,
says to answer the open question first, and **Try again** sends it once you
have.

### Suggested next prompt

After a reply, Claude Code guesses what you might ask next. Brain's Chat and the
Chat of a Claude Session you started show it as grey text in the empty composer.
On a phone or tablet, tap it to put it in the field; on the Mac or in a browser,
press Tab. Nothing is sent until you press Send, and typing anything hides it.
On a phone, a long press puts it aside so you can paste into the field.
It is not shown while a reply is coming or while a request waits for your answer.

It is Claude Code's own suggestion, read from its input box: Mewla asks no model
of its own for it. A Brain or a Session already running when you update takes it
from its next start. Claude suggests nothing in the first turns of a
conversation.

### Copy and edit a message

Hold a word in a message to select it, drag the handles and pick **Copy**,
**Select all** or **Share**. **Copy message** in the same menu copies the
whole message as the Markdown it was written in, with a list's numbers and
bullets (**Copy** of a selection leaves those out). Code blocks have their own
**Copy**.

A `mermaid` code block shows as its diagram once the reply is complete; tap it
for full screen with zoom.

### Interactive cards (Labs)

With **Settings → Labs → Interactive cards** on, an agent can answer with a
small card you use rather than read: a calculator with a live chart, a choice,
a diagram you step through. The computer holds the switch, and agents are told
about cards only while it is on. They learn the format from `mewla ui --help`.
Claude Code is told with every message you send, so turning the switch off
reaches it on its next turn. Codex is told on every turn from when its Session
starts, alongside your own `developer_instructions`, so the switch reaches it
when the Session starts again. Other agents, and a Codex started with its own
`developer_instructions` on the command line, are told only in their first
message.

- The agent writes its answer in a `mewla-ui` block: prose, and parts such as
  sliders, charts, tables, choices and buttons, with short scripts beside the
  parts they drive. The computer checks and compiles it, and the phone and the
  Mac draw it natively in the reply, each card in an engine of its own that
  caps its memory and time. The answer appears part by part while the agent
  writes it, and what you set on it stays set as the rest arrives.
- A picture in an answer is found for its words in your connected Onlora
  library and credited under it. A part the others can't draw (3D, sound) can
  be plain HTML in a sandboxed web view with no network and no storage; on the
  Mac it shows a note instead.
- In a browser, an answer shows its words and its HTML parts; its other parts
  say to open it in the Mewla app. A browser can't yet give each card a
  process of its own and a memory cap, so a card that went wrong there could
  stop the Session's terminal or use the computer's memory; browsers will run
  cards once they can. A card has no network, no files and nothing else of the
  app: only its own state and what you press.
- A press on a card's button reaches the agent as your message, and the card
  shows what you chose. What a card keeps (a slider, a step) is kept on this
  device for the next time it opens.
- A card that doesn't compile or fails while it runs shows its title. Its
  error goes to the agent once, so the agent can fix it. You never see the
  card's code, and notifications show the card's title instead.
- With the switch off, or on a Mewla without cards, the block shows as code.

### Comics (Labs)

With **Settings → Labs → Comics** on, a moment in your chat with Brain can
become a four-panel comic starring your pet. Long-press a message or a picture
and choose **Make a comic** (**Comic** on an iPhone), or just ask Brain for one. It takes about a minute
and a half, and draws itself in the chat.

- Your own agent finds the joke and writes the script on your computer. Names,
  companies, places, dates, prices and long numbers are taken out before
  anything is sent, and the script is checked again before every drawing
  ([what leaves](security-and-privacy.md#comics-labs)).
- Swipe to the empty sheet beside it for another ending, up to four. **Change**
  takes your next message as what should be different ("make the last line
  drier"), and **Undo** brings the line back. A change that didn't come is kept:
  **Try again** fetches it, and it is paid for once.
- **Share** has the picture to share, save or copy, with or without the cat
  mark, and lists what was left out. **Friends**, while that is on, keeps it as
  a draft: nothing is posted by itself.
- Some moments aren't for laughing: then the pet says so in a line and draws
  nothing.
- It draws through your connected Onlora account (**Extensions**), one image of
  its allowance for each picture and each changed line, and keeps them in a
  project there called **Mewla comics**. Turning the switch on lets Mewla itself
  use four of Onlora's tools for that: `create_project`, `add_asset`,
  `generate_image` and `edit_image`. Your agents are allowed nothing by it:
  what they may use stays as you set it in **Extensions**. To stop comics,
  turn the switch off, or turn the account off.
- Turning it off stops what is being made.
- An earlier Mewla's switch allowed comic tools to every agent. Mewla takes
  that back by itself; what you had allowed yourself stays. Nothing goes on by itself when
  you turn it on again: **Try again** does.
- **Delete comic**, under **Share**, or **Delete** when nothing was drawn, deletes its
  pictures and the copy of the moment kept with it.
- Your comics are written by the agent Brain runs on: Claude Code or Codex.
  While the switch is off, Brain isn't told that comics exist and Chat never
  suggests one.
- In a browser, held text shows the browser's own menu, so ask Brain instead.

### Feed

Your own agent looks for things in the world that are worth your time and puts
them in a stream, newest on top. Brain's cat lies on the message box, and
**a tap on it opens the Feed**, whatever it is doing. In a wide window the Feed
also has a button in the bar at the lower left, with a dot while something is
unread; on a keyboard, Ctrl J (⌘J on a Mac) opens it and goes back.

It is on unless you turn it off in **Settings → General → Feed**; off, the cat is
in the header again. **Until you have opened it, it makes one round at most**,
and only once you have written to Brain on three days, so that there is something
to go by. The next waits until you have looked, and a Calendar task that brings its results
here puts them in the chat until then. To have one before that, open it and
press **Look now**: the first cards take about a minute and a half.

- While something new is unread, the cat has fetched a newspaper and reads it,
  also while Brain works or you write. When Brain asks you something it pats the
  box first. Once you have had each card of the last three days before you, it
  puts the paper away.
- Cards stand in two columns on a phone, more on a wider window, one with very
  large text. The newest are on top, each day under its name: from top to bottom
  is from new to old, whatever you have read.
- A card shows a picture of its page, whole, and its whole title. Now and then
  a good wide picture stands across two columns. One whose page has nothing good to see shows a few large
  words instead, with a small drawing. All of its words are on its own page. A small mark says that it has a video, or that you saved
  it or talked about it.
- **Tap a card** and its picture grows into its own page: up to four pictures to
  swipe, its words, the site it is from, when it came, and of a page more than a week older than
  that its own day. Tap a picture there to see it large, the site's name to open
  the page it came from. Save it, share its headline and link, or ask for less
  like it at the top. Back, the Feed is where you left it.
- Write in the box at the card's foot to **ask Brain about it**, with a picture or
  a file if you like. What you both say stays there and is in Brain's chat too.
- **Hold a card** (right click with a mouse) to save it, share it, open its page or
  ask for less like it without opening it.
- A page's own video shows a small play mark; nothing of it loads until you
  open the card and tap it. A video file then plays there with sound, and a tap on it
  fills the screen; one on YouTube or Bilibili opens in its app or the browser.
- A card that stood before you for a second was read; one you scrolled past
  quickly was not. The next time you open the Feed the title of a read card is a shade softer; nothing else changes.
- Pull down, or press the round arrow at the top, to ask for something new. The arrow
  turns while your agent looks, which takes a few minutes: read on, or leave and come
  back. What it brings waits behind **3 new** at the top, so nothing moves under
  you. When it found nothing, a line says so and goes away.
- The bookmark at the top shows what you saved. The button beside it takes what
  you want more or less of. Tap a line there to say it another way; its × takes
  it back.
- **`feed.md` in Brain's workspace decides** what the Feed brings and how: what
  you want and don't want, the mix, sites to read every time, how new, how many,
  and how a card is written. Tell Brain, "films at the weekend" or "headlines
  only", and it changes the file, or edit it yourself: the next round follows
  it. What you say in the Feed stands there too. It starts with a short text of
  ours, which updates replace only until somebody changes it.
- What you are like and enjoy is not in there but in Brain's own notes
  (`profile.md`), which the Feed reads and everything else Brain does uses too.
  What you do with the cards reaches the next round directly.
- A task in your Calendar that gathers news for you again and again counts as an
  interest. It can also bring its own results here: open it in Calendar and set
  **Results** to **Feed**, or tell Brain. Each thing it found becomes a card
  with the task's name on its page, checked against its page like the others, instead of a
  message in the chat and a notification. A last line says how many things have
  no card and opens the whole result. The next one waits until you have looked
  at the last, and have been there since. This is for what is made of public pages: a failure, something
  you have to do, a result about your own mail, bookings or accounts, or one no
  card could be made of comes to the chat, and so does what you had not looked
  at when you switch the Feed off.
- A card goes to whoever did the thing or found it out, not to a page that
  retells it, when that first page can be found and read: the release notes, the
  paper, the maker's own post. What is only told at second hand stands last.
- A site you like to read, such as Hacker News, is read as it is that day when `feed.md` or Brain's notes name it, and a
  card can say in a few words what its discussion is about.
- A round is there about when you usually start. Two small ones of up to five
  cards follow before 12:00 and before 18:00 where you are, once you have looked
  at the one before, with nothing you had that day. Another comes when you pull
  the stream down; reading on makes none. A round with little worth showing is
  short.
- **It rests while you are away.** After each round, whatever came of it, no
  other is made until you have opened Mewla or the Feed, or written to Brain.
  Away for a month, you find one round. A computer that runs or a Mewla left
  open doesn't count as you. When you are back, a round that fell due is made
  while you look.
- Pulled down, only the arrow at the top turns while it looks. The first cards
  come as soon as one search has some, the others together at the end; they wait
  behind **New** at the top. You can leave: it goes on, and the cat has the paper
  afterwards. A short line says when nothing was found. If an update fails,
  the Feed shows which step failed when known. Above the previous cards,
  **Latest cards** gives the time of the newest batch, including cards waiting behind **New**.
- If a round fails without any cards, the Feed waits at least an hour before
  another automatic attempt that day. Two consecutive failures in the same
  Feed day pause automatic updates for the rest of that day. A new Feed day
  starts at 04:00 where you are.
- A round uses your agent's plan or key. **Settings → General → Feed** shows
  what the last seven days took at the agent's list prices, day by day (press a
  day for its own), with the steps that failed, and the last 30 days once they
  took more. **≈** stands where the figure is not exact: a step ran on an agent
  that gives no price, or was stopped before it answered. What a day will take
  is told from the last five rounds of each kind; before you have had one, from
  what one took when it was measured.
- The three rounds of a day stand there with their times and what each takes.
  **Tap one to turn it off**: without the first, a day begins with the small one
  at noon; without any, the Feed looks only when you pull it down.
- A round cut short by a restart
  goes on from the steps already done. Measured on 30 December 2026 at list
  prices, a round over full notes brought 9 or 10 cards in three minutes for
  about $0.58, and one over few notes 10 cards in two minutes for $0.39. Most
  of that is the web search, at a cent for each.
- The Feed follows Brain's agent. Claude Code and Codex can search the web.
  Grok can search with an isolated API-key setup. Pi needs an extension,
  OpenCode needs a separately chosen search service, and Antigravity cannot
  limit a run to search alone here. If the selected agent cannot search
  safely, the Feed explains why and keeps any previous cards.
  Each step can have its own row in `routing.md` for an explicit choice.
  **Feed reading**, **Feed privacy**, **Feed finding**, **Feed checking** and
  **Feed writing**.
- While the switch is off nothing runs, and Brain isn't told that the feed
  exists. [What leaves your computer](security-and-privacy.md#feed).

While the cat is on the message box, the computer page (computers, Screen,
Extensions, Settings) is a swipe to the right on Brain's chat, **Brain** in the
header, or **⋯ → Computer**; holding **Brain** switches computers. With the list
beside the chat, press the computer's name; its arrow has the other computers.

Tap one of your messages to **Edit** it. With a hardware keyboard, ↑ in the
empty composer edits your last message and Esc cancels.

| Agent | Sending an edited message |
| --- | --- |
| Claude Code, Codex, Pi | Rewinds the conversation to that message and sends the new text from there. Later turns leave the chat; files the agent changed stay changed. |
| Other agents, and Brain | Sends the text as a new message. |

Mewla rewinds only when the agent is idle and showing that message; otherwise
nothing is sent and the text waits in the composer. A message that could not
be delivered shows **Not sent**, with **Send again** and **Delete**.

### Files and links in a reply

Tap a file path in a reply, a tool row or a changed-files list to preview it
in the chat:

| Kind | Preview |
| --- | --- |
| Markdown, text, code | Rendered or as text; text files also have **Copy** (up to 50 MB) |
| Images, PDF | Zoomable; up to 50 MB. In a browser a PDF opens in its own tab |
| Video (mp4, m4v, mov, webm), audio (mp3, m4a, wav, ogg, opus, flac) | Streamed, so seeking starts at once; up to 2 GB |
| HTML | The page runs as a browser shows it, scripts and neighbouring files included; its films play and its download links save, whatever their size; **Full screen** and **Open in browser** |

Every file has **Download**, whatever its size, and is saved under its own name. On Android and iOS you choose
the folder; Mewla for Mac saves into Downloads (an existing name gets " (1)");
a browser saves as usual. A codec the device cannot decode (HEVC in some
browsers) needs Download.

A path becomes a link once the computer confirms the file exists. Relative
paths are read from the Session's folder (Brain's: its workspace). Windows
paths work too. A folder named with its trailing slash opens its
`index.html`. A Session's files still open after it ended; a file that was
cleaned up shows **File is gone**. An HTML page runs in a sandbox that reads
only its own folder (see [Security and privacy](security-and-privacy.md)).
The page itself, its scripts and stylesheets show up to 64 MB each. A page a
Session on another computer wrote shows without the files beside it: name a
film there by its path to watch or download it.

What a page keeps in `localStorage` your computer keeps for that file: close
it, restart the app or let the agent write a new version at the same path, and
your place and marks are still there, in the app and through **Open in
browser** on the same device. Each file has its own (pages it links to in its
folder share it), up to the 5 MB a browser allows; one unused for six months
is dropped, as are the longest unused once all of them pass 200 MB.
`sessionStorage` and cookies last until the page is closed.

Android's Back goes back inside the page first, then closes the file. On the
iPhone swipe back closes the file. The close button closes at once.

**Open in browser** opens the page in your browser, for 30 minutes. On a
phone that is your computer's own address, so it stays open and reloads
whatever Mewla does: its `https://….m.mewla.ai` name when it is signed in
(`mewla login`), the https address you added, or the home network or Tailscale
address you paired while `mewla --lan` serves it. A computer on a relay of
your own has no name a browser trusts: sign it in, or pair by address.

Web and email addresses open in your browser and mail app; `javascript:` and
`data:` links never open.

**Pictures.** Tap a picture for the viewer: swipe or arrow keys step through
the chat's pictures, pinch or double-tap zooms. **Save** keeps the original in
Pictures/Mewla on Android or Photos on iOS; **Share** opens the share sheet
(iOS also has **Copy**); on the web they are Download and Copy.

### Attachments

**+** at the left of the composer (Brain's chat, a Session's chat, a Work's
reply) adds files to the message:

- **Phone or tablet**: **Photos** (no permission asked; HEIC arrives as JPEG),
  **Camera** and **Files**.
- **Desktop and browser**: the file dialog, or drag files onto the
  conversation. On Mewla for Mac a file copied in Finder pastes as the file. A
  dropped or pasted file is read up to 64 MB; folders are not attached.

Pasting a screenshot or copied picture into the composer, from a keyboard or
the phone's keyboard, attaches it too.

Picks stand in one row inside the composer, above the text: a picture or video
as its thumbnail, any other file as a tile with its name. A ring fills while a
file uploads; when it is gone the file is up. A retry mark means it failed: tap
it to try again and to read why. **×** takes a file out, and a tap on a picture
opens it. A message carries at most eight files.

In the Terminal, **Attach** uploads a file and types its quoted path at the
prompt. On the phone it is the first key of the key bar; on Mewla for Mac it is
**Attach File…** at the top of the Session's menu (**⋯**, or a right-click on its header). A failed upload stays as a tile with its
retry mark.

## The Session's menu

**⋯** at the right end of a Session's header holds the rows that apply to it (on Mewla for Mac a right-click on
the header opens it too):

| Item | Does |
| --- | --- |
| **Attach File…** | Mewla for Mac, in the Terminal: uploads a file and types its path |
| **Git** | Mewla for Mac: the Session's Git review ("Git · changes" when there are changes) |
| **Model & Effort** | The model and effort for this Session only ([A Session's models](executors.md#a-sessions-models)) |
| **Open Web** | A DSH Session's web page |
| **New Terminal** | A Shell in the same folder on the same computer |
| **Rename** | The Session's name |
| **Skills** | The agent's skills and plugins for this folder |
| **Open its Work** | Work detail for the Work this Worker does |
| **Open in Calendar** | The Calendar item that started this run |
| **Terminate** | Stops the Session, after you confirm |

## Git review

When the Session's folder is a Git repository, a **Git** button sits in the
header (tinted when there are changes; on Mewla for Mac it is **Git** in the Session's menu); the changed-files card in the chat
opens the same page. It reads the worktree the Session last worked in, else the
folder it started in.

- When the repository has several worktrees, a pill under its name picks one,
  the Session's own first. Everything below is that worktree's.
- **Changes** lists **Staged** and **Not staged** files with added and removed
  lines. The branch pill opens **Branches**; beside it, how many commits wait to
  be pushed.
- Tap a file for its diff, then **Ask {agent}** (for example **Ask Claude**)
  about it, **Discard** (after you confirm), **Stage** or **Unstage**.
- **Commit N files** opens the commit sheet. **History** lists commits.
- Git's **⋯**: **Refresh**, **Browse files**, **Filter files**, **Show as
  folders**, **Stage all** / **Unstage all**, **Fetch**, **Pull** and **Push**
  (when the branch has an upstream), **Copy path**, **Copy branch**, **Undo last
  discard** and **Discard all changes**.

<a id="files"></a>
**Browse files** lists the repository's folders and files; a file opens in the
preview. Outside a repository, open files by tapping their paths in the chat.

## At the desk: `mewla attach`

```sh
mewla attach            # pick a live Session
mewla attach brain      # by name: a Worker's name or its start, "brain", or an id
mewla attach --all      # every live Session as a live grid
mewla host status       # the session host and its Sessions
```

Ctrl-\ detaches; the Session keeps running. In the grid, Enter opens a
Session and Ctrl-] returns to the grid. Attaching gives the Session your
terminal's size.

## Services

Agents start dev servers, previews and APIs. **Services**, in the tray's **⋯**,
lists the ports they listen on, by project:

| Source | Shown when |
| --- | --- |
| Session | A process in a live Session listens on a port |
| Persistent | A registered user `systemd` unit is running and listening |

Tap a port for details, **Open Web** and a public tunnel. Ports are listed on
Linux and macOS (macOS uses `lsof`), not on Windows. A service bound only to
`127.0.0.1` is marked local. A registered unit that stopped shows **Inactive**;
one whose state cannot be read shows **Error** with the reason.

### Keep a service after its Session ends

Run it as a user `systemd` unit and register it. Registering never starts,
stops or changes the unit:

```sh
mewla service register -unit my-preview.service -name "Docs preview" \
  -project docs -port 3080 -cwd ~/projects/docs
mewla service list --json
mewla service unregister -unit my-preview.service   # removes the registration only
```

Only plain user unit names are accepted. Registrations survive daemon restarts
and Worker cleanup. Linux with a user `systemd` only.

### Share one with a temporary public URL

A service can start a Cloudflare **Quick Tunnel**: a random
`trycloudflare.com` URL for that one service. It needs `cloudflared` on the
computer (no Cloudflare account) and a Linux daemon.

> [!WARNING]
> Anyone with the URL can reach the service. Do not tunnel anything that holds
> secrets or has no login of its own.

- A tunnel starts only when you tap it, after Mewla checks the service answers
  HTTP.
- It stops when the process that owns the port exits. Stopping a tunnel never
  stops the service.
- After a daemon restart there is no tunnel until you start one again.
- Cloudflare limits Quick Tunnels to 200 concurrent requests and does not
  support Server-Sent Events.
- Mewla never touches your own named tunnels or `~/.cloudflared`.

From the computer, with the ID and generation from `mewla service list --json`:

```sh
mewla service tunnel start  -id SERVICE_ID -generation PROCESS_GENERATION
mewla service tunnel status -id SERVICE_ID -generation PROCESS_GENERATION
mewla service tunnel stop   -id SERVICE_ID -generation PROCESS_GENERATION
```

## What a Session leaves behind

When a Session ends, every process it started ends with it, and its TMPDIR
scratch goes to the trash for three days (`mewla gc restore ID` puts an item
back). Inside a Session, `mewla gc status` lists what it holds. Files a
container wrote there as root stay in the trash after the three days:
`mewla gc status --all` shows the command that deletes them. Run such a
container with `--user "$(id -u):$(id -g)"` and there are none.

To keep something on purpose:

| What | How |
| --- | --- |
| A file or folder in TMPDIR | `mewla gc keep PATH --until DATE --why REASON` (30 days at most). When the Session ends it moves to `~/.mewla/gc/kept/`; `mewla gc status` shows where, `mewla gc release ID` ends the keep. |
| A worktree under `$MEWLA_WORKTREE_ROOT` | It stays while it holds work or is in use (below). To keep a finished one too: `mewla gc keep PATH --until DATE --why REASON`; it stays where it is. |
| A cache later Sessions reuse | `$MEWLA_CACHE_DIR` (`~/.mewla/gc/cache`). On Linux, over 64 GiB, the least recently changed entries are deleted. A Rust target folder over 30 GiB is cleared between builds. |
| A process | A registered user `systemd` unit: [Keep a service after its Session ends](#keep-a-service-after-its-session-ends). |

A git worktree under `~/.mewla/worktrees` goes to the trash for three days once
its work is in the remote's default branch, every file is committed (its
submodules' too), nothing in it has changed for 24 hours, and no Session,
process, service or other repository uses it. Its branch stays. Files git
ignores go with it. `mewla gc status --all` says why each of the others stays,
and `mewla gc plan` looks again now. Mewla never takes a checkout or a worktree
that is anywhere else.

Do not create folders next to TMPDIR in `~/.mewla/t`: an unmarked item there
goes to the trash once nothing uses it and it has not been touched for 48
hours. A helper that must outlast its Session belongs in the project's
worktree or Brain's `worklog/`.

Before stopping a process or deleting a path you did not make, run
`mewla gc why PID` (Linux) or `mewla gc why PATH`: it names the Session and
Work that hold it, or says it is not Mewla's.
