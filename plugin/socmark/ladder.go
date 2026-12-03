package socmark

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

type ladderTier struct {
	Models []string `json:"models"`
}

type ladderData struct {
	Updated string       `json:"updated"`
	Tiers   []ladderTier `json:"tiers"`
}

const (
	gpuLadderURL = "https://www.mydrivers.com/zhuanti/tianti/gpu/"
	cpuLadderURL = "https://www.mydrivers.com/zhuanti/tianti/cpu/"
)

var (
	gpuLadderBox cacheBox[ladderData]
	cpuLadderBox cacheBox[ladderData]

	reUpdated = regexp.MustCompile(`更新日期：\s*([^<\s]+)`)
)

func ladderOf(kind string) (ladderData, error) {
	if kind == "cpu" {
		return cpuLadderBox.get("cpu_ladder.json", 24*time.Hour, func() (ladderData, error) {
			body, err := httpGet(cpuLadderURL)
			if err != nil {
				return ladderData{}, err
			}
			return parseLadder(string(body)), nil
		})
	}
	return gpuLadderBox.get("gpu_ladder.json", 24*time.Hour, func() (ladderData, error) {
		body, err := httpGet(gpuLadderURL)
		if err != nil {
			return ladderData{}, err
		}
		return parseLadder(string(body)), nil
	})
}

func parseLadder(page string) ladderData {
	out := ladderData{}
	if m := reUpdated.FindStringSubmatch(page); m != nil {
		out.Updated = strings.TrimSpace(m[1])
	}
	rows := reTR.FindAllStringSubmatch(page, -1)
	seen := map[string]bool{}
	for _, rm := range rows {
		row := rm[1]
		if !strings.Contains(row, "<a") {
			continue
		}
		cells := reTD.FindAllStringSubmatch(row, -1)
		if len(cells) < 7 {
			continue
		}
		var models []string
		for _, cm := range cells {
			cell := cm[1]
			anchors := reAnchor.FindAllStringSubmatch(cell, -1)
			var texts []string
			if len(anchors) > 0 {
				for _, a := range anchors {
					texts = append(texts, cleanHTML(a[1]))
				}
			} else {
				for _, part := range reBR.Split(cell, -1) {
					texts = append(texts, cleanHTML(part))
				}
			}
			for _, t := range texts {
				if !isModelName(t) || seen[t] {
					continue
				}
				seen[t] = true
				models = append(models, t)
			}
		}
		if len(models) == 0 {
			continue
		}
		out.Tiers = append(out.Tiers, ladderTier{Models: models})
	}
	return out
}

func isModelName(s string) bool {
	if s == "" || s == "-" || strings.Contains(s, "高性能中性能低性能") {
		return false
	}
	if strings.Contains(s, "更新日期") || strings.Contains(s, "纠错") {
		return false
	}
	if strings.Contains(s, "天梯") || strings.Contains(s, "排行榜") {
		return false
	}
	return true
}

func sendLadder(ctx *zero.Ctx, kind string, page int) {
	data, err := ladderOf(kind)
	if err != nil {
		reply(ctx, "获取天梯数据失败："+err.Error())
		return
	}
	if len(data.Tiers) == 0 {
		reply(ctx, "暂时没有取到天梯数据，请稍后再试。")
		return
	}
	name := "桌面显卡天梯"
	if kind == "cpu" {
		name = "桌面 CPU 天梯"
	}
	per := 8
	totalPages := (len(data.Tiers) + per - 1) / per
	if page > totalPages {
		reply(ctx, fmt.Sprintf("已经到最后一页了（共 %d 页）。", totalPages))
		return
	}
	title := fmt.Sprintf("%s 第 %d/%d 页", name, page, totalPages)
	if data.Updated != "" {
		title = fmt.Sprintf("%s（更新 %s）第 %d/%d 页", name, data.Updated, page, totalPages)
	}
	start := (page - 1) * per
	end := start + per
	if end > len(data.Tiers) {
		end = len(data.Tiers)
	}
	nodes := make([]message.Segment, 0, 2)
	var b strings.Builder
	for i := start; i < end; i++ {
		fmt.Fprintf(&b, "第%d梯队：%s\n", i+1, strings.Join(data.Tiers[i].Models, " / "))
		if b.Len() > 1200 {
			nodes = append(nodes, msgNode(ctx, strings.TrimRight(b.String(), "\n")))
			b.Reset()
		}
	}
	if b.Len() > 0 {
		nodes = append(nodes, msgNode(ctx, strings.TrimRight(b.String(), "\n")))
	}
	forward(ctx, title, nodes)
}

func lookupLadder(ctx *zero.Ctx, kind, kw string) {
	data, err := ladderOf(kind)
	if err != nil {
		reply(ctx, "获取天梯数据失败："+err.Error())
		return
	}
	q := normName(kw)
	if q == "" {
		reply(ctx, "用法：显卡 5090")
		return
	}
	type hit struct {
		tier  int
		model string
	}
	var hits []hit
	for i, t := range data.Tiers {
		for _, m := range t.Models {
			if strings.Contains(normName(m), q) {
				hits = append(hits, hit{i, m})
			}
		}
	}
	if len(hits) == 0 {
		reply(ctx, fmt.Sprintf("天梯里没有找到「%s」。\n可以试试「电脑显卡 %s」查参数与价格。", kw, kw))
		return
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].tier != hits[j].tier {
			return hits[i].tier < hits[j].tier
		}
		return len(hits[i].model) < len(hits[j].model)
	})
	h := hits[0]
	label := "显卡"
	if kind == "cpu" {
		label = "CPU"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【%s天梯】%s\n", label, h.model)
	fmt.Fprintf(&b, "位置：第 %d 梯队（共 %d 梯队）\n", h.tier+1, len(data.Tiers))
	fmt.Fprintf(&b, "同梯队：%s\n", strings.Join(data.Tiers[h.tier].Models, " / "))
	if h.tier > 0 {
		fmt.Fprintf(&b, "上一梯队：%s\n", strings.Join(data.Tiers[h.tier-1].Models, " / "))
	}
	if h.tier+1 < len(data.Tiers) {
		fmt.Fprintf(&b, "下一梯队：%s\n", strings.Join(data.Tiers[h.tier+1].Models, " / "))
	}
	if data.Updated != "" {
		fmt.Fprintf(&b, "天梯更新时间：%s\n", data.Updated)
	}
	b.WriteString("数据来源：快科技天梯图")
	reply(ctx, b.String())
}
