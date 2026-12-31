# Resource telemetry contract (v2)

Mewla exposes a read-only machine resource snapshot over the authenticated daemon
WebSocket. Clients send `{ "type": "get_resource_telemetry", "request_id":
"…" }`; the daemon replies with `resource_telemetry` and the same
`request_id`. The endpoint is poll-friendly: clients request the latest cached snapshot every
five seconds; reads never trigger another sample.

The response is versioned. Linux and macOS each fill what their kernel offers;
unsupported platform measurements are omitted rather than reported as zero, and
the top-level `unavailable` array names them (for example `"psi"`).

```json
{
  "type": "resource_telemetry",
  "request_id": "optional-client-id",
  "version": 2,
  "sampled_at": "2026-10-01T06:00:00Z",
  "state": "normal|elevated|critical",
  "cpu": {
    "load1": 1.2, "load5": 0.9, "load15": 0.7,
    "utilization_percent": 18.4,
    "per_core_percent": [12.0, 24.8]
  },
  "memory": {
    "total_bytes": 34359738368,
    "available_bytes": 17179869184,
    "used_bytes": 17179869184,
    "cache_bytes": 4294967296,
    "shared_bytes": 123456,
    "swap_total_bytes": 0,
    "swap_used_bytes": 0
  },
  "psi": {
    "cpu": {"some": {"avg10": 0, "avg60": 0, "avg300": 0}},
    "memory": {"some": {"avg10": 0, "avg60": 0, "avg300": 0}, "full": {"avg10": 0, "avg60": 0, "avg300": 0}},
    "io": {"some": {"avg10": 0, "avg60": 0, "avg300": 0}, "full": {"avg10": 0, "avg60": 0, "avg300": 0}}
  },
  "disks": [{"mount": "/", "total_bytes": 0, "free_bytes": 0, "used_bytes": 0, "read_bytes_per_second": 0, "write_bytes_per_second": 0}],
  "consumers": [{
    "owner": "worker|brain|docker|user|orphaned_worker",
    "worker_id": "optional-session-id",
    "work_id": "optional-work-id",
    "title": "optional Work title",
    "status": "running|idle|done|unknown",
    "executor": "codex",
    "cwd": "/workspace",
    "age_seconds": 120,
    "rss_bytes": 1000000,
    "cpu_percent": 25.0,
    "kinds": ["qemu", "gradle", "chrome", "node"]
  }],
  "history": [{
    "sampled_at": "2026-10-01T05:59:55Z",
    "state": "normal",
    "cpu_percent": 18.4,
    "load15": 0.7,
    "memory_available_bytes": 17179869184,
    "memory_used_bytes": 17179869184,
    "swap_used_bytes": 0,
    "psi_cpu_some_avg10": 0.1,
    "psi_memory_some_avg10": 0.2,
    "psi_io_some_avg10": 0.3,
    "disk_read_bytes_per_second": 1048576,
    "disk_write_bytes_per_second": 524288
  }],
  "endpoint": "get_resource_telemetry"
}
```

PSI values are kernel pressure averages in percent. `history` is a bounded
30 minute ring buffer containing up to 360 samples at a five-second interval,
oldest first. Version 2 adds the compact history fields above so the app can
draw CPU, memory, swap, pressure and disk-throughput charts from one response.
All percentage values are 0–100, except consumer CPU (100% means one core).
`cpu_percent` is total machine utilization. Disk history rates sum each unique
sampled mount device once. Rates and unavailable metrics are omitted until a
valid sample interval exists; measured zero is retained. `memory_used_bytes`
is total minus available, and `swap_used_bytes` is swap total minus swap free.
The ring is in memory and restarts empty. No synthetic backfill is generated. Consumers are
best-effort attribution from process ownership markers, the Brain host, Docker
metadata, and remaining user processes. A consumer with `owner=orphaned_worker`
is a process tree this daemon started (it holds this daemon's Worker resource
lease) left after its Worker reached `done` or was closed. A process that only
carries a Worker id in its environment (another Mewla daemon's Session, or a
service an agent detached, such as Codex's shared app-server) is `user`:
this daemon did not start it and does not end it. Closing a Session stops its
lease, which ends every process holding it, reparented ones included.

## Brain pressure events

When the hysteresis state changes, the daemon sends a compact `resource_pressure`
event through the same Brain event channel used by `mewla_work_event`. The event
contains `state`, `previous_state`, `crossed` signal names, `trend`, machine
totals, the top attributed consumers, orphaned consumers, queue/in-flight
counts, `sampled_at`, and `snapshot_endpoint: "get_resource_telemetry"`.
Events are emitted on entry to `elevated` or `critical`, and once on recovery
to `normal`; sustained pressure and cooldowns prevent spam. The daemon never
kills or throttles a process in response to this event. Brain decides whether
to dispatch, ask a Worker to release resources, or close a Worker.

Before anyone has written to Brain on this computer (any thread; Watch's and an
outside agent's inputs don't count), Brain is not handed the event: a first
run's empty thread stays Brain's blank thread instead of Brain talking about the disk.
The Work is still made, and the tray shows it under Needs you with what crossed
("Disk / is 69% full."). The person's first message, or their answer on that
card, hands Brain the event, and the line leaves the card: what stays in Needs
you is what Brain asks.

Brain is told only news about pressure: a state higher than it was told, or a
signal it was not told, since pressure was last clear for 30 minutes. Every
other event (pressure coming and going, critical falling back to elevated and
climbing again) makes nothing: no Work, no tray line, no push and no Brain
turn. Resources shows the pressure as it is, without a model call. A recovery
still closes pressure Work Brain has not engaged. A sample left pending across a
stop longer than 30 minutes is dropped at start, not told. A Brain turn re-reads
Brain's whole context on the person's model key; v0.4.5 woke Brain at every flip
(about 960 turns a day for a Mac whose memory pressure moved between warn and
critical every few minutes).

Memory PSI uses the one-minute average (`avg60`) and counts only while host
memory is scarce: available memory at or below the elevated availability
threshold, or at most 4 GiB. A container confined by its own cgroup limit
stalls reclaim and raises host memory PSI while the host keeps most of its
memory available, so that stall alone is not an alert. CPU and IO PSI keep
their 10-second averages; CPU utilization, disk capacity and available memory
keep their existing thresholds.

Defaults require 20 seconds of sustained pressure and use a 60 second
notification cooldown. See the threshold configuration below.

## Transport and data details

The implemented transport is cached polling: request `get_resource_telemetry`
on the current server's existing authenticated WebSocket every five seconds.
There is no unconditional telemetry broadcast. `GET /resources` returns the
same flat response with the existing signed device authentication and purpose
`mewla-resource-telemetry`; responses use `Cache-Control: no-store`. The local
control socket exposes the same snapshot through `mewla resources --json` under
`resource_telemetry`. Before the first sample, the WebSocket returns
`resource_telemetry_unavailable` and HTTP returns 503. On a web UI origin, a page
load of `/resources` (a GET that prefers `text/html`) gets the web app instead, so
reloading the Resources page works; `/browser` shares the path the same way.
Changing the app's current
server must clear its previous history and polling state.

Consumers additionally include `id` (stable group key), `process_count`,
`commands` (bounded executable labels), and up to five largest `processes`:
`{ "pid": 123, "start": "1234567", "command": "qemu-system-x86", "rss_bytes": 123 }`.
`start` is an opaque kernel process-generation token. Use it with
`mewla worker release -id SESSION -pid PID -start START` to release a selected
owned tool tree. This command refuses stale/unowned processes and the provider's
ancestor chain. Worker close/Work acceptance remain the full cleanup commands.
A Session's own resources (its processes and its TMPDIR scratch) are released
when the Session ends, however it ends: Worker close, a reclaim, or a session
host that went away and took its Sessions with it (a reboot, a crash). For that
last case the watcher needs positive evidence: the Session's resource unit is on
no Session in two successful inventories at least two minutes apart from the
same session host (same pid and start time), the lease is older than two
minutes and not a spawn still being prepared, and none of its processes is a
direct child of that host (a live pane). A Session whose agent exited stays on
the host and keeps its resources until it is closed or reclaimed; its agent can
be relaunched. On Linux with a systemd user manager, a Session is a slice of
it (`mewla-worker-<owner>-<token>.slice`): each program the session host starts
for it runs in a scope of its own inside that slice (`OOMPolicy=continue`, so
an out-of-memory kill takes only its victim), and what the program starts stays
in the slice whatever it does to its session or environment (`setsid`,
`env -i`, a tmux pane, which tmux puts in a scope of the caller's slice). A
Mewla started inside another Mewla's Session finds that slice in its own
cgroup and puts its session host unit and its own Sessions' slices in it, so
ending the outer Session ends the nested one. A daemon restarted from a shell
in one of its own Sessions does not nest there: it skips its own Sessions'
slices. A host started before this change keeps its
programs where they were until it restarts. A release stops the Session's
slice and the processes, then moves the scratch to
`gc/trash/` under the state root, then removes the lease. A process still
running from the scratch (its executable or working directory inside it) keeps
the scratch and the lease until it is gone. The trash keeps it
for three days: `mewla gc status` lists it and `mewla gc restore <id>` puts it
back. After that it is deleted. What a container left in it as root (or as
another user) the daemon cannot delete: it deletes the rest, writes the paths
and the one `sudo rm -rf` command to its log once, and does not try again
until they are gone. `mewla gc status` keeps showing the command. What the Session kept (`mewla gc keep`) moves to `gc/kept/` first and
goes to the trash when its keep ends. Hourly, on Linux, an unmarked item of
the `t/` root that was not there when this rule came, that no process uses
(executable, working directory or open file) and in which nothing was changed
or read for 48 hours goes to the trash too (a read shows in a file's access
time). On a file system mounted `noatime` reads leave no trace, so an item
holding any file cannot be proven unread and is taken by no rule: it goes to
review instead, whether it is new or was there before the rule. Brain is asked
about the new ones in one Work, "Review what t/ holds" (the biggest first, with
who made each and what it looks like), when something is new to review and a
day has passed since the last asking; the whole list is a file under the
worklog's `t-review/`. Brain answers with `mewla gc keep` (30 days at most,
then the trash) or `mewla gc release` (the trash now); nothing is taken without
an answer, and `mewla gc why` says an item is in review or asked about. An item
that changes or is used leaves review. A path a keep names
there stays until the keep ends, then goes to the trash. An item restored to
the `t/` root comes back as an ordinary unmarked item: its Session's marker is
dropped and its 48 hours start at the restore. `gc/cache` (`$MEWLA_CACHE_DIR`) over 64 GiB
loses its least recently changed top-level entries, deleted, not trashed.

Every six hours, on Linux and macOS, a round looks at the git worktrees under
`worktrees/` in the state root and at the cargo target folders in `gc/cache`.
Only the daemon the state root belongs to runs it, because it needs the live
Sessions. A linked worktree goes to the trash, its git folder with it, when all
of this could be read and holds: nothing uncommitted or untracked, in its
submodules either; its HEAD is in the remote's default branch as last fetched,
and every commit, branch and stash of a submodule is on a branch of its remote;
no process has a file or its folder in it (`/proc`, or `lsof` on macOS); no
listed Session works in it or made it; no systemd user unit, LaunchAgent or
trigger names it; it is not kept or locked; nothing in it changed for 24 hours;
and no other repository borrows its objects or links into it. A clone, a
squash-merged branch (its commit is not in the default branch) and anything
that cannot be read stay. The branch stays and is free to be checked out
again; `mewla gc restore` puts both folders back. Files git ignores go with the
tree. A cargo target folder over 30 GiB (a full build of the largest one here
takes about 11) in which nothing was written for an hour and no process has a
file is cleared: its profile folders are emptied while cargo's own locks are
held, so a build never loses what it is making. Nothing else in the cache is
touched by this rule. What the last round said of each is in `gc/round.json`.

Every one of these steps is written to the collector's ledger,
`gc/ledger.db`. The ledger also records which Session each resource unit
was, so `mewla gc why` still names a Session after it has ended. It records
why a Session is held: its Work is closed but it is still busy, the same
reason the daemon log gives after 10 minutes. And once a day it records the
size of each kind of thing in `t/` and the collector's directories. `mewla gc
status` shows what was collected today and which Sessions are held.
What a Session can keep and how is in [Sessions](sessions.md#what-a-session-leaves-behind).
No command-line arguments or environment variables are exposed by telemetry.
Java is labelled `gradle` as a notable workload family, without claiming all Java
processes are Gradle. Container identifiers come from cgroup paths; no Docker
socket or Docker CLI polling is performed. RSS sums may double-count shared
pages. CPU rates are interval deltas, with a consumer's 100% representing one
CPU core. The first interval has no CPU or IO rates.

Linux reads `/proc/stat`, `/proc/loadavg`, `/proc/meminfo`, PSI, process metadata,
`/proc/diskstats`, and local mount metadata. Relevant mounts are `/` plus local
ext4/xfs/btrfs/zfs filesystems, deduplicated by device; pseudo and network mounts
are excluded. IO rates are per mount's block device when a matching counter
exists, and omitted on overlay filesystems without an exposed block counter.
The sampler never shells out on Linux. Processes are sampled once per interval,
with environment ownership fields cached by PID/start identity. Network,
temperature and GPU metrics are outside this version. A platform that cannot be
sampled at all lists every measurement in `unavailable` with empty disks and
consumers; the app renders that as "No reading", never as Normal or zero.

## macOS

The macOS sampler reads the kernel directly and runs no shell command of its
own. The daemon stays cgo-free: sysctl goes through `golang.org/x/sys/unix`, and
the Mach, libproc and IOKit calls go through purego, as `daemon/screen` does.

| Field | Source |
| --- | --- |
| `cpu.utilization_percent`, `per_core_percent` | `host_processor_info(PROCESSOR_CPU_LOAD_INFO)` tick deltas, user + system + nice over all four states, one entry per logical CPU |
| `cpu.load1/5/15` | sysctl `vm.loadavg` |
| `memory.total_bytes` | sysctl `hw.memsize` |
| `memory.used_bytes`, `available_bytes`, `cache_bytes` | `host_statistics64(HOST_VM_INFO64)` with Activity Monitor's definitions: used is app memory (anonymous pages minus purgeable) + wired + compressed; cache is file-backed + purgeable pages; available is total minus used. Page counts use the kernel page size from `host_page_size` |
| `memory.swap_*` | sysctl `vm.swapusage` |
| `memory.shared_bytes` | not reported; always 0 and listed as `memory.shared` in `unavailable` |
| `memory_pressure` | sysctl `kern.memorystatus_vm_pressure_level` (1 normal, 2 warn, 4 critical; any other value is left out, not read as normal) and `kern.memorystatus_level` as `free_percent` |
| `disks[]` | `getfsstat` capacity of `/` and of local volumes under `/Volumes`, one per APFS container |
| `disks[0].read/write_bytes_per_second` | the sum of the byte counters of every `IOBlockStorageDriver` (IOKit `Statistics`), reported on the startup volume. It covers every physical or disk-image drive, not that volume alone |
| `consumers[]` | `workerproc.Processes` (identity, ownership, `ps` for the list) completed with libproc: `proc_pidinfo(PROC_PIDTASKALLINFO)` for owner UID and CPU time, `proc_pidpath` for the executable name |

There is no PSI on macOS. The `psi` object is absent and `psi` is listed in
`unavailable`; no PSI figure is ever synthesized. `memory_pressure.level` is the
kernel's own `normal`, `warn` or `critical`, and each history sample carries it
as `memory_pressure_level`. The app labels the tile Memory pressure and shows the level as a three-step meter.

Consumers are grouped by executable name, as on Linux, so every Chrome renderer
is one row. Only processes of the daemon's own user are listed. CPU time is
converted from Mach time with `mach_timebase_info` into the 100 Hz ticks the
Linux rates use, so a consumer's 100% is one core on both platforms.

Pressure on a Mac: the state machine reads `cpu.busy_percent` from the CPU
utilization above, `disk.free_percent:<mount>` from the volume capacity, and
`memory.pressure_level`: `warn` is an elevated signal (value 2) and `critical`
a critical one (value 4). The level is the memory authority: where it is
reported the `memory.available_percent` threshold is not applied, because an
Activity-Monitor-style availability sits near the threshold on a healthy Mac.
The same sustain, recovery and cooldown times apply, and Brain's
`resource_pressure` event adds `memory_pressure`. A level the kernel does not
report leaves the memory signal out; a failed read is never recovery.

`signals` contains active threshold conditions as
`{ "name": "psi.memory.some.avg60", "value": 3, "threshold": 2, "state": "elevated" }`.
A transient crossed signal can appear while the sustained `state` remains normal.

## Threshold configuration

The defaults use the following elevated/critical thresholds. High-water signals
trigger at or above the value; low-water signals trigger at or below it.

| Signal | Elevated | Critical |
| --- | ---: | ---: |
| Available memory (% total, low) | 15 | 7 |
| Total CPU utilization (%) | 90 | 98 |
| CPU PSI some avg10 (%) | 20 | 60 |
| Memory PSI some avg60 (%) | 2 | 10 |
| Memory PSI full avg60 (%) | 3 | 15 |
| IO PSI full avg10 (%) | 15 | 40 |
| Free disk (% capacity, low) | 10 | 3 |
| Headroom: available memory + free swap (GiB, low; only with swap) | twice critical | 6, or a fifth of RAM if less |

Headroom under two heavy starts (an emulator takes 2–3 GiB, a VM its `-m`) is
elevated and under one is critical. Swap used up is not pressure on its own: the
kernel leaves pages in swap long after a peak while memory is plentiful again
(12-11: full swap with half of RAM available flipped the state every 15
minutes); it only words the warning (`swap_free_percent`). A memory signal
that turns critical is told on the next sample (about 5 seconds), not after the
20 seconds below, and a climb from elevated to critical keeps the time it
began: on 12-01 the last of the memory went in seconds. The event's `warning`
says plainly what the next heavy start is likely to do, and the Brain payload
carries `headroom_gib` and `commit_percent` (Committed_AS of RAM plus swap).

Memory PSI signals are reported under their `avg60` names and are skipped
unless available memory is at or below the elevated availability threshold or
at most 4 GiB.

A higher state requires 20 seconds of continuous pressure. Recovery/downgrade
requires 30 seconds and 20% headroom beyond the active threshold. Re-entry into
the same elevated/critical state has a 60-second cooldown. Going back to
elevated with no signal the last elevated event did not name, within
`quiet_seconds` (30 minutes) of last being elevated, changes the state without
an event, and leaving it again is quiet too: a signal that comes and goes is told
once. A new signal, critical, or a return after a quiet half hour is told. Continued pressure in the same state produces no repeat events.
Threshold state, cooldown timestamps, a climb's start and pending events persist
under the daemon state directory, so hot reload cannot repeatedly notify the
same sustained state or start a climb's wait over.

Override defaults with the `MEWLA_RESOURCE_THRESHOLDS` JSON environment variable,
or an optional `resource-telemetry.json` file in the daemon state directory
(normally `~/.mewla`). The file is checked every sample and overrides the environment
without restarting the daemon. Removing it restores environment/default values.
Malformed or invalid files retain the last valid configuration. Unknown JSON
fields must be avoided. Example (partial overrides are supported):

```json
{
  "available_memory_percent": { "elevated": 15, "critical": 7 },
  "cpu_busy_percent": { "elevated": 90, "critical": 98 },
  "cpu_some": { "elevated": 20, "critical": 60 },
  "memory_some": { "elevated": 2, "critical": 10 },
  "memory_full": { "elevated": 3, "critical": 15 },
  "io_full": { "elevated": 15, "critical": 40 },
  "disk_free_percent": { "elevated": 10, "critical": 3 },
  "swap_free_percent": 10,
  "headroom_gib": 6,
  "sustain_seconds": 20,
  "recovery_seconds": 30,
  "cooldown_seconds": 60,
  "quiet_seconds": 1800
}
```

Sustain/recovery durations accept 15–600 seconds; cooldown accepts 30–3600 seconds.
`swap_free_percent` accepts 0–100, `headroom_gib` 0–1024 (0 turns it off) and
`quiet_seconds` 0–7200 (0 tells every flip).
Thresholds must be positive and at most 100, with ordered elevated/critical
values. Notifications are `mewla_work_event` envelopes with `kind=resource_pressure`
and an embedded `resource_pressure` object. They use the durable Work review
channel and exact delivery receipts, not user-input admission. Each transition
has a deterministic event identity and a separate bounded notification Work;
Brain can record its disposition with the existing Work commands. The compact
payload is bounded to top consumers and a few trend points; `mewla resources`
and `get_resource_telemetry` expose the full cached view.

## Sampling cost acceptance

Sampling runs once every five seconds. API polls read the latest in-memory
snapshot; they never trigger a process scan. History is an in-memory ring and
is not rewritten to disk on each tick. Only pressure transitions and their
acknowledgements update the small durable notification state. Ownership leases
are updated only when the exact owned process identities change.

The opt-in Linux acceptance test `TestResourceSamplerLiveCost` measures six
samples at the production cadence, including `/proc` process attribution. It
requires mean CPU below 50 ms/tick (1% of one core at five seconds) and no
logical or physical writes during sampling. Run its compiled test binary
without Go's test-log instrumentation when measuring IO:

```sh
cd daemon
GOMAXPROCS=2 go test -c -o "$MEWLA_BUILD_TMPDIR/resource-watcher.test" ./watcher
MEWLA_VERIFY_RESOURCE_COST=1 GOMAXPROCS=2 "$MEWLA_BUILD_TMPDIR/resource-watcher.test" \
  -test.run '^TestResourceSamplerLiveCost$' -test.v
```

Whole-daemon profiling must distinguish this sampler from provider usage
statistics and channel projections. Usage statistics retain validated sparse
metadata under `~/.cache/mewla/usage-v1` across restarts; source identity, size,
modification time and timezone invalidate entries. This disposable cache never
contains transcript bodies. A summary younger than five minutes can serve a
quick restart; normal periodic collection resumes afterwards. Brain presentation
reuses provider readers for unchanged transcript sources.

The cost of these loops is read syscalls and bytes read, not CPU, and it must not
grow with the size of a transcript or of the machine:

- A Claude session file that only grew is read from where the last scan stopped
  (the usage scan) or parsed from the bytes it gained (the conversation reader,
  `claude_incremental.go`). A replaced, shortened or rewritten file, or a rewind
  of the conversation, starts that file over; nothing else does.
- The per-file Claude usage aggregates are also kept in
  `~/.cache/mewla/usage-v1/claude-files-v1.json`, keyed by the shape of the
  aggregate and the price table, so a restart or hot reload reads only the files
  that changed meanwhile. Edit `claudeUsageStoreVersion` when the scan starts to
  add up something else.
- Grok sessions are kept the same way (`grok-files-v1.json` beside it): a
  session is read again only when its summary, history or updates changed. The
  per-file Pi and Codex caches are remembered in memory as well as on disk, and
  Codex's thread list is asked of `sqlite3` only when its database or log
  changed, so a refresh with nothing new reads nothing. Codex's quota is asked
  of its app server (a child that reads about 100 MB to start) at most every 15
  minutes while Codex's state database changes and every hour while it does
  not; the last answer survives a restart. OpenCode's per-session usage
  (`opencode-sessions-v1.json`) is kept too, because reading a session starts
  an `opencode` process.
- `/proc` is walked once per tick at most: the panes' own process trees are read
  afresh, every other process at most every 30 seconds, and an ownership
  decision (which processes a Worker owns) takes records up to 10 seconds old.
  A command line that read back empty (a program exec is still setting up) is
  never kept; the next read takes it again.
  Only a decision that a process is gone, such as stopping a Worker, reads every
  process again.
- The daemon's I/O counters include what its reaped child processes read, so a
  process started per tick is a read cost of its own. A poll does not ask the session host
  for what it just observed (a pane's generation is the digest of its id), and
  the sign-in probes of the configured agents, which start every agent CLI
  (several MB of reads each for a Node or Bun CLI), run every 15 minutes once
  every agent is found, runnable and signed in, and every 30 seconds while one
  is missing, signed out or unsupported. An agent's version is asked once per
  build of its binary.

## App entry and refresh behavior

Open **Resources** from the menu (☰ on a phone; on a wide screen, **Search or run** or `G` then `R`).
That row is its only entry point; no page menu repeats it. The view always uses
the canonical current server and shows its name above the latest machine
snapshot. It never merges measurements across servers.

The screen requests `get_resource_telemetry` immediately when focused and
connected, then five seconds after each completed read. Requests use the
existing authenticated WebSocket and match both server identity and
`request_id`; there is no separate connection, HTTP fallback or demo data.
A read times out after ten seconds. Blur, background, server switch and
unmount stop polling and cancel local pending listeners. Returning to the
foreground or reconnecting starts a fresh read. A server switch clears the
previous server's snapshot and history before displaying any new data.

Without a server the view links to Settings; connecting and initial loading
have explicit progress states. The first-sample-unavailable error and other
request errors expose Retry and continue bounded polling. After a successful
sample, disconnect or refresh failure keeps the last snapshot with a visible
status notice and a **Last sample** label instead of **Live**. Omitted first
interval consumer CPU is unavailable (`—`), while measured zero is `0%`.

## Resources dashboard presentation

The shared view (`client/ui/more/resources`) uses its measured content width: four trend cards
at 1040 pt and above, two below that, and one below 340 pt. Consumers use aligned
columns at 760 pt and a stacked row on phones. Both use the same normalized data,
owner filters, sorting and inline process disclosure; there is no web-only view.

The header shows the current server, pressure state, sample time, refresh action
and active threshold signals. CPU, memory, disk throughput and PSI remain visible.
**Details** reveals core activity, load averages, available/cache/shared memory,
swap, mount capacity and rates, and PSI some/full 10s/1m/5m averages with each
resource's history. PSI keeps sub-percent precision. Disk throughput never uses
an older history interval as the current rate. Missing rates display `—`.

Consumers sort globally by RSS by default; **CPU** switches the sort, with unknown
CPU last. Owner filters distinguish Workers, Orphaned Workers, Brain, Docker and
User processes. Group RSS/CPU summaries appear on wide screens; phones show totals
for the selected filter. Consumer CPU uses percent of one core. **Residual** on an
orphaned Worker describes process ownership; its original Worker status remains
visible (for example, `Residual · done`). Unknown status is never inferred as running.
The list initially shows up to 30 consumers, with **Show more** for the rest.

The normalizer retains `id`, `commands` and `processes`, including validated PID,
opaque string `start`, command and RSS. Older snapshots get empty command/process
arrays and remain expandable with an explicit details-unavailable message. Names
prefer `title` (including Work title), then optional `work_title`/`worker_title`;
commands and process commands precede IDs for non-Docker consumers. Docker uses
a short ID plus command, with the full ID available on expansion. Work/Worker IDs
and executor/owner labels are additional fallbacks. A wholly unnamed entry is
`Unknown process`, with PID when available. Owner always has its own field.

Tapping a consumer expands its full identity, executor/cwd, commands/kinds and a
PID/command/RSS table in the same outer scroll view. Start values are **kernel
generation tokens**, not wall-clock start times. The `reported / total` label
makes the daemon's bounded process list explicit; the UI does not claim these
are every process. Disclosure stays attached to consumer identity across polling
and sorting. Switching the canonical server still clears the previous snapshot.

### Held by Mewla

A snapshot from a daemon whose collector runs (Linux and macOS; Windows has none)
carries `holds`. The daemon reads it from the ledger and the trash and keep records, and reuses one reading
for 30 seconds. It holds:

- `kinds`: one entry each for Session scratch, unclaimed scratch, the trash, kept
  paths and the shared cache, and "To review" while items wait for Brain's answer. Each gives count, bytes, the oldest item, and
  `growth_7d` when the day 7 days earlier was measured. Sizes are measured once a
  day.
- `owners`: the five Sessions holding the most bytes (scratch, kept paths and
  their items in the trash), with their Work.
- `kept`: every keep, with its path, Session, date and reason.
- `collected_today`: the items moved to the trash or evicted from the cache since
  local midnight, and their bytes. `restorable` lists those still in the trash.

Below **Using this machine**, the Resources page shows these under **Held by
Mewla**, **Most held by**, **Kept** and **Collected today**. **Restore** on an item
collected today sends `{ "type": "gc_restore", "id": "<trash id>" }`, the same as
`mewla gc restore`. The daemon puts the item back where it was and answers
`gc_restored`. Snapshots without `holds`, from older daemons, show none of this.

### Reproducible fixture inspection

`client/core/resources/fixtures/dashboard-v2.json` is synthetic, with all five
owners, unknown names, missing CPU, orphaned status, process identities and five
minutes of history. It is separate from existing local telemetry captures. The
core and UI tests render Resources from it without pairing:

```sh
cd client && bun test core/resources
cd client/ui && ~/.nsh/bin/nsh test more/resources
```

The Refresh callback is a no-op in this static fixture; real refresh/polling is
covered by the lifecycle tests (`client/core/resources/poll.test.ts`).
