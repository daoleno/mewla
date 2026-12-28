<p align="center">
  <img src="client/ios/Assets.xcassets/AppIcon.appiconset/icon.png" width="88" alt="Mewla seal-cat logo">
</p>

<h1 align="center">Mewla</h1>

<p align="center">
  <strong>Naps all day. Ships all night.</strong><br>
  A personal agent on your own computer.
</p>

<p align="center">
  <a href="https://github.com/daoleno/mewla/releases"><img alt="GitHub release" src="https://img.shields.io/github/v/release/daoleno/mewla?sort=semver&include_prereleases"></a>
  <a href="https://github.com/daoleno/mewla/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/daoleno/mewla/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue.svg"></a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mewla-brain-wide-dark.png">
    <img src="docs/assets/mewla-brain-wide-light.png" width="880" alt="Mewla on a wide screen: what is running and what needs you on the left, Brain's conversation on the right">
  </picture>
</p>

Mewla is a personal agent for daily life and work. Ask Brain from your phone: it
uses your files and apps, leads the agent CLIs you already have (Claude Code,
Codex, Grok, Pi, OpenCode, Antigravity), each in a real terminal on your own
computer, checks their work, and calls you only when it needs you. Open source,
self-hosted, in beta.

[Homepage](https://mewla.ai/) · [Docs](https://mewla.ai/docs/) · [Releases](https://github.com/daoleno/mewla/releases)

## Install

You need a computer that stays on, with an agent like Claude Code or Codex
signed in.

| Computer | Do this |
| --- | --- |
| Mac (Apple Silicon) | [Download Mewla for Mac](https://github.com/daoleno/mewla/releases/latest/download/Mewla-macos-arm64.dmg), drag it into Applications, open it |
| macOS, Linux, WSL2 | `curl -fsSL https://mewla.ai/install.sh \| sh`, then `mewla` |
| Windows x64 (beta) | `irm https://mewla.ai/install.ps1 \| iex` in PowerShell, then `mewla` |

`mewla` asks how your phone should reach this computer: pick 1 and sign in
with GitHub to reach it from anywhere. It then shows a QR code.

## Pair your phone

1. Get the app: [iPhone on the App Store](https://apps.apple.com/app/mewla/id6846463285)
   or [Android on the Google Play beta](https://mewla.ai/get/android/).
2. Open it and scan the QR code. On the Mac app, choose **Pair a phone…** from
   the cat in the menu bar; anywhere else, `mewla pair` shows a new code.
3. Tell Brain a goal.

The full path is [Get started](docs/get-started.md); other ways to connect are
in [Connect and pair](docs/connect-and-pair.md).

> [!WARNING]
> Agents Mewla launches run with your full permissions and can act without
> asking. On a machine with secrets or production access, read
> [the risks](docs/executors.md#permission-bypass-risks) first.

Mewla sends anonymous usage counts, never your prompts, replies, file names,
paths or addresses. Turn them off with `mewla telemetry off`,
`MEWLA_TELEMETRY=0`, the switch in Settings, or `--no-telemetry` on the
installer. [What is sent](docs/security-and-privacy.md#usage-counts).

## Documentation

[mewla.ai/docs](https://mewla.ai/docs/): [Sessions](docs/sessions.md),
[Brain and Work](docs/brain-and-work.md), [Screen](docs/screen.md),
[Extensions](docs/extensions.md), [Commands](docs/cli.md),
[Security and privacy](docs/security-and-privacy.md),
[Troubleshooting](docs/troubleshooting.md) and
[known issues](docs/releases/README.md#known-issues).

## Develop

The daemon is Go in `daemon/`; the app is the NSH client in `client/`. Start
with [CONTRIBUTING.md](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md). Report
vulnerabilities as described in [SECURITY.md](SECURITY.md).

## License

Apache License 2.0; see [LICENSE](LICENSE) and [NOTICE](NOTICE). The Mewla name
and seal-cat logo are covered by [TRADEMARKS.md](TRADEMARKS.md).
