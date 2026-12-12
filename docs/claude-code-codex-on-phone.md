# Run Claude Code and Codex from your phone

Claude Code and Codex keep running in a real terminal on your own computer.
Mewla is the phone app that starts them, shows what they do and lets you answer
when they stop to ask.

## What you need

- Claude Code or Codex installed and signed in on your computer. Mewla never
  signs in for you.
- Mewla on that computer and on your phone: [Get started](get-started.md).

## Start one

Tap the state control next to **Brain**, then **+**. Pick a repository, tap
**Claude** or **Codex**, say what it should do in **Task** and tap **Start**.
Other agents and your own commands work the same way
([Sessions](sessions.md#start-a-session)).

## Follow it and answer

- **Chat** shows the conversation: messages, tool calls and plans. **Terminal**
  is the live terminal, with a key bar for Esc, Tab, Ctrl and the arrows.
  The header's Chat/Terminal switch moves between them.
- Your phone gets a push when the agent **needs input**, **failed** or
  **finished** ([Notifications](notifications.md)). Nothing is sent while it
  works.
- Back at your desk, `mewla attach` opens the same Session in your terminal.

## Let Brain run them

You can also give Brain a goal. It splits the work, starts Claude Code or Codex
Workers on your computer and checks their results
([Brain and Work](brain-and-work.md)).

> [!WARNING]
> Agents run without asking for approval. Read
> [Permission bypass risks](executors.md#permission-bypass-risks) before you
> leave one working on a computer with secrets.
