# Requests and Session state on the wire

What a device reads about a Session's requests and its running state. The user
guide is [Sessions](../sessions.md); this is the contract behind it.

## A permission prompt's subject

A Claude permission prompt also says what it asks about as data, not as screen
text: `tool` (`Bash`) and `summary` (the command, or the file), taken from the
tool call Claude wrote to its transcript before it asked. Claude's own hints in
the box (such as "Tip: auto mode handles these prompts") are left out of
`request`. They are absent when the transcript has no such call yet.

## A prompt's showing

A screen prompt's `id` is drawn from what it shows, so an agent that asks the
same thing again, word for word, shows the same `id`. Each time it is shown it
carries `asked_at`, when that showing appeared; a prompt read again keeps it,
and so does one that blinks off the screen for under 5 seconds, unless Mewla
answered it or it names another tool call. A device keys the prompt's card and
tray row by `id` and `asked_at` (`prompt:<session>:<id>@<ms>`), and the record
of its answer (below) carries the same `asked_at`: the answer to one showing
never hides the next. A prompt first read from the screen alone (a question's
other tabs as headers only) and completed from the transcript a moment later
keeps its `id` and `asked_at`, and is sent to devices again with its `call_id`
and questions.

## Answered requests

**An answered request stays answered.** The daemon keeps one record for each
request that is answered: a screen prompt, an agent approval, an agent's
question, or Brain's question on a Work. The record holds the short form of
what was asked, the answer, the outcome (`answered`, `approved`, `denied`,
`dismissed`, or `not_answered` when it timed out), who answered, and when.
A permission or approval also carries `tool` and `summary`, the tool and the
command or file it asked about, so the sealed line can say what was approved.
One answered in the Session's own terminal gets its outcome (`approved` or
`denied`) from the tool call Claude recorded; the option picked there is not
recorded, so it has no `answer`.
A request from a delegated Worker also names the Work it was working on
(`work_id`). A Session that asks the same thing again gets a new record for
each time it asks. Who answered is one of:

- a paired device, with its id and name;
- Brain, with the sentence of its brief it relied on;
- an operator using `mewla worker answer`;
- the Session's own terminal, when the prompt left the screen and no answer
  came through Mewla within 5 seconds;
- a timeout.

The records are kept in `<state>/answered_requests.jsonl`: each Session's
newest 240 (its thread's window), and every Work question. A device can read
them in three places:

- In the request's thread, as a row of kind `request_answered` placed where
  the request was asked. The row carries `request`, whose `anchor` names the
  transcript call, screen prompt or approval when there is one. Brain's thread
  shows only what was answered in it (`thread_id`): Brain's own prompts, and
  questions on the Work that thread started. An app that does not know the
  kind drops the row.
- In the `request_answered` broadcast, sent to every device the moment a record
  is written.
- In `answered_requests`, the history the tray lists, newest first. It takes
  an optional `session_id` and a `limit`.

The first explicit answer stands. A terminal answer, which is inferred, gives
way to the app's or Brain's answer if that is recorded a moment later.

**One request, one record.** (A prompt answered unasked in bypass mode is not a
request and is not in this record.) A delegated Worker's Claude permission in a
mode that asks is asked
twice at once: the dialog on its screen, and the PermissionRequest hook, whose
decision is routed to Brain and is not in the app's list. When the dialog is
answered by its key (from a device, or `mewla worker answer` with an option the
hook has no form for), the decision the hook holds for that same call (matched
by `tool` and `summary`) is settled with it, as one answered in the terminal
is: the hook lets go with no decision, Brain's question is over, and Brain
answering the held approval afterwards is refused as no longer pending.
Before, the hook kept waiting while the call ran, Brain answered it again, and
the one call had two records (and, unanswered, it was escalated to the user
after Brain's wait).

On a device, a record's line at the foot of a thread (the `request_answered`
broadcast) shows only until the thread has a row newer than `answered_at`, or
the thread holds the record as its own row. A record Brain answered
(`by.kind` `brain`) makes no foot line.

## Running state

**A Session that is working.** A Claude or Codex Session you started
reports `running` while its own terminal says it works (Claude's footer shows
"esc to interrupt") and `unknown`, which apps list as idle, when it does not.
`running_since` is the poll that first saw the run. A prompt ends the run and
the answer starts a new one, so the time a Session waits on you is not counted.
A Claude Session that Mewla's hooks follow also carries `activity`, the tool
call it started last (`Bash curl -sI https://example.org`), with its parts in
`activity_tool` (`Bash`) and `activity_summary` (`curl -sI https://example.org`),
from the hook, not the screen. A Session whose agent is not followed by hooks
(one launched with its own `--settings`, for example) has `running_since` and
no `activity`. A Brain-delegated Worker keeps the status of its turn; its
`running_since` is when its turn was accepted, and after a prompt, the answer.
