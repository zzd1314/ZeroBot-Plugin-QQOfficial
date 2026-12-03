// Package announce 提供跨群 Markdown 公告：超级用户发布后，
// 机器人把公告推送到所有已知群（收到过消息的群）。
package announce

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official/qmsg"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const helpText = `公告
- 公告：查看当前公告
- 公告 发布 <内容>：发布 Markdown 公告并推送到所有已知群（仅超级用户）
- 公告 预览 <内容>：只在当前群预览，不广播（仅超级用户）
- 公告 重发：再次推送当前公告到所有已知群（仅超级用户）
- 公告 清空：清空当前公告（仅超级用户）
- 公告 群列表：查看已记录群数量（仅超级用户）
支持 Markdown：## 标题、**加粗**、> 引用、![](https://图片地址)、--- 分割线
群列表来自机器人收到过消息的群，从未互动的群无法主动推送`

const (
	maxContentRunes = 4000
	broadcastGap    = 300 * time.Millisecond
)

type config struct {
	Current string          `json:"current"`
	Updated int64           `json:"updated"`
	Groups  map[string]bool `json:"groups"`
}

var (
	cfgMu   sync.Mutex
	cfg     = config{Groups: map[string]bool{}}
	cfgPath string
)

func init() {
	en := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "跨群 Markdown 公告",
		Help:              helpText,
		PrivateDataFolder: "announce",
	})
	cfgPath = filepath.Join(en.DataFolder(), "config.json")
	loadConfig()

	// 记录收到过消息的群，供公告广播使用
	en.On("message").SetBlock(false).Handle(func(ctx *zero.Ctx) {
		if gid := ctx.Event.GroupID; gid != 0 {
			recordGroup(gid)
		}
	})

	// (?s) 让 . 匹配换行：公告内容通常是多行 Markdown
	en.OnRegex(`(?s)^\s*[/／]?\s*公告\s*(.*)$`).SetBlock(true).Handle(onCommand)
}

func loadConfig() {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if cfg.Groups == nil {
		cfg.Groups = map[string]bool{}
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return
	}
	_ = json.Unmarshal(b, &cfg)
	if cfg.Groups == nil {
		cfg.Groups = map[string]bool{}
	}
}

func saveConfigLocked() {
	_ = os.MkdirAll(filepath.Dir(cfgPath), 0o755)
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return
	}
	tmp := cfgPath + ".tmp"
	if err = os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, cfgPath)
}

// recordGroup 记录一个群（仅首次出现时写盘）
func recordGroup(gid int64) {
	key := strconv.FormatInt(gid, 10)
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if cfg.Groups[key] {
		return
	}
	cfg.Groups[key] = true
	saveConfigLocked()
	log.Infof("[announce] 记录新群 %d，当前共 %d 个群", gid, len(cfg.Groups))
}

func onCommand(ctx *zero.Ctx) {
	arg := ""
	if m, ok := ctx.State["regex_matched"].([]string); ok && len(m) > 1 {
		arg = strings.TrimSpace(m[1])
	}
	if arg == "" {
		showCurrent(ctx)
		return
	}
	keyword, rest := splitFirst(arg)
	switch keyword {
	case "发布":
		if !requireSuper(ctx) {
			return
		}
		content := strings.TrimSpace(rest)
		if content == "" {
			ctx.SendChain(message.Text("用法：公告 发布 <Markdown 内容>"))
			return
		}
		// QQ 客户端会把 [ ] & 等转成 HTML 实体，这里还原成 Markdown 原文
		content = html.UnescapeString(content)
		if err := checkContent(content); err != nil {
			ctx.SendChain(message.Text(err.Error()))
			return
		}
		cfgMu.Lock()
		cfg.Current = content
		cfg.Updated = time.Now().Unix()
		saveConfigLocked()
		cfgMu.Unlock()
		ok, fail := broadcast(ctx, content)
		ctx.SendChain(message.Text(fmt.Sprintf("公告已发布并推送：成功 %d 个群，失败 %d 个群", ok, fail)))
	case "预览":
		if !requireSuper(ctx) {
			return
		}
		content := strings.TrimSpace(rest)
		if content == "" {
			ctx.SendChain(message.Text("用法：公告 预览 <Markdown 内容>"))
			return
		}
		content = html.UnescapeString(content)
		if err := checkContent(content); err != nil {
			ctx.SendChain(message.Text(err.Error()))
			return
		}
		ctx.SendChain(qmsg.Markdown(content))
	case "重发":
		if !requireSuper(ctx) {
			return
		}
		content := currentContent()
		if content == "" {
			ctx.SendChain(message.Text("当前没有公告，请先使用「公告 发布 <内容>」"))
			return
		}
		ok, fail := broadcast(ctx, content)
		ctx.SendChain(message.Text(fmt.Sprintf("公告已重新推送：成功 %d 个群，失败 %d 个群", ok, fail)))
	case "清空":
		if !requireSuper(ctx) {
			return
		}
		cfgMu.Lock()
		cfg.Current = ""
		cfg.Updated = 0
		saveConfigLocked()
		cfgMu.Unlock()
		ctx.SendChain(message.Text("当前公告已清空"))
	case "群列表", "群":
		if !requireSuper(ctx) {
			return
		}
		cfgMu.Lock()
		n := len(cfg.Groups)
		cfgMu.Unlock()
		ctx.SendChain(message.Text(fmt.Sprintf("已记录 %d 个群，公告会推送到这些群。\n（群列表来自机器人收到过消息的群）", n)))
	default:
		showCurrent(ctx)
	}
}

func requireSuper(ctx *zero.Ctx) bool {
	if !zero.SuperUserPermission(ctx) {
		ctx.SendChain(message.Text("仅机器人超级用户可以使用公告管理功能"))
		return false
	}
	return true
}

func splitFirst(s string) (string, string) {
	s = strings.TrimSpace(s)
	for i, r := range s {
		switch r {
		case ' ', '\t', '\r', '\n', '　':
			return s[:i], s[i:]
		}
	}
	return s, ""
}

func checkContent(content string) error {
	if n := len([]rune(content)); n > maxContentRunes {
		return fmt.Errorf("公告过长（%d 字），请控制在 %d 字以内", n, maxContentRunes)
	}
	return nil
}

func currentContent() string {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return cfg.Current
}

func showCurrent(ctx *zero.Ctx) {
	content := currentContent()
	if content == "" {
		ctx.SendChain(message.Text("当前没有公告"))
		return
	}
	ctx.SendChain(qmsg.Markdown(content))
}

// broadcast 把公告推送到所有已记录的群，返回成功/失败数
func broadcast(ctx *zero.Ctx, content string) (ok, fail int) {
	// 确保当前群在列表里（即使之前的消息没被记录到）
	if gid := ctx.Event.GroupID; gid != 0 {
		recordGroup(gid)
	}
	cfgMu.Lock()
	groups := make([]int64, 0, len(cfg.Groups))
	for k := range cfg.Groups {
		if gid, err := strconv.ParseInt(k, 10, 64); err == nil {
			groups = append(groups, gid)
		}
	}
	cfgMu.Unlock()

	for _, gid := range groups {
		if ctx.SendGroupMessage(gid, qmsg.Markdown(content)) != 0 {
			ok++
		} else {
			fail++
			log.Warnf("[announce] 群 %d 公告推送失败", gid)
		}
		time.Sleep(broadcastGap)
	}
	return ok, fail
}
