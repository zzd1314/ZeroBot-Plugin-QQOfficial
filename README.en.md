<div align="center">

  <img src=".github/hua_nobg_512.gif" alt="椛" width="220">

  <h1>ZeroBot-Plugin-QQOfficial</h1>

  <p><strong>ZBPQ</strong> — a QQ Official Bot built on ZeroBot-Plugin</p>

  <p>
    <a href="README.md">简体中文</a> ·
    <a href="README.en.md">English</a> ·
    <a href="README.ja.md">日本語</a>
  </p>

  <p>
    <img alt="Go" src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white">
    <img alt="License" src="https://img.shields.io/badge/license-AGPL--3.0-blue">
    <img alt="Platform" src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey">
    <img alt="QQ" src="https://img.shields.io/badge/QQ-Official%20Bot-12B7F5">
  </p>

</div>

> **In one sentence**: keep the ZeroBot-Plugin ecosystem while connecting directly to the
> QQ Official Bot OpenAPI. No go-cqhttp / LLOneBot required — just fill in AppID / AppSecret.

---

## Contents

- [Features](#features)
- [Quick Start](#quick-start)
- [Configuration](#configuration)
- [Commands](#commands)
- [QQ Open Platform Setup](#qq-open-platform-setup)
- [Deployment](#deployment)
- [Platform Limits](#platform-limits)
- [FAQ](#faq)
- [Development](#development)
- [Credits & License](#credits--license)

---

## Features

### 1. QQ Official Bot Driver

- QQ OpenAPI v2 over WebSocket with automatic token refresh, heartbeat and reconnect
- Group chat, private chat (C2C), sandbox mode, event intents and fixed egress proxy
- Text, Markdown, keyboard buttons, images, videos, files and voice receive
- Markdown images, message buttons, button callbacks and music cards
- Multi-image forwarding is merged into one long image to avoid spam
- Official events are converted to OneBot 11 events, so most existing plugins work unchanged

### 2. Plugin System

- 100+ plugins: AI chat, AI painting, music, games, gacha, queries, group tools and more
- Enable/disable plugins per group
- `/服务列表` renders a frosted-glass style plugin list with themes, pages, categories and search
- `/插件禁用列表` shows disabled plugins; `/启动插件 <number|name>` enables one for the group
- Search only matches enabled plugins, so disabled plugins never get in the way

### 3. Official-Bot Features

| Plugin | Description |
| --- | --- |
| `announce` | Cross-group Markdown announcements: preview, publish, resend, clear, group list |
| `imgreview` | Every image sent by the bot is checked; blocked images are not sent. Local WD14 + Baidu fallback, loose/strict levels |
| `joinreview` | Join-request card (avatar, request flag, time, method), admin approval or member voting |
| `recall` | An admin replies to a bot message with「撤回」to recall it |
| `aifalse` | Self-check card, server status, data overview, scheduled subscription |
| `ownerverify` | Add superusers via a console verification code (official IDs are not real QQ numbers) |
| `servicemenu` | Plugin list, usage cards, themes and disabled-plugin list |

### 4. AI

- **AI chat**: OpenAI-compatible API, global configuration, agent mode, context and trigger probability
- **AI painting**: Stable Diffusion / Zerobot API, img2img, interrogate, models / VAE / LoRA / presets
- **Image enhancement**: `/大清晰术`, upscale and redraw (consumes coins, auto-refund on failure)
- **Voice**: AI voice chat, TTS and AI cover (enable as needed)
- **Lexicon**: `lexicon` multi-engine replies and `atri` persona replies

### 5. Operations & Fun

- Coin system: sign-in, wallet, transfer, level ranking; AI image operations consume coins
- Music: `music` song requests and `splayer` control for SPlayer-Next with lyric cards
- Games: chess, poker, Genshin, gacha, tarot, guess-the-song and more
- Utilities: translation, GitHub, Bilibili parsing, RSS, image search, phone benchmarks, etc.

> Send `/服务列表` in a group to see the live plugin list.
> Send `/插件禁用列表` to see disabled plugins.

---

## Quick Start

### Requirements

- Windows 10/11, Linux or macOS
- **Go 1.26+** when building from source
- A QQ Open Platform bot (AppID + AppSecret)
- The machine's **public egress IP** added to the QQ Open Platform IP allowlist

### Option 1: Download a Release

Download the archive for your platform from GitHub Releases:

| Platform | Example file |
| --- | --- |
| Windows x64 | `zbpq_<version>_windows_amd64.zip` |
| Linux x64 | `zbpq_<version>_linux_amd64.tar.gz` |
| Linux arm64 | `zbpq_<version>_linux_arm64.tar.gz` |
| macOS Intel | `zbpq_<version>_darwin_amd64.tar.gz` |
| macOS Apple Silicon | `zbpq_<version>_darwin_arm64.tar.gz` |

Put `config.json` next to the executable and run:

```bash
./zbpq -c config.json
```

### Option 2: Build from Source

```bash
git clone https://github.com/<your-name>/ZeroBot-Plugin-QQOfficial.git
cd ZeroBot-Plugin-QQOfficial

# Windows
go build -trimpath -ldflags "-s -w" -o zbpq.exe .

# Linux / macOS
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o zbpq .
```

### Minimal Configuration

Create `config.json` in the working directory (comments and a UTF-8 BOM are supported):

```jsonc
{
  "mode": "qbot",

  "zero": {
    "nickname": ["Atri"],
    "command_prefix": "/",
    "super_users": [],
    "mark_message": true
  },

  "official": {
    "app_id": "YOUR_APP_ID",
    "client_secret": "YOUR_APP_SECRET",
    "sandbox": false,
    "intents": 33554432,
    "superuser_openids": [],
    "proxy": ""
  },

  "ws": [],
  "wss": null
}
```

```bash
./zbpq -c config.json
```

If `-c` is omitted, `config.json` in the current directory is loaded automatically.

> `AppSecret` is sensitive. Never commit it to a public repository.
> The `config.json` in this repository intentionally contains placeholders.

---

## Configuration

### Top-level fields

| Field | Default | Description |
| --- | --- | --- |
| `mode` | `qq` | `qbot` = QQ Official Bot; `qq` = personal QQ / OneBot |
| `zero` | - | Nickname, command prefix, superusers, etc. |
| `official` | - | QQ Official Bot settings |
| `ws` / `wss` | - | Used only in `qq` mode |

> Legacy values `personal` / `official` are normalized to `qq` / `qbot`.

### official fields

| Field | Default | Description |
| --- | --- | --- |
| `app_id` | empty | Bot AppID, required in `qbot` mode |
| `client_secret` | empty | Bot AppSecret (or use `app_token`) |
| `app_token` | empty | Pre-generated access token, usually empty |
| `sandbox` | `false` | Use the sandbox API |
| `intents` | `33554432` | Event intents; use `100663296` when button callbacks are needed |
| `self_id` | `0` | Override bot self_id, usually empty |
| `nickname` | `[]` | Extra bot nicknames |
| `superuser_openids` | `[]` | Superuser openids (recommended) |
| `user_map` | `{}` | user openid → real QQ number |
| `group_map` | `{}` | group_openid → real group number |
| `proxy` | empty | Egress proxy: `http://`, `https://` or `socks5://` |
| `disable_openid_log` | `false` | Disable "unbound openid" logs |
| `reconnect_ms` | `3000` | Reconnect interval in milliseconds |
| `all_messages_to_me` | `false` | Treat all group messages as @bot in full-message mode |

### Superusers

QQ Official Bots do not expose real QQ numbers. Two options:

1. Add admin openids to `official.superuser_openids`.
2. Use the `ownerverify` plugin: send `@bot 申请主人` in a group; the code is printed only to
   the console; then send `验证主人 <code>`.

### openid mapping

Without mapping, persistent data uses synthetic IDs (larger than `0x100000000`), which is fine.
To use real group/QQ numbers for plugins and admin APIs:

```jsonc
"official": {
  "user_map":  { "member_openid_xxx": 2062271425 },
  "group_map": { "group_openid_xxx": 123456789 }
}
```

Restart and let the bot receive a message again after changing the mapping.

---

## Commands

> By default only messages that @ the bot are delivered in groups.
> The default command prefix is `/`.

### Menu & plugins

| Command | Description |
| --- | --- |
| `服务列表` | Render the enabled plugin list |
| `服务列表 <page>` | Page navigation |
| `服务列表 搜索 <keyword>` | Search enabled plugins only |
| `插件禁用列表 [page]` | Show disabled plugins for this group (numbered cards) |
| `启动插件 <number\|name>` | Enable a plugin for this group (admin) |
| `用法 <name>` | Show detailed plugin usage |
| `主题列表` / `主题 <name>` | Switch card theme |
| `切换用法横屏` / `切换用法竖屏` | Usage card orientation |

### Official-bot commands

| Command | Description |
| --- | --- |
| `公告` | Show the current announcement |
| `公告 预览 <Markdown>` | Preview |
| `公告 发布 <Markdown>` | Publish to all recorded groups (superuser) |
| `公告 重发` / `公告 清空` / `公告 群列表` | Resend / clear / group count |
| `图片审核` | Show moderation status |
| `图片审核 开启` / `图片审核 关闭` | Toggle outbound image moderation (admin) |
| `图片审核 档位 宽松\|严格` | Loose: explicit only; strict: questionable + explicit |
| `图片审核 本地 [url] [token]` | Configure local WD14 moderation (superuser) |
| `图片审核 配置 <key> <secret>` | Configure Baidu fallback (superuser) |
| `进群审核` | Show join-review status |
| `进群审核 开启` / `进群审核 关闭` | Toggle join review (admin) |
| `进群审核 模式 投票\|管理员` | Switch approval mode (admin) |
| `进群审核 票数 <N>` | Set the net vote threshold |
| Reply to a bot message with `撤回` | Recall the latest bot message (admin) |
| `自检` / `检查身体` / `系统状态` | Self-check card |
| `数据总览` / `数据排行` / `数据响应` `[日\|周\|月]` | Statistics |
| `申请主人` / `验证主人 <code>` / `取消主人申请` | Console-code superuser setup |

### Coins & entertainment

| Command | Description |
| --- | --- |
| `签到` | Daily sign-in coins |
| `查看等级排名` | Sign-in level ranking |
| `查看钱包排名` | Wallet ranking |
| `钱包转账 <@user> <amount>` | Transfer coins |
| `绘图 <prompt>` | AI painting (consumes coins) |
| `重绘 <prompt>` (reply to an image) | Image-to-image |
| `鉴赏` (reply to an image) | Interrogate prompt |
| `/大清晰术` (reply to an image) | Upscale (consumes coins) |
| `音乐播放` / `音乐暂停` / `音乐状态` / `音乐歌词` | SPlayer-Next control |

> Use `用法 <plugin-name>` for more commands, e.g. `用法 aipainting`.

---

## QQ Open Platform Setup

1. Open [QQ Open Platform](https://q.qq.com/), create a bot and get `AppID` / `AppSecret`.
2. Enable group and private (C2C) message capabilities in the developer settings.
3. Add the bot to a test group, or publish it following the platform flow.
4. Add the machine's **public egress IP** to the IP allowlist.
5. For button callbacks, set `official.intents` to `100663296`.
6. Restart the bot after changing `config.json`.

> A stable egress IP is recommended. Use a fixed proxy or run `tools/ipwatch`
> to get notified when the IP changes.

---

## Deployment

### Windows

- Run `zbpq.exe -c config.json`
- Auto-start: put a shortcut in `shell:startup`, or create a scheduled task
- From source, double-click `官机启动.bat`

### Linux (systemd)

```ini
[Unit]
Description=ZBPQ QQ Official Bot
After=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/zbpq
ExecStart=/opt/zbpq/zbpq -c /opt/zbpq/config.json
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now zbpq
```

### Fixed egress IP / proxy

```jsonc
"official": {
  "proxy": "socks5://127.0.0.1:1080"
}
```

The proxy is used for tokens, OpenAPI calls, WebSocket and media uploads.
Add the proxy's public IP to the platform allowlist.

### Data directory

- `data/`: plugin databases, configs, caches and logs
- `data/Font/`, `data/aifalse/` etc. are downloaded on first use (network required)
- Back up `data/` and `config.json` together

---

## Platform Limits

- By default, only messages that **@ the bot** are delivered; enable "receive all group messages" in the platform to change this
- Official APIs do not expose real QQ numbers, group numbers, avatars, nicknames, age or group cards
- Group management actions such as kick, mute, rename, announcements, join/leave and friend requests are not supported
- No inviting bots to groups, adding friends, or @all
- Forwarded messages are flattened into text/long images
- Active messages are rate/quotas limited; keep scheduled pushes modest
- Voice can be received but not sent
- Group/member lists are approximations based on what the bot has seen (except `group_map` / `user_map`)

> These are platform limitations. The driver converts official events to OneBot 11
> so existing plugins mostly work unchanged.

---

## FAQ

**Q: No group messages in official mode?**
A: Make sure the bot is in the group and group messaging is enabled. By default only @bot
messages are delivered; enable full-message mode in the platform if needed.

**Q: Admin commands do nothing?**
A: Add admin openids to `official.superuser_openids`, or use `ownerverify`.

**Q: "IP not in allowlist" on startup?**
A: Add the public egress IP to the QQ Open Platform allowlist. Use a fixed egress proxy
if your home IP keeps changing.

**Q: AI chat does not reply?**
A: Check that `aichat` is enabled for the group, trigger probability is non-zero, and the
API endpoint/key are correct. The endpoint must be a full `.../v1/chat/completions` URL.

**Q: Normal images are blocked by moderation?**
A: Anime-style images may be classified as `questionable`. Send `图片审核 档位 宽松`
to block only `explicit`.

**Q: Can it coexist with personal QQ (OneBot)?**
A: Yes. Set `mode` to `qq` and configure `ws` / `wss`.

---

## Development

```bash
# Driver and configuration tests
go test ./driver/official/ ./driver/selector/ -v

# Egress IP watcher
go test ./tools/ipwatch/ -v

# Local mock end-to-end test
go run ./tools/officialmock
# in another terminal
go run . -c config.official.mock.json
```

Release:

```bash
git tag v1.0.0
git push origin v1.0.0
```

Pushing a `v*` tag triggers GitHub Actions / GoReleaser to build Windows, Linux and macOS
artifacts and upload them to Releases.

---

## Credits & License

- Upstream: [FloatTech/ZeroBot-Plugin](https://github.com/FloatTech/ZeroBot-Plugin)
- Framework: [wdvxdr1123/ZeroBot](https://github.com/wdvxdr1123/ZeroBot)
- This project adapts the upstream plugin ecosystem for QQ Official Bots
- Not affiliated with Tencent

Licensed under [AGPL-3.0](LICENSE).
