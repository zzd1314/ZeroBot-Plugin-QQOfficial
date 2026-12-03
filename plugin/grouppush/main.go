// Package grouppush 向指定群发送主动消息（仅超级用户）。
package grouppush

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
)

const helpText = "- 发送群消息 <群ID> <内容>\n" +
	"群ID 可用日志中收到的群号，或 official.group_map 中配置的真实群号\n" +
	"只能发给机器人收到过消息的群；主动消息受平台频率与额度限制"

func init() {
	engine := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault: false,
		Brief:            "向指定群发送主动消息（超管）",
		Help:             helpText,
	})

	engine.OnPrefix("发送群消息", zero.SuperUserPermission).SetBlock(true).Limit(ctxext.LimitByUser).
		Handle(func(ctx *zero.Ctx) {
			args, _ := ctx.State["args"].(string)
			args = strings.TrimSpace(args)
			idx := strings.IndexFunc(args, unicode.IsSpace)
			if idx <= 0 {
				ctx.SendChain(message.Text("用法：发送群消息 <群ID> <内容>\n" + helpText))
				return
			}
			gid, err := strconv.ParseInt(args[:idx], 10, 64)
			if err != nil || gid <= 0 {
				ctx.SendChain(message.Text("群ID 必须是正整数，例如：发送群消息 7982955663230582221 测试"))
				return
			}
			content := strings.TrimSpace(args[idx:])
			if content == "" {
				ctx.SendChain(message.Text("内容不能为空。\n用法：发送群消息 <群ID> <内容>"))
				return
			}
			if id := ctx.SendGroupMessage(gid, message.Text(content)); id == 0 {
				ctx.SendChain(message.Text(fmt.Sprintf(
					"发送失败：群 %d 不在已知群列表，或主动消息额度/权限不足。\n"+
						"请确认机器人收到过该群消息，或在 official.group_map 中配置了真实群号。", gid)))
				return
			}
			ctx.SendChain(message.Text(fmt.Sprintf("已向群 %d 发送主动消息", gid)))
		})
}
