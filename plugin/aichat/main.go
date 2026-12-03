// Package aichat 大模型聊天和Agent
package aichat

import (
	"encoding/json"
	"math/rand"
	"strings"

	"github.com/RomiChan/syncx"
	"github.com/fumiama/deepinfra"
	"github.com/fumiama/deepinfra/model"
	goba "github.com/fumiama/go-onebot-agent"
	"github.com/sirupsen/logrus"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/extension/single"
	"github.com/wdvxdr1123/ZeroBot/message"

	"github.com/FloatTech/AnimeAPI/airecord"
	"github.com/FloatTech/floatbox/process"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/chat"
	"github.com/FloatTech/zbputils/control"
)

var (
	// en data [8 temp] [8 rate] LSB
	en = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault: true,
		Extra:            control.ExtraFromString("aichat"),
		Brief:            "大模型聊天和Agent",
		Help:             "- (随意聊天, 概率匹配)",

		PrivateDataFolder: "aichat",
	}).ApplySingle(single.New(
		single.WithKeyFn(func(ctx *zero.Ctx) int64 {
			if ctx.Event.GroupID == 0 {
				return -ctx.Event.UserID
			}
			return ctx.Event.GroupID
		}),
		// no post option, silently quit
	))
)

var (
	fastfailnorecord = false
)

// globalGID 是 aichatcfg 保存全局群聊配置用的行号, 与 plugin/aichatcfg 保持一致。
// 不能用 0: 控制引擎把 gid=0 当作服务全局开关的记录行。
const globalGID int64 = -1

func init() {
	// 不要手动降低优先级: aichatcfg 的预处理器会在本插件的匹配器之前把
	// 聊天配置写入 keep 状态, 若本匹配器优先级比 aichatcfg 更靠前,
	// 就读不到配置而静默退出, 表现为 @机器人也没有任何回复。
	aim := en.OnMessage(chat.EnsureConfig, func(ctx *zero.Ctx) bool {
		// 命令消息（# / ／ 开头）交给对应功能插件，AI 聊天不插话
		if txt := strings.TrimSpace(ctx.MessageString()); strings.HasPrefix(txt, "#") || strings.HasPrefix(txt, "/") || strings.HasPrefix(txt, "／") {
			return false
		}
		k := zero.StateKeyPrefixKeep + "aichatcfg_stor__"
		stor, ok := ctx.State[k].(chat.Storage)
		if !ok {
			// 兜底: aichatcfg 被禁用或未先执行时, 自行读取全局配置
			var err error
			stor, err = chat.NewStorage(ctx, globalGID)
			if err != nil {
				logrus.Warnln("[aichat] 读取聊天配置失败:", err)
				return false
			}
			ctx.State[k] = stor
		}
		mp := ctx.State[control.StateKeySyncxState].(*syncx.Map[string, any])
		// Agent 事件钩子目前没有任何插件安装(聊天事件记录功能未启用),
		// 此处若直接返回 false, 普通聊天也会被一起挡掉, 表现为永远不回复。
		// 改为记录状态, 在 Handler 中跳过 Agent 模式, 退回普通聊天。
		_, agentHooked := mp.Load(chat.StateKeyAgentHooked)
		ctx.State["aichat_agent_hooked"] = agentHooked && !stor.NoAgent()
		if !agentHooked && !stor.NoAgent() {
			logrus.Debugln("[aichat] agent 事件钩子未挂载, 本次退回普通聊天")
		}
		// 纯图片消息（表情包、截图）也算有内容: 之前只认纯文本, 导致这类消息
		// 完全不进 handler, 表现为「发表情包机器人不回复」。图片是否真的被看懂
		// 由 Handler 里的视觉模型决定, 没有配置图像模型时也会有一句自然回应。
		if !((ctx.ExtractPlainText() != "" || len(imageURLs(ctx.Event.Message)) > 0) &&
			(!stor.NoReplyAt() || (stor.NoReplyAt() && !ctx.Event.IsToMe))) {
			return false
		}
		rate := stor.Rate()
		if !ctx.Event.IsToMe && rand.Intn(100) >= int(rate) {
			return false
		}
		if ctx.Event.IsToMe {
			ctx.Block()
		}
		return true
	}).SetBlock(false)
	// 使用插件自身优先级: abineundo 的优先级表里 aichatcfg 排在 aichat 之前,
	// 这样 aichatcfg 的预处理器一定先执行, 聊天配置才能被读到。
	aim.Handle(func(ctx *zero.Ctx) {
		gid := ctx.Event.GroupID
		if gid == 0 {
			gid = -ctx.Event.UserID
		}
		stor := ctx.State[zero.StateKeyPrefixKeep+"aichatcfg_stor__"].(chat.Storage)
		temperature := stor.Temp()
		topp, maxn := chat.AC.MParams()
		mp := ctx.State[control.StateKeySyncxState].(*syncx.Map[string, any])

		if chat.AC.Key == "" {
			logrus.Warnln("[aichat] 未配置AI接口密钥, 无法请求模型, 请在私聊中由主人发送「设置AI聊天密钥xxx」")
			return
		}

		agentHooked, _ := ctx.State["aichat_agent_hooked"].(bool)
		logrus.Debugln("[aichat] agent mode test: hooked", agentHooked, "noagent", stor.NoAgent(), "hasapi", chat.AC.AgentAPI != "", "hasmodel", chat.AC.AgentModelName != "")
		if agentHooked && chat.AC.AgentAPI != "" && chat.AC.AgentModelName != "" && chat.AC.Key != "" {
			logrus.Debugln("[aichat] enter agent mode")
			x := deepinfra.NewAPI(chat.AC.AgentAPI, string(chat.AC.AgentKey))
			mod, err := chat.AC.Type.Protocol(chat.AC.AgentModelName, temperature, topp, maxn, chat.AC.ReasoningEffort)
			if err != nil {
				logrus.Warnln("ERROR: ", err)
				return
			}
			role := goba.PermRoleUser
			if zero.AdminPermission(ctx) {
				role = goba.PermRoleAdmin
				if zero.SuperUserPermission(ctx) {
					role = goba.PermRoleOwner
				}
			}
			c, ok := ctx.State["manager"].(*ctrl.Control[*zero.Ctx])
			if !ok {
				logrus.Warnln("ERROR: cannot get ctrl mamager")
			}
			ag := chat.AgentOf(ctx.Event.SelfID, c.Service)
			logrus.Debugln("[aichat] got agent")
			if chat.AC.ImageAPI != "" && !ag.CanViewImage() {
				mod, err := chat.AC.ImageType.Protocol(chat.AC.ImageModelName, temperature, topp, maxn, chat.AC.ReasoningEffort)
				if err != nil {
					logrus.Warnln("ERROR: ", err)
					return
				}
				ag.SetViewImageAPI(deepinfra.NewAPI(chat.AC.ImageAPI, string(chat.AC.ImageKey)), mod)
				logrus.Debugln("[aichat] agent set img")
			}
			ctx.NoTimeout()
			logrus.Debugln("[aichat] agent set no timeout")
			hasresp := false
			for i := 0; i < 8; i++ { // 最大运行 8 轮因为问答上下文只有 16
				reqs := chat.CallAgent(ag, zero.SuperUserPermission(ctx), i+1, x, mod, gid, role)
				if len(reqs) == 0 {
					logrus.Debugln("[aichat] agent call got empty response")
					break
				}
				hasresp = true
				mp.Store(chat.StateKeyAgentTriggered, struct{}{})
				for _, req := range reqs {
					if req.Action == goba.SVM { // is a fake action
						continue
					}
					logrus.Debugln("[chat] agent triggered", gid, "add requ:", &req)
					ag.AddRequest(gid, &req)
					rsp := ctx.CallAction(req.Action, req.Params)
					logrus.Debugln("[chat] agent triggered", gid, "add resp:", &rsp)
					ag.AddResponse(gid, &goba.APIResponse{
						Status:  rsp.Status,
						Data:    json.RawMessage(rsp.Data.Raw),
						Message: rsp.Message,
						Wording: rsp.Wording,
						RetCode: rsp.RetCode,
					})
				}
			}
			if hasresp {
				return
			}
			// no response, fall back to normal chat
			logrus.Debugln("[aichat] agent fell back to normal chat")
		}

		// 只有图片没有文字时, 聊天上下文里没有可用的用户消息,
		// 这里单独走一次「看图」请求; 处理完直接结束, 不再进普通聊天流程。
		if ctx.ExtractPlainText() == "" {
			if urls := imageURLs(ctx.Event.Message); len(urls) > 0 {
				replyToImages(ctx, gid, stor, urls)
				return
			}
		}

		x := deepinfra.NewAPI(chat.AC.API, string(chat.AC.Key))
		mod, err := chat.AC.Type.Protocol(chat.AC.ModelName, temperature, topp, maxn, chat.AC.ReasoningEffort)
		if err != nil {
			logrus.Warnln("ERROR: ", err)
			return
		}
		data, err := x.Request(chat.GetChatContext(mod, gid, chat.AC.SystemP, bool(chat.AC.NoSystemP)))
		if err != nil {
			if isAuthErr(err) {
				logrus.Warnln("[aichat] 接口拒绝了当前密钥(401/403), 本次不会回复: 密钥无效或已过期。请让主人在私聊发送「设置AI聊天密钥xxx」重新配置(发送后会当场验证); 也可发送「测试AI聊天接口」自检。当前地址:", chat.AC.API, "当前模型:", chat.AC.ModelName, "原始返回:", err)
			} else {
				logrus.Warnln("[aichat] post err:", err)
			}
			return
		}

		txt := chat.Sanitize(strings.Trim(data, "\n 　"))
		if len(txt) > 0 {
			chat.AddChatReply(gid, txt)
			nick := zero.BotConfig.NickName[rand.Intn(len(zero.BotConfig.NickName))]
			txt = strings.ReplaceAll(txt, "{name}", ctx.CardOrNickName(ctx.Event.UserID))
			txt = strings.ReplaceAll(txt, "{me}", nick)
			id := any(nil)
			if ctx.Event.IsToMe {
				id = ctx.Event.MessageID
			}
			for _, t := range strings.Split(txt, "{segment}") {
				if t == "" {
					continue
				}
				logrus.Debugln("[aichat] 回复内容:", t)
				recCfg := airecord.GetConfig()
				record := ""
				if !fastfailnorecord && !stor.NoRecord() {
					record = ctx.GetAIRecord(recCfg.ModelID, recCfg.Customgid, t)
					if record != "" {
						ctx.SendChain(message.Record(record))
						continue
					}
					fastfailnorecord = true
				}
				if id != nil {
					id = ctx.SendChain(message.Reply(id), message.Text(t))
				} else {
					id = ctx.SendChain(message.Text(t))
				}
				process.SleepAbout1sTo2s()
			}
		}
	})
}

// isAuthErr 判断接口错误是否属于密钥/权限被拒(401/403)。
func isAuthErr(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "401") || strings.Contains(s, "403") ||
		strings.Contains(s, "invalid api key") || strings.Contains(s, "invalid_api_key") ||
		strings.Contains(s, "unauthorized") || strings.Contains(s, "forbidden")
}

// imageURLs 提取消息里可公网访问的图片地址。
// QQ 官方驱动把附件地址放在 url/file 上, OneBot 驱动的图片段通常也带 url。
func imageURLs(msg message.Message) []string {
	var urls []string
	for _, seg := range msg {
		if seg.Type != "image" {
			continue
		}
		u := strings.TrimSpace(seg.Data["url"])
		if u == "" {
			u = strings.TrimSpace(seg.Data["file"])
		}
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			urls = append(urls, u)
		}
	}
	return urls
}

// replyToImages 处理「只有图片、没有文字」的消息。
// 配置了图像模型时让视觉模型看图; 否则退化为纯文本提示, 保证这类消息至少会有回应。
func replyToImages(ctx *zero.Ctx, gid int64, stor chat.Storage, urls []string) {
	const maxImages = 4
	if len(urls) > maxImages {
		urls = urls[:maxImages]
	}
	api, key := chat.AC.API, chat.AC.Key
	typ, modelName := chat.AC.Type, chat.AC.ModelName
	vision := chat.AC.ImageAPI != "" && chat.AC.ImageModelName != ""
	if vision {
		api, key = chat.AC.ImageAPI, chat.AC.ImageKey
		typ, modelName = chat.AC.ImageType, chat.AC.ImageModelName
	}
	topp, maxn := chat.AC.MParams()
	mod, err := typ.Protocol(modelName, stor.Temp(), topp, maxn, chat.AC.ReasoningEffort)
	if err != nil {
		logrus.Warnln("[aichat] 处理图片消息时模型参数有误:", err)
		return
	}
	sysp := chat.AC.SystemP
	if bool(chat.AC.NoSystemP) {
		sysp = ""
	}
	var req model.Protocol
	if vision {
		cs := make([]model.Content, 0, len(urls)+1)
		cs = append(cs, model.NewContentText("群里有人发来图片, 用一两句自然简短的话回应。"))
		for _, u := range urls {
			cs = append(cs, model.NewContentImageURL(u))
		}
		logrus.Infoln("[aichat] 使用图像模型看图:", modelName, "图片数:", len(urls))
		req = mod.System(sysp).User(cs...)
	} else {
		logrus.Infoln("[aichat] 未配置图像模型, 用文本模型回应图片消息")
		req = mod.System(sysp).User(model.NewContentText("群里有人发来一张图片, 你看不到内容, 用一两句自然的话简短接一句。"))
	}
	x := deepinfra.NewAPI(api, string(key))
	data, err := x.Request(req)
	if err != nil {
		if isAuthErr(err) {
			logrus.Warnln("[aichat] 图片消息请求被拒绝(401/403), 请检查密钥。地址:", api, "模型:", modelName, "原始返回:", err)
		} else {
			logrus.Warnln("[aichat] 图片消息请求失败:", err)
		}
		return
	}
	txt := chat.Sanitize(strings.Trim(data, "\n 　"))
	if txt == "" {
		return
	}
	nick := ""
	if n := len(zero.BotConfig.NickName); n > 0 {
		nick = zero.BotConfig.NickName[rand.Intn(n)]
	}
	txt = strings.ReplaceAll(txt, "{name}", ctx.CardOrNickName(ctx.Event.UserID))
	txt = strings.ReplaceAll(txt, "{me}", nick)
	id := any(nil)
	if ctx.Event.IsToMe {
		id = ctx.Event.MessageID
	}
	for _, t := range strings.Split(txt, "{segment}") {
		if t == "" {
			continue
		}
		if id != nil {
			id = ctx.SendChain(message.Reply(id), message.Text(t))
		} else {
			id = ctx.SendChain(message.Text(t))
		}
		process.SleepAbout1sTo2s()
	}
}
