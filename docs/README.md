# Mewla documentation

Mewla is a phone app and a small daemon on your own computer: you tell Brain
the goal, it leads your coding agents there as Sessions you can read as chat
or drive as a terminal, and it calls you only when something needs you.

New here? [Get started](get-started.md) is one path from install to your first goal.

## Get it running

- [Get started](get-started.md): install, pair, first Session, first goal.
- [Mewla for Mac](mac-app.md): the signed app for Apple Silicon Macs: download, what runs, updates, permissions.
- [Install and update](install-daemon.md): Linux, macOS and Windows, manual download, starting at login, updates, the app builds, uninstalling.
- [Connect and pair](connect-and-pair.md): same Wi-Fi, Tailscale or an HTTPS tunnel; more devices and browsers.

## Use it

- [Sessions](sessions.md): start agents and shells, Chat, Terminal, Git, and the ports they open.
- [Brain and Work](brain-and-work.md): hand Brain a goal, follow the Work, answer when it asks.
- [Notifications](notifications.md): when Mewla interrupts you.
- [Calendar](calendar.md): reminders and scheduled actions that run as Work.
- [Extensions](extensions.md): let Brain read Linear, Notion, GitHub and more, and change them with your consent.
- [Screen](screen.md): see and control your computer's screen from the phone.
- [Phone use](phone.md): agents use your Android phone on a hidden screen, or your iPhone through your Mac (Labs), with you in charge.
- [Agents in your browser](your-browser.md): agents use your own Chrome and its logins, in a tab group of their own.
- [Your other computers](computers.md): Brain runs Workers, reads files and runs commands on your Mac, Mac mini or another computer running Mewla.
- [Agents outside Mewla](outside-agents.md): let Claude Code or Codex in a terminal hand work to Brain over MCP.
- [Watch](watch.md): Mewla looks over your projects and tells you which problems need you.
- [Repo map](repo-map.md): one page that explains any repository: architecture, key flows, where to start.

## Configure it

- [Agents and models](executors.md): which agent CLIs run, how much they may do unasked, model keys and Skills.
- [Usage and resources](usage-and-resources.md): what agents cost, and what they use on the computer.

## Look something up

- [Commands](cli.md): the `mewla` CLI.
- [Security and privacy](security-and-privacy.md): what is trusted, exposed and stored.
- [Troubleshooting](troubleshooting.md): symptom, then fix.
- [Releases](releases/README.md): release notes and known issues.

<!-- repo-only -->
## For contributors

These files stay in the repository and are not published on the docs site.

- [Contributing](../CONTRIBUTING.md) and [internal engineering notes](internal/README.md)
- [Architecture](architecture.md)
- [Work lifecycle](work-lifecycle.md) and [behavior testing](behavior-testing.md)
- [Resource telemetry contract](resource-telemetry.md)
- [CI release pipeline](ci-release.md) and [iOS CI and TestFlight](ios-ci-release.md)
- [Known release blockers](release-blockers.md)
- [Third-party assets and licenses](third-party-assets.md)

The public docs site is generated from the pages above by
`scripts/site-docs/build.py`; its page list is `scripts/site-docs/nav.json`.
The pictures in `docs/assets/` are screenshots of the homepage's app screens.
<!-- /repo-only -->
