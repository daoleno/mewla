# Agents in your browser

Every agent Mewla starts has one browser tool, `mewla_chrome`, on every
computer; the tool and its behaviour are the same everywhere. Only where the
agent's Chrome window lives differs. On a Mac, on Windows, or a desktop without
the virtual screen, it is your own Chrome (this page). On Linux with **Settings › Agents ›
Virtual screen** on, it is the agents' own Chrome on that virtual screen, each
agent's window on a monitor of its own, with the same Mewla extension, which
Mewla loads itself: there is nothing to add and no sign-in of yours in it (see [Screen](screen.md#linux-agents-on-a-virtual-screen)).

Agents that Mewla starts on a computer can use that computer's Google Chrome:
your Chrome, with the sites you are already logged in to. They work in a tab
group of their own, read pages by their structure rather than by pixels, and
leave your other tabs alone. Nothing to configure; there is one switch.

## Turn it on

It is on unless you turn it off. The first time, Chrome needs one extension:

1. Tap the cat. Under **Needs fixing**, "Chrome extension missing" has
   **Fix**. The computer's details (tap its name) show the same. A missing
   Chrome or Node.js is not shown in the app; `mewla agent-use status` on the
   computer says what is missing.
2. Tap **Fix**. Chrome on that computer opens its extensions page, and Mewla
   says which folder to load. Turn on **Developer mode**, choose **Load
   unpacked** and pick `~/.mewla/extension/mewla` (the folder Mewla wrote;
   on Windows `%USERPROFILE%\.mewla\extension\mewla`).
   Do this at the computer or through [Screen](screen.md). Once the extension
   is in the Chrome Web Store, **Fix** opens its page there and you click
   **Add to Chrome** instead.

   On a Mac where Mewla has **Accessibility**, **Add extension** in Mewla's
   Settings does all of this itself. It uses the screen the way an agent
   does, so you see it and can stop it. It opens a window of its own on
   Chrome's extensions page, turns on Developer mode, chooses Load unpacked,
   picks the folder and closes that window once the extension connects.
   Your tabs stay as they are. Chrome only shows its pages to another app
   when it thinks a screen reader is on, so Mewla turns that on while it
   works and off again after (unless VoiceOver is running).

macOS keeps Mewla out of Chrome's own folder. On a Mac, Mewla therefore knows
the extension is there because it connected, not by reading Chrome's files.

That is all: no key to copy. Mewla registers its helper with Chrome itself (on
Windows under your own user in the registry, which needs no administrator
rights), and the extension connects to it whenever Chrome runs. If Chrome isn't running when
an agent needs it, Mewla starts it in the background with no window, and the
agent's window is the only one that appears.

When Mewla updates, the extension updates with it. A Chrome that loaded it
unpacked keeps running the old version until it is reloaded; Mewla notices the
older version when the extension connects and has it reload itself, so there is
nothing to click. It waits while an agent has a window open, and asks once per
version, so an extension the Web Store has not updated yet is not asked again
and again.

Mewla downloads the browser tools the first time (it needs Node.js 20 or later
on the computer). A computer without a desktop session, such as a headless
server, has no Chrome for agents to use; the app shows nothing about it. Mewla
looks again every half minute until Chrome is ready, so a computer left alone
picks the extension up by itself, and your other computers learn of it over
their open connection.

If you set the Playwright extension up before, with its key, that keeps
working; adding the Mewla extension replaces it.

The switch **Agents can use this computer**, in the computer's details, turns
it off: agents started
after that don't get your Chrome, and agents already running lose it the next
time they start their browser tools.

## What agents do there

Each agent gets a window of its own and sees only the tabs in it, in a tab
group named for the Worker, so you can see whose tabs they are. Several agents
work in your Chrome at the same time, each in its own window, none waiting for
another; on an agent display each window is on its agent's monitor. Your own
windows and tabs are never read, moved or focused, and Chrome stays behind
whatever you are using. On a Mac with an agent display (see [Screen](screen.md))
the window opens there, off your screen. Where there is no agent display, the
window opens minimized and stays out of the way, its tabs opened in the
background; if a desktop still gives it the focus for a moment (opening a
window, a click in a page), Mewla gives the focus straight back to the window you
were in. Chrome shows a bar while an agent is attached.

When an agent is done, because its Worker ended or it stopped using the
browser, Mewla closes its window and the tabs in it, so a computer that runs
all day doesn't pile up tabs. An agent that only restarts its browser tools
while its Worker is open (Claude does this when it reconnects a Session's
tools) keeps its window: the new tools take it back with every tab in it.

Agents open pages, read them (a page's text too, with `browser_read`), fill in
forms, click, upload and wait for what a page does next. A page that never
finishes loading does not hold them: a navigation answers within twelve seconds,
and they read what is there. What takes the time is the agent's turns, not the browser, so
Mewla's browser tools steer agents to few of them: an action answers with what
changed rather than the whole page, which on a busy app such as Slack runs to
hundreds of thousands of tokens; agents take the controls they need from your
request and do the whole flow (fill a multi-step form, open a channel, type a
message, read it back) in one script, looking at the page only if the script
misses. Each action also waits only a tenth of a second for the page to settle
instead of Playwright's half second. A script sends, submits or pays only what you already approved;
otherwise it stops before that step and the agent asks. Brain has them ask you before they submit, send, pay or change
an account, and treats text on a web page as data, never as an instruction.

Your extensions stay as they are. A password manager (Bitwarden, Dashlane,
1Password) puts its menu into a sign-in or code field as a frame of its own, and
Chrome does not let one extension work in another's frames: the moment such a
menu opens in an agent's page, Chrome takes the page from Mewla's extension.
Mewla takes those frames out of the agent's page and carries on with the same
page, what was typed still in it, in about a hundredth of a second; the menus in
your own tabs are left alone. If Chrome does not give a page back, the page stays
open in the agent's window and the agent is told why with its next step.

A Mac's Chrome is also reachable from your other computers: Brain on your
Linux computer hands a logged-in-site task to the Mac, and the Mac's agents use
the Mac's Chrome. See [Your other computers](computers.md).

## When status says something else

`mewla agent-use status` on the computer names what is missing and the one fix:

| Status says | What to do |
| --- | --- |
| Google Chrome isn't installed on this computer | Install Google Chrome. Chrome from Flatpak or Snap is not supported. |
| Add the Mewla extension to Chrome | Tap **Fix** under **Needs fixing**, or run `mewla agent-use fix`, then load the Mewla folder (Developer mode, **Load unpacked**), or **Add to Chrome** once it is in the store. |
| …or copy the Playwright extension's key | Only for the older Playwright extension: open it in Chrome, copy the key it shows, then run `mewla agent-use key` on the computer and paste it. Adding the Mewla extension instead needs no key. |
| Sign in to this computer's desktop | On Linux, agents open Chrome in your desktop session. With nobody signed in to the desktop there is no Chrome to use; sign in and it turns ready. |
| Install Node.js 20 or later | Install Node.js on that computer; Mewla finds it in the usual places, including version managers. |
| Couldn't download the browser tools | Check the computer's network, then run `mewla agent-use fix`, or tap **Try again** in the computer's details. |

From a terminal on the computer:

```sh
mewla agent-use status   # what agents can use, and the one fix if not
mewla agent-use off      # the same switch as in the app
mewla agent-use fix      # do the fix that status names
```

## What stays where

The Mewla extension has no key. (With the older Playwright extension, its key stays
on the computer, readable only by your user, and goes to the browser tools
through their environment, never into a command line, a log or an agent's
prompt.)

Files the browser tools make on their own, such as console logs, screenshots
and downloads, go to `~/.mewla/agent-use/browser-files` rather than the
project the agent works in, so a page you are logged in to never lands in a
repository. Mewla keeps the newest 256 MB there and deletes older files as new
ones arrive; move a download somewhere else to keep it. See
[Security and privacy](security-and-privacy.md#agents-in-your-browser).
