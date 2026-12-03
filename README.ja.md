<div align="center">

  <img src=".github/hua_nobg_512.gif" alt="椛" width="220">

  <h1>ZeroBot-Plugin-QQOfficial</h1>

  <p><strong>ZBPQ</strong> — ZeroBot-Plugin ベースの QQ 公式 Bot</p>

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

> **一言でいうと**：ZeroBot-Plugin のプラグインエコシステムをそのままに、
> QQ 公式 Bot の OpenAPI に直接接続します。go-cqhttp / LLOneBot は不要で、
> AppID / AppSecret を設定するだけで動きます。

---

## 目次

- [機能](#機能)
- [クイックスタート](#クイックスタート)
- [設定](#設定)
- [コマンド](#コマンド)
- [QQ 開放プラットフォームの設定](#qq-開放プラットフォームの設定)
- [デプロイ](#デプロイ)
- [プラットフォームの制限](#プラットフォームの制限)
- [FAQ](#faq)
- [開発](#開発)
- [謝辞とライセンス](#謝辞とライセンス)

---

## 機能

### 1. QQ 公式 Bot ドライバー

- QQ OpenAPI v2 の WebSocket 長接続。トークン自動更新、ハートビート、自動再接続
- グループ / プライベート（C2C）、サンドボックス、イベント `intents`、固定出口プロキシ
- テキスト、Markdown、メッセージボタン、画像、動画、ファイル、音声受信
- Markdown 画像、ボタンコールバック、楽曲カードの自動変換
- 複数画像の転送を 1 枚の長い画像に結合して連投を防止
- 公式イベントを OneBot 11 イベントに変換するため、既存プラグインはほぼそのまま動作

### 2. プラグインシステム

- 100 以上のプラグイン：AI チャット、AI お絵かき、音楽、ゲーム、ガチャ、検索など
- グループごとにプラグインを有効化 / 無効化
- `/服务列表` はテーマ・ページ・カテゴリ・検索に対応したすりガラス風の一覧画像を生成
- `/插件禁用列表` で無効プラグインを確認し、`/启动插件 <番号|名前>` で有効化
- 検索は有効なプラグインのみを対象とし、無効プラグインは表示されません

### 3. 公式 Bot 向け機能

| プラグイン | 説明 |
| --- | --- |
| `announce` | グループ横断の Markdown お知らせ：プレビュー、配信、再送、クリア、グループ一覧 |
| `imgreview` | Bot が送る全画像を審査し、違反画像は送信しない。ローカル WD14 + Baidu フォールバック、緩め/厳しめ |
| `joinreview` | 入群申請カード（アバター、申請種別、時刻、方法）。管理者承認またはメンバー投票 |
| `recall` | 管理者が Bot のメッセージに「撤回」と返信すると撤回 |
| `aifalse` | セルフチェックカード、サーバー状態、データ概要、定期配信 |
| `ownerverify` | コンソールの確認コードでスーパーユーザーを追加 |
| `servicemenu` | プラグイン一覧、使い方カード、テーマ、無効プラグイン一覧 |

### 4. AI

- **AI チャット**：OpenAI 互換 API、全体設定、Agent モード、コンテキスト、発火確率
- **AI お絵かき**：Stable Diffusion / Zerobot API、img2img、プロンプト逆生成、モデル / VAE / LoRA / プリセット
- **画像補正**：`/大清晰术`、アップスケール、再描画（コイン消費、失敗時は返金）
- **音声**：AI 音声チャット、TTS、AI カバー（必要に応じて有効化）
- **辞書**：`lexicon` の多エンジン応答、`atri` の人格応答

### 5. 運用とエンタメ

- コイン：サインイン、財布、送金、レベルランキング。AI 画像操作でコインを消費
- 音楽：`music` の曲リクエスト、`splayer` による SPlayer-Next 制御と歌詞カード
- ゲーム：チェス、ポーカー、原神、ガチャ、タロット、曲当てなど
- ツール：翻訳、GitHub、Bilibili 解析、RSS、画像検索、スマホ性能ランキングなど

> グループで `/服务列表` を送ると最新のプラグイン一覧を確認できます。
> 無効なプラグインは `/插件禁用列表` で確認できます。

---

## クイックスタート

### 必要なもの

- Windows 10/11、Linux、macOS
- ソースからビルドする場合は **Go 1.26+**
- QQ 開放プラットフォームの Bot（AppID + AppSecret）
- 実行マシンの**公衆出口 IP** を QQ 開放プラットフォームの IP ホワイトリストに登録

### 方法 1：Release をダウンロード

GitHub Releases からプラットフォーム別のアーカイブを取得します：

| プラットフォーム | ファイル例 |
| --- | --- |
| Windows x64 | `zbpq_<version>_windows_amd64.zip` |
| Linux x64 | `zbpq_<version>_linux_amd64.tar.gz` |
| Linux arm64 | `zbpq_<version>_linux_arm64.tar.gz` |
| macOS Intel | `zbpq_<version>_darwin_amd64.tar.gz` |
| macOS Apple Silicon | `zbpq_<version>_darwin_arm64.tar.gz` |

`config.json` を実行ファイルと同じディレクトリに置き、起動します：

```bash
./zbpq -c config.json
```

### 方法 2：ソースからビルド

```bash
git clone https://github.com/<your-name>/ZeroBot-Plugin-QQOfficial.git
cd ZeroBot-Plugin-QQOfficial

# Windows
go build -trimpath -ldflags "-s -w" -o zbpq.exe .

# Linux / macOS
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o zbpq .
```

### 最小設定

作業ディレクトリに `config.json` を作成します（`//`、`/* */` コメントと UTF-8 BOM に対応）：

```jsonc
{
  "mode": "qbot",

  "zero": {
    "nickname": ["アトリ"],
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

`-c` を省略すると、カレントディレクトリの `config.json` を自動で読み込みます。

> `AppSecret` は機密情報です。公開リポジトリにコミットしないでください。
> リポジトリ内の `config.json` はプレースホルダーのままです。

---

## 設定

### トップレベル

| フィールド | 既定値 | 説明 |
| --- | --- | --- |
| `mode` | `qq` | `qbot` = QQ 公式 Bot；`qq` = 個人 QQ / OneBot |
| `zero` | - | ニックネーム、コマンド接頭辞、スーパーユーザーなど |
| `official` | - | QQ 公式 Bot の設定 |
| `ws` / `wss` | - | `qq` モードでのみ使用 |

> 旧値 `personal` / `official` は `qq` / `qbot` に正規化されます。

### official

| フィールド | 既定値 | 説明 |
| --- | --- | --- |
| `app_id` | 空 | Bot の AppID。`qbot` モードでは必須 |
| `client_secret` | 空 | Bot の AppSecret（`app_token` と二択） |
| `app_token` | 空 | 事前生成トークン。通常は空 |
| `sandbox` | `false` | サンドボックス API を使用 |
| `intents` | `33554432` | イベント購読。ボタンコールバックを使う場合は `100663296` |
| `self_id` | `0` | Bot の self_id を上書き。通常は空 |
| `nickname` | `[]` | 追加の Bot ニックネーム |
| `superuser_openids` | `[]` | スーパーユーザーの openid（推奨） |
| `user_map` | `{}` | ユーザー openid → 実際の QQ 番号 |
| `group_map` | `{}` | group_openid → 実際のグループ番号 |
| `proxy` | 空 | 出口プロキシ：`http://`、`https://`、`socks5://` |
| `disable_openid_log` | `false` | 「未バインド openid」ログを無効化 |
| `reconnect_ms` | `3000` | 再接続間隔（ミリ秒） |
| `all_messages_to_me` | `false` | 全メッセージモードで全グループメッセージを @Bot 扱いにする |

### スーパーユーザー

QQ 公式 Bot は実際の QQ 番号を提供しません。次のいずれかを使用します：

1. 管理者の openid を `official.superuser_openids` に設定
2. `ownerverify` プラグインを使用：グループで `@Bot 申请主人` と送信し、
   コンソールにだけ表示される確認コードを `验证主人 <code>` で入力

### openid マッピング

マッピングしない場合、永続データは合成 ID（`0x100000000` より大きい値）を使いますが問題ありません。
実際のグループ番号 / QQ 番号が必要な場合：

```jsonc
"official": {
  "user_map":  { "member_openid_xxx": 2062271425 },
  "group_map": { "group_openid_xxx": 123456789 }
}
```

変更後に再起動し、もう一度メッセージを受信させてください。

---

## コマンド

> 既定ではグループでは @Bot されたメッセージだけが配信されます。
> コマンド接頭辞の既定値は `/` です。

### メニューとプラグイン

| コマンド | 説明 |
| --- | --- |
| `服务列表` | 有効なプラグイン一覧を画像で表示 |
| `服务列表 <ページ>` | ページ移動 |
| `服务列表 搜索 <キーワード>` | 有効なプラグインのみ検索 |
| `插件禁用列表 [ページ]` | このグループの無効プラグインを番号付きで表示 |
| `启动插件 <番号\|名前>` | このグループでプラグインを有効化（管理者） |
| `用法 <名前>` | プラグインの詳しい使い方 |
| `主题列表` / `主题 <名前>` | カードテーマの切り替え |
| `切换用法横屏` / `切换用法竖屏` | 使い方カードの向き |

### 公式 Bot 向け

| コマンド | 説明 |
| --- | --- |
| `公告` | 現在のお知らせを表示 |
| `公告 预览 <Markdown>` | プレビュー |
| `公告 发布 <Markdown>` | 記録済みの全グループへ配信（スーパーユーザー） |
| `公告 重发` / `公告 清空` / `公告 群列表` | 再送 / クリア / グループ数 |
| `图片审核` | 審査状態を表示 |
| `图片审核 开启` / `图片审核 关闭` | 送信画像審査の ON/OFF（管理者） |
| `图片审核 档位 宽松\|严格` | 緩め：explicit のみ / 厳しめ：questionable + explicit |
| `图片审核 本地 [URL] [Token]` | ローカル WD14 審査を設定（スーパーユーザー） |
| `图片审核 配置 <Key> <Secret>` | Baidu フォールバックを設定（スーパーユーザー） |
| `进群审核` | 入群審査の状態 |
| `进群审核 开启` / `进群审核 关闭` | 入群審査の ON/OFF（管理者） |
| `进群审核 模式 投票\|管理员` | 承認モードの切り替え（管理者） |
| `进群审核 票数 <N>` | 通過に必要な純賛成票数 |
| Bot のメッセージに `撤回` と返信 | 直近の Bot メッセージを撤回（管理者） |
| `自检` / `检查身体` / `系统状态` | セルフチェックカード |
| `数据总览` / `数据排行` / `数据响应` `[日\|周\|月]` | 統計 |
| `申请主人` / `验证主人 <コード>` / `取消主人申请` | コンソールコードでスーパーユーザー登録 |

### コインとエンタメ

| コマンド | 説明 |
| --- | --- |
| `签到` | デイリーサインインでコイン獲得 |
| `查看等级排名` | サインインレベルランキング |
| `查看钱包排名` | 財布ランキング |
| `钱包转账 <@ユーザー> <数量>` | 送金 |
| `绘图 <プロンプト>` | AI お絵かき（コイン消費） |
| `重绘 <プロンプト>`（画像に返信） | img2img |
| `鉴赏`（画像に返信） | プロンプト逆生成 |
| `/大清晰术`（画像に返信） | アップスケール（コイン消費） |
| `音乐播放` / `音乐暂停` / `音乐状态` / `音乐歌词` | SPlayer-Next 制御 |

> 詳しくは `用法 <プラグイン名>`（例：`用法 aipainting`）を送信してください。

---

## QQ 開放プラットフォームの設定

1. [QQ 開放プラットフォーム](https://q.qq.com/) で Bot を作成し、`AppID` と `AppSecret` を取得
2. 開発設定でグループチャット / プライベート（C2C）メッセージ機能を有効化
3. Bot をテストグループに追加（または公開フローに従って公開）
4. 「開発設定 → IP ホワイトリスト」に実行マシンの**公衆出口 IP** を追加
5. ボタンコールバックを使う場合は `official.intents` を `100663296` に変更
6. `config.json` を変更したら Bot を再起動

> 出口 IP は安定している必要があります。固定プロキシを使用するか、
> `tools/ipwatch` で IP 変化を通知できます。

---

## デプロイ

### Windows

- `zbpq.exe -c config.json` を実行
- 自動起動：ショートカットを `shell:startup` に置く、またはタスクスケジューラに登録
- ソースからなら `官机启动.bat` をダブルクリック

### Linux（systemd）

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

### 固定出口 IP / プロキシ

```jsonc
"official": {
  "proxy": "socks5://127.0.0.1:1080"
}
```

プロキシはトークン取得、OpenAPI、WebSocket、メディアアップロードに使用されます。
プロキシサーバーの公衆 IP をホワイトリストに追加してください。

### データディレクトリ

- `data/`：プラグインの DB、設定、キャッシュ、ログ
- `data/Font/`、`data/aifalse/` などは初回利用時に自動ダウンロード（ネットワーク必須）
- バックアップは `data/` と `config.json` をまとめて取得

---

## プラットフォームの制限

- 既定では **@Bot** されたグループメッセージのみ配信。全メッセージ受信はプラットフォーム側で有効化が必要
- 実際の QQ 番号、グループ番号、アバター、ニックネーム、年齢、グループカードは取得不可
- キック、ミュート、名前変更、グループ告知、入退群、友達申請などの管理操作は非対応
- Bot のグループ招待、友達追加、@全体メンションは非対応
- 転送メッセージはテキスト / 長い画像に平坦化
- アクティブメッセージにはレート制限・配额あり。定期配信は控えめに
- 音声は受信のみで送信不可
- グループ / メンバー一覧は「見たものを記録する」近似（`group_map` / `user_map` を除く）

> これらはプラットフォームの制限です。ドライバーが公式イベントを OneBot 11 に変換するため、
> 既存プラグインはほぼそのまま動作します。

---

## FAQ

**Q：公式モードでグループメッセージが届かない**
A：Bot がグループに参加しているか、グループメッセージ機能が有効かを確認してください。
既定では @Bot されたメッセージのみ配信されます。

**Q：管理者コマンドが反応しない**
A：`official.superuser_openids` に管理者 openid を追加するか、`ownerverify` を使用してください。

**Q：起動時に IP がホワイトリストにないと言われる**
A：公衆出口 IP を QQ 開放プラットフォームの IP ホワイトリストに追加してください。
IP が頻繁に変わる場合は固定出口プロキシを使用してください。

**Q：AI チャットが返信しない**
A：グループで `aichat` が有効か、発火確率が 0 でないか、API アドレスとキーが正しいか確認してください。
アドレスは `.../v1/chat/completions` の完全な URL である必要があります。

**Q：正常な画像が審査でブロックされる**
A：アニメ調画像は `questionable` と判定されることがあります。
`图片审核 档位 宽松` で `explicit` のみブロックできます。

**Q：個人 QQ（OneBot）と共存できる？**
A：はい。`mode` を `qq` にして `ws` / `wss` を設定してください。

---

## 開発

```bash
# ドライバーと設定のテスト
go test ./driver/official/ ./driver/selector/ -v

# 出口 IP 監視ツール
go test ./tools/ipwatch/ -v

# ローカル mock による E2E テスト
go run ./tools/officialmock
# 別ターミナル
go run . -c config.official.mock.json
```

リリース：

```bash
git tag v1.0.0
git push origin v1.0.0
```

`v*` タグを push すると GitHub Actions / GoReleaser が
Windows / Linux / macOS の成果物をビルドして Releases にアップロードします。

---

## 謝辞とライセンス

- 上流プロジェクト：[FloatTech/ZeroBot-Plugin](https://github.com/FloatTech/ZeroBot-Plugin)
- フレームワーク：[wdvxdr1123/ZeroBot](https://github.com/wdvxdr1123/ZeroBot)
- 本プロジェクトは上流のプラグインエコシステムを QQ 公式 Bot 向けに適応したものです
- テンセントとは提携・公式な関係はありません

[AGPL-3.0](LICENSE) ライセンスで公開されています。
