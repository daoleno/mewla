# Usage and resources

See what your agents cost in **Stats** and how hard the computer is working in **Resources**; tap the cat to find both.

Both show the current computer only.

## Stats

Stats reads the agents' own history on the computer: Claude Code, Codex,
OpenCode and Pi. Pick 7, 14 or 30 days; the title is the total cost.

- **Tiles**: **Cost**, **Tokens**, **Agent time** (minutes agents were
  working; "4.5× at once" is how many ran in parallel) and **Your time** (your
  sittings with Brain; typing straight into a Worker's terminal is not
  counted).
- **Spend by day**: drag across the chart to read a day; tap one to open it.
- **Where it went**: cost by **Projects**, **Kinds** (build, fix, review,
  research, ops, release, design, other) and **Works**. Change a Work's project
  or kind from Work › ⋯; **Let Mewla choose** hands the kind back.
- **When**: spend or agent time by weekday and hour.
- **Models**: tap one for input, output and cache tokens and the price source.

Costs are labeled:

| Kind | Meaning |
| --- | --- |
| Reported | The agent recorded an actual charge |
| Estimated | Priced from public reference prices; marked `≈` |
| Mixed | Part reported, part estimated |
| Unknown | No known price; shown as `—`, never as zero |

Estimates use the public models.dev price list, refreshed daily. Your provider
or gateway may bill differently, and Claude Code estimates are not your
subscription bill.

With Codex signed in with ChatGPT through **Official login**, Stats also shows
the plan's usage windows (such as 5 hours and 1 week) and the share left.

## Resources

A live view of the computer, refreshed every five seconds while open:

- A headline with the pressure level and which signals crossed a threshold.
- **CPU**, **Memory**, **Disk** and **Pressure** tiles. On Linux, Pressure is
  PSI; on a Mac it is the system's memory pressure (Normal, Warning, Critical).
- **Using this machine**: processes grouped by owner: Workers, orphaned
  Workers, Brain, Docker and you.

When pressure turns elevated or critical, Brain is told and decides what to do,
such as waiting before starting more Workers. Mewla never kills or throttles a
process itself.

Memory available plus free swap at or under 6 GiB (or a fifth of RAM, if less)
is critical: the next emulator or VM start will likely make the kernel kill a
process. Under twice that is elevated. A change needs 20 seconds of sustained
pressure; critical memory is told within about 5 seconds.

To change thresholds, write the values you want to
`~/.mewla/resource-telemetry.json`; it is picked up without a restart:

```json
{
  "available_memory_percent": { "elevated": 15, "critical": 7 },
  "cpu_busy_percent": { "elevated": 90, "critical": 98 },
  "disk_free_percent": { "elevated": 10, "critical": 3 },
  "headroom_gib": 6
}
```

From the computer: `mewla resources` prints one sample as JSON.
