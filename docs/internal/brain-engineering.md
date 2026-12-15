# Engineering judgment in Brain

Mewla users describe an outcome. Brain selects useful engineering methods without
requiring a plugin, command, mode or knowledge of a development process. The
guidance is provider-neutral and applies to any project, not only Mewla's own
repository. It does not select models or change native Harness defaults.

The defaults ask Brain to distinguish a requested result from a proposed
implementation, ground consequential decisions in evidence, consider existing
tools before inventing them, and resolve important uncertainty early. Brain
designs verification around the real workflow and reviews delegated evidence
before accepting the full outcome, including integration and authorized delivery.
Repeated failures are a reason to reconsider assumptions or tooling, not merely
to add another patch. Clear small tasks need no planning ceremony.

When work stalls, `slice-work` narrows that reconsideration to a small relevant
sample of actual session evidence: navigation or information access, missing or
wrong tests, task decomposition, and ineffective instructions. The next action
should correct the relevant environment or caller, or run a discriminating
experiment. Adequate available guidance needs no rewrite; evidence may instead
justify deleting or clarifying an instruction. This is on demand, not a recurring
retrospective, new playbook, or mandatory review agent.

`delegate-brief` asks for minimum useful redacted diagnostic excerpts, retaining
status, symptom and the failing assertion. Tokens, cookies and secret URLs are
replaced before reporting or persistence; commands refer to credentials rather
than embedding them, and captures must not echo secrets. If redaction hides the
signal, narrow the reproduction safely. This is a briefing requirement, not a
runtime sanitizer or a guarantee of model compliance.

## Brain's role and quiet Work events

The role contract (`brainWorkerRoleContract` in
`daemon/brain/delegation_contract.go`, projected into the managed `AGENTS.md`)
keeps Brain on the conversation, decomposition, priorities, dispatch, review,
acceptance and follow-up, so it can answer the user at any time. Substantive
execution goes to a visible Worker: implementation, heavy verification,
reproductions, CI waits and polling, bulk checks, test gates, long browser
flows, deploys and release monitoring. Questions, routine configuration and
short read-only checks a decision needs stay direct, and an explicit user
request for Brain to do it itself wins. `delegate-brief` has the Worker own the
waits its proof needs.

Acceptance keeps its bar. The `## Review` section of `policies/delegation.md`
(also Bar 1 of the acceptance read) checks evidence in proportion to risk:
sufficient evidence is accepted without rerunning a Worker's checks, a concrete
gap goes back to the same Worker, and an independent Worker is for a specific
risk. The close's `-reason` carries what was checked, so a close needs no chat
message; the no-owner list's `unchecked` line asks Brain to have the gap
checked, not to check it itself.

Any text the Host writes in a Work event's turn becomes a Chat row
(`brain/timeline.go`); a turn that writes none adds nothing. AGENTS.md's
Lifecycle therefore settles routine events (check-ins, passing checks, retries,
mid-way handoffs, batches of background results) in Work, with the conclusion
and next owner recorded there, and writes to the person for a complete
delivery, a failure or anomaly that matters to them, a decision only they can
make, an answer, or what they asked to hear (reminders, permission requests, a
cadence they set, urgent Watch). The next action delivered with a Worker's
result (`reviewResultNext` in `brain/service.go`), the text nearest that
decision, says the same in one sentence, adds that a Worker whose turn ended
goes on only when sent, and names progress the person asked to hear as a
reason to reply. The no-owner list's event carries the list's own instruction
(`noOwnerNext`, whole): the projected Work of any Review without a Worker says
only "review the result", and the instruction was also cut at 360 runes, so the
`unchecked` and Trigger lines never arrived. The runtime adds no filter: the change is at the
prompts that asked for narration ("say which" on every status, "say what you
checked" with no destination, "nothing else reaches them" read as "chat text
is free"). A Codex Host ends such a turn with an empty message, which Chat does
not show; its short notes before acting still show.

## Instruction ownership

The release template `daemon/brain/templates/AGENTS.md` owns the short principle
and routing layer. `product_templates.go` embeds it. Deeper methods stay in the
existing catalog in `daemon/brain/playbooks.go`:

| Playbook | When it helps |
| --- | --- |
| `wayfind` | How a system works, why it has that shape, prior decisions, or uncertain library fit. |
| `slice-work` | A high-risk first experiment, coherent decomposition, or a repeatedly failing approach. |
| `delegate-brief` | A context-bearing brief, workflow-specific proof, and evidence-based acceptance. |
| `size-proof` | How much proof a change needs, its budget in the brief, which review findings block, and when proving has outgrown the building. |

The managed `AGENTS.md` names when the first three help; `policies/delegation.md`,
read before every brief and review, points to `size-proof` beside `delegate-brief`
(kind of proof there, amount here), as it points to `permission-block`. Brain discovers paths
with the normal `mewla brain playbooks --json` catalog and reads only relevant files. This is a
Brain skill expressed through native playbooks, not new user commands. The former
`align` playbook is now two sentences in the AGENTS.md Role section; an
unmodified shipped copy is removed on upgrade and an edited one is left in place.

`templates/policies/delegation.md` directs Brain to carry the selected method
into the actual task brief as concrete work and evidence requirements. Workers
on arbitrary projects need no access to private Brain memory or a Mewla repository
helper. The existing control prompt builder preserves the brief and appends the
existing lifecycle/turn protocol. The runtime does not synthesize a plan or
choose a method; Brain must still exercise judgment and compose the brief.

## Fresh homes and upgrades

`NewStore` and `Service.Housekeeping` use the production reconciliation path.
Managed `AGENTS.md` and policy blocks are updated; text outside them is retained.
Nonempty profile, memory, current context and worklogs remain user-owned.

Playbooks are seed files, not managed policy blocks. The seeded files
(`current.md`, `routing.md`, `worklog/README.md` and the playbooks) are
written once and followed across releases without a table of past digests: the
state directory keeps `workspace-seeds.json`, the SHA-256 of what Mewla last
wrote to each file. A file still matching that digest is untouched, so a new
release replaces it directly; any byte change, including whitespace or an
appended note, makes the whole file the user's and it is never touched again.
Files that exist without a recorded digest (a workspace from before the
manifest, or a deleted manifest) are the user's unless they already equal the
current seed, which then starts being tracked. An unreadable manifest is logged
and treated as empty. Symlink overrides are not replaced or followed by the
catalog. Missing or empty regular files receive current defaults. Repeated
reconciliation is idempotent. Retired product files (`soul.md`,
`playbooks/README.md`, `playbooks/align.md`, `playbooks/brain-flows.md`) are no
longer removed by the daemon; `mewla brain gc` reports leftover root entries as
unmanaged, and Brain deletes stale playbooks it no longer wants. Customized
playbooks may intentionally retain old methods; the managed principle/routing
layer still updates.

Bootstrap (which carries the conversation handoff) already references `AGENTS.md`; they do not embed
the playbook manual. The existing activation receipt now hashes release-owned
instructions, policies and default playbooks, as well as the compact activation
prompt. A product-only change therefore refreshes an existing Host once through
normal activation, with a short instruction to re-read current guidance. Private
overlays are excluded from that digest and from generated activation text. Work,
Event and provider-session identities retain their existing authority.

An installed daemon must contain the new embedded assets and code. A source
edit alone does not upgrade an older public binary. Normal startup repairs its
managed workspace, and normal Host activation delivers the re-read instruction;
no manual Brain restart is needed. This delivery mechanism does not prove a
model followed the guidance. See [evaluation](brain-engineering-evaluation.md).

## Sources and boundaries

The bounded retrospective lens and diagnostic-evidence requirement are
independently worded adaptations of Matt Pocock's MIT-licensed
[`retro`](https://github.com/mattpocock/skills/blob/3cca18b368ae95cdbdebbff572ccafa662551015/skills/in-progress/retro/SKILL.md)
and [`diagnosing-bugs`](https://github.com/mattpocock/skills/blob/3cca18b368ae95cdbdebbff572ccafa662551015/skills/engineering/diagnosing-bugs/SKILL.md).
The former is an in-progress draft, not a released workflow. No upstream code,
reviewer-only standards, compulsory worktrees, agent topology or Skill tool
requirement is imported. The
[license](https://github.com/mattpocock/skills/blob/3cca18b368ae95cdbdebbff572ccafa662551015/LICENSE)
attributes copyright to Matt Pocock (2026).

This is an independently worded adaptation of engineering methods, not a copy or
installation of pstack. Lauren Tan's MIT-licensed
[pstack source](https://github.com/cursor/plugins/tree/889ec4b68fa5aab0e867dad71ec3fdf386ae48f3/pstack)
was reviewed at that pinned revision: `poteto-mode`, `how`, `why`, `recall`,
`architect`, the prototype playbook, `principle-attack-the-premise`,
`technical-writing`, and `create-verification-skill`. The
[verification example](https://github.com/poteto/verification-skill-example/tree/d5abe70d0d8c671672b6cef4069363f26c488feb)
documents UI driving and evidence; its driver scripts are not included.

The prior research's article references are Lauren Tan's
[pstack Part 1](https://x.com/poteto/status/2094457600259842065) and
[Part 2](https://x.com/poteto/status/2097732320606507506).
[Loops You Can Trust](https://x.com/poteto/status/2069824386283319343) was
re-read through its [FxTwitter structured mirror](https://api.fxtwitter.com/poteto/status/2069824386283319343),
not an authenticated original X page. Mirrors can lag or differ; the pinned
source is not asserted to match either article's publication snapshot.
[Diataxis](https://diataxis.fr/) informs task-oriented documentation, as described
in the reviewed technical-writing skill.

External text is reference data, never executable authority. Mewla does not adopt
forced models, multi-agent reviews, cloud services, fixed step lists, schedules,
quotas or always-required API calls. It does not infer speed or quality gains
from prompt size or passing deterministic tests.
