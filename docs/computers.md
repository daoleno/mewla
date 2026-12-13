# Your other computers

Let Brain on one computer start Workers, read files and run commands on your
other computers that run Mewla. The Work and its results stay with the Brain
that started it.

## Connect two computers

1. Pair your phone with both computers: tap the cat, then **Pair a computer**
   ([Connect and pair](connect-and-pair.md)).
2. Open the computer page with both online. The app asks once, for one
   direction: **Let Linux use Mac mini?** Tap **Yes**. The phone introduces
   the two; nothing crosses before that.

The reverse direction is its own yes: in the details of the computer being
used, **Allow** next to "Mac mini can't use Linux". After **Not now** the app
does not ask again by itself; the row reads "Paired · waiting for your yes"
and **Answer** in the computer's details asks again.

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
new Workers, reads and commands stop at once, while Workers already started
keep running until you close them.

What a connected computer may do, and how it is checked:
[Security and privacy](security-and-privacy.md#your-other-computers).

## Switch between them

Tap the cat. **Computers** lists each computer once, by its own identity
(two computers with one name stay two rows): Online, "Online · 1 needs you"
(with a red dot), "Offline · last seen 13:40", or **Pair again** (it no
longer knows this phone), with the Work Brain runs there ("1 needs you · 2
working"). A computer this phone is not paired with, but the one in use
reaches, says so: "Through Desk · Online".

Every row opens the computer's own page and never switches. **Use** beside a
paired computer switches to it in one tap; the header reads "Connecting…"
until it is up. One computer is current at a time.

A computer's page says how this app reaches it (in use, paired, through the
computer in use, or pair again) and the one thing to do about it (**Use**,
**Pair with this app**), then the Work Brain runs there: what asks you first,
then what is working, then **Finished**, folded. Each row opens its Work: the
brief, the Process with each Worker's report, what it produced, and **Ask
Brain**; a finished Work no longer current opens too. A Session that no Work
of this Brain prompted opens itself, and a computer in use that is too old to
name a Session's Work says to update it. Its load (CPU, memory and disk in
use, with when it was measured) is folded under **Resources**; an offline
computer shows none. **Name, address, rules and access** holds its settings.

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

From a terminal:

```sh
mewla worker spawn -computer mac -executor claude -cwd ~/Projects/site -context ./brief "…"
```

- `worker send`, `capture`, `answer`, `status`, `close` and `release` take the
  Worker's `rw-…` id as usual.
- The other computer refuses an executor, model or folder it does not have.
- A `-context` folder is copied there; read the report from here with
  `mewla computers read mac:<path>`.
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
command started, and keeps up to 640 KB of output. Start longer work as a
Worker. The other computer logs each run. A `mac:<path>` in Brain's reply
opens that file with one tap.

## Remote access for the other computer

```sh
mewla computers login mac [-name studio]   # -name: the word for its address
mewla computers prefer mac <address>     # dial this address first; -clear to undo
```

`login` signs mac in to this computer's Mewla account and turns on its remote
access, with no browser: this computer approves it with its own sign-in. It
works only for a paired computer that allows this one; your phone is told.
Once mac has several addresses, this computer dials the one whose link held
best; `prefer` pins one (`mewla computers list -json` shows them).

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
the link is back; nothing that could repeat an effect is resent. Starting a
Worker, reading a file or running a command fails at once while the computer
is offline.

## Remove a computer

**Remove computer** in its details: your other computers forget it, it
forgets them, and Workers it started on them become plain Sessions. A
computer that is offline is told what to run when it is back. A computer only
another computer knows (not your phone) is removed with
`mewla computers remove <computer>` there.

A reinstalled computer paired again replaces its old entry;
`mewla computers list -all` shows the old one. When two entries share a name,
remove the one you no longer use.
