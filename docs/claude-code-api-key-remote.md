# Claude Code from your phone with an API key or gateway

Claude Code's own Remote Control needs a claude.ai subscription sign-in. Its
[requirements](https://code.claude.com/docs/en/remote-control#requirements)
say "API keys are not supported", and it is not available on Amazon Bedrock,
Google Cloud's Agent Platform or Microsoft Foundry, or when
`ANTHROPIC_BASE_URL` points at an LLM gateway or proxy.

Mewla takes a different path: it runs Claude Code in a real terminal on your
own computer, and the phone app talks to Mewla on that computer, not to
claude.ai. So Claude Code can run on whatever you give it: an Anthropic API
key, your own gateway, a vendor key, OpenRouter or a local model.

## What you need

- A computer that stays on: an Apple Silicon Mac, Linux, WSL2 or Windows x64
  (beta), with Claude Code installed.
- An API key or a gateway address with its key.
- An iPhone or an arm64 Android phone.

## 1. Install Mewla and pair your phone

```sh
curl -fsSL https://mewla.ai/install.sh | sh
mewla
```

On a Mac you can use the [Mac app](mac-app.md) instead; on Windows, the
PowerShell installer in [Get started](get-started.md). `mewla` asks how your
phone reaches the computer, then shows a QR code. Install the app (iPhone from
the [App Store](https://apps.apple.com/app/mewla/id6846463285) (not in your
country's store? [TestFlight](https://testflight.apple.com/join/mG4MkEp3)),
Android on the Google Play beta), scan the code and tap **Pair and grant
access**. The whole path is in [Get started](get-started.md).

## 2. Give Claude Code your key or gateway

In the app, tap the cat, then **Settings › Model Providers**.

1. Under **Providers**, tap **Add Provider** and pick one:

   | Pick | You enter |
   | --- | --- |
   | Anthropic | Your Anthropic API key |
   | DeepSeek, Kimi, GLM (Z.ai) or MiniMax, global or regional | That vendor's key |
   | OpenRouter, OpenAI | That key |
   | Custom Gateway | The gateway's endpoint root (with any proxy path, optionally ending in `/v1`) and its key |
   | Ollama, LM Studio, Local server | Nothing; Mewla lists servers already running on the computer |

2. Tap the new connection and run its connection test.
3. Under **Agents**, tap **Claude Code** and choose that connection.

A gateway may speak Anthropic Messages, OpenAI Chat Completions or OpenAI
Responses; Mewla translates. If Claude Code asks for a Claude model the
connection does not serve, a model it does serve answers. Keys are never shown
again after you save them.

## 3. Start Claude Code from the phone

Tap the state control next to **Brain**, then **+**. Pick a repository, tap
**Claude**, say what it should do in **Task** and tap **Start**.

- **Chat** shows its messages and tool calls; **Terminal** is the live
  terminal.
- Your phone gets a push when it **needs input**, **failed** or **finished**.
- At your desk, `mewla attach` opens the same Session in your terminal.

You can also give [Brain](brain-and-work.md) a goal: it starts Claude Code or
Codex Workers on the same connection, reviews what they bring back and asks you
only when a decision is yours.

## What changes on your computer

The daemon runs a local gateway on `127.0.0.1:3425` (or the next free port)
and sets `ANTHROPIC_BASE_URL` in `~/.claude/settings.json` to it, with the
gateway's token in `ANTHROPIC_CUSTOM_HEADERS` (the gateway refuses requests
without it; Mewla makes the file readable by you only). So a
`claude` you start in a terminal or an IDE uses the same connection, and fails
while Mewla is stopped. Choosing **Official login** again, or
`mewla boot uninstall`, gives back what you had. Mewla changes the value only
while it is still the one Mewla wrote.

A Claude Session Mewla starts on an API key or gateway gets
`CLAUDE_CODE_PROMPT_CACHE_TTL=1h`; 1-hour cache writes cost more than 5-minute
ones. To choose yourself, set `"promptCacheTtl"` in a Claude Code settings file
([details](executors.md#model-providers)).

Bedrock, Agent Platform and Foundry are not Model Provider choices. A
gateway in front of them that speaks one of the three formats above works as a
Custom Gateway.

> [!WARNING]
> Every agent Mewla starts, Claude Code included, runs in
> `bypassPermissions` mode: it runs tools and commands without asking. There
> is no safe mode. Read [Permission bypass risks](executors.md#permission-bypass-risks)
> before you use it on a computer with secrets or production access.

## Related

- [Agents and models](executors.md#model-providers): every connection setting,
  Fallback and usage.
- [Codex remote control on Linux](codex-remote-linux.md)
- [Connect and pair](connect-and-pair.md): reach the computer from any network.
