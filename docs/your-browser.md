# Agents in your browser

Let agents Mewla starts on a computer use that computer's Google Chrome, with
the sites you are already signed in to, in windows of their own.

On Linux with **Settings › Agents › Virtual screen** on, agents use their own
Chrome on a virtual screen instead, with nothing to add and none of your
sign-ins (see [Screen](screen.md#linux-agents-on-a-virtual-screen)).

## Turn it on

It is on unless you turn it off. The first time, Chrome needs the Mewla
extension:

1. Tap the cat. Under **Needs fixing**, **Chrome extension missing** has an
   **Install** button; the computer's details (tap its name) show **Add
   extension**.
2. Tap it. On a Mac where Mewla has **Accessibility**, Mewla adds the extension
   itself in a Chrome window of its own, which closes once the extension
   connects.
3. Anywhere else, Chrome on that computer opens its extensions page. Turn on
   **Developer mode**, choose **Load unpacked** and pick `~/.mewla/extension/mewla`
   (on Windows `%USERPROFILE%\.mewla\extension\mewla`). Do this at the computer
   or through [Screen](screen.md).

When Mewla updates, the extension reloads itself to the new version. On a Mac,
an agent's window in Chrome stays open while Mewla restarts or updates, off
your screen, and the agent carries on in it.

You also need:

- **Google Chrome** installed normally. Chrome from Flatpak or Snap is not
  supported.
- **Node.js 20 or later** on the computer. Mewla downloads the browser tools
  the first time.
- **A desktop session.** A headless server has no Chrome for agents.

To turn it off, switch off **Agents can use this computer** in the computer's
details. Agents already running lose Chrome the next time they start their
browser tools.

## What agents do there

- **A window each.** Each agent works in a window of its own, with its tabs in
  a tab group named for its Worker, and sees only those tabs. Several agents
  work at once without waiting for each other. They open pages, read them,
  fill in forms, click and upload.
- **Out of your way.** Your own windows and tabs are never read, moved or
  focused. Where there is an agent display (a Mac, or Windows with **Virtual
  screen** on; see [Screen](screen.md)) the window opens there, off your
  screen; elsewhere it opens minimized.
- **Cleanup.** When an agent is done, Mewla closes its window and tabs.
- **Password managers.** Their menus are removed from agents' pages only,
  so Chrome doesn't take the page from the extension.
- **Asking first.** Brain has agents ask you before they submit, send, pay or
  change an account, and treats text on a page as data, never as an
  instruction.

Brain on another computer can hand a signed-in-site task to this one; see
[Your other computers](computers.md).

## When status says something else

`mewla agent-use status` on the computer names what is missing and the fix:

| Status says | What to do |
| --- | --- |
| Google Chrome isn't installed on this computer | Install Google Chrome (not from Flatpak or Snap). |
| Add the Mewla extension to Chrome | Tap **Install**, or run `mewla agent-use fix`, then load the folder as in [Turn it on](#turn-it-on). |
| …or copy the Playwright extension's key | Older Playwright extension only: paste its key into `mewla agent-use key`, or add the Mewla extension, which needs none. |
| Couldn't add the Mewla extension to Chrome: … | The Mac's automatic add failed for the reason shown. Tap **Try again**, or load the folder by hand. |
| Sign in to this computer's desktop | Linux: sign in to the desktop session; Chrome opens there. |
| Install Node.js 20 or later | Install Node.js; version managers work. |
| The virtual screen's browser can't start: … | Linux with **Virtual screen** on: fix what it names (see [Screen](screen.md#linux-agents-on-a-virtual-screen)). |
| Couldn't download the browser tools | Check the network, then run `mewla agent-use fix` or tap **Try again**. |

```sh
mewla agent-use status   # what agents can use, and the one fix if not
mewla agent-use off      # the same switch as in the app (on turns it back on)
mewla agent-use fix      # do the fix that status names
```

## What stays where

Downloads, screenshots and logs the browser tools save go to
`~/.mewla/agent-use/browser-files`, not the agent's project. Only the newest
256 MB are kept; move a download elsewhere to keep it. See
[Security and privacy](security-and-privacy.md#agents-in-your-browser).
