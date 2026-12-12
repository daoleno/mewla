# Mewla documentation

Find the page for what you want to do. New here? Start with [Get started](get-started.md).

## Get it running

- [Get started](get-started.md): install, pair, first goal.
- [Mewla for Mac](mac-app.md): the Mac app.
- [Install and update](install-daemon.md): other installs, updates, start at login, uninstall.
- [Connect and pair](connect-and-pair.md): addresses, more devices, revoking.

## Use it

- [Sessions](sessions.md): start and drive agents.
- [Claude Code and Codex on your phone](claude-code-codex-on-phone.md): start, follow and answer them.
- [Claude Code with an API key or gateway](claude-code-api-key-remote.md): when Remote Control will not take your key.
- [Codex on Linux from your phone](codex-remote-linux.md): a headless server, no desktop app.
- [Claude Code 中转/国产 plan 手机远程](zh-claude-code-gateway-phone.md): 中文。
- [Brain and Work](brain-and-work.md): hand Brain a goal.
- [Notifications](notifications.md): when Mewla interrupts you.
- [Calendar](calendar.md): reminders and scheduled Work.
- [Extensions](extensions.md): connect Linear, Notion, GitHub and more.
- [Screen](screen.md): see and control a computer's screen.
- [Phone use](phone.md): agents on your phone.
- [Agents in your browser](your-browser.md): agents in your own Chrome.
- [Your other computers](computers.md): Workers on your other machines.
- [Agents outside Mewla](outside-agents.md): hand work to Brain from a terminal agent.
- [Watch](watch.md): problems in your projects that need you.
- [Repo map](repo-map.md): one page that explains a repository.

## Configure it

- [Agents and models](executors.md): agents, models, keys, permissions.
- [Usage and resources](usage-and-resources.md): cost and machine load.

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

`scripts/site-docs/build.py` builds the docs site from the pages above;
`scripts/site-docs/nav.json` lists them.
<!-- /repo-only -->
