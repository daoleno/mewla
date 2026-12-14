# Agents outside Mewla

Let Claude Code, Codex or another MCP client in a terminal hand work to Brain; Brain decides what to do with it.

## Connect an agent

On the computer where the agent runs, with Mewla running:

```sh
mewla agents mcp connect -for claude     # or -for codex; default -for print shows both setups
```

It prints the agent's name and a three-digit number, then waits. In the app,
open the **Needs you** row in the tray (or **Settings › Permissions › Outside agents**),
check the name and number, and tap **Approve**. From a terminal:
`mewla agents mcp approve <number>`. A request expires after five minutes.

Once approved, `-for claude` runs `claude mcp add` for you and `-for codex`
prints the lines Codex needs. `-name` labels the agent. Keep its token private.

An agent on another computer uses this computer's remote access address, https
only: `mewla agents mcp connect -url https://<your address>/mcp`.

## What the agent can do

| Tool | What it does |
| --- | --- |
| `list_work` | Open Work on this computer (`all` includes finished) |
| `get_work` | One Work: status, question, recent events |
| `ask_brain` | Hand Brain a request; returns a request id |
| `get_request` | Brain's reply and the Work it linked |
| `send_followup` | Add to or change a request |

Brain knows the request is not your own words and asks you before anything
sensitive. The agent never starts or steers a Worker. Each agent can send 30
requests and follow-ups an hour and sees only its own requests.

## Manage agents

```sh
mewla agents mcp list              # approved agents and waiting requests
mewla agents mcp revoke <agent id> # its token stops working at once
mewla agents mcp requests          # what agents handed to Brain
```

The app lists them under **Settings › Permissions › Outside agents**, with **Revoke**. Trust
details: [Security and privacy](security-and-privacy.md#agents-outside-mewla).
