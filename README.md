<div align="center">

  <img src=".github/hua_nobg_512.gif" alt="椛" width="220">

  <h1>ZeroBot-Plugin-QQOfficial</h1>

  <p><strong>ZBPQ</strong> —— 基于 ZeroBot-Plugin 的 QQ 官方机器人</p>

  <p>
    <a href="README.md">简体中文</a> ·
    <a href="README.en.md">English</a> ·
    <a href="README.ja.md">日本語</a>
  </p>

  <p>
    <img alt="Go" src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white">
    <img alt="License" src="https://img.shields.io/badge/license-AGPL--3.0-blue">
    <img alt="Platform" src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey">
    <img alt="QQ" src="https://img.shields.io/badge/QQ-%E5%AE%98%E6%96%B9%E6%9C%BA%E5%99%A8%E4%BA%BA-12B7F5">
  </p>

</div>

> **一句话介绍**：保留 ZeroBot-Plugin 的插件生态，同时直接接入 QQ 官方机器人 OpenAPI。
> 不需要 go-cqhttp、LLOneBot 等 OneBot 实现，填写 AppID / AppSecret 即可上线。

---

## 目录

- [功能特性](#功能特性)
- [快速开始](#快速开始)
- [配置说明](#配置说明)
- [常用命令](#常用命令)
- [QQ 开放平台设置](#qq-开放平台设置)
- [部署建议](#部署建议)
- [平台限制](#平台限制)
- [常见问题](#常见问题)
- [开发与测试](#开发与测试)
- [致谢与许可](#致谢与许可)

---

## 功能特性

### 1. QQ 官方机器人驱动

- 基于 QQ 官方 OpenAPI v2，WebSocket 长连接，自动获取/刷新 `AccessToken`、心跳与断线重连
- 支持群聊、私聊（C2C）、沙箱环境、事件订阅 `intents`、固定出口代理
- 文本、Markdown、消息按钮、图片、视频、文件、语音接收等消息能力
- Markdown 图片、消息按钮、按钮回调事件、点歌卡片自动适配
- 多图转发自动拼接成长图，减少刷屏
- 驱动层把官方事件转换成 OneBot 11 事件，**现有插件基本无需修改**

### 2. 插件系统

- 100+ 插件：AI 聊天、AI 绘图、点歌、游戏、抽卡、查询、群管、娱乐等
- 按群启用/禁用插件，互不影响
- `/服务列表` 渲染毛玻璃风格长图，支持主题、分页、分类与全局搜索
- `/插件禁用列表` 查看本群已禁用插件，`/启动插件 <编号|英文名>` 一键启用
- 插件搜索只匹配已启用插件，避免禁用插件干扰

### 3. 官方机器人特色功能

| 插件 | 说明 |
| --- | --- |
| `announce` | 跨群 Markdown 公告：预览、发布、重发、清空、群列表 |
| `imgreview` | 机器人发出的每张图片都审核，违规拦截不发送；本地 WD14 + 百度兜底，支持宽松/严格档位 |
| `joinreview` | 进群审核卡片（头像、申请标识、时间、方式），支持管理员审批或群成员投票 |
| `recall` | 管理员回复机器人消息并发送「撤回」，即可撤回该消息 |
| `aifalse` | 自检卡片、服务器状态、数据总览（全局/本群功能调用排行、收发统计）、定时订阅 |
| `ownerverify` | 控制台验证码添加超级用户，解决官方模式拿不到真实 QQ 号的问题 |
| `servicemenu` | 服务列表、用法卡片、主题切换、插件禁用列表 |

### 4. AI 能力

- **AI 聊天**：OpenAI 兼容接口，全局配置一次生效；支持 Agent 模式、上下文、触发概率
- **AI 绘图**：Stable Diffusion / Zerobot API，支持绘图、重绘、反推、模型/VAE/LoRA、预设
- **图片增强**：`/大清晰术`、高清化、局部重绘等（消耗金币，失败自动退款）
- **语音**：AI 声聊、TTS、AI 翻唱（按需启用）
- **词库**：`lexicon` 多引擎词库、`atri` 人格回复

### 5. 运营与娱乐

- 金币系统：签到、钱包、转账、等级排名；AI 图片操作消耗金币
- 点歌与音乐播放器：`music` 点歌、`splayer` 控制 SPlayer-Next 并生成歌词卡片
- 游戏娱乐：象棋、扑克、原神、抽卡、塔罗、猜歌、海龟汤等
- 实用工具：翻译、GitHub、B 站解析、RSS、以图搜番、手机性能排行、图吧助手等

> 完整插件列表与实时状态请直接在群里发送 `/服务列表`。
> 已禁用的插件发送 `/插件禁用列表` 查看。

---

## 快速开始

### 环境要求

- Windows 10/11、Linux 或 macOS
- 从源码构建需要 **Go 1.26+**
- 一个 QQ 开放平台机器人（AppID + AppSecret）
- 运行机器的**公网出口 IP** 已加入 QQ 开放平台 IP 白名单

### 方式一：下载 Release

在 GitHub Releases 下载对应平台压缩包：

| 平台 | 文件示例 |
| --- | --- |
| Windows x64 | `zbpq_<version>_windows_amd64.zip` |
| Linux x64 | `zbpq_<version>_linux_amd64.tar.gz` |
| Linux arm64 | `zbpq_<version>_linux_arm64.tar.gz` |
| macOS Intel | `zbpq_<version>_darwin_amd64.tar.gz` |
| macOS Apple Silicon | `zbpq_<version>_darwin_arm64.tar.gz` |

解压后把 `config.json` 放在可执行文件同目录，运行：

```bash
./zbpq -c config.json
```

### 方式二：从源码构建

```bash
git clone https://github.com/<your-name>/ZeroBot-Plugin-QQOfficial.git
cd ZeroBot-Plugin-QQOfficial

# Windows
go build -trimpath -ldflags "-s -w" -o zbpq.exe .

# Linux / macOS
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o zbpq .
```

Windows 也可以直接双击仓库里的 `官机启动.bat`（内部执行 `go run .`）。

### 最小配置

在项目根目录创建 `config.json`（支持 `//`、`/* */` 注释和 UTF-8 BOM）：

```jsonc
{
  "mode": "qbot",

  "zero": {
    "nickname": ["亚托莉"],
    "command_prefix": "/",
    "super_users": [],
    "mark_message": true
  },

  "official": {
    "app_id": "你的 AppID",
    "client_secret": "你的 AppSecret",
    "sandbox": false,
    "intents": 33554432,
    "superuser_openids": [],
    "proxy": ""
  },

  "ws": [],
  "wss": null
}
```

启动：

```bash
./zbpq -c config.json
```

未指定 `-c` 时会自动读取当前目录的 `config.json`。启动成功后日志类似：

```text
[main] 从 config.json 读取配置文件, 运行模式: qbot(QQ官方机器人)
[official] 已获取 AppAccessToken, 有效期 7200 秒
[official] QQ 官方机器人已连接, bot openid=xxxx
```

> `AppSecret` 属于敏感信息，请勿提交到公开仓库。仓库内 `config.json` 默认留空。

---

## 配置说明

### 顶层字段

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `mode` | `qq` | `qbot` = QQ 官方机器人；`qq` = 个人 QQ / OneBot |
| `zero` | - | ZeroBot 通用配置：昵称、命令前缀、超级用户等 |
| `official` | - | QQ 官方机器人配置 |
| `ws` / `wss` | - | 仅 `qq` 模式使用 |

> 旧值 `personal` / `official` 仍然兼容，会自动转换为 `qq` / `qbot`。

### official 字段

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `app_id` | 空 | 机器人 AppID，`qbot` 模式必填 |
| `client_secret` | 空 | 机器人 AppSecret，与 `app_token` 二选一 |
| `app_token` | 空 | 预生成的 access_token，一般留空 |
| `sandbox` | `false` | 使用沙箱 API |
| `intents` | `33554432` | 事件订阅；需要按钮回调时改为 `100663296` |
| `self_id` | `0` | 覆盖机器人 self_id，一般留空 |
| `nickname` | `[]` | 追加机器人昵称，便于唤醒词/聊天插件 |
| `superuser_openids` | `[]` | 超级用户 openid 列表（推荐） |
| `user_map` | `{}` | 用户 openid → 真实 QQ 号 |
| `group_map` | `{}` | 群 group_openid → 真实群号 |
| `proxy` | 空 | 出口代理，支持 `http://`、`https://`、`socks5://` |
| `disable_openid_log` | `false` | 关闭「未绑定 openid」日志 |
| `reconnect_ms` | `3000` | 断线重连间隔（毫秒） |
| `all_messages_to_me` | `false` | 全量消息模式下，是否把所有群消息都视为 @机器人 |

### 超级用户

QQ 官方机器人不提供真实 QQ 号。推荐两种方式：

1. 把管理员 openid 填入 `official.superuser_openids`；
2. 或使用 `ownerverify` 插件：群里 `@机器人 申请主人`，验证码只输出到控制台，再发送 `验证主人 <验证码>`。

`superuser_openids` 会与 `zero.super_users` 自动合并去重。

### openid 映射

未绑定时所有持久化数据使用合成 ID（大于 `0x100000000`），功能正常。
需要真实群号/QQ 号的功能（按群数据、管理 API 等）可配置：

```jsonc
"official": {
  "user_map":  { "member_openid_xxx": 2062271425 },
  "group_map": { "group_openid_xxx": 123456789 }
}
```

修改后重启，并让机器人重新收到一次消息。

---

## 常用命令

> 群聊默认只有 @机器人 的消息会推送；开启「允许获取群内全部消息」后可按需调整
> `official.all_messages_to_me`。命令前缀默认 `/`。

### 菜单与插件

| 命令 | 说明 |
| --- | --- |
| `服务列表` | 渲染已启用插件长图 |
| `服务列表 <页码>` | 翻页 |
| `服务列表 搜索 <关键词>` | 只在已启用插件中搜索 |
| `插件禁用列表 [页码]` | 查看本群已禁用插件（卡片带编号） |
| `启动插件 <编号\|英文名>` | 在当前群启用插件（管理员） |
| `用法 <英文名>` | 查看插件详细用法 |
| `主题列表` / `主题 <名称>` | 切换卡片主题 |
| `切换用法横屏` / `切换用法竖屏` | 切换用法卡片方向 |

### 官方机器人功能

| 命令 | 说明 |
| --- | --- |
| `公告` | 查看当前公告 |
| `公告 预览 <Markdown>` | 预览公告 |
| `公告 发布 <Markdown>` | 发布并推送到所有记录过的群（超级用户） |
| `公告 重发` / `公告 清空` / `公告 群列表` | 重发 / 清空 / 查看群数量 |
| `图片审核` | 查看审核状态 |
| `图片审核 开启` / `图片审核 关闭` | 开关出站图片审核（管理员） |
| `图片审核 档位 宽松\|严格` | 宽松只拦 explicit；严格拦 questionable + explicit |
| `图片审核 本地 [地址] [Token]` | 配置本地 WD14 审核服务（超级用户） |
| `图片审核 配置 <APIKey> <SecretKey>` | 配置百度兜底审核（超级用户） |
| `进群审核` | 查看本群审核状态 |
| `进群审核 开启` / `进群审核 关闭` | 开关进群审核（管理员） |
| `进群审核 模式 投票\|管理员` | 切换审批模式（管理员） |
| `进群审核 票数 <N>` | 设置投票通过所需净支持票数 |
| 回复机器人消息并发送 `撤回` | 撤回机器人最近一条消息（管理员） |
| `自检` / `检查身体` / `系统状态` | 生成自检卡片 |
| `数据总览` / `数据排行` / `数据响应` `[日\|周\|月]` | 数据统计 |
| `申请主人` / `验证主人 <验证码>` / `取消主人申请` | 控制台验证码添加主人 |

### 金币与娱乐

| 命令 | 说明 |
| --- | --- |
| `签到` | 每日签到获得金币 |
| `查看等级排名` | 签到等级排行 |
| `查看钱包排名` | 金币排行 |
| `钱包转账 <@用户> <数量>` | 转账 |
| `绘图 <提示词>` | AI 绘图（消耗金币） |
| `重绘 <提示词>`（回复图片） | 图生图 |
| `鉴赏`（回复图片） | 反推提示词 |
| `/大清晰术`（回复图片） | 图片高清化（消耗金币） |
| `音乐播放` / `音乐暂停` / `音乐状态` / `音乐歌词` | SPlayer-Next 控制 |

> 更多命令请发送 `用法 <插件英文名>`，例如 `用法 aipainting`。

---

## QQ 开放平台设置

1. 打开 [QQ 开放平台](https://q.qq.com/)，创建机器人，获取 `AppID` 与 `AppSecret`。
2. 在「开发设置」中开通群聊 / 私聊（C2C）消息能力。
3. 把机器人添加到测试群，或按平台流程发布上线。
4. 在「开发设置 → IP 白名单」加入运行机器的**公网出口 IP**。
5. 需要按钮回调时，把 `official.intents` 改为 `100663296`（群/私聊事件 + 互动事件）。
6. 修改 `config.json` 后重启机器人。

> 平台要求出口 IP 稳定。家宽 IP 变化时可使用固定出口代理（见下文），
> 或运行 `tools/ipwatch` 在 IP 变化时提醒。

---

## 部署建议

### Windows

- 直接运行 `zbpq.exe -c config.json`
- 开机自启：把快捷方式放入 `shell:startup`，或创建计划任务
- 源码运行可双击 `官机启动.bat`

### Linux（systemd 示例）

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

### 固定出口 IP / 代理

```jsonc
"official": {
  "proxy": "socks5://127.0.0.1:1080"
}
```

代理会用于获取 token、调用 OpenAPI、连接 WebSocket 和上传媒体。
把代理服务器的公网 IP 加入平台白名单即可长期稳定运行。

### 数据目录

- `data/`：插件数据库、配置、缓存、日志
- `data/Font/`、`data/aifalse/` 等资源首次运行会自动下载（需要联网）
- 备份时建议整体备份 `data/` 与 `config.json`

---

## 平台限制

- 默认只有 **@机器人** 的群消息会推送；可在平台后台开启「允许获取群内全部消息」
- 官方 API 不提供真实 QQ 号、群号、头像、昵称、年龄、群名片
- 不支持踢人、禁言、设置名片、群公告、加群/退群、好友申请等群管理动作
- 不支持主动拉群/加好友、@全体成员
- 合并转发会被拍平成文本/长图
- 主动消息有频率与额度限制，定时推送请控制频率
- 语音只能接收，不能发送
- 群列表、成员列表是「见过谁记谁」的近似结果，`group_map` / `user_map` 除外

> 这是平台限制，不是驱动或插件 bug。驱动已尽量把官方事件转换为 OneBot 11，
> 让现有插件无需修改即可运行。

---

## 常见问题

**Q：官方模式收不到群消息？**
A：确认机器人已在群里、平台已开通群消息能力；默认只有 @机器人 的消息会推送。
需要读取全部群消息时，在平台后台开启对应权限并重启。

**Q：管理员命令没反应？**
A：官方模式下请把管理员 openid 填入 `official.superuser_openids`，
或使用 `ownerverify` 插件通过控制台验证码添加主人。

**Q：启动提示 IP 不在白名单？**
A：把运行机器的公网出口 IP 加入 QQ 开放平台 IP 白名单；
经常变化时使用固定出口代理。

**Q：AI 聊天没有回复？**
A：检查本群是否 `/启用 aichat`、触发概率是否大于 0、接口地址与密钥是否配置正确。
接口地址必须是完整的 `.../v1/chat/completions`。

**Q：图片审核把正常图片拦了？**
A：二次元图片可能被 WD14 判为 `questionable`，发送 `图片审核 档位 宽松` 只拦 `explicit`。

**Q：能和个人 QQ（OneBot）模式共存吗？**
A：可以。把 `mode` 改为 `qq` 并配置 `ws` / `wss` 即可切回个人 QQ 模式。

---

## 开发与测试

```bash
# 驱动与配置测试
go test ./driver/official/ ./driver/selector/ -v

# 出口 IP 监测工具
go test ./tools/ipwatch/ -v

# 本地 mock 端到端验证
go run ./tools/officialmock
# 另一个终端
go run . -c config.official.mock.json
```

发布新版本：

```bash
git tag v1.0.0
git push origin v1.0.0
```

推送 `v*` 标签后，GitHub Actions 会通过 GoReleaser 自动构建
Windows / Linux / macOS 各平台版本并上传到 Releases。

---

## 致谢与许可

- 上游项目：[FloatTech/ZeroBot-Plugin](https://github.com/FloatTech/ZeroBot-Plugin)
- 机器人框架：[wdvxdr1123/ZeroBot](https://github.com/wdvxdr1123/ZeroBot)
- 本项目基于上游插件生态，针对 QQ 官方机器人做了驱动与功能适配
- 本项目与腾讯公司无隶属或官方关联

本项目使用 [AGPL-3.0](LICENSE) 许可证。使用或分发时请遵守许可证条款。
