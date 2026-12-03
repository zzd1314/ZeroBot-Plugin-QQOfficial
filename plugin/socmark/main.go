// Package socmark 手机性能排行：SoC/手机/显卡跑分排行、参数查询与对比
package socmark

import (
	"fmt"
	"strconv"
	"strings"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const helpText = `- SoC榜 [旗舰|高端|中端|入门]（安兔兔手机芯片天梯，合并转发）
- 手机榜 [CPU|GPU|总分]（安兔兔手机性能榜，合并转发）
- SoC 天玑9500（芯片参数 + 跑分；也可用「跑分 天玑9500」）
- SoC对比 天玑9500 骁龙8Elite（最多 3 款，合并转发）
- 手机 iPhone 17（参数、参考价与平台报价）
- 手机对比 iPhone 17 小米17（合并转发）
- DXO（影像排行）/ DXO iPhone（搜索）/ DXO 2（翻页）
- PPI 6.7 2712x1220（屏幕像素密度计算）
- 显卡榜（桌面显卡天梯）/ 显卡 5090（查天梯位置）
- CPU榜（桌面 CPU 天梯）
- 电脑CPU 14600K / 电脑显卡 4070（参数与价格）
- 收藏 SoC 天玑9500 / 收藏 手机 iPhone 17 / 收藏列表 / 取消收藏 1
数据来源：安兔兔、极客湾、快科技、DXOMARK、中关村在线。`

var en = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
	DisableOnDefault: false,
	Brief:            "手机性能排行",
	Help:             helpText,
	PublicDataFolder: "SocMark",
})

var dataDir string

func init() {
	dataDir = en.DataFolder()
	initFav()

	en.OnRegex(`^/?(?:手机性能|性能帮助)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdHelp)
	en.OnRegex(`(?i)^/?soc(?:榜|天梯)(?:\s*(\S+))?$`, zero.OnlyGroup).SetBlock(true).Handle(cmdSocRank)
	en.OnRegex(`^/?手机榜(?:\s*(\S+))?$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPhoneRank)
	en.OnRegex(`(?i)^/?soc对比\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdSocCompare)
	en.OnRegex(`(?i)^/?(?:soc|跑分|处理器)(?:详情)?\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdSocDetail)
	en.OnRegex(`^/?手机对比\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPhoneCompare)
	en.OnRegex(`^/?手机(?:详情|参数)?\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPhone)
	en.OnRegex(`(?i)^/?dxo(?:\s+(.+))?$`, zero.OnlyGroup).SetBlock(true).Handle(cmdDXO)
	en.OnRegex(`(?i)^/?ppi\s+(\S+)\s+(\S+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPPI)
	en.OnRegex(`^/?显卡榜(?:\s*(\d+))?$`, zero.OnlyGroup).SetBlock(true).Handle(cmdGPURank)
	en.OnRegex(`(?i)^/?cpu榜(?:\s*(\d+))?$`, zero.OnlyGroup).SetBlock(true).Handle(cmdCPURank)
	en.OnRegex(`^/?显卡(?:天梯)?\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdGPULookup)
	en.OnRegex(`(?i)^/?电脑cpu\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPCCPU)
	en.OnRegex(`^/?电脑显卡\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPCGPU)
	en.OnRegex(`^/?收藏\s+(\S+)\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdFavAdd)
	en.OnRegex(`^/?收藏列表$`, zero.OnlyGroup).SetBlock(true).Handle(cmdFavList)
	en.OnRegex(`^/?取消收藏\s*(\d+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdFavDel)
}

func reply(ctx *zero.Ctx, text string) {
	ctx.SendChain(message.Reply(ctx.Event.MessageID), message.Text(text))
}

func arg(ctx *zero.Ctx, idx int) string {
	m, ok := ctx.State["regex_matched"].([]string)
	if !ok || idx >= len(m) {
		return ""
	}
	return strings.TrimSpace(m[idx])
}

func msgNode(ctx *zero.Ctx, text string) message.Segment {
	return ctxext.FakeSenderForwardNode(ctx, message.Text(text))
}

// forward 以合并转发发送标题 + 若干正文节点
func forward(ctx *zero.Ctx, title string, nodes []message.Segment) {
	msg := message.Message{msgNode(ctx, title)}
	msg = append(msg, nodes...)
	ctx.SendGroupForwardMessage(ctx.Event.GroupID, msg)
}

func cmdHelp(ctx *zero.Ctx) {
	reply(ctx, "手机性能排行\n"+helpText)
}

func parsePage(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func cmdSocRank(ctx *zero.Ctx) {
	rows, err := socRank()
	if err != nil {
		reply(ctx, "获取安兔兔芯片榜失败："+err.Error())
		return
	}
	if len(rows) == 0 {
		reply(ctx, "暂时没有取到芯片排行数据，请稍后再试。")
		return
	}
	tier := strings.TrimSpace(arg(ctx, 1))
	if tier != "" {
		if key, ok := tierKey(tier); ok {
			filtered := make([]socScore, 0, len(rows))
			for _, r := range rows {
				if c, found := chipBySocName(r.Name); found && c.Meta.Tier == key {
					filtered = append(filtered, r)
				}
			}
			if len(filtered) > 0 {
				rows = filtered
			}
		}
	}
	title := fmt.Sprintf("安兔兔手机芯片天梯（%d 款，展示前 %d）", len(rows), minInt(len(rows), 50))
	if len(rows) > 50 {
		rows = rows[:50]
	}
	nodes := make([]message.Segment, 0, len(rows)/10+1)
	for i := 0; i < len(rows); i += 10 {
		end := i + 10
		if end > len(rows) {
			end = len(rows)
		}
		var b strings.Builder
		for _, r := range rows[i:end] {
			fmt.Fprintf(&b, "#%d %s\n", r.Rank, r.Name)
			if r.Cores != "" {
				fmt.Fprintf(&b, "    %s\n", r.Cores)
			}
			fmt.Fprintf(&b, "    CPU %d · GPU %d · 总分 %d\n", r.CPU, r.GPU, r.Total)
		}
		nodes = append(nodes, msgNode(ctx, strings.TrimRight(b.String(), "\n")))
	}
	forward(ctx, title, nodes)
}

func cmdPhoneRank(ctx *zero.Ctx) {
	rows, err := phoneRank()
	if err != nil {
		reply(ctx, "获取安兔兔手机性能榜失败："+err.Error())
		return
	}
	if len(rows) == 0 {
		reply(ctx, "暂时没有取到手机性能榜数据，请稍后再试。")
		return
	}
	by := strings.ToUpper(strings.TrimSpace(arg(ctx, 1)))
	label := "总分"
	switch by {
	case "CPU":
		label = "CPU"
	case "GPU":
		label = "GPU"
	case "MEM", "内存":
		label, by = "MEM", "MEM"
	case "UX":
		label = "UX"
	}
	rows = sortPhoneRows(rows, by)
	title := fmt.Sprintf("安兔兔手机性能榜（按 %s，%d 款，展示前 %d）", label, len(rows), minInt(len(rows), 50))
	if len(rows) > 50 {
		rows = rows[:50]
	}
	nodes := make([]message.Segment, 0, len(rows)/10+1)
	for i := 0; i < len(rows); i += 10 {
		end := i + 10
		if end > len(rows) {
			end = len(rows)
		}
		var b strings.Builder
		for _, r := range rows[i:end] {
			fmt.Fprintf(&b, "#%d %s\n", r.Rank, r.Name)
			if r.Spec != "" {
				fmt.Fprintf(&b, "    %s\n", r.Spec)
			}
			fmt.Fprintf(&b, "    CPU %d · GPU %d · MEM %d · UX %d\n", r.CPU, r.GPU, r.MEM, r.UX)
			fmt.Fprintf(&b, "    总分 %d\n", r.Total)
		}
		nodes = append(nodes, msgNode(ctx, strings.TrimRight(b.String(), "\n")))
	}
	forward(ctx, title, nodes)
}

func cmdSocDetail(ctx *zero.Ctx) {
	sendSocDetail(ctx, arg(ctx, 1))
}

func cmdSocCompare(ctx *zero.Ctx) {
	names := splitNames(arg(ctx, 1))
	if len(names) < 2 {
		reply(ctx, "用法：SoC对比 天玑9500 骁龙8Elite（最多 3 款）")
		return
	}
	if len(names) > 3 {
		names = names[:3]
	}
	chips := make([]chip, 0, len(names))
	for _, n := range names {
		c, ok := findChip(n)
		if !ok {
			reply(ctx, fmt.Sprintf("没有找到芯片「%s」，试试更短的关键词。", n))
			return
		}
		chips = append(chips, c)
	}
	title := "SoC 对比：" + strings.Join(names, " vs ")
	nodes := make([]message.Segment, 0, len(chips)+1)
	for _, c := range chips {
		nodes = append(nodes, msgNode(ctx, socText(c)))
	}
	nodes = append(nodes, msgNode(ctx, compareSocSummary(chips)))
	forward(ctx, title, nodes)
}

func cmdPhone(ctx *zero.Ctx) {
	sendPhoneDetail(ctx, arg(ctx, 1))
}

func cmdPhoneCompare(ctx *zero.Ctx) {
	names := splitNames(arg(ctx, 1))
	if len(names) < 2 {
		reply(ctx, "用法：手机对比 iPhone 17 小米17")
		return
	}
	if len(names) > 3 {
		names = names[:3]
	}
	sendPhoneCompare(ctx, names)
}

func cmdDXO(ctx *zero.Ctx) {
	param := strings.TrimSpace(arg(ctx, 1))
	devices, err := dxoList()
	if err != nil {
		reply(ctx, "获取 DXOMARK 数据失败："+err.Error())
		return
	}
	if param == "" || isDigits(param) {
		page := parsePage(param)
		per := 20
		start := (page - 1) * per
		if start >= len(devices) {
			reply(ctx, "已经到最后一页了。")
			return
		}
		end := start + per
		if end > len(devices) {
			end = len(devices)
		}
		title := fmt.Sprintf("DXOMARK 影像排行 第 %d 页（共 %d 款）", page, len(devices))
		nodes := make([]message.Segment, 0, 4)
		for i := start; i < end; i += 5 {
			j := i + 5
			if j > end {
				j = end
			}
			var b strings.Builder
			for k := i; k < j; k++ {
				d := devices[k]
				fmt.Fprintf(&b, "#%d %s\n", k+1, d.Name)
				fmt.Fprintf(&b, "    影像 %d", d.MobileScore)
				if d.Mobile != nil {
					fmt.Fprintf(&b, "（照片 %d / 视频 %d）", d.Mobile.Subscores.Photo, d.Mobile.Subscores.Video)
				}
				b.WriteString("\n")
				if d.DisplayScore > 0 {
					fmt.Fprintf(&b, "    屏幕 %d\n", d.DisplayScore)
				}
			}
			nodes = append(nodes, msgNode(ctx, strings.TrimRight(b.String(), "\n")))
		}
		forward(ctx, title, nodes)
		return
	}
	matches := searchDXO(devices, param)
	if len(matches) == 0 {
		reply(ctx, "DXOMARK 榜单里没有找到「"+param+"」。")
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "DXOMARK「%s」：\n", param)
	for _, d := range matches {
		fmt.Fprintf(&b, "%s：影像 %d", d.Name, d.MobileScore)
		if d.Mobile != nil {
			fmt.Fprintf(&b, "（照片 %d / 视频 %d", d.Mobile.Subscores.Photo, d.Mobile.Subscores.Video)
			if z := zoomScore(d.Mobile); z > 0 {
				fmt.Fprintf(&b, " / 变焦 %d", z)
			}
			b.WriteString("）")
		}
		if d.SelfieScore > 0 {
			fmt.Fprintf(&b, "，自拍 %d", d.SelfieScore)
		}
		if d.DisplayScore > 0 {
			fmt.Fprintf(&b, "，屏幕 %d", d.DisplayScore)
		}
		if d.LaunchDate != "" {
			fmt.Fprintf(&b, "，%s", monthOf(d.LaunchDate))
		}
		b.WriteString("\n")
	}
	reply(ctx, b.String())
}

func cmdPPI(ctx *zero.Ctx) {
	out, err := calcPPI(arg(ctx, 1), arg(ctx, 2))
	if err != nil {
		reply(ctx, "用法：PPI 6.7 2712x1220\n"+err.Error())
		return
	}
	reply(ctx, out)
}

func cmdGPURank(ctx *zero.Ctx) {
	sendLadder(ctx, "gpu", parsePage(arg(ctx, 1)))
}

func cmdCPURank(ctx *zero.Ctx) {
	sendLadder(ctx, "cpu", parsePage(arg(ctx, 1)))
}

func cmdGPULookup(ctx *zero.Ctx) {
	lookupLadder(ctx, "gpu", arg(ctx, 1))
}

func cmdPCCPU(ctx *zero.Ctx) {
	sendPartDetail(ctx, "cpu", arg(ctx, 1))
}

func cmdPCGPU(ctx *zero.Ctx) {
	sendPartDetail(ctx, "vga", arg(ctx, 1))
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
