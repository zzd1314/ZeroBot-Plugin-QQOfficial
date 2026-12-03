package lexicon

import (
	"fmt"
	"log"
	"strings"
	"time"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	zero "github.com/wdvxdr1123/ZeroBot"
)

var en *control.Engine

// lexiconHelp 服务列表 / 用法兜底展示的帮助文本
const lexiconHelp = `lexicon
- 从 data/lexicon/lexicon 读取 .txt 词库，按消息/通知/请求自动应答
- 词库首行为触发正则，其余行为输出文本或 $命令$ 脚本
- 支持条件分支、变量、JSON、HTTP、本地存取、图片/语音/视频、画布、群管与定时任务
- 详细用法见「/用法 lexicon」`

func init() {
	en = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "多引擎词库（txt 脚本词库应答）",
		Help:              lexiconHelp,
		PrivateDataFolder: "lexicon",
	})
	loadConfig(en.DataFolder())
	ensureHTTPClient()
	LoadAll()

	en.OnMessage().SetBlock(false).Handle(handleMessage)
	en.OnNotice().SetBlock(false).Handle(handleNotice)
	en.OnRequest().SetBlock(false).Handle(handleRequest)

	go timerLoop()
}

func handleMessage(ctx *zero.Ctx) {
	if ctx == nil || ctx.Event == nil || ctx.Event.UserID == ctx.Event.SelfID {
		return
	}
	recordRecv(ctx.Event.SelfID, ctx.Event.GroupID, ctx.Event.UserID)
	maybeReloadLexicons()
	b := ensureBot(ctx.Event.SelfID)
	initBot(b, ctx)
	b.setLastCtx(ctx)

	vars := baseVars(b)
	fillMessageVars(vars, ctx)

	if vars["Json"] != "" {
		runEventEntries(b, ctx, "群聊消息", "JSON", vars)
		return
	}
	text := vars["Text"]
	if strings.TrimSpace(text) == "" {
		return
	}
	isGroup := ctx.Event.GroupID != 0
	en := b.matchEntry(text, false, isGroup)
	if en == nil {
		return
	}
	ex := newExec(ctx, b, en.Lex, en, vars)
	if en.Re != nil {
		ex.bindCaptures(en.Re.FindStringSubmatch(text))
	}
	ex.run()
	ex.sendOut()
}

func handleNotice(ctx *zero.Ctx) {
	if ctx == nil || ctx.Event == nil {
		return
	}
	maybeReloadLexicons()
	b := ensureBot(ctx.Event.SelfID)
	initBot(b, ctx)
	b.setLastCtx(ctx)

	vars := baseVars(b)
	vars["QQ"] = fmt.Sprint(ctx.Event.UserID)
	if ctx.Event.GroupID != 0 {
		vars["群号"] = fmt.Sprint(ctx.Event.GroupID)
		vars["群"] = vars["群号"]
	}
	vars["MsgId"] = fmt.Sprint(ctx.Event.MessageID)
	vars["Op"] = fmt.Sprint(ctx.Event.OperatorID)
	if ctx.Event.Sender != nil {
		vars["昵称"] = ctx.Event.Sender.Name()
	}
	if vars["昵称"] == "" && ctx.Event.UserID != 0 {
		vars["昵称"] = memberName(ctx, ctx.Event.GroupID, ctx.Event.UserID)
	}
	if ctx.Event.File != nil {
		vars["Name"] = ctx.Event.File.Name
		vars["Size"] = fmt.Sprint(ctx.Event.File.Size)
	}
	if ctx.Event.OperatorID != 0 {
		vars["OpName"] = memberName(ctx, ctx.Event.GroupID, ctx.Event.OperatorID)
	}

	var sub string
	switch ctx.Event.DetailType {
	case "group_admin":
		if ctx.Event.SubType == "set" {
			sub = "群管添加"
		} else {
			sub = "群管删除"
		}
	case "group_increase":
		if ctx.Event.SubType == "invite" {
			sub = "被动进群"
		} else {
			sub = "主动进群"
		}
	case "group_decrease":
		if ctx.Event.SubType == "leave" {
			sub = "主动退群"
		} else {
			sub = "被动退群"
		}
	case "group_upload":
		sub = "新文件"
	case "group_sign_in", "group_signin":
		sub = "打卡"
	}
	if strings.Contains(strings.ToLower(ctx.Event.Event), "sign") {
		sub = "打卡"
	}
	if sub == "" {
		return
	}
	runEventEntries(b, ctx, "群聊消息", sub, vars)
}

func handleRequest(ctx *zero.Ctx) {
	if ctx == nil || ctx.Event == nil {
		return
	}
	maybeReloadLexicons()
	b := ensureBot(ctx.Event.SelfID)
	initBot(b, ctx)
	b.setLastCtx(ctx)

	vars := baseVars(b)
	vars["QQ"] = fmt.Sprint(ctx.Event.UserID)
	vars["MsgId"] = ctx.Event.Flag
	vars["Comment"] = ctx.Event.Comment
	if ctx.Event.GroupID != 0 {
		vars["群号"] = fmt.Sprint(ctx.Event.GroupID)
		vars["群"] = vars["群号"]
	}
	if ctx.Event.Sender != nil {
		vars["昵称"] = ctx.Event.Sender.Name()
	}
	if vars["昵称"] == "" && ctx.Event.UserID != 0 {
		if nick := ctx.GetStrangerInfo(ctx.Event.UserID, false).Get("nickname").String(); nick != "" {
			vars["昵称"] = nick
		}
	}

	if ctx.Event.RequestType == "friend" || ctx.Event.DetailType == "friend" {
		runEventEntries(b, ctx, "群通知", "添加好友", vars)
		return
	}
	switch ctx.Event.SubType {
	case "add":
		runEventEntries(b, ctx, "群通知", "别人进群主动", vars)
	case "invite":
		if !botInGroup(ctx, ctx.Event.GroupID) {
			runEventEntries(b, ctx, "群通知", "邀请进群", vars)
		} else {
			runEventEntries(b, ctx, "群通知", "别人进群被动", vars)
		}
	default:
		runEventEntries(b, ctx, "群通知", "别人进群主动", vars)
	}
}

func (b *BotState) setLastCtx(ctx *zero.Ctx) {
	b.mu.Lock()
	b.LastCtx = ctx
	b.mu.Unlock()
}

func baseVars(b *BotState) map[string]string {
	uin := fmt.Sprint(b.Uin)
	return map[string]string{
		"QQ":      "0",
		"群号":      "0",
		"群":       "0",
		"昵称":      "",
		"MsgId":   "",
		"Text":    "",
		"参数-1":    "",
		"Url":     "",
		"Json":    "",
		"MD5":     "",
		"Robot":   uin,
		"用户账号":    uin,
		"上线模式":    "OneBot",
		"Op":      "",
		"OpName":  "",
		"Name":    "",
		"Size":    "",
		"Comment": "",
		"循环索":     "0",
		"执行索":     "0",
	}
}

func fillMessageVars(vars map[string]string, ctx *zero.Ctx) {
	raw := strings.TrimSpace(plainTextWithAt(ctx))
	text := strings.TrimSpace(strings.TrimLeft(raw, "/／"))
	vars["Text"] = text
	vars["参数-1"] = text
	vars["MsgId"] = fmt.Sprint(ctx.Event.MessageID)
	if ctx.Event.GroupID != 0 {
		vars["群号"] = fmt.Sprint(ctx.Event.GroupID)
		vars["群"] = vars["群号"]
	}
	vars["QQ"] = fmt.Sprint(ctx.Event.UserID)
	if ctx.Event.Sender != nil {
		vars["昵称"] = ctx.Event.Sender.Name()
	}
	atIndex := 0
	for _, seg := range ctx.Event.Message {
		switch seg.Type {
		case "image":
			if vars["Url"] == "" {
				if u := seg.Data["url"]; u != "" {
					vars["Url"] = u
				} else {
					vars["Url"] = seg.Data["file"]
				}
			}
		case "json":
			if vars["Json"] == "" {
				vars["Json"] = seg.Data["data"]
			}
		case "at":
			qq := seg.Data["qq"]
			if qq == "" || qq == "all" {
				continue
			}
			vars["AT"+fmt.Sprint(atIndex)] = qq
			if name := seg.Data["name"]; name != "" {
				vars["AtName"+fmt.Sprint(atIndex)] = name
			}
			atIndex++
		}
	}
	md5src := vars["Url"]
	if md5src == "" {
		md5src = text
	}
	vars["MD5"] = md5Hex(md5src)
}

// plainTextWithAt 把 OneBot 消息转成词库文本（保留 @ 提及，便于 "禁言@某人 60" 这类触发）
func plainTextWithAt(ctx *zero.Ctx) string {
	if ctx == nil || ctx.Event == nil {
		return ""
	}
	var sb strings.Builder
	for _, seg := range ctx.Event.Message {
		switch seg.Type {
		case "text":
			sb.WriteString(seg.Data["text"])
		case "at":
			qq := seg.Data["qq"]
			if qq == "" {
				continue
			}
			if qq == "all" {
				sb.WriteString("@全体成员")
				continue
			}
			// 跳过 @机器人 本身：QQ 官方机器人只在被 @ 时推送群消息，
			// 若保留 @ 前缀，词条将无法匹配纯文本指令
			if qq == fmt.Sprint(ctx.Event.SelfID) {
				continue
			}
			name := seg.Data["name"]
			if name == "" {
				name = qq
			}
			sb.WriteString("@" + name)
		}
	}
	return sb.String()
}

func (b *BotState) lookupAtName(e *Exec, name string) (string, bool) {
	idx := strings.TrimPrefix(name, "AtName")
	qq := parseI64Default(e.Vars["AT"+idx], 0)
	if qq == 0 || e.ZCtx == nil {
		return "", true
	}
	group := parseI64Default(e.Vars["群号"], 0)
	return memberName(e.ZCtx, group, qq), true
}

func memberName(ctx *zero.Ctx, group, qq int64) string {
	if ctx == nil || qq == 0 {
		return ""
	}
	if group != 0 {
		res := ctx.GetGroupMemberInfo(group, qq, false)
		if card := res.Get("card").String(); card != "" {
			return card
		}
		if nick := res.Get("nickname").String(); nick != "" {
			return nick
		}
	}
	if qq == ctx.Event.SelfID {
		if nick := ctx.GetLoginInfo().Get("nickname").String(); nick != "" {
			return nick
		}
	}
	if nick := ctx.GetStrangerInfo(qq, false).Get("nickname").String(); nick != "" {
		return nick
	}
	return fmt.Sprint(qq)
}

func initBot(b *BotState, ctx *zero.Ctx) {
	b.InitOnce.Do(func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[lexicon] 词库初始化崩溃: %v", r)
			}
			b.mu.Lock()
			b.InitOK = true
			b.mu.Unlock()
		}()
		lexicons := b.currentLexicons()
		if len(lexicons) == 0 {
			return
		}
		for _, lex := range lexicons {
			for _, en := range lex.Entries {
				if en.Kind == "系统消息" && en.Sub == "词库初始化" {
					vars := baseVars(b)
					ex := newExec(ctx, b, lex, en, vars)
					ex.run()
					ex.sendOut()
				}
			}
		}
	})
}

func runEventEntries(b *BotState, ctx *zero.Ctx, kind, sub string, vars map[string]string) {
	for _, lex := range b.currentLexicons() {
		for _, en := range lex.Entries {
			if en.Kind != kind || en.Sub != sub {
				continue
			}
			ex := newExec(ctx, b, lex, en, cloneVars(vars))
			ex.run()
			ex.sendOut()
		}
	}
}

func botInGroup(ctx *zero.Ctx, group int64) bool {
	if group == 0 || ctx == nil {
		return false
	}
	for _, g := range ctx.GetGroupList().Array() {
		if g.Get("group_id").Int() == group {
			return true
		}
	}
	return false
}

func timerLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		flushBotStats()
		botMu.Lock()
		list := make([]*BotState, 0, len(bots))
		for _, b := range bots {
			list = append(list, b)
		}
		botMu.Unlock()
		for _, b := range list {
			b.mu.Lock()
			inited := b.InitOK
			lexicons := b.Lexicons
			last := b.LastCtx
			b.mu.Unlock()
			if !inited {
				continue
			}
			ctx := timerCtx(b, last)
			for _, lex := range lexicons {
				for _, en := range lex.Entries {
					if en.Kind == "系统消息" && en.Sub == "定时任务" {
						func() {
							defer func() {
								if r := recover(); r != nil {
									log.Printf("[lexicon] 定时任务崩溃: %v", r)
								}
							}()
							vars := baseVars(b)
							ex := newExec(ctx, b, lex, en, vars)
							ex.run()
							ex.sendOut()
						}()
					}
				}
			}
		}
	}
}

func timerCtx(b *BotState, last *zero.Ctx) *zero.Ctx {
	ctx := zero.GetBot(b.Uin)
	if ctx == nil {
		return nil
	}
	ev := &zero.Event{SelfID: b.Uin, PostType: "meta_event"}
	if last != nil && last.Event != nil {
		cp := *last.Event
		cp.GroupID = 0
		cp.UserID = 0
		cp.MessageID = nil
		cp.Flag = ""
		cp.Sender = &zero.User{ID: 0}
		ev = &cp
	}
	ctx.Event = ev
	return ctx
}
