// Package tuba 图吧助手：电脑配件详细信息、多平台价格、涨跌幅与装机清单
package tuba

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const helpText = `- 图吧搜索 [关键词] [类别]（查配件/手机；类别可为 CPU/散热器/主板/显卡/内存/硬盘/机箱/电源/手机）
- 搜索结果后直接回复序号（如 1）即可查看该商品详情
- 图吧详情 [关键词]（参数 + 京东/天猫/经销商报价 + 涨跌幅）
- 图吧比价 [关键词]（多平台价格对比）
- 图吧涨跌 [关键词]（1/7/30 日涨跌幅）
- 图吧登录（查看 ZOL 登录状态与配置方法）
- 装机 添加 [关键词] [×数量]（加入装机清单）
- 装机 移除 [序号] / 装机 清空
- 装机（查看清单与总价）
数据来源：中关村在线，价格仅供参考。`

var en = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
	DisableOnDefault: false,
	Brief:            "图吧助手",
	Help:             helpText,
	PublicDataFolder: "Tuba",
})

var dataDir string

func init() {
	dataDir = en.DataFolder()
	initCatalog()
	initHistory()
	initPlans()
	if !strings.Contains(os.Args[0], ".test") {
		go func() {
			warmCatalog()
			for {
				expandSources()
				catMu.RLock()
				done := catCache.SourceDone
				catMu.RUnlock()
				if done {
					return
				}
				// 被 ZOL 拦截时稍后再续抓，逐步补全长尾配件
				time.Sleep(10 * time.Minute)
			}
		}()
	}

	en.OnRegex(`^/?图吧(?:帮助)?$`, zero.OnlyGroup).SetBlock(true).Handle(cmdHelp)
	en.OnRegex(`^/?图吧搜索\s*(.*)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdSearch)
	en.OnRegex(`^\s*(\d{1,2})\s*$`, zero.OnlyGroup).Handle(cmdPick)
	en.OnRegex(`^/?图吧详情\s*(.*)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdDetail)
	en.OnRegex(`^/?图吧(?:比价|价格)\s*(.*)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdCompare)
	en.OnRegex(`^/?图吧涨跌\s*(.*)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdChange)
	en.OnRegex(`^/?图吧登录$`, zero.OnlyGroup).SetBlock(true).Handle(cmdLogin)
	en.OnRegex(`^/?装机\s*(?:添加|加)\s+(.+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPlanAdd)
	en.OnRegex(`^/?装机\s*(?:移除|删除|删)\s*(\d+)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPlanRemove)
	en.OnRegex(`^/?装机\s*(?:清空|重置)$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPlanClear)
	en.OnRegex(`^/?装机(?:\s*清单|\s*列表)?$`, zero.OnlyGroup).SetBlock(true).Handle(cmdPlanShow)
}

func reply(ctx *zero.Ctx, text string) {
	ctx.SendChain(message.Reply(ctx.Event.MessageID), message.Text(text))
}

func arg(ctx *zero.Ctx, idx int) string {
	m := ctx.State["regex_matched"].([]string)
	if idx < len(m) {
		return strings.TrimSpace(m[idx])
	}
	return ""
}

// parseKeyword 拆分「关键词 + 类别」
func parseKeyword(raw string) (kw, cat string) {
	raw = strings.TrimSpace(raw)
	fields := strings.Fields(raw)
	switch {
	case len(fields) == 0:
		return "", ""
	case len(fields) == 1:
		if k, ok := catAlias(fields[0]); ok {
			return "", k
		}
		return fields[0], ""
	default:
		if k, ok := catAlias(fields[len(fields)-1]); ok {
			return strings.Join(fields[:len(fields)-1], " "), k
		}
		return raw, ""
	}
}

var qtyRe = regexp.MustCompile(`(?i)^(.+?)\s*[×x]\s*(\d+)\s*$`)

func splitQty(s string) (string, int) {
	s = strings.TrimSpace(s)
	if m := qtyRe.FindStringSubmatch(s); m != nil {
		if n, err := strconv.Atoi(m[2]); err == nil && n > 0 && n <= 99 {
			return strings.TrimSpace(m[1]), n
		}
	}
	return s, 1
}

// resolveItem 搜索并取最匹配的一件配件
func resolveItem(ctx *zero.Ctx, raw string) (Item, bool) {
	kw, cat := parseKeyword(raw)
	if kw == "" {
		return Item{}, false
	}
	res := searchAll(kw, cat, 1)
	if len(res) == 0 {
		return Item{}, false
	}
	return res[0], true
}

func cmdHelp(ctx *zero.Ctx) {
	reply(ctx, "图吧助手\n"+helpText+"\n\n首次使用会自动建立配件索引，稍等片刻即可。")
}

func cmdLogin(ctx *zero.Ctx) {
	if ck := zolCookie(); ck != "" {
		reply(ctx, fmt.Sprintf("已配置 ZOL 登录状态（Cookie 长度 %d），站内搜索会优先使用登录态。", len(ck)))
		return
	}
	reply(ctx, "未配置 ZOL 登录状态。\n配置方法：在浏览器登录中关村在线 → F12 → 网络 → 打开任意 detail.zol.com.cn 页面 → 复制请求头里的 Cookie → 粘贴到 data/Tuba/cookie.txt。\n保存后无需重启，下一条搜索会自动生效。")
}

// 搜索结果序号会话：记录每个群内每位成员最近一次搜索的列表，便于直接回复序号查看详情
const pickTTL = 10 * time.Minute

type pickSession struct {
	items []Item
	at    time.Time
}

var (
	pickMu   sync.Mutex
	pickList = map[string]pickSession{}
)

func pickKey(ctx *zero.Ctx) string {
	return fmt.Sprintf("%d:%d", ctx.Event.GroupID, ctx.Event.UserID)
}

func rememberSearch(ctx *zero.Ctx, items []Item) {
	if len(items) == 0 {
		return
	}
	now := time.Now()
	k := pickKey(ctx)
	pickMu.Lock()
	for key, s := range pickList {
		if now.Sub(s.at) > pickTTL {
			delete(pickList, key)
		}
	}
	pickList[k] = pickSession{items: items, at: now}
	pickMu.Unlock()
}

// cmdPick 回复序号，直接查看搜索结果中对应商品的详情
func cmdPick(ctx *zero.Ctx) {
	n, err := strconv.Atoi(arg(ctx, 1))
	if err != nil || n <= 0 {
		return
	}
	pickMu.Lock()
	s, ok := pickList[pickKey(ctx)]
	pickMu.Unlock()
	if !ok || time.Since(s.at) > pickTTL || n > len(s.items) {
		return
	}
	sendDetail(ctx, s.items[n-1])
}

func cmdSearch(ctx *zero.Ctx) {
	kw, cat := parseKeyword(arg(ctx, 1))
	var res []Item
	if kw == "" && cat != "" {
		res = listCatalog(cat, 10)
	} else {
		if kw == "" {
			reply(ctx, "用法：图吧搜索 14600K\n也可以指定类别：图吧搜索 4070 显卡、图吧搜索 iPhone 15 手机")
			return
		}
		res = searchAll(kw, cat, 8)
	}
	if len(res) == 0 {
		reply(ctx, "没有找到相关商品，试试更短的关键词，例如「14600K」「4070」「B760」「iPhone 15」。")
		return
	}
	var b strings.Builder
	if kw == "" {
		fmt.Fprintf(&b, "【%s】热门商品\n", catLabel(cat))
	} else {
		fmt.Fprintf(&b, "图吧搜索「%s」：找到 %d 条\n", kw, len(res))
	}
	for i, it := range res {
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, catLabel(it.Cat), it.Name)
		if it.Price > 0 {
			fmt.Fprintf(&b, "   ¥%d · %s\n", it.Price, it.Vendor)
		} else {
			fmt.Fprintf(&b, "   暂无参考价 · %s\n", it.Vendor)
		}
	}
	b.WriteString("\n直接回复序号（如 1）查看该商品的参数与平台报价。")
	reply(ctx, b.String())
	rememberSearch(ctx, res)
}

func cmdDetail(ctx *zero.Ctx) {
	it, ok := resolveItem(ctx, arg(ctx, 1))
	if !ok {
		reply(ctx, "没有找到相关商品，请用「图吧搜索 关键词」先查一下。")
		return
	}
	sendDetail(ctx, it)
}

func sendDetail(ctx *zero.Ctx, it Item) {
	d, err := getDetail(it)
	if err != nil {
		d = &Detail{ID: it.ID, Name: it.Name, Cat: it.Cat, Vendor: it.Vendor, RefPrice: it.Price, Image: it.Image}
	}
	data, rerr := renderDetailCard(d, it)
	if rerr != nil {
		reply(ctx, detailText(d, it))
		return
	}
	caption := detailText(d, it)
	ctx.SendChain(message.Reply(ctx.Event.MessageID), message.ImageBytes(data), message.Text(caption))
}

func detailText(d *Detail, it Item) string {
	name := d.Name
	if name == "" {
		name = it.Name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【%s】%s", catLabel(d.Cat), name)
	if d.Vendor != "" {
		fmt.Fprintf(&b, "（%s）", d.Vendor)
	}
	b.WriteString("\n")
	if d.RefPrice > 0 {
		fmt.Fprintf(&b, "参考价：¥%d\n", d.RefPrice)
	}
	for _, p := range d.Platforms {
		fmt.Fprintf(&b, "%s：¥%d\n", p.Name, p.Price)
	}
	if d.DealerLow > 0 {
		fmt.Fprintf(&b, "经销商：¥%d-%d", d.DealerLow, d.DealerHigh)
		if d.DealerCount > 0 {
			fmt.Fprintf(&b, "（%d家）", d.DealerCount)
		}
		b.WriteString("\n")
	}
	pts := historyPoints(d.ID)
	for _, c := range []struct {
		label string
		days  int
	}{{"1日", 1}, {"7日", 7}, {"30日", 30}} {
		if pct, base, ok := pctChange(pts, c.days, time.Now()); ok {
			fmt.Fprintf(&b, "%s：%+.2f%%（基准 ¥%d）\n", c.label, pct, base)
		} else {
			fmt.Fprintf(&b, "%s：暂无数据\n", c.label)
		}
	}
	if len(d.Params) > 0 {
		b.WriteString("主要参数：\n")
		n := len(d.Params)
		if n > 8 {
			n = 8
		}
		for _, p := range d.Params[:n] {
			fmt.Fprintf(&b, "· %s：%s\n", p.Key, p.Value)
		}
	}
	b.WriteString("参考价来自中关村在线，实际成交价以平台为准。")
	return b.String()
}

func cmdCompare(ctx *zero.Ctx) {
	it, ok := resolveItem(ctx, arg(ctx, 1))
	if !ok {
		reply(ctx, "没有找到相关商品，请用「图吧搜索 关键词」先查一下。")
		return
	}
	d, err := getDetail(it)
	if err != nil {
		reply(ctx, fmt.Sprintf("获取报价失败：%v", err))
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【多平台比价】%s\n", it.Name)
	if d.RefPrice > 0 {
		fmt.Fprintf(&b, "参考价：¥%d\n", d.RefPrice)
	}
	for _, p := range d.Platforms {
		fmt.Fprintf(&b, "%s：¥%d", p.Name, p.Price)
		if p.URL != "" {
			fmt.Fprintf(&b, "\n    %s", shortURL(p.URL))
		}
		b.WriteString("\n")
	}
	if d.DealerLow > 0 {
		fmt.Fprintf(&b, "经销商：¥%d-%d", d.DealerLow, d.DealerHigh)
		if d.DealerCount > 0 {
			fmt.Fprintf(&b, "（%d家）", d.DealerCount)
		}
		b.WriteString("\n")
	}
	if len(d.Platforms) == 0 && d.DealerLow == 0 {
		b.WriteString("暂无电商/经销商报价，只有参考价。\n")
	} else {
		lowName, lowPrice := "参考价", d.RefPrice
		for _, p := range d.Platforms {
			if p.Price > 0 && (lowPrice == 0 || p.Price < lowPrice) {
				lowName, lowPrice = p.Name, p.Price
			}
		}
		if lowPrice > 0 {
			fmt.Fprintf(&b, "当前最低：%s ¥%d\n", lowName, lowPrice)
		}
	}
	b.WriteString("注意：不同平台可能含不同赠品/优惠，价格仅供参考。")
	reply(ctx, b.String())
}

func shortURL(u string) string {
	if len(u) > 96 {
		return u[:96] + "…"
	}
	return u
}

func cmdChange(ctx *zero.Ctx) {
	it, ok := resolveItem(ctx, arg(ctx, 1))
	if !ok {
		reply(ctx, "没有找到相关商品，请用「图吧搜索 关键词」先查一下。")
		return
	}
	d, err := getDetail(it)
	if err != nil {
		d = &Detail{ID: it.ID, Name: it.Name, Cat: it.Cat, RefPrice: it.Price}
	}
	cur := d.RefPrice
	if cur <= 0 {
		if p, _, ok := latestSnapshot(it.ID); ok {
			cur = p
		}
	}
	if cur <= 0 {
		cur = it.Price
	}
	pts := historyPoints(it.ID)
	if cur > 0 {
		recordSnapshot(it.ID, cur)
		pts = historyPoints(it.ID)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【涨跌幅】%s\n", it.Name)
	if cur > 0 {
		fmt.Fprintf(&b, "当前价格：¥%d\n", cur)
	} else {
		b.WriteString("当前价格：暂无\n")
	}
	if p, date, ok := latestSnapshot(it.ID); ok {
		fmt.Fprintf(&b, "最新记录：¥%d（%s）\n", p, date)
	}
	for _, c := range []struct {
		label string
		days  int
	}{{"1日", 1}, {"7日", 7}, {"30日", 30}} {
		if pct, base, ok := pctChange(pts, c.days, time.Now()); ok {
			fmt.Fprintf(&b, "%s：%+.2f%%（基准 ¥%d）\n", c.label, pct, base)
		} else {
			fmt.Fprintf(&b, "%s：暂无数据\n", c.label)
		}
	}
	fmt.Fprintf(&b, "已记录 %d 个价格点。插件会每日自动记录价格，积累后即可查看长期涨跌。", len(pts))
	reply(ctx, b.String())
}

func cmdPlanAdd(ctx *zero.Ctx) {
	raw, qty := splitQty(arg(ctx, 1))
	it, ok := resolveItem(ctx, raw)
	if !ok {
		reply(ctx, "没有找到相关商品，请用「图吧搜索 关键词」先查一下。")
		return
	}
	_, kinds := addPlan(int64(ctx.Event.UserID), it, qty)
	entries := getPlan(int64(ctx.Event.UserID))
	var b strings.Builder
	b.WriteString("已加入装机清单：\n")
	fmt.Fprintf(&b, "[%s] %s ¥%d ×%d\n", catLabel(it.Cat), it.Name, it.Price, qty)
	fmt.Fprintf(&b, "清单共 %d 种 %d 件，合计 ¥%d", kinds, planItemCount(entries), planTotal(entries))
	reply(ctx, b.String())
}

func cmdPlanRemove(ctx *zero.Ctx) {
	idx, err := strconv.Atoi(arg(ctx, 1))
	if err != nil {
		reply(ctx, "用法：装机 移除 序号（序号见「装机」清单）")
		return
	}
	e, ok := removePlan(int64(ctx.Event.UserID), idx)
	if !ok {
		reply(ctx, fmt.Sprintf("清单里没有第 %d 项", idx))
		return
	}
	entries := getPlan(int64(ctx.Event.UserID))
	reply(ctx, fmt.Sprintf("已移除 [%s] %s\n剩余 %d 种 %d 件，合计 ¥%d",
		catLabel(e.Cat), e.Name, len(entries), planItemCount(entries), planTotal(entries)))
}

func cmdPlanClear(ctx *zero.Ctx) {
	n := clearPlan(int64(ctx.Event.UserID))
	reply(ctx, fmt.Sprintf("已清空装机清单（%d 种配件）", n))
}

func cmdPlanShow(ctx *zero.Ctx) {
	entries := getPlan(int64(ctx.Event.UserID))
	if len(entries) == 0 {
		reply(ctx, "装机清单还是空的。\n发送「装机 添加 14600K」开始装机，支持写成「装机 添加 4070 ×2」。")
		return
	}
	// 刷新为索引里的最新参考价
	for i := range entries {
		if p := priceByID(entries[i].ID, 0); p > 0 {
			entries[i].Price = p
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "装机清单（%d 种 / %d 件）\n", len(entries), planItemCount(entries))
	for i, e := range entries {
		price := "暂无报价"
		if e.Price > 0 {
			price = fmt.Sprintf("¥%d", e.Price)
		}
		sub := ""
		if e.Price > 0 {
			sub = fmt.Sprintf(" = ¥%d", e.Price*e.Qty)
		}
		fmt.Fprintf(&b, "%d. [%s] %s  %s ×%d%s\n", i+1, catLabel(e.Cat), e.Name, price, e.Qty, sub)
	}
	b.WriteString("——\n")
	fmt.Fprintf(&b, "合计：¥%d\n", planTotal(entries))
	b.WriteString("如需调整：装机 添加 关键词、装机 移除 序号、装机 清空")
	reply(ctx, b.String())
}
