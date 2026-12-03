# QQ 官方机器人 / 个人 QQ 双模式说明

本项目是 ZeroBot-Plugin 的 QQ 官方机器人版本，核心是让同一份插件生态
既能像以前一样连接个人 QQ（OneBot），也能直接登录 QQ 官方机器人（QQBot OpenAPI）。

切换方式只有一个：修改 `config.json` 顶层的 `mode` 字段，然后重启机器人。

```jsonc
"mode": "qq"     // 个人 QQ（原有 OneBot ws/wss 方式）
"mode": "qbot"   // QQ 官方机器人（AppID + ClientSecret 方式）
```

> 旧值 `personal` / `official` 仍然兼容，会自动归一化为 `qq` / `qbot`。

---

## 1. 快速开始

### 1.1 编译

```powershell
cd C:\Users\Administrator\Desktop\ZeroBot-Plugin-QQOfficial
go build -o ZeroBot-Plugin-QQOfficial.exe .
```

### 1.2 个人 QQ 模式（保持原行为）

```jsonc
{
  "mode": "qq",
  "zero": { "...": "原有配置不变" },
  "ws": [{ "Url": "ws://192.168.1.244:6700", "AccessToken": "" }],
  "wss": null
}
```

`official` 段（官方机器人配置）会被完全忽略，行为和原项目一致。

### 1.3 QQ 官方机器人模式

1. 在 [QQ 开放平台](https://q.qq.com/) 创建机器人，拿到 `AppID` 与 `AppSecret`。
2. 在平台后台开启群聊 / 私聊（C2C）消息能力，并把机器人添加到测试群。
3. 修改 `config.json`：

```jsonc
{
  "mode": "qbot",
  "zero": {
    "nickname": ["亚托莉"],
    "command_prefix": "/",
    "super_users": [],
    "mark_message": true,
    "...": "其余字段保持原样"
  },
  "official": {
    "app_id": "你的 AppID",
    "client_secret": "你的 AppSecret",
    "app_token": "",
    "sandbox": false,
    "intents": 33554432,
    "self_id": 0,
    "nickname": ["亚托莉"],
    "superuser_openids": [],
    "user_map": {},
    "group_map": {},
    "token_url": "",
    "api_base": "",
    "gateway_url": "",
    "proxy": "",
    "disable_openid_log": false,
    "reconnect_ms": 3000,
    "all_messages_to_me": false
  }
}
```

4. 启动：

```powershell
.\ZeroBot-Plugin-QQOfficial.exe
```

未指定 `-c` 时会自动读取当前目录的 `config.json`。也可以显式指定：

```powershell
.\ZeroBot-Plugin-QQOfficial.exe -c config.json
```

启动成功后日志类似：

```
[main] 从 config.json 读取配置文件, 运行模式: qbot(QQ官方机器人)
[main] 已启用 QQ 官方机器人驱动, app_id: 你的AppID
[official] 已获取 AppAccessToken, 有效期 7200 秒
[official] QQ 官方机器人已连接, bot openid=xxxx, self_id=xxxx
```

> `config.json` 中的 AppSecret 属于敏感信息，请勿提交到公开仓库。仓库内默认留空。

---

## 2. 配置字段说明

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `mode` | `qq` | `qq` = 个人 QQ / OneBot；`qbot` = QQ 官方机器人（兼容旧值 `personal` / `official`） |
| `ws` / `wss` | 原配置 | 仅 `qq` 模式使用 |
| `official.app_id` | 空 | 官方机器人 AppID，`qbot` 模式必填 |
| `official.client_secret` | 空 | 官方机器人 AppSecret，与 `app_token` 二选一 |
| `official.app_token` | 空 | 预生成的 access_token，一般留空；仅调试用 |
| `official.sandbox` | `false` | `true` 时使用沙箱 API（`sandbox.api.sgroup.qq.com`） |
| `official.intents` | `33554432` | 事件订阅，默认 `1<<25`（群聊 + 私聊 C2C）；使用回调按钮时改为 `100663296`（加 `1<<26` 互动事件） |
| `official.self_id` | `0` | 可选，覆盖机器人 self_id；默认由 bot openid 生成 |
| `official.nickname` | `[]` | 追加到 ZeroBot 昵称列表，便于唤醒词/`chat` 插件使用 |
| `official.superuser_openids` | `[]` | 超级用户 openid 列表，见第 3 节 |
| `official.user_map` | `{}` | `用户 openid -> 真实 QQ 号` |
| `official.group_map` | `{}` | `群 group_openid -> 真实群号` |
| `official.token_url` | 空 | 覆盖默认取 token 地址，正常留空 |
| `official.api_base` | 空 | 覆盖 OpenAPI 根地址，正常留空 |
| `official.gateway_url` | 空 | 覆盖 WebSocket 网关地址，正常留空 |
| `official.proxy` | 空 | 可选出口代理，支持 `http://`、`https://`、`socks5://`；留空时读取 `HTTP_PROXY`/`HTTPS_PROXY` 环境变量 |
| `official.disable_openid_log` | `false` | 关闭「未绑定 openid」提示 |
| `official.reconnect_ms` | `3000` | 断线重连间隔（毫秒） |
| `official.all_messages_to_me` | `false` | 开启平台「允许获取群内全部消息」后，是否把所有群消息都当作 @机器人（`IsToMe=true`）；默认只标记真正 @机器人 的消息 |

`zero`、`force_base64_file` 等其余配置与个人 QQ 模式完全一致。

配置文件支持 JSONC 写法：以 `//` 开头的行注释、`/* ... */` 块注释以及 UTF-8 BOM 都会在读取时忽略；
字符串内的 `ws://`、`http://` 不会被当作注释。手改配置时可以直接注释掉旧配置。

---

## 3. openid 与真实 QQ 号的映射

QQ 官方机器人**不会提供真实 QQ 号**，只提供：

- 群：`group_openid`
- 群成员：`member_openid`
- 私聊用户：`user_openid`

驱动会把 openid 通过 crc64 转换成稳定的正 int64「合成 ID」（大于 `0x100000000`，
与真实 QQ 号区间区分），因此现有插件无需改代码即可运行。但以下场景需要绑定真实号码：

1. **超级用户**：`zero.super_users`、`data/superusers.txt` 里都是真实 QQ 号。
   官方模式下有两种做法：
   - 把管理员 openid 填到 `official.superuser_openids`（推荐，最简单）；
   - 或把管理员 openid 填到 `official.user_map`，映射成真实 QQ 号，原 `super_users` 即可生效。
   `superuser_openids` 会与 `zero.super_users` 自动合并去重。
2. **按群保存的插件数据 / 管理 API**：建议用 `group_map` 把 `group_openid` 映射为真实群号，
   这样 `/启停`、管理客户端、以群号为主键的插件数据与个人 QQ 模式保持一致。
3. **JM 注册 / 音乐下载等依赖真实 QQ 号或群号的功能**：需要对应的 `user_map` / `group_map`。

### 如何获取 openid

官方模式下，收到未绑定用户/群的消息时，日志会打印：

```
[official] 未绑定 openid: group_openid=xxxx, member_openid=yyyy
           -> group_id=1234567890123456789, user_id=1234567890123456789;
           可在 config.json 的 official.group_map/user_map 中填写真实号码后重启
```

把 `group_openid`、`member_openid` 抄到 `config.json` 后重启即可：

```jsonc
"official": {
  "user_map":  { "member_openid_xxxx": 2062271425 },
  "group_map": { "group_openid_xxxx": 123456789 },
  "superuser_openids": ["member_openid_xxxx"]
}
```

未绑定时也能正常收发消息，只是所有持久化数据使用合成 ID。绑定后请让机器人重新收到一次
消息，映射才会用于后续事件。

---

## 4. 官方机器人的能力与限制

### 4.1 已适配的 OneBot 动作

| 类别 | 动作 | 说明 |
| --- | --- | --- |
| 消息 | `send_group_msg` / `send_private_msg` / `send_msg` | 文本、markdown、消息按钮、音乐卡片、@、图片、视频、语音/文件（媒体走上传接口） |
| 消息 | `send_group_forward_msg` / `send_private_forward_msg` | 多图自动拼成一张长图（3 列）再发送，不刷屏；少量媒体直接发送；拼图失败时退回最多 3 个媒体 |
| 消息 | `delete_msg` | 撤回机器人发送的消息（受平台时间限制） |
| 消息 | `get_msg` | 返回驱动记录过的消息 |
| 消息 | `mark_msg_as_read` | 空操作，直接返回成功 |
| 信息 | `get_login_info` / `get_status` / `get_version_info` | 返回合成 self_id 与配置昵称；`stat.message_received` / `stat.message_sent` 由驱动实时统计（自检图的「收 N / 发 N」） |
| 群 | `get_group_info` / `get_group_list` | 只包含「收到过消息」或 `group_map` 中的群 |
| 群 | `get_group_member_info` / `get_group_member_list` | 只包含「见过」的成员 |
| 用户 | `get_friend_list` / `get_stranger_info` | 只包含「见过」或 `user_map` 中的用户 |
| 媒体 | `can_send_image` / `can_send_record` | 图片 `true`，语音 `false` |
| 媒体 | `upload_group_file` / `upload_private_file` | 以文件类型 4 上传 |
| 其他 | `get_cookies` / `get_csrf_token` / `get_credentials` | 返回空值 |
| 其他 | `get_group_at_all_remain` | `can_at_all=false` |
| 其他 | `get_online_clients` | 返回空列表 |

不支持的动作为 `failure(1404, "QQ 官方机器人不支持 API: xxx")`，不会导致机器人退出。

### 4.2 平台限制（无法通过适配层解决）

- **默认群消息只有 @机器人 时才会推送**。可在平台后台开启「允许获取群内全部消息」，
  驱动会同时处理 `GROUP_MESSAGE_CREATE`（见 4.3）。
  驱动会给确认 @机器人 的消息补一个 `at` 段，所以 `OnlyToMe`、`OnFullMatch` 等规则可正常工作。
- **拿不到真实 QQ 号、群号、头像、昵称、年龄、群名片**；成员昵称显示为 `用户xxxxxx`。
- **群管理动作不支持**：踢人、禁言、设置名片、群公告、加群/退群、好友申请等。
- **无法主动拉群/加好友**，只能由平台后台或用户操作。
- `@全体成员` 不支持。
- 合并转发只能拍平成文本。
- 群列表、成员列表是「见过谁记谁」的近似结果，进程重启后清空（`group_map`/`user_map` 中的除外）。
- 官方 API 对**主动消息**有频率/额度限制；驱动优先使用 5 分钟内的 `msg_id` 做被动回复，
  超时后才发主动消息。定时推送类插件请自行控制频率，避免触发平台限流。
- 语音只能接收（转为 `record` 段），不能发送；`/api` 对语音的发送会失败。

### 4.3 群内全部消息（不 @ 触发）

在 QQ 开放平台后台开启「允许获取群内全部消息」后，平台会改用
`GROUP_MESSAGE_CREATE` 推送群内所有消息（包括 @机器人 的消息）。驱动已同时处理
`GROUP_AT_MESSAGE_CREATE` 与 `GROUP_MESSAGE_CREATE`，并根据 `mentions`（User 数组）
或内容中的 `<@openid>` 识别 @机器人。全量模式的 `content` 会保留 @机器人 前缀，
驱动转换时会把它映射成指向 `self_id` 的 `at` 段。

- `official.all_messages_to_me` 保持默认 `false`：
  - 所有群消息都会交给插件；
  - 只有真正 @机器人 的消息才标记 `IsToMe=true`；
  - 不带前缀的普通聊天不会触发 `OnlyToMe` 指令，适合群里有其他人正常聊天的场景。
- `official.all_messages_to_me` 设为 `true`：
  - 所有群消息都标记 `IsToMe=true`，`OnlyToMe` 指令不 @ 也能触发；
  - 普通聊天也可能命中关键词/前缀类指令，建议只在小群或测试群使用。

驱动会忽略 `author.bot=true` 以及机器人自己发送的消息，避免全量模式下自我循环回复。
以机器人昵称开头的消息（如「亚托莉」「亚托莉 /服务列表」）会走 ZeroBot 原生昵称唤醒，
驱动不会补 `at` 段，确保 `chat` 等依赖昵称剥离的插件正常工作。

> 修改配置后需要重启机器人。若平台未开通「允许获取群内全部消息」，即使设置
> `all_messages_to_me=true`，平台也不会推送普通群消息。

官方字段说明见
[群消息（全量模式）](https://bot.q.qq.com/wiki/develop/api-v2/autogen/event/group_message_create.html)。

### 4.4 Markdown 消息与消息按钮

驱动会识别两个自定义消息段，插件可以直接用 `driver/official/qmsg` 构造：

```go
import "github.com/FloatTech/ZeroBot-Plugin/driver/official/qmsg"

ctx.SendChain(
    qmsg.Markdown("## 标题\n**加粗**、[链接](https://example.com)\n\n![图片](https://example.com/a.png)"),
    qmsg.Keyboard(qmsg.Row(
        qmsg.Link("打开网页", "https://example.com"),
        qmsg.Command("再来一次", "点歌晴天"),
        qmsg.Callback("回调测试", "callback-data"),
    )),
)
```

- `markdown` 段使用 `msg_type=2` 发送；官方要求**同一条消息不能再带 `content` 字段**，
  驱动已自动处理。文本段与 markdown 段混合时会合并进 markdown 正文。
- `keyboard` 段支持两种写法：
  - `qmsg.Template("模板ID")`：使用在平台申请的消息按钮模板；
  - `qmsg.Keyboard(qmsg.Row(...))`：内联自定义按钮（最多 5 行 × 5 个按钮，驱动会自动裁剪并补齐按钮 id）。
- **只有 markdown 消息支持消息按钮**。插件只发键盘段时，驱动会把同条消息的文本升级为
  markdown；文本为空时用占位内容，保证按钮能发出去。
- 按钮类型：`action.type=0` 跳转、`1` 回调、`2` 指令；`qmsg.Link` / `qmsg.Callback` /
  `qmsg.Command` 已封装常用参数，`permission.type` 默认 `2`（所有人可用）。
- 降级策略：markdown 发送失败时自动去掉键盘重试一次，仍失败则回退为纯文本；
  纯文本驱动不会报错中断。
- Markdown 图片必须是公网可访问的 **https** URL（平台会下载转存）。
- 返回的错误码含义见
  [Markdown](https://bot.q.qq.com/wiki/develop/api-v2/server-inter/message/type/markdown.html)、
  [消息按钮](https://bot.q.qq.com/wiki/develop/api-v2/server-inter/message/trans/msg-btn.html)。

#### 回调按钮需要额外开启互动事件

跳转按钮、指令按钮不需要额外配置；**回调按钮**（`action.type=1`）依赖
`INTERACTION_CREATE` 事件：

1. 在 QQ 开放平台后台为机器人开通互动事件权限；
2. 把 `config.json` 的 `official.intents` 从 `33554432` 改为 `100663296`
   （`1<<25 | 1<<26`，即群/私聊事件 + 互动事件）；
3. 重启机器人。

驱动收到 `INTERACTION_CREATE` 后会在后台调用 `PUT /interactions/{id}` 并传
`{"code":0}`，避免客户端一直显示 loading。未开启权限时该事件不会推送，回调按钮
点击后只会显示 loading，跳转/指令按钮不受影响。

### 4.5 点歌卡片适配

官方机器人不支持 OneBot 的 `music` 分享段，也没有 QQ 音乐分享卡片（悬浮播放窗）
对应的消息类型。驱动会把 `message.CustomMusic(...)` 自动转换为 markdown 卡片 +
跳转按钮，`plugin/music` 已额外提供 `qqmusic` 字段（QQ 音乐 H5 播放页），例如：

```markdown
## 🎵 晴天
**歌手**：周杰伦

![封面](https://cdn.example.com/cover.jpg)

[▶ 点击播放](https://i.y.qq.com/v8/playsong.html?songmid=xxx) · [歌曲页面](https://www.kuwo.cn/play_detail/123) · [下载 MP3](https://cdn.example.com/a.mp3)
```

并附带「▶ 点击播放」「歌曲页面」跳转按钮。

- 「点击播放」指向 `https://i.y.qq.com/v8/playsong.html?songmid=xxx`，在 QQ 内点击会直接
  开始播放，而不是下载 mp3；已安装 QQ 音乐时会提示跳转 App。
- 该播放页由 `plugin/music` 生成：`qq点歌` 直接用 songmid；其他平台会用「歌名 歌手」
  在 QQ 音乐里匹配一首（匹配失败则退回原平台页面/直链）。
- 封面只有 `https://` 开头时才会放进 markdown，避免平台拒绝 http 图片；
- 无播放页时退回 mp3 直链，此时点击仍然会下载文件；
- 若平台未开放 markdown 权限或返回 `40034124`，会自动回退成纯文本，不会没有回复；
- 个人 QQ（`mode=qq`）模式保持原有音乐卡片（悬浮窗播放）行为，不受影响。

---

## 5. 实现结构

```
driver/official/
  official.go   官方驱动：取 token、网关、WebSocket、心跳、断线重连、READY
  event.go      官方事件 -> OneBot 11 事件（GROUP_AT/GROUP_MESSAGE、at 段、附件、合成 ID、openid 映射）
  api.go        OneBot 动作 -> QQ 官方 OpenAPI（发送/撤回/查询/上传/分片/markdown/按钮/音乐卡片）
  mapper.go     openid <-> 合成 int64 ID，群成员/用户/群记录
  proxy.go      HTTP/HTTPS/SOCKS5 出口代理（固定 IP 场景）
  qmsg/         插件侧 markdown / 消息按钮构造器
  official_test.go / proxy_test.go
driver/selector/
  selector.go   加载 JSON/JSONC 配置，按 mode(qq/qbot) 组装 zero.Driver，合并超管与昵称
  selector_test.go
tools/officialmock/
  main.go       本地 mock：token + 网关 + WebSocket + OpenAPI，用于端到端验证
tools/ipwatch/
  main.go       公网出口 IPv4 监测：多端点回退、状态文件、变化提醒、可选代理/剪贴板/蜂鸣
config.official.mock.json  指向本地 mock 的官方模式配置
```

修改点仅两处：

- `main.go`：配置结构改用 `driver/selector.Config`，未指定 `-c` 时自动读取 `config.json`；
  使用兼容注释的加载器读取配置，按 `mode` 构建驱动，并打印运行模式。
- `config.json`：新增 `mode` 与 `official` 段，其余字段不变。

100+ 个插件本身**没有任何改动**。

---

## 6. 验证

### 6.1 单元测试

```powershell
go test ./driver/official/ ./driver/selector/ -v
go test ./tools/ipwatch/ -v
```

覆盖：

- 配置校验与超级用户合并；
- openid 合成 ID 的稳定性；
- 群消息事件转换（at 段、提及、图片附件、映射）；
- `config.json` 仅改 `mode` 即可在 `qq` 与 `qbot` 之间切换；
- 基于 `httptest` + WebSocket 的端到端链路：取 token → 网关 → Identify → READY →
  接收 `GROUP_AT_MESSAGE_CREATE` → 发送文本（带被动 `msg_id`/`msg_seq`）→ 图片上传 → `get_login_info`。

### 6.2 本地 mock 端到端验证

终端 1：

```powershell
go run ./tools/officialmock
```

终端 2：

```powershell
$env:DEBUG_MODE = "1"   # 仅在重定向日志时需要，正常控制台启动可省略
go run . -c config.official.mock.json
```

`tools/officialmock` 会在 `127.0.0.1:18080` 模拟：

- `POST /app/getAppAccessToken`
- `GET /gateway` 与 `ws://127.0.0.1:18080/ws`
- 伪造 `GROUP_AT_MESSAGE_CREATE`（内容 `/help`，群 `mock-group`，成员 `mock-member`）
- 接收 `/v2/groups/{group_openid}/messages` 与 `/files` 并写入 `mock_result.json`

预期结果：

- 机器人日志显示 `运行模式: qbot(QQ官方机器人)`、连接成功、`self_id` 为合成 ID；
- 收到群消息后触发 `/help`，mock 捕获到带 `msg_id=mock-msg-1`、`msg_seq=1` 的回复；
- 生成 `mock_result.json`，内容包含机器人实际发送的 `content`。

该 mock 仅用于本地验证，不连接腾讯服务器，不会消耗真实机器人额度。
验证完成后可用 `Ctrl+C` 停止两个进程；`*.log`、`mock_result.json`、mock 可执行文件已在
`.gitignore` 中忽略。

### 6.3 出口 IP 监测工具 `tools/ipwatch`

QQ 开放平台没有修改白名单的公开 API，`ipwatch` 只做「发现变化 + 提醒」：

```powershell
cd tools/ipwatch
go build -o ipwatch.exe .
.\ipwatch.exe                    # 每 5 分钟检测一次
.\ipwatch.exe -once -verbose     # 只检测一次
.\ipwatch.exe -interval 30s -proxy socks5://127.0.0.1:1080
```

首次运行会在当前目录写入 `ipwatch_state.json`；之后检测到公网 IPv4 变化时，控制台会
打印新旧 IP 和平台入口，Windows 下默认蜂鸣并把新 IP 复制到剪贴板（`-clipboard=false` 可关闭）。
退出码：检测成功为 `0`，`-once` 模式下检测失败为 `1`。

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-interval` | `5m` | 检测间隔 |
| `-once` | `false` | 只检测一次 |
| `-timeout` | `10s` | 单次请求超时 |
| `-endpoint` | 内置 4 个 | 自定义检测地址，逗号分隔 |
| `-proxy` | 空 | 出口代理，支持 `http://`、`https://`、`socks5://`、`socks5h://`；留空读取环境变量 |
| `-state` | `ipwatch_state.json` | 状态文件 |
| `-verbose` | `false` | 输出端点失败原因和 IP 来源 |
| `-clipboard` | Windows 下 `true` | IP 变化时复制新 IP |
| `-beep` | `true` | IP 变化时蜂鸣三声 |
| `-version` | - | 显示版本 |

说明：

- 默认按顺序尝试 `4.ipw.cn`、`api.ipify.org`、`ipv4.icanhazip.com`、`ifconfig.me/ip`，
  某个端点超时、返回内网地址或 IPv6 时会自动换下一个。
- 使用固定出口代理时，加上与 `config.json` 相同的 `-proxy`，这样监测到的才是
  `official.proxy` 的实际出口 IP。
- 开机自启可把快捷方式放进 `shell:startup`，或创建计划任务运行
  `ipwatch.exe -state D:\ipwatch\state.json`。
- 工具不会自动修改白名单；要彻底免维护仍需固定出口 IP。

### 6.4 控制台验证码添加主人（`plugin/ownerverify`）

QQ 官方模式的事件 `user_id` 是 openid 经 crc64 生成的合成 ID，配置里的真实 QQ 号无法匹配，
因此无法直接在 `config.json` 里填超级用户。该插件通过「群内申请 + 控制台验证码」解决：

1. 申请人在群聊 `@机器人 申请主人`（私聊直接发送「申请主人」）。
2. 机器人只在群里回复「验证码已输出到控制台」，**验证码不会出现在群聊**。
3. 服务器管理员在机器人控制台找到 `[ownerverify]` 开头的日志：

   ```text
   [ownerverify] 收到主人申请（群 123456）
   [ownerverify] 申请人：昵称（ID: 1234567890）
   [ownerverify] 验证码：483920（10m0s 内有效，仅限本次申请人）
   [ownerverify] 确认方式：让申请人在群聊或私聊发送「验证主人 483920」
   ```

4. 管理员把 6 位验证码私下发给申请人，申请人发送 `验证主人 483920`。
5. 验证成功后立即获得超级用户权限，并追加到 `data/superusers.txt`；重启时由 `main.go`
   读取并通过 `selector.MergeIDs` 恢复，**重启后仍然有效**。

限制与说明：

- 验证码 6 位数字，`crypto/rand` 生成，绑定申请人 ID，10 分钟过期；其他人拿到也无法使用。
- 同一用户 60 秒冷却；连续输错 5 次本次申请作废；全局最多 100 个待验证申请。
- 申请人可发送 `取消主人申请` 作废自己的申请。
- 验证码只写入控制台日志（logrus），群里和私聊都不会显示；`plugin/adminapi` 的
  日志流需要管理令牌才能查看，属于受控范围。
- 群聊的 `member_openid` 与私聊的 `user_openid` 是两套 ID，主人身份按会话类型分别绑定；
  如果希望私聊也拥有主人权限，请在私聊再申请一次。
- 如需移除主人，编辑 `data/superusers.txt` 删除对应行并重启机器人。

---

## 7. 常见问题

**Q：切换模式后需要改插件吗？**
A：不需要。事件与 API 都在驱动层转换为 OneBot 11，插件照常工作。

**Q：官方模式启动报 `official.app_id 不能为空`？**
A：`mode` 已切到 `qbot` 但没填 `official.app_id` / `client_secret`；也可以把
`mode` 改回 `qq`。

**Q：官方模式收不到群消息？**
A：确认机器人在群里、平台后台已开通群消息能力。默认只有 @机器人 的消息会推送；
如需读取群内全部消息，在后台开启「允许获取群内全部消息」并重启机器人（见 4.3）。
开了全量消息后，普通消息默认不会触发 `OnlyToMe` 指令，可把
`official.all_messages_to_me` 设为 `true`。

**Q：管理员命令没反应？**
A：驱动已把官方 `author.member_role`（`owner` / `admin`）映射为 OneBot 的
`sender.role`，群主和管理员可直接通过 `AdminPermission`。如果仍没反应，可把管理员 openid
填入 `official.superuser_openids`，或通过 `user_map` 映射成 `zero.super_users`
中的真实 QQ 号后重启。

**Q：管理客户端里的群号是一串很大的数字？**
A：那是合成群号。用 `group_map` 绑定真实群号即可显示为原群号。

**Q：艾特机器人后 `aichat` 没有任何回复？**
A：按顺序检查：

1. 该群已启用服务：`/启用aichat`；`设置AI聊天触发概率` 不能是 0。
2. 已配置模型接口与密钥。仓库里没有内置密钥，需要用主人账号在**私聊**中依次发送：
   - `设置AI聊天接口地址https://api.siliconflow.cn/v1/chat/completions`
   - `设置AI聊天密钥sk-xxx`
   - `设置AI聊天模型名Qwen/Qwen3-8B`

   这几条要求 `SuperUserPermission`，而官方模式下私聊用户 ID 默认是合成 ID，
   需要把私聊 openid 填入 `official.superuser_openids`，或用 `user_map` 映射成
   `zero.super_users` 中的真实 QQ 后重启（见第 3 节）。
   没配密钥时日志会打印 `[aichat] 未配置AI接口密钥`。

   注意**接口地址必须是完整的 chat/completions 端点**（OpenAI 类型不会自动补路径）：
   `https://xxx/v1` 会直接 404，要写成 `https://xxx/v1/chat/completions`。
   另外历史版本里「先设接口地址、后设密钥」会被 `EnsureConfig` 的重置覆盖掉地址，
   现已改为用数据库里的已保存配置还原，顺序不再影响结果。
3. 历史版本里 `aichat` 的匹配器被手动设成优先级 10，比 `aichatcfg`（1100）更靠前，
   于是读不到 `aichatcfg` 写下的聊天配置而静默 `return false`，日志里一条 `[aichat]`
   都不会出现。现已改回插件自身优先级，并在配置键缺失时自行兜底读取；
   同时 Agent 事件钩子未挂载时会退回普通聊天，而不是整体跳过。
4. 都配好后群里发一句话，日志出现 `[aichat] post err: 401 ... invalid_api_key`
   说明链路已通、只是密钥或接口地址不对；出现正常消息即成功。

**Q：AI 聊天的配置能不能全局，不想每个群都设一遍？**
A：可以，本分支已改成**全局配置**：

- `设置AI聊天触发概率`、`设置AI聊天温度`、`设置AI聊天(不)响应AT`、
  `设置AI聊天(不)使用Agent模式`、`设置AI聊天(不)以AI语音输出`
  以及所有接口地址/密钥/模型名/系统提示词等，**改一次对所有群生效**。
- 这些开关现在只允许**主人**修改（`SuperUserPermission`），群管理员不能改；
  群管理员仍可在本群执行 `/启用aichat`、`/禁用aichat`。
- `查看AI聊天配置` 输出「全局配置·群聊部分」和「全局配置·模型部分」两块。
- 实现上配置保存在 `aichatcfg` 表的 `gid = -1` 行（`0` 是控制引擎的全局开关行，
  不能占用）；聊天上下文仍按群号分开，不会串群。
- 只有服务开关（`/启用aichat`）还是按群的：`aichat` 默认关闭，新群需要启用
  一次，或在 `plugin/aichat/main.go` 把 `DisableOnDefault` 改为 `false`。

**Q：启动后提示 `接口访问源IP不在白名单`？**
A：这是 QQ 开放平台的限制，不是代码错误。打开 QQ 开放平台 → 机器人 → 开发设置 →
IP 白名单，把运行机器人的公网出口 IP 加进去；IP 变化后需要重新添加。

**Q：家宽 IP 经常变，能不能自动填写白名单？**
A：QQ 开放平台没有公开的「修改 IP 白名单」API，无法可靠地自动填写；用脚本登录网页端
还会遇到验证码、风控和登录态失效，不建议这样做。
推荐改用**固定出口 IP**，白名单只填一次：

1. 准备一台有固定公网 IP 的云服务器（VPS）。
2. 让机器人经 VPS 出网，任选一种：
   - SSH SOCKS5：`ssh -N -D 127.0.0.1:1080 user@vps`，
     配置 `"official.proxy": "socks5://127.0.0.1:1080"`；
   - HTTP 代理：在 VPS 上运行 Squid/3proxy，
     配置 `"official.proxy": "http://127.0.0.1:3128"`，需要认证时写
     `"http://user:pass@host:port"`。
3. 只把 VPS 公网 IP 加入 QQ 开放平台白名单，家宽 IP 变化就不再影响机器人。

代理会同时用于获取 token、调用 OpenAPI 和连接 WebSocket；图片/文件上传也会走代理，
注意 VPS 流量。`official.proxy` 留空时仍可用 `HTTP_PROXY` / `HTTPS_PROXY` 环境变量。
没有固定 IP 服务器时只能手动更新；只做测试可以尝试 `"sandbox": true`（是否免白名单以平台为准）。
想先收到变化提醒，可运行 `tools/ipwatch`（见 6.3），它会在出口 IP 变化时打印新 IP、
蜂鸣并复制到剪贴板。

**Q：提示 `接口调用超过频率限制`？**
A：等待几分钟再启动，并确认同一个 AppID 没有多个实例同时运行。
驱动会缓存 access_token，遇到 IP 白名单类 401 不会反复刷新 token，避免放大请求频率。

**Q：需要公网 IP 吗？**
A：不需要公网入站端口。官方驱动主动连接腾讯 WebSocket 网关，只需能访问外网；
但平台侧要求把**公网出口 IP**加入 IP 白名单。
