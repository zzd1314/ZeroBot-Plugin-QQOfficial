// Package aichatcfg aichat 的配置, 优先级要比 aichat 高
package aichatcfg

import (
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fumiama/deepinfra"
	"github.com/fumiama/deepinfra/model"
	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/chat"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
)

// globalGID 保存群聊配置的行号, 所有群共用一份。
// 不能用 0: 控制引擎把 gid=0 当作服务全局开关的记录行。
const globalGID int64 = -1

var (
	// en data [8 temp] [8 rate] LSB
	en = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault: false,
		Extra:            control.ExtraFromString("aichat"),
		Brief:            "aichat 的配置",
		Help: "- 设置AI聊天触发概率10\n" +
			"- 设置AI聊天温度80\n" +
			"- 设置AI聊天(|识图|Agent)接口类型[OpenAI|OLLaMA|GenAI]\n" +
			"- 设置AI聊天(不)使用Agent模式\n" +
			"- 设置AI聊天(不)支持系统提示词\n" +
			"- 设置AI聊天(|识图|Agent)接口地址https://api.siliconflow.cn/v1/chat/completions\n" +
			"- 设置AI聊天(|识图|Agent)密钥xxx(设置主密钥后会自动验证能否调用)\n" +
			"- 设置AI聊天(|识图|Agent)模型名Qwen/Qwen3-8B\n" +
			"- 查看AI聊天系统提示词\n" +
			"- 重置AI聊天系统提示词\n" +
			"- 设置AI聊天系统提示词xxx\n" +
			"- 设置AI聊天Agent性格xxx" +
			"- 查看AI聊天Agent性格" +
			"- 设置AI聊天Agent性别xxx" +
			"- 查看AI聊天Agent性别" +
			"- 重置AI聊天Agent性格性别\n" +
			"- 设置AI聊天分隔符</think>(留空则清除)\n" +
			"- 设置AI聊天(不)响应AT\n" +
			"- 设置AI聊天最大长度4096\n" +
			"- 设置AI聊天TopP 0.9\n" +
			"- 设置AI聊天(不)以AI语音输出\n" +
			"- 设置AI聊天努力度none(留空则清除)\n" +
			"- 测试AI聊天接口|模型ID(用当前地址/密钥发一次最小请求, 可临时指定模型)\n" +
			"- 查看AI聊天可用模型(向接口的 /models 拉取该密钥可用的模型ID)\n" +
			"- 查看AI聊天配置\n" +
			"- 重置AI聊天Agent\n" +
			"- 重置AI聊天\n" +
			"- 注: 概率/温度/语音/Agent/响应AT 与模型配置均为全局, 所有群共用\n",
	})
)

func init() {
	en.UsePreHandler(chat.EnsureConfig, func(ctx *zero.Ctx) bool {
		// EnsureConfig 在密钥为空时会把 AC 整体重置为默认值, 之前设置的接口地址/模型名
		// 会被一起覆盖。这里用已保存的配置还原, 保证「先设地址、再设密钥」也能生效。
		if chat.AC.Key == "" {
			if c, ok := ctx.State["manager"].(*ctrl.Control[*zero.Ctx]); ok {
				var saved chat.AgentConfig
				if err := c.GetExtra(&saved); err == nil && (saved.API != "" || saved.ModelName != "") {
					chat.AC = saved
				}
			}
		}
		k := zero.StateKeyPrefixKeep + "aichatcfg_stor__"
		if _, ok := ctx.State[k]; ok {
			return true
		}
		stor, err := chat.NewStorage(ctx, globalGID)
		if err != nil {
			logrus.Warnln("ERROR: ", err)
			return false
		}
		ctx.State[k] = stor
		return true
	})
	en.OnPrefix("设置AI聊天触发概率", zero.SuperUserPermission).SetBlock(true).
		Handle(saveBitmap(chat.BitmapRate, 0, 100))
	en.OnPrefix("设置AI聊天温度", zero.SuperUserPermission).SetBlock(true).
		Handle(saveBitmap(chat.BitmapTemp, 0, 100))
	en.OnPrefix("设置AI聊天接口类型", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetModelType(&chat.AC.Type))
	en.OnPrefix("设置AI聊天识图接口类型", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetModelType(&chat.AC.ImageType))
	en.OnPrefix("设置AI聊天Agent接口类型", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetModelType(&chat.AC.AgentType))
	en.OnPrefix("设置AI聊天接口地址", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.API))
	en.OnPrefix("设置AI聊天识图接口地址", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.ImageAPI))
	en.OnPrefix("设置AI聊天Agent接口地址", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.AgentAPI))
	en.OnPrefix("设置AI聊天密钥", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(saveChatKey)
	en.OnPrefix("设置AI聊天识图密钥", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.ImageKey))
	en.OnPrefix("设置AI聊天Agent密钥", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.AgentKey))
	en.OnPrefix("设置AI聊天模型名", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.ModelName))
	en.OnPrefix("设置AI聊天识图模型名", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.ImageModelName))
	en.OnPrefix("设置AI聊天Agent模型名", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.AgentModelName))
	en.OnPrefix("设置AI聊天系统提示词", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.SystemP))
	en.OnPrefix("设置AI聊天Agent性格", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.AgentChar), func(_ *zero.Ctx) {
			chat.AgentCharConfig.Chars = chat.AC.AgentChar
		})
	en.OnPrefix("设置AI聊天Agent性别", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.AgentSex), func(_ *zero.Ctx) {
			chat.AgentCharConfig.Sex = chat.AC.AgentSex
		})
	en.OnFullMatch("查看AI聊天系统提示词", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).Handle(func(ctx *zero.Ctx) {
		ctx.SendChain(message.Text(chat.AC.SystemP))
	})
	en.OnFullMatch("查看AI聊天Agent性格", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).Handle(func(ctx *zero.Ctx) {
		ctx.SendChain(message.Text(chat.AC.AgentChar))
	})
	en.OnFullMatch("重置AI聊天系统提示词", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).Handle(func(ctx *zero.Ctx) {
		c, ok := ctx.State["manager"].(*ctrl.Control[*zero.Ctx])
		if !ok {
			ctx.SendChain(message.Text("ERROR: no such plugin"))
			return
		}
		chat.AC.SystemP = chat.SystemPrompt
		err := c.SetExtra(&chat.AC)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: set extra err: ", err))
			return
		}
		ctx.SendChain(message.Text("成功"))
	})
	en.OnFullMatch("重置AI聊天Agent性格性别", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).Handle(func(ctx *zero.Ctx) {
		c, ok := ctx.State["manager"].(*ctrl.Control[*zero.Ctx])
		if !ok {
			ctx.SendChain(message.Text("ERROR: no such plugin"))
			return
		}
		chat.ResetAgentCharConfig()
		err := c.SetExtra(&chat.AC)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: set extra err: ", err))
			return
		}
		ctx.SendChain(message.Text("成功, 请重置AI聊天Agent"))
	})
	en.OnPrefix("设置AI聊天分隔符", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.Separator))
	en.OnRegex("^设置AI聊天(不)?响应AT$", zero.SuperUserPermission).SetBlock(true).
		Handle(saveBool(chat.BitmapNrat))
	en.OnRegex("^设置AI聊天(不)?支持系统提示词$", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetBool(&chat.AC.NoSystemP))
	en.OnRegex("^设置AI聊天(不)?使用Agent模式$", zero.SuperUserPermission).SetBlock(true).
		Handle(saveBool(chat.BitmapNagt))
	en.OnPrefix("设置AI聊天最大长度", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetUint(&chat.AC.MaxN))
	en.OnPrefix("设置AI聊天TopP", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetFloat32(&chat.AC.TopP))
	en.OnRegex("^设置AI聊天(不)?以AI语音输出$", zero.SuperUserPermission).SetBlock(true).
		Handle(saveBool(chat.BitmapNrec))
	en.OnPrefix("设置AI聊天努力度", chat.EnsureConfig, zero.OnlyPrivate, zero.SuperUserPermission).SetBlock(true).
		Handle(chat.NewExtraSetStr(&chat.AC.ReasoningEffort))
	en.OnPrefix("测试AI聊天接口", chat.EnsureConfig, zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			modn := strings.TrimSpace(ctx.State["args"].(string))
			ok, msg := verifyChatAPI(modn)
			if ok {
				ctx.SendChain(message.Text("✅ ", msg))
			} else {
				ctx.SendChain(message.Text("❌ ", msg))
			}
		})
	en.OnFullMatch("查看AI聊天可用模型", chat.EnsureConfig, zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			ok, msg := listAIModels()
			if ok {
				ctx.SendChain(message.Text("✅ ", msg))
			} else {
				ctx.SendChain(message.Text("❌ ", msg))
			}
		})
	en.OnFullMatch("查看AI聊天配置", chat.EnsureConfig, zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			stor, err := chat.NewStorage(ctx, globalGID)
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			ctx.SendChain(
				message.Text(
					"【AI聊天全局配置·群聊部分】\n",
					"• 触发概率：", int(stor.Rate()), "\n",
					"• 温度：", stor.Temp(), "\n",
					"• 以AI语音输出：", chat.ModelBool(!stor.NoRecord()), "\n",
					"• 使用Agent：", chat.ModelBool(!stor.NoAgent()), "\n",
					"• 响应@：", chat.ModelBool(!stor.NoReplyAt()), "\n",
				),
				message.Text("【AI聊天全局配置·模型部分】\n", &chat.AC),
			)
		})
	en.OnFullMatch("重置AI聊天Agent", chat.EnsureConfig, zero.SuperUserPermission).SetBlock(true).Handle(func(ctx *zero.Ctx) {
		chat.ResetAgents()
		ctx.SendChain(message.Text("成功"))
	})
	en.OnFullMatch("重置AI聊天", chat.EnsureConfig, zero.SuperUserPermission).SetBlock(true).Handle(func(ctx *zero.Ctx) {
		chat.ResetChat()
		ctx.SendChain(message.Text("成功"))
	})
}

// saveBitmap 把参数写入全局配置的连续位段。
// ctxext 自带版本按当前群写入, 这里统一写到 globalGID, 使配置全局生效。
func saveBitmap(bmp, minv, maxv int64) func(ctx *zero.Ctx) {
	return func(ctx *zero.Ctx) {
		args := strings.TrimSpace(ctx.State["args"].(string))
		if args == "" {
			ctx.SendChain(message.Text("ERROR: empty args"))
			return
		}
		r, err := strconv.ParseInt(args, 10, 64)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: parse int64 err: ", err))
			return
		}
		if r > maxv {
			r = maxv
		} else if r < minv {
			r = minv
		}
		stor, err := ctxext.NewStorage(ctx, globalGID)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if err = stor.Set(r, bmp).SaveTo(ctx, globalGID); err != nil {
			ctx.SendChain(message.Text("ERROR: set data err: ", err))
			return
		}
		ctx.SendChain(message.Text("成功(全局生效)"))
	}
}

// saveBool 语义与 ctxext.NewStorageSaveBoolHandler 相同, 但写入全局配置行。
// 第一个正则子匹配必须是 (不)?
func saveBool(bmp int64) func(ctx *zero.Ctx) {
	if bits.OnesCount64(uint64(bmp)) != 1 {
		panic("bool bmp must be 1-bit-long")
	}
	return func(ctx *zero.Ctx) {
		args := ctx.State["regex_matched"].([]string)
		isone := args[1] == "不"
		v := 0
		if isone {
			v = 1
		}
		stor, err := ctxext.NewStorage(ctx, globalGID)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if err = stor.Set(int64(v), bmp).SaveTo(ctx, globalGID); err != nil {
			ctx.SendChain(message.Text("ERROR: set data err: ", err))
			return
		}
		ctx.SendChain(message.Text("成功设置为", isone, "(全局生效)"))
	}
}

// saveChatKey 保存主密钥, 并立即用当前地址和模型发一次最小请求验证,
// 这样主人在私聊里就能马上知道这把 key 到底能不能用, 不用再去群里试。
func saveChatKey(ctx *zero.Ctx) {
	args := strings.TrimSpace(ctx.State["args"].(string))
	if args == "" {
		ctx.SendChain(message.Text("ERROR: empty args"))
		return
	}
	c, ok := ctx.State["manager"].(*ctrl.Control[*zero.Ctx])
	if !ok {
		ctx.SendChain(message.Text("ERROR: no such plugin"))
		return
	}
	chat.AC.Key = chat.ModelKey(args)
	if err := c.SetExtra(&chat.AC); err != nil {
		ctx.SendChain(message.Text("ERROR: set extra err: ", err))
		return
	}
	ctx.SendChain(message.Text("密钥已保存(全局生效), 正在用当前接口地址/模型名验证..."))
	if ok, msg := verifyChatAPI(""); ok {
		ctx.SendChain(message.Text("✅ ", msg))
	} else {
		ctx.SendChain(message.Text("❌ ", msg))
	}
}

// verifyChatAPI 用当前配置发一次最小请求, 判断接口地址/模型名/密钥是否真的可用。
// modn 为空时使用已保存的模型名, 也可以在命令后面临时指定模型ID做对比测试。
func verifyChatAPI(modn string) (bool, string) {
	if chat.AC.API == "" {
		return false, "接口地址为空, 请先发送「设置AI聊天接口地址xxx」"
	}
	if chat.AC.Key == "" {
		return false, "密钥为空, 请先发送「设置AI聊天密钥xxx」"
	}
	if modn == "" {
		modn = chat.AC.ModelName
	}
	if modn == "" {
		return false, "模型名为空, 请先发送「设置AI聊天模型名xxx」"
	}
	mod, err := chat.AC.Type.Protocol(modn, 0.2, 0.9, 16, chat.AC.ReasoningEffort)
	if err != nil {
		return false, "接口类型不支持: " + err.Error()
	}
	req := mod.User(model.NewContentText("ping"))
	x := deepinfra.NewAPI(chat.AC.API, string(chat.AC.Key))
	x.SetHTTPClient(&http.Client{Timeout: 25 * time.Second})
	if _, err = x.Request(req); err != nil {
		return false, aiTestContext(modn) + "\n" + describeAIError(err) + "\n也可发「查看AI聊天可用模型」拉取该密钥支持的真实模型ID"
	}
	return true, "验证通过\n" + aiTestContext(modn)
}

// aiTestContext 输出本次验证用的地址/模型/掩码密钥, 方便确认测的到底是哪套配置。
func aiTestContext(modn string) string {
	return fmt.Sprintf("地址: %s\n模型: %s\n密钥: %v", chat.AC.API, modn, chat.AC.Key)
}

// listAIModels 用当前密钥请求接口的 /models, 拉取该密钥真正可用的模型ID。
// 401 说明密钥或账号本身有问题; 200 则能把真实模型ID直接告诉主人。
func listAIModels() (bool, string) {
	if chat.AC.API == "" {
		return false, "接口地址为空, 请先发送「设置AI聊天接口地址xxx」"
	}
	if chat.AC.Key == "" {
		return false, "密钥为空, 请先发送「设置AI聊天密钥xxx」"
	}
	base := strings.TrimRight(chat.AC.API, "/")
	base = strings.TrimSuffix(base, "/chat/completions")
	modelsURL := base + "/models"
	req, err := http.NewRequest(http.MethodGet, modelsURL, nil)
	if err != nil {
		return false, "构造请求失败: " + err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+string(chat.AC.Key))
	resp, err := (&http.Client{Timeout: 25 * time.Second}).Do(req)
	if err != nil {
		return false, "请求模型列表失败: " + err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return false, aiTestContext(chat.AC.ModelName) + "\n请求 " + modelsURL + " 返回 " + resp.Status + ": " + truncateRunes(string(body), 200)
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || len(payload.Data) == 0 {
		return false, "没能从返回里解析出模型列表, 原始返回: " + truncateRunes(string(body), 300)
	}
	ids := make([]string, 0, 20)
	for _, d := range payload.Data {
		if d.ID == "" {
			continue
		}
		ids = append(ids, d.ID)
		if len(ids) >= 20 {
			break
		}
	}
	if len(ids) == 0 {
		return false, "接口返回的模型列表为空, 原始返回: " + truncateRunes(string(body), 300)
	}
	return true, fmt.Sprintf("密钥可用, 共 %d 个模型(最多显示20个):\n%s\n把要用的模型ID发给「设置AI聊天模型名xxx」即可",
		len(payload.Data), strings.Join(ids, "\n"))
}

// describeAIError 把接口报错翻译成中文, 便于直接定位问题。
func describeAIError(err error) string {
	s := err.Error()
	ls := strings.ToLower(s)
	switch {
	case strings.Contains(s, "401") || strings.Contains(ls, "invalid api key") ||
		strings.Contains(ls, "invalid_api_key") || strings.Contains(ls, "unauthorized"):
		return "密钥无效或已过期(401), 请去模型平台确认这把 key 还能用, 或重新生成后再发「设置AI聊天密钥xxx」。原始返回: " + truncateRunes(s, 240)
	case strings.Contains(s, "403"):
		return "权限不足(403), 这把密钥可能没有该模型的权限。原始返回: " + truncateRunes(s, 240)
	case strings.Contains(s, "404"):
		return "接口地址不存在(404), 请检查「设置AI聊天接口地址」是否为完整的 /chat/completions 地址。原始返回: " + truncateRunes(s, 240)
	case strings.Contains(s, "429"):
		return "请求过于频繁或额度已用尽(429), 稍后再试或检查账户余额。原始返回: " + truncateRunes(s, 240)
	case strings.Contains(s, "400"):
		return "密钥已通过, 但模型名或请求参数被拒(400), 多半是模型名不对。原始返回: " + truncateRunes(s, 240)
	case strings.Contains(ls, "timeout") || strings.Contains(ls, "deadline") ||
		strings.Contains(ls, "no such host") || strings.Contains(ls, "connection"):
		return "连接接口失败, 请检查接口地址与本机网络。原始返回: " + truncateRunes(s, 200)
	}
	return "验证失败: " + truncateRunes(s, 240)
}

func truncateRunes(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "..."
}
