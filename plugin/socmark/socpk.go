package socmark

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lithammer/fuzzysearch/fuzzy"
	zero "github.com/wdvxdr1123/ZeroBot"
)

type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(strings.Trim(string(b), `"`))
	return nil
}

type chipCluster struct {
	Label string `json:"label"`
	Size  string `json:"size"`
	Count int    `json:"count"`
}

type chipCache struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type chipMemory struct {
	Type  string `json:"type"`
	Speed string `json:"speed"`
	Bus   string `json:"bus"`
}

type chipGPU struct {
	Name  string `json:"name"`
	Clock string `json:"clock"`
	Cores string `json:"cores"`
}

type chipBench struct {
	ID     string `json:"id"`
	Single int    `json:"single"`
	Multi  int    `json:"multi"`
}

type chipMeta struct {
	Codenames  []string      `json:"codenames"`
	Tier       string        `json:"tier"`
	Year       flexString    `json:"year"`
	Process    string        `json:"process"`
	Clusters   []chipCluster `json:"clusters"`
	Caches     []chipCache   `json:"caches"`
	Memory     chipMemory    `json:"memory"`
	GPU        chipGPU       `json:"gpu"`
	Benchmarks []chipBench   `json:"benchmarks"`
	Features   string        `json:"features"`
	Notes      string        `json:"notes"`
}

type chip struct {
	ID       int      `json:"id"`
	Name     string   `json:"name"`
	NameEN   string   `json:"name_en"`
	Category string   `json:"category"`
	Brand    string   `json:"-"`
	Meta     chipMeta `json:"meta"`
}

type chipBrand struct {
	Brand   string `json:"brand"`
	BrandEN string `json:"brand_en"`
	Chips   []chip `json:"chips"`
}

type chipsResp struct {
	Brands []chipBrand `json:"brands"`
}

var chipBox cacheBox[[]chip]

func chipList() ([]chip, error) {
	return chipBox.get("socpk_chips.json", 24*time.Hour, func() ([]chip, error) {
		body, err := httpGet("https://www.socpk.com/api/chips")
		if err != nil {
			return nil, err
		}
		var resp chipsResp
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, err
		}
		out := make([]chip, 0, 256)
		for _, b := range resp.Brands {
			for _, c := range b.Chips {
				c.Brand = b.Brand
				c.Category = strings.TrimSpace(c.Category)
				out = append(out, c)
			}
		}
		return out, nil
	})
}

func chipNames(c chip) []string {
	names := []string{c.Name, c.NameEN, c.Brand + c.Name, c.Brand + " " + c.Name}
	names = append(names, c.Meta.Codenames...)
	return names
}

// nameScore 返回匹配分，0 表示不匹配
func nameScore(query string, names []string) int {
	if query == "" {
		return 0
	}
	best := 0
	for _, n := range names {
		nn := normName(n)
		if nn == "" {
			continue
		}
		switch {
		case nn == query:
			if 10000 > best {
				best = 10000
			}
		case strings.HasPrefix(nn, query):
			if s := 8000 - len(nn); s > best {
				best = s
			}
		case strings.Contains(nn, query):
			if s := 6000 - len(nn); s > best {
				best = s
			}
		default:
			if len(query) >= 3 {
				if r := fuzzy.RankMatchFold(query, nn); r >= 0 {
					if s := 3000 - r*10; s > best {
						best = s
					}
				}
			}
		}
	}
	return best
}

func findChips(kw string, limit int) []chip {
	all, err := chipList()
	if err != nil {
		return nil
	}
	q := normName(kw)
	type scored struct {
		c chip
		s int
	}
	hits := make([]scored, 0, 8)
	for _, c := range all {
		if c.Category != "" && c.Category != "mobile" {
			continue
		}
		if s := nameScore(q, chipNames(c)); s > 0 {
			hits = append(hits, scored{c, s})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].s != hits[j].s {
			return hits[i].s > hits[j].s
		}
		return len(hits[i].c.Name) < len(hits[j].c.Name)
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]chip, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.c)
	}
	return out
}

func findChip(kw string) (chip, bool) {
	cs := findChips(kw, 1)
	if len(cs) == 0 {
		return chip{}, false
	}
	return cs[0], true
}

// chipBySocName 用安兔兔榜单里的名称反查极客湾芯片
func chipBySocName(name string) (chip, bool) {
	all, err := chipList()
	if err != nil {
		return chip{}, false
	}
	q := normName(name)
	best := chip{}
	bestScore := 0
	for _, c := range all {
		s := nameScore(q, chipNames(c))
		if s > bestScore {
			bestScore, best = s, c
		}
	}
	if bestScore >= 3000 {
		return best, true
	}
	return chip{}, false
}

func tierText(t string) string {
	switch t {
	case "flagship":
		return "旗舰"
	case "high":
		return "高端"
	case "mid":
		return "中端"
	case "low":
		return "入门"
	}
	return t
}

func (c chip) clusterText() string {
	parts := make([]string, 0, len(c.Meta.Clusters))
	for _, cl := range c.Meta.Clusters {
		parts = append(parts, fmt.Sprintf("%d× %s", cl.Count, cl.Label))
	}
	return strings.Join(parts, " + ")
}

func (c chip) benchText() string {
	parts := make([]string, 0, len(c.Meta.Benchmarks))
	for _, b := range c.Meta.Benchmarks {
		if b.Single == 0 && b.Multi == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s 单核 %d / 多核 %d", strings.ToUpper(b.ID), b.Single, b.Multi))
	}
	return strings.Join(parts, "；")
}

// socScoreOf 查找该芯片在安兔兔榜单中的成绩
func socScoreOf(c chip) (socScore, bool) {
	rows, err := socRank()
	if err != nil {
		return socScore{}, false
	}
	names := chipNames(c)
	best := socScore{}
	bestScore := 0
	for _, r := range rows {
		q := normName(r.Name)
		for _, n := range names {
			nn := normName(n)
			if nn == "" {
				continue
			}
			s := 0
			if strings.Contains(q, nn) || strings.Contains(nn, q) {
				s = 5000 - abs(len(q)-len(nn))
			}
			if s > bestScore {
				bestScore, best = s, r
			}
		}
	}
	if bestScore > 0 {
		return best, true
	}
	return socScore{}, false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func socText(c chip) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【SoC】%s", c.Name)
	if c.NameEN != "" && normName(c.NameEN) != normName(c.Name) {
		fmt.Fprintf(&b, "（%s）", c.NameEN)
	}
	b.WriteString("\n")
	head := make([]string, 0, 4)
	if c.Brand != "" {
		head = append(head, c.Brand)
	}
	if c.Meta.Tier != "" {
		head = append(head, "定位 "+tierText(c.Meta.Tier))
	}
	if c.Meta.Year != "" {
		head = append(head, "年份 "+string(c.Meta.Year))
	}
	if len(head) > 0 {
		b.WriteString(strings.Join(head, " · ") + "\n")
	}
	if c.Meta.Process != "" {
		fmt.Fprintf(&b, "工艺：%s\n", c.Meta.Process)
	}
	if cl := c.clusterText(); cl != "" {
		fmt.Fprintf(&b, "CPU：%s\n", cl)
	}
	if c.Meta.GPU.Name != "" {
		fmt.Fprintf(&b, "GPU：%s", c.Meta.GPU.Name)
		var extra []string
		if c.Meta.GPU.Clock != "" {
			extra = append(extra, c.Meta.GPU.Clock)
		}
		if c.Meta.GPU.Cores != "" {
			extra = append(extra, c.Meta.GPU.Cores)
		}
		if len(extra) > 0 {
			fmt.Fprintf(&b, "（%s）", strings.Join(extra, " / "))
		}
		b.WriteString("\n")
	}
	if c.Meta.Memory.Type != "" {
		mem := c.Meta.Memory.Type
		if c.Meta.Memory.Speed != "" {
			mem += " " + c.Meta.Memory.Speed
		}
		if c.Meta.Memory.Bus != "" {
			mem += " " + c.Meta.Memory.Bus
		}
		fmt.Fprintf(&b, "内存：%s\n", mem)
	}
	if len(c.Meta.Caches) > 0 {
		parts := make([]string, 0, len(c.Meta.Caches))
		for _, ca := range c.Meta.Caches {
			parts = append(parts, ca.Name+" "+ca.Value)
		}
		fmt.Fprintf(&b, "缓存：%s\n", strings.Join(parts, " / "))
	}
	if bt := c.benchText(); bt != "" {
		fmt.Fprintf(&b, "%s\n", bt)
	}
	if sc, ok := socScoreOf(c); ok {
		fmt.Fprintf(&b, "安兔兔：CPU %d · GPU %d · 总分 %d（第 %d 名）\n", sc.CPU, sc.GPU, sc.Total, sc.Rank)
	} else {
		b.WriteString("安兔兔：暂未收录\n")
	}
	if c.Meta.Features != "" {
		fmt.Fprintf(&b, "特性：%s\n", c.Meta.Features)
	}
	if c.Meta.Notes != "" {
		fmt.Fprintf(&b, "备注：%s\n", c.Meta.Notes)
	}
	b.WriteString("数据来源：极客湾芯片数据库 / 安兔兔")
	return b.String()
}

func compareSocSummary(chips []chip) string {
	var b strings.Builder
	b.WriteString("【对比小结】\n")
	for _, c := range chips {
		fmt.Fprintf(&b, "%s：%s", c.Name, c.Meta.GPU.Name)
		if cl := c.clusterText(); cl != "" {
			fmt.Fprintf(&b, " · %s", cl)
		}
		if sc, ok := socScoreOf(c); ok {
			fmt.Fprintf(&b, " · 安兔兔 %d", sc.Total)
		}
		if bt := c.benchText(); bt != "" {
			fmt.Fprintf(&b, " · %s", bt)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func sendSocDetail(ctx *zero.Ctx, kw string) {
	if strings.TrimSpace(kw) == "" {
		reply(ctx, "用法：SoC 天玑9500")
		return
	}
	c, ok := findChip(kw)
	if !ok {
		reply(ctx, "没有找到芯片「"+kw+"」，试试「天玑9500」「骁龙8Elite」「A19 Pro」。")
		return
	}
	text := socText(c)
	if it, ok := findPhoneByChip(c); ok {
		text += "\n参考机型：" + it
	}
	reply(ctx, text)
}

func findPhoneByChip(c chip) (string, bool) {
	rows, err := phoneRank()
	if err != nil {
		return "", false
	}
	names := chipNames(c)
	for _, r := range rows {
		q := normName(r.Name + r.Spec)
		for _, n := range names {
			nn := normName(n)
			if nn != "" && strings.Contains(q, nn) {
				return r.Name, true
			}
		}
	}
	return "", false
}
