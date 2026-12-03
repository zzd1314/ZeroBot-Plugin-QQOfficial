// Package recall 提供群管理员撤回机器人消息的功能：
// 管理员在群里发送「撤回」，机器人撤回自己在当前群最近一条发出的消息。
// 官方平台不提供入群消息的引用对象，因此按「最近一条机器人消息」定位。
package recall

import (
	"strings"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const helpText = `撤回
- 撤回：群管理员发送后，机器人撤回自己在当前群最近一条发出的消息
- 官方平台仅允许撤回机器人自己发送的消息，且有时效限制（超时会提示失败）
- 也可直接回复机器人消息并发送「撤回」`

func init() {
	en := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "管理员撤回机器人消息",
		Help:              helpText,
		PrivateDataFolder: "recall",
	})
	en.OnFullMatch("撤回").SetBlock(true).Handle(onRecall)
}

func onRecall(ctx *zero.Ctx) {
	if ctx.Event.GroupID == 0 {
		ctx.SendChain(message.Text("撤回命令只能在群聊中使用"))
		return
	}
	if !zero.AdminPermission(ctx) {
		ctx.SendChain(message.Text("仅群管理员或机器人主人可以撤回机器人消息"))
		return
	}
	mid, at, ok := official.LastOutboundMessage(ctx.Event.GroupID)
	if !ok {
		ctx.SendChain(message.Text("没有找到可撤回的机器人消息"))
		return
	}
	if time.Since(at) > 2*time.Minute {
		ctx.SendChain(message.Text("机器人最近一条消息已超过 2 分钟，平台可能不允许撤回，仍尝试执行…"))
	}
	rsp := ctx.CallAction("delete_msg", zero.Params{"message_id": mid})
	if rsp.RetCode != 0 {
		reason := strings.TrimSpace(rsp.Wording)
		if reason == "" {
			reason = strings.TrimSpace(rsp.Message)
		}
		if reason == "" {
			reason = "平台拒绝撤回"
		}
		ctx.SendChain(message.Text("撤回失败：" + reason))
		return
	}
	ctx.SendChain(message.Text("已撤回机器人最近一条消息"))
}
