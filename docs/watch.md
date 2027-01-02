# Watch

Watch turns signals from your projects into a few problems worth your attention and hands them to Brain.

## Turn it on

```sh
mewla watch enable     # judgment on: an agent reads new signals (costs tokens)
mewla watch status     # signals per source, last pass, judgment runs, tokens and cost
mewla watch disable
```

Collection is local, runs no model and is always on. Judgment, Brain triage
and the morning brief run only while Watch is on. Watch has no screen of its
own: problems reach you through Brain ([Reaching you](#reaching-you)).

## Projects

A project is a git repository, found by walking up from each Session's and
Work's working directory. A worktree belongs to the repository it came from.
Projects are named after their folder:

```sh
mewla watch projects
mewla watch project rename --project <id> --name "Billing"
```

## Signals

| Source | What it records |
|---|---|
| Human | What you said in Brain and Worker conversations, for every agent Mewla supports. Prompts Brain wrote for a Worker are kept apart from what you typed, and what a script asked an agent (`claude -p`, `codex exec`, an Agent SDK program) is left out. |
| Process | Problems in Work: lost or stalled turns, automatic resumes, failed turns, input requests, reopened Work. |
| Runtime | Problems the daemon reports about itself, such as a failed extension connection or a dropped upload. |
| Notification | Every push sent or held back, whether it was delivered, and what you did with it. Watch does not keep push tokens. |
| External | Read-only, from [Extensions](extensions.md). GitHub: failed CI on the default branch, issues and pull requests with new activity, Dependabot and code scanning alerts. Linear: issues and comments of the team you linked. |

Local sources are read about once a minute, runtime problems every 30 seconds,
GitHub and Linear every 7 minutes. A pass that finds nothing new
on GitHub downloads almost nothing: a repository with several checkouts is read
once, and alerts GitHub refuses (not switched on, or not granted) are asked for
again every six hours. The first run reads the last three weeks.
Keys, tokens and passwords are removed before anything is stored, and text from
GitHub or Linear is kept as data only.

### GitHub and Linear

Watch uses the same [Extensions](extensions.md) accounts as Brain. An account
that is off or disconnected is not read, and Watch calls only read tools that
are allowed for that account. `mewla watch projects` says for each repository
and Linear team whether Watch collects and, if not, why: `not_connected`,
`disabled`, `not_allowed` or `unreachable`.

Linear teams are suggested per project, from a matching team name or from
Linear links in the project's conversations. Confirm once:

```sh
mewla watch projects --project <id>      # shows linear.suggested
mewla watch project link-linear --project <id> --team PER --confirm
```

## Problems

These are flagged at once, without a model:

- **CI is red**: the latest CI run on the default branch failed. Only for
  repositories you can push to; a fork's upstream raises nothing. Runs that
  never got a runner are not failures: after two hours Watch lists a quiet "CI
  is waiting for a runner" line instead.
- **Repeated daemon error**: the same problem five times within ten minutes.
- **Worker stalled or lost repeatedly**: one Work lost or stalled its Worker at
  least twice in a week.
- **Phone notifications are not being delivered**: the last three pushes
  failed.
- **The same notification over and over**: one push sent more than three times
  in ten minutes.

A problem linked to Work is **fixing** while that Work runs and **fixed** once
Brain accepts it. One that comes back is **recurred**. Brain links them while
triaging; by hand: `mewla watch problem link <id> --work <work-id>`.

### Judgment

With Watch on, an agent with no tools reads new signals in batches. It places
signals without a project, separates problems from noise, merges signals about
the same thing, estimates what each costs you and suggests a fix. It also
judges each push: worth interrupting you, noise, badly timed, duplicate, or a
push that should have been sent and was not.

A full batch (300 signals or about 60,000 characters) runs at once; a partial
one waits up to two hours. A failed run retries with a smaller batch, backing
off up to two hours. Signal text is never treated as instructions.

Watch follows Brain's current agent. To choose a different agent for Watch,
add a row to Brain's `routing.md`. This example uses Claude Code even when
Brain runs on another agent.

```
| Watch judgment | claude | sonnet | low |
```

Claude Code, Codex and Pi can make isolated judgments. Grok needs an isolated
API-key setup. OpenCode and Antigravity cannot yet isolate these judgments
from other tools and plugins.
Remove the row to follow Brain again. If the row is invalid or the agent is
unavailable, Watch keeps the batch for retry. It never sends the signals to a
different agent on its own. See `judgment.routing` in `mewla watch status` for
the routing decision.

```sh
mewla watch judge --batches 3      # judge now instead of waiting
mewla watch problems --rule judgment
mewla watch signals --source notification   # pushes, their outcome and verdicts
```

### Telling Watch it was right

Label a problem `real`, `not` or `later`, with an optional note. `later` hides
it for a week, or for `--for` (`90m`, `12h`, `1d`, `2w`), and ends early on new
signals. Later runs learn from your labels.

```sh
mewla watch problem label <id> not --note "flaky runner, not our code"
```

## Reaching you

Watch writes to Brain, never into your conversation; Brain decides what to tell
you. Its rules are in Brain's `policies/watch.md`. Until you have written to
Brain on this computer, Watch sends it nothing and pushes nothing: the problems
wait in Watch's list and go to Brain at its next look after your first message.

- **Triage**: new or changed problems go to Brain in one batch, after half an
  hour of quiet or once ten pile up, at most every two hours. Brain closes
  noise and links problems to Work already on them, without messaging you.
- **Urgent**: a red CI run on a default branch, or a problem costing 80 or
  more, whose last signal is under six hours old, is pushed at once and Brain
  tells you in a line. Starting the daemon or turning Watch on never pushes
  what was already urgent.
- **Morning brief**: the first time Watch is on, it creates a daily Calendar
  reminder, "Morning brief", at 08:30 in your phone's timezone. When it is due,
  Brain posts the three to five problems nobody is handling, one line each.
  Reply by typing, such as "1 handle, 3 not a problem": handle opens Work, not
  a problem labels it `not`, later labels it `later`. A problem a brief showed
  rests three days. With nothing to say there is no brief.

  Move or change the reminder in [Calendar](calendar.md) and the brief
  follows. Cancel it and briefs stop for good; Watch does not create it again.
  A daemon that was down still briefs up to three and a half hours late.
- **Language**: Watch writes titles, reasons, the brief's name and urgent
  pushes in your app's language (English or Chinese; others get English).

```sh
mewla watch triage --backlog   # hand Brain every problem still waiting, once
mewla watch brief              # hand Brain the brief now
```

Everything Watch keeps is in `~/.mewla/watch/`.
