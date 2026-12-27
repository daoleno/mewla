# Your other computers

Let Brain on one computer start Workers, read files and run commands on your
other computers that run Mewla. The Work and its results stay with the Brain
that started it.

## Connect two computers

1. Pair your phone with both computers: tap the cat, then **Pair** beside
   **Computers** ([Connect and pair](connect-and-pair.md)).
2. With both online, open the Permissions of the computer to be used:
   **Settings › Permissions** while Mac mini is in use, or **Other computers**
   at the bottom of that page. Under **Who runs Workers here**, switch on
   **Linux**, and tap **Yes** in **Let Linux use Mac mini?**. The phone
   introduces the two; nothing crosses before that.

The reverse direction is its own switch, on Linux's Permissions. A computer
that paired in and isn't allowed yet is a switch that is off. Switching it off
takes the yes back, with no question: that computer then neither sees nor
types into the Workers it started here, and they keep running as this
computer's own Sessions.

The computer that uses the other dials it, so the used one must be reachable
over Tailscale, an HTTPS address, or the address your phone uses (not Mewla
Relay). A Mac reachable only through Mewla Relay dials out instead. Plain HTTP
on a shared network is refused. When neither can reach the other, the
computer's details say so.

From a terminal instead:

```sh
mewla computers invite                  # on the computer to be used (valid 15 minutes)
mewla computers add <invite> -name mac  # on the other one
mewla computers allow linux             # on the used one: linux may use it
```

Only you can say yes, from a terminal of your own; Brain, a Worker or another
computer is refused. `mewla computers allow <computer> -no` takes it back:
new Workers, reads and commands stop at once. Workers that computer already
started keep running here as this computer's own Sessions: it no longer reads
their chat or terminal, or sends to them, and a new yes does not give them
back. What it had read before, it keeps.

What a connected computer may do, and how it is checked:
[Security and privacy](security-and-privacy.md#your-other-computers).

## Switch between them

Tap the cat. **Computers** lists each computer once, by its own identity
(two computers with one name stay two rows, each with the start of its id,
"ID 877bcc", the words `mewla computers` takes for it): Online, "Online · 1 needs you"
(with a red dot), "Offline · last seen 13:40", or **Pair again** (it no
longer knows this phone), with the Work Brain runs there ("1 needs you · 2
working"). A computer this phone is not paired with, but the one in use
reaches, says so: "Through Desk · Online".

**The quick way.** On a phone, press and hold the cat, or **‹** on any other
page: your computers come up under your finger. Slide to one and let go. The
first is the one you used last, so hold and let go takes you back. In Mewla for
Mac, click the computer's name at the top left, or use the keys:

| Keys | |
|---|---|
| **⌃** and the key left of **1** | The last computer. Hold **⌃** and press it again to go on through the others; let go to switch, **Esc** to stay |
| **⌥⌘1** … **⌥⌘9** | A computer by its number, in the order you paired them |
| **⌘K** | Type its name |

You stay where you were: from Screen to its Screen, from a Session to its
Sessions. Each computer keeps the page, the folder and the draft you left on it.
A browser page reaches only the computer that served it, so there is nothing to
switch there.

On the cat's page, every row opens the computer's own page and never switches. **Use** beside a
paired computer switches to it in one tap; the header reads "Connecting…"
until it is up. One computer is current at a time.

A computer's page starts with what only you can mend: that computer took its
yes back from the computer in use (the page says what this app can do about
it first, **Open** for its Permissions when this app is paired with it, else
**Pair**, and the terminal command after), or it no longer knows this app.

Then the Work Brain runs there, by what it asks of you: **Needs you** (Brain's
question opens the Work at it; an agent's prompt or approval opens its
terminal), **Working**, **Results to review** (a Worker reported and the Work
waits on a decision: Ready, Reviewing; reported is not passed until it is
accepted), **Failed**, then **Finished** (Done, Cancelled, or no Work),
folded. One row per Work: a Work tried again by several Workers there is one
row, its most pressing Worker's, with how many tried ("Ready · agent finished
· 2 attempts"); each attempt and why one failed are on the Work's page. Each
row says the Work's state first and its agent's after, and opens its Work, a
finished one too. A Worker of another computer that ended with no Work of
this Brain has no arrow. Its own last summary, when it left one, is shown
under **Last summary**: a line it wrote of itself, not its report. Then where
more may be: its conversation on that computer, if that computer kept it, with
**Switch to** that computer when this app is paired with it. A Worker's terminal that ended
on another computer never opens blank; its page says where it ran and offers
its Work. **Switch to** names the computer it switches this app to, with the
start of its id when another has its name, and opens the Worker there. There, a Session that computer ran
for another computer's Brain, ended and left nothing to read says so, with a
way back to its Work on the computer it came from (else **All Sessions**),
never an empty chat or terminal. While it finds that Work the button says so; leave the page, switch, or lose
the connection before it answers, and nothing opens. A link by the id this computer's Brain gave a Worker it ran on
another computer opens, on that other computer, the Session it lists under
its own id. Until the computer's list is in, the page says it is finding it
(slow, no answer and offline each with **Try again**). An id the list lacks
is asked about once: one a Work still names opens where it ran and that Work;
any other says the computer doesn't list it, with **All Sessions**, and never
guesses why. A computer in use that is too old to name a Session's Work says
to update it. When it can't be asked (offline, no answer), each row it
left unasked says so with **Try again**, and a folded group says how many;
the rows it did answer keep what they were told.

Under the Work, how this app reaches it (in use, paired, through the computer
in use) and what it can do about it: **Use** switches to a paired one; Brain
on the computer in use can run Workers on a computer it reaches and read its
files; **Pair with this app** adds its terminals and screen. A browser served
by a computer reaches only that computer and pairs no other, so **Use**,
**Switch to** and **Pair** are the phone's and the Mac app's; there the page
points to Mewla on that computer instead. Its load (CPU, memory and disk in use, with when
it was measured) is folded under **Resources**; an offline computer shows
none. **Name, address and rules** holds its settings.

## Workers there

Ask Brain as usual. If you name a computer, Brain uses it; otherwise it picks
the one with the app, site or files the task needs, and asks only when the
choice would change the result or the computer is offline.

```text
You:    Use Feishu to send this week's report to A.
Brain:  Feishu is on the Mac. A Worker there is sending it.
```

The Work card says where its Worker runs ("on Mac"); tapping that opens the
computer's page. The computer's page lists its Workers by their Work. Its questions and permission
prompts come to the Brain that started it.

Its Session opens here as any other does, on its chat: the same rows, history,
questions, attached files, queue, stop and model, under a line that says where
it runs. **Show terminal** is its real terminal, typed into as if it ran here.
Its Git, web services and skills stay on that computer.

A computer with a Mewla from before 0.5.14 has no chat to give: its Worker opens
on a view of its terminal, and says once that updating Mewla there brings the chat.

From a terminal:

```sh
mewla worker spawn -new-thing "The site on the Mac" -computer mac -executor claude -cwd ~/Projects/site -context ./brief "…"
```

- `worker send`, `capture`, `answer`, `status`, `close` and `release` take the
  Worker's `rw-…` id as usual.
- The other computer refuses an executor, model or folder it does not have.
- A `-context` folder is copied there; read the report from here with
  `mewla computers read mac:<path>`. On its Work's page, the latest report
  comes first and the files it names open from that computer, never a file at
  the same path here; offline, or with its yes taken back, the file says so.
- One `-context` folder holds up to 32 MB in 500 files. The other computer
  keeps a copy for 14 days after its last change, and longer while a Session
  there uses it. Past 2 GB of copies no Session uses, or with under 1 GB of
  disk free there, the oldest go first; one changed in the last day stays.
  That needs Mewla 0.5.17 or later on the computer the Worker runs on.
- Retries and continuations of a Work go to the same computer.
- On the other computer, `worker list` shows the Worker with `lent_to`. Its
  own Brain cannot send to, answer or close it; you can still use its
  terminal.
- A Worker whose start the owner gave up on is closed after 10 minutes.

## Files and commands

```sh
mewla computers read mac:~/Projects/site/RESULT.md      # print a file (-o FILE saves it)
mewla computers ls mac:~/Projects/site                  # list a folder
mewla computers read "My MacBook Pro:~/x/notes.md"     # quote names with spaces
mewla computers run mac -dir ~/Projects/site -- git status
echo "$TOKEN" | mewla computers run mac -- gh auth login --with-token
```

`run` runs as you, with what you pipe in as its input. It stops after 2
minutes unless you pass `-timeout` (30 minutes at most), ends everything the
command started, and keeps up to 640 KB of output. Stopping `mewla computers
run` here (Ctrl-C) stops the command there too. Start longer work as a Worker. The other computer logs each run. A `mac:<path>` in Brain's reply
opens that file with one tap.

## Remote access for the other computer

```sh
mewla computers login mac [-name studio]   # -name: the word for its address
mewla computers prefer mac <address>     # dial this address first; -clear to undo
```

`login` signs mac in to this computer's Mewla account and turns on its remote
access, with no browser: this computer approves it with its own sign-in. It
works only for a paired computer that allows this one; your phone is told.
`prefer` pins one of mac's addresses (`mewla computers list -json` shows
them); without it, Mewla chooses.

## The way between two computers

**Which address.** A link that is up but slow, or loses answers, counts as
bad. Mewla then measures all of the other computer's addresses and moves to
one that is at least twice as good, usually within a minute or two. Running
commands finish first, unless the link answers nothing at all. The bad address
is remembered, also through a restart: it is measured again after 2 hours, and
after 4 and then 8 if it proves bad again, and until then used only if no other
answers. An address set with `prefer` is never left for a better one.

**On the same network.** When both are on one Wi-Fi or LAN, calls and files
go straight between them, encrypted, and not through Mewla Relay.
`mewla computers list` then says "online, directly on the local network". The
ordinary link stays open beside it. Leave the network and what was asked goes
on over that link: a running command keeps running, and its result still
comes. Only a result that was on its way in that second can be lost; you are
then told it may have happened. Nothing runs twice. A computer that stands
still for some seconds (out of memory, a busy disk) loses only the direct way,
which comes back by itself; the ordinary link waits 45 seconds for it, with
what runs there. Only one of the two has to be able to reach the other. A Mac
never opens this connection itself, because macOS would ask you about the
local network; the other computer does. Two Macs therefore keep to the
ordinary link. See
[what is exposed](security-and-privacy.md#direct-connections-on-the-local-network).

## A computer's own rules

Each computer keeps its own rules for agents ("no builds on battery"). Every
Worker started there gets them, whichever Brain started it. Only you write
them: in the computer's details under **Rules**, or in a terminal of your own
on that computer:

```sh
mewla computers rules -set "No builds on battery."   # or -file rules.md, or -clear
mewla computers rules mac                            # read another computer's rules
```

Rules are kept to 4,000 characters. `mewla computers list` shows each
computer's rules, executors and sign-ins.

## When a computer is offline

A Worker keeps running when the link drops, and its card says since when the
computer was last heard from. What it reports waits there and arrives when
the link is back; nothing that could repeat an effect is resent. Its chat stays
readable here and says since when, then catches up without gaps or doubles. A
message you sent as the link went is asked again when it is back, and reaches
the agent once; one that still could not be proven to arrive says **Not sent**
and leaves the choice to you. Starting a
Worker, reading a file or running a command fails at once while the computer
is offline.

If a Worker's agent there is killed or crashes, that computer starts it again in
the same conversation, as Mewla does here, once this one says so: the Worker
keeps its id, and the turn that was cut off is carried on. Several at once come
back about five seconds apart. While this computer is away or slow the Worker
waits for it, and that computer's own Sessions carry on. Both computers need
Mewla 0.5.16 or later.

"Connected, but not answering" in `mewla computers list` means the link is
open but nothing has come back over it for 25 seconds. The app shows the
computer as offline then. Mewla opens the link anew by itself after about 45
seconds, or after 2 minutes while something still arrives.

"Offline or out of reach from here" means this computer cannot connect to it.
The other computer may be off, or the way between them may be broken. When
this computer itself has lost Mewla Relay, the list says so in its first line,
with the time. Ask from a computer on another network to tell the two apart.

## Remove a computer

**Remove computer** in its details: your other computers forget it, it
forgets them, and Workers it started on them become plain Sessions. A
computer that is offline is told what to run when it is back. A computer only
another computer knows (not your phone) is removed with
`mewla computers remove <computer>` there.

A reinstalled computer paired again replaces its old entry;
`mewla computers list -all` shows the old one. When two entries share a name,
remove the one you no longer use.
