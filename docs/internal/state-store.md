# State store

Brain, the calendar and Triggers keep their durable state in SQLite
(`modernc.org/sqlite`, already a dependency of memory search). A commit writes
the rows it changed and nothing else; no state is rewritten as a whole file.

| Database | Holds |
| --- | --- |
| `~/.mewla/brain/state/brain.db` | lifecycle Works and Events, Brain presentation, the chat timeline |
| `~/.mewla/calendar/calendar.db` | calendar items and runs |
| `~/.mewla/triggers/triggers.db` | Triggers, one JSON row each (`trg_item`); see [Calendar](calendar-engineering.md#triggers) |

They are separate files because separate owners open them: the calendar
and Triggers do not know where Brain's state lives, and their schemas
change on their own schedules. They share one package, `daemon/sqlitedb`, for
opening, transactions, schema versions and migration.

## Rules every database follows

- **One daemon owns it.** The daemon holds the state-directory lock; WAL mode
  lets other processes read. Brain's presentation commit carries a generation
  number and fails (once, then resyncs) if another process changed the database
  since this one read it, instead of overwriting it.
- **Every commit is durable.** `synchronous=FULL`: when a command returns, its
  transaction is on disk, as the old `fsync` + rename was.
- **Rows are the same JSON the code already used.** Each row is the JSON of the
  struct the old file held an array of, so readers and writers did not change
  shape. After a commit the in-memory copy is the decode of what was stored, so
  a restart never changes a value's representation.
- **Schema changes are numbered steps** per component (`schema_version`
  table), each in one transaction. A database from a newer build is refused.

## Brain (`brain.db`)

| Table | Row | Key |
| --- | --- | --- |
| `lc_work` | a Work's reduced state, without its source index | `id` |
| `lc_event` | one lifecycle Event | `seq`; indexed `(work_id, kind, turn_token)`; unique `(work_id, source_id)` |
| `lc_meta` | `next_seq` | |
| `pres_work`, `pres_event`, `pres_turn`, `pres_admission` | the presentation rows | their ids |
| `pres_meta` | host foreground turn, `next_event_sequence`, commit `generation` | |
| `timeline` | one chat or Work-card row | `seq` (order), unique `id`, indexed by thread |
| `timeline_archive` | chat rows earlier repairs removed from the live timeline | `seq`, unique `(origin, id)` |

- A lifecycle command commits its Events, the Work row they reduce into and
  `next_seq` together. The Event log is never rewritten or compacted; lookups
  go through the indexes, so it can grow without slowing reads (it holds
  113 thousand Events on the author's machine and one query touches a handful).
- Exactly-once admission is a database constraint: `UNIQUE(work_id, source_id)`
  is what `State.SeenSources` always was (the set of a Work's Event source
  ids), so a duplicate source cannot be committed. The in-memory index is
  rebuilt from it: at start for open Works, and for an ended Work when a
  command comes to it, for an hour (`lifecycle/sources.go`).
- Lifecycle and presentation commit separately, as they always did: the
  lifecycle engine is the authority, the presentation rows are a projection,
  and startup repair rebuilds the projection from the engine.
- Works and presentation rows stay resident, so a read is a memory copy. The
  Event log and the timeline's history are read by index.
- A Work closed for a week rests (`brain/resting.go`): its row stays resident,
  its events and Turns are read by index when someone opens it or writes to it.
  Memory keeps a mark of each for the readers of all of history (Brain's chat
  places, a Session's current Turn). A commit refuses a change to a resting
  Work whose rows were not read first, and never deletes an event or a Turn.
  Nothing in the database says which Works rest, so an older version reads it
  as before.
- The timeline appends with `INSERT` (the unique `id` replaces the old linear
  scan for duplicates). Rewriting it (moving a Work card, marking read) deletes,
  updates and inserts only the rows that differ.
- Memory search (`memory.sqlite`, derived) reads `timeline_archive` then
  `timeline` from a per-source position and rebuilds from the database when its
  own schema changes.

## Calendar (`calendar.db`)

`cal_item` holds an item without its runs; `cal_run` holds each run, keyed
`(item_id, seq)`. Claiming or finishing a run writes that run and the item, not
the run history (a recurring action's history was most of the old 2.8 MB file).

## The JSON files before SQLite

Until v0.2.49 (2026-10-23) Brain and Calendar kept whole-file JSON
(`lifecycle/state.json`, `presentation.json`, `messages.jsonl`,
`calendar.json`). That release moved them into the databases once and left
dated `legacy-*` backups. The import is gone: a daemon started on a state
directory that never ran v0.2.49 or later opens empty databases and leaves the
old files where they are.
