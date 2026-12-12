# Claude Code 用中转或国产 plan，也能在手机上远程

Claude Code 自带的 Remote Control 只认 claude.ai 订阅登录。它的
[使用条件](https://code.claude.com/docs/en/remote-control#requirements)写明
"API keys are not supported"（不支持 API key）；用 Bedrock、Agent Platform、
Foundry，或者把 `ANTHROPIC_BASE_URL` 指向网关、代理时，也用不了。
所以走中转、用国产模型 plan 跑 Claude Code 的人，用不上官方遥控。

Mewla 走的是另一条路：Claude Code 在你自己电脑的真终端里跑，手机连的是你电脑上的
Mewla，不经过 claude.ai。Claude Code 背后接什么模型由你定：Anthropic key、中转、
DeepSeek、Kimi、智谱 GLM、MiniMax，或者本地模型都行。Codex 也一样。

## 你需要

- 一台一直开着的电脑：Apple Silicon 的 Mac、Linux、WSL2，或者 Windows x64（beta），
  装好 Claude Code。
- 中转地址和 key，或者国产模型的 key。
- 一台 iPhone，或者 arm64 的 Android 手机。

## 1. 装 Mewla，配对手机

```sh
curl -fsSL https://mewla.ai/install.sh | sh
mewla
```

Mac 也可以用 [Mac App](mac-app.md)；Windows 的装法见 [Get started](get-started.md)。
`mewla` 会问手机怎么连到这台电脑，然后显示一个二维码。

手机 App：iPhone 走 [TestFlight](https://testflight.apple.com/join/nMQheDCE)；
Android 走 [Google Play 测试版](https://mewla.ai/get/android/)，没有 Google Play 就从
[GitHub Releases](https://github.com/daoleno/mewla/releases) 下 APK。打开 App，
扫码，点 **Pair and grant access**。

## 2. 把 Claude Code 接到中转或国产模型

在 App 里点左上角的猫，进 **Settings › Model Providers**。

1. 在 **Providers** 下点 **Add Provider**，选一个：

   | 选 | 填 |
   | --- | --- |
   | Kimi (China)、GLM (China)、MiniMax (China)、DeepSeek | 对应厂商的 key |
   | Custom Gateway（中转、自建网关） | 中转给你的根地址（带上它的路径，可以以 `/v1` 结尾）和 key |
   | Anthropic、OpenRouter、OpenAI | 对应的 key |
   | Ollama、LM Studio、Local server | 不用填，Mewla 会列出这台电脑上已经在跑的模型服务 |

2. 点开新加的连接，跑一下连接测试。
3. 在 **Agents** 下点 **Claude Code**，选这个连接。

中转说的是 Anthropic Messages、OpenAI Chat Completions 还是 OpenAI Responses 都行，
Mewla 会转换。Claude Code 要的 Claude 模型如果这个连接没有，会由它有的模型来回答。
key 存好后不会再显示。

coding plan 给的是专用地址的，按 Custom Gateway 填它给的 Anthropic 地址和 key。

## 3. 在手机上开一个 Claude Code

点 **Brain** 旁边的状态按钮，再点 **+**。选一个仓库，点 **Claude**，在 **Task** 里写要它做什么，
点 **Start**。

- **Chat** 看它的消息和工具调用，**Terminal** 是实时终端。
- 它**等你输入**、**失败**或**结束**时，手机会收到推送。
- 回到电脑前，`mewla attach` 能在终端里接着看同一个 Session。

也可以直接跟 [Brain](brain-and-work.md) 说目标：它会在你电脑上开 Claude Code 或 Codex 去干，
结果回来先自己审，只有需要你拍板时才叫你。

## 手机怎么连到电脑

- **远程访问**：`mewla` 第一次运行时选 1，用 GitHub 登录，电脑会拿到一个 HTTPS 地址，
  走 Mewla Relay。Relay 只转发加密的数据，读不到内容。
- **同一个 Wi-Fi**：`mewla --lan`。明文 HTTP，只在信得过的网络里用。
- **Tailscale 或你自己的 HTTPS 隧道**：见 [Connect and pair](connect-and-pair.md)。

## 你电脑上会变的东西

Mewla 在本机起一个网关（`127.0.0.1:3425`，被占用就顺延），把
`~/.claude/settings.json` 里的 `ANTHROPIC_BASE_URL` 指向它。所以你在终端或 IDE 里自己开的
`claude` 也会走同一个连接，Mewla 没在跑的时候会失败。改回 **Official login**，或者运行
`mewla boot uninstall`，就恢复成原来的样子。

> [!WARNING]
> Mewla 启动的每个 agent 都是 `bypassPermissions` 模式，Claude Code 也一样：
> 执行工具和命令前不问你，也没有安全模式。电脑上有密钥或生产环境权限的话，先看
> [Permission bypass risks](executors.md#permission-bypass-risks)。

## 相关

- [Agents and models](executors.md#model-providers)：连接的全部设置、备用连接和用量。
- [Codex remote control on Linux](codex-remote-linux.md)
- [Security and privacy](security-and-privacy.md)：什么留在你电脑上，什么会发出去。
