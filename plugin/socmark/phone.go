package socmark

import (
	"fmt"
	"strings"

	"github.com/FloatTech/ZeroBot-Plugin/plugin/tuba"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

var phoneParamKeys = []string{
	"上市日期", "屏幕尺寸", "分辨率", "屏幕类型", "CPU型号", "CPU频率", "核心数",
	"GPU型号", "RAM容量", "ROM容量", "电池容量", "充电", "后置摄像头", "前置摄像头",
	"摄像头数量", "重量", "厚度", "操作系统",
}

func sendPhoneDetail(ctx *zero.Ctx, kw string) {
	if strings.TrimSpace(kw) == "" {
		reply(ctx, "用法：手机 iPhone 17")
		return
	}
	items := tuba.SearchItems(kw, "phone", 6)
	if len(items) == 0 {
		reply(ctx, "没有找到手机「"+kw+"」，试试更短的关键词。")
		return
	}
	it := items[0]
	d, err := tuba.ItemDetail(it)
	if err != nil {
		d = &tuba.Detail{ID: it.ID, Name: it.Name, Cat: it.Cat, Vendor: it.Vendor, RefPrice: it.Price}
	}
	text := phoneText(d, it, 14)
	if len(items) > 1 {
		alts := make([]string, 0, 4)
		for _, o := range items[1:] {
			alts = append(alts, o.Name)
			if len(alts) >= 4 {
				break
			}
		}
		if len(alts) > 0 {
			text += "\n其他匹配：" + strings.Join(alts, "、")
		}
	}
	reply(ctx, text)
}

func sendPhoneCompare(ctx *zero.Ctx, names []string) {
	type entry struct {
		it tuba.Item
		d  *tuba.Detail
	}
	entries := make([]entry, 0, len(names))
	for _, name := range names {
		items := tuba.SearchItems(name, "phone", 1)
		if len(items) == 0 {
			reply(ctx, "没有找到手机「"+name+"」，试试更完整的型号。")
			return
		}
		it := items[0]
		d, err := tuba.ItemDetail(it)
		if err != nil {
			d = &tuba.Detail{ID: it.ID, Name: it.Name, Cat: it.Cat, Vendor: it.Vendor, RefPrice: it.Price}
		}
		entries = append(entries, entry{it, d})
	}
	title := "手机对比：" + strings.Join(names, " vs ")
	nodes := make([]message.Segment, 0, len(entries)+1)
	for _, e := range entries {
		nodes = append(nodes, msgNode(ctx, phoneText(e.d, e.it, 10)))
	}
	var b strings.Builder
	b.WriteString("【价格对比】\n")
	for _, e := range entries {
		price := e.d.RefPrice
		if price <= 0 {
			price = e.it.Price
		}
		if price > 0 {
			fmt.Fprintf(&b, "%s：¥%d\n", e.d.Name, price)
		} else {
			fmt.Fprintf(&b, "%s：暂无参考价\n", e.d.Name)
		}
	}
	b.WriteString("参数与价格来自中关村在线，实际成交价以平台为准。")
	nodes = append(nodes, msgNode(ctx, strings.TrimRight(b.String(), "\n")))
	forward(ctx, title, nodes)
}

func phoneText(d *tuba.Detail, it tuba.Item, paramLimit int) string {
	name := d.Name
	if name == "" {
		name = it.Name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【手机】%s", name)
	if d.Vendor != "" {
		fmt.Fprintf(&b, "（%s）", d.Vendor)
	}
	b.WriteString("\n")
	price := d.RefPrice
	if price <= 0 {
		price = it.Price
	}
	if price > 0 {
		fmt.Fprintf(&b, "参考价：¥%d\n", price)
	}
	if len(d.Platforms) > 0 {
		n := len(d.Platforms)
		if n > 3 {
			n = 3
		}
		parts := make([]string, 0, n)
		for _, p := range d.Platforms[:n] {
			parts = append(parts, fmt.Sprintf("%s ¥%d", p.Name, p.Price))
		}
		fmt.Fprintf(&b, "平台：%s\n", strings.Join(parts, " / "))
	}
	if sc, ok := findPhoneScore(name); ok {
		fmt.Fprintf(&b, "安兔兔：CPU %d · GPU %d · 总分 %d（第 %d 名）\n", sc.CPU, sc.GPU, sc.Total, sc.Rank)
	}
	params := pickParams(d.Params, phoneParamKeys, paramLimit)
	if len(params) > 0 {
		b.WriteString("主要参数：\n")
		for _, p := range params {
			fmt.Fprintf(&b, "· %s：%s\n", p.Key, p.Value)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func pickParams(all []tuba.Param, keys []string, limit int) []tuba.Param {
	out := make([]tuba.Param, 0, limit)
	used := make(map[int]bool)
	for _, key := range keys {
		if len(out) >= limit {
			break
		}
		for i, p := range all {
			if used[i] {
				continue
			}
			if strings.Contains(p.Key, key) && strings.TrimSpace(p.Value) != "" {
				out = append(out, p)
				used[i] = true
				break
			}
		}
	}
	if len(out) < 6 {
		for i, p := range all {
			if len(out) >= limit {
				break
			}
			if used[i] || strings.TrimSpace(p.Value) == "" {
				continue
			}
			out = append(out, p)
			used[i] = true
		}
	}
	return out
}

func sendPartDetail(ctx *zero.Ctx, cat, kw string) {
	if strings.TrimSpace(kw) == "" {
		if cat == "cpu" {
			reply(ctx, "用法：电脑CPU 14600K")
		} else {
			reply(ctx, "用法：电脑显卡 4070")
		}
		return
	}
	items := tuba.SearchItems(kw, cat, 4)
	if len(items) == 0 {
		reply(ctx, "没有找到「"+kw+"」，试试更短的关键词。")
		return
	}
	it := items[0]
	d, err := tuba.ItemDetail(it)
	if err != nil {
		d = &tuba.Detail{ID: it.ID, Name: it.Name, Cat: it.Cat, Vendor: it.Vendor, RefPrice: it.Price}
	}
	var b strings.Builder
	label := "CPU"
	if cat == "vga" {
		label = "显卡"
	}
	fmt.Fprintf(&b, "【%s】%s", label, d.Name)
	if d.Vendor != "" {
		fmt.Fprintf(&b, "（%s）", d.Vendor)
	}
	b.WriteString("\n")
	if d.RefPrice > 0 {
		fmt.Fprintf(&b, "参考价：¥%d\n", d.RefPrice)
	}
	if len(d.Platforms) > 0 {
		parts := make([]string, 0, 3)
		for i, p := range d.Platforms {
			if i >= 3 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s ¥%d", p.Name, p.Price))
		}
		fmt.Fprintf(&b, "平台：%s\n", strings.Join(parts, " / "))
	}
	params := pickParams(d.Params, []string{"核心", "线程", "频率", "加速", "缓存", "工艺", "接口", "显存", "位宽", "带宽", "功耗", "供电"}, 10)
	if len(params) > 0 {
		b.WriteString("主要参数：\n")
		for _, p := range params {
			fmt.Fprintf(&b, "· %s：%s\n", p.Key, p.Value)
		}
	}
	b.WriteString("参数与价格来自中关村在线。")
	reply(ctx, strings.TrimRight(b.String(), "\n"))
}
