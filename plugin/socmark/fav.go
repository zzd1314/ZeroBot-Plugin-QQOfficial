package socmark

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/plugin/tuba"
	zero "github.com/wdvxdr1123/ZeroBot"
)

type favEntry struct {
	Type string `json:"type"`
	Name string `json:"name"`
	At   int64  `json:"at"`
}

var (
	favMu   sync.Mutex
	favData = map[string][]favEntry{}
)

func favPath() string {
	return filepath.Join(dataDir, "favs.json")
}

func initFav() {
	b, err := os.ReadFile(favPath())
	if err != nil {
		return
	}
	_ = json.Unmarshal(b, &favData)
}

func saveFav() {
	favMu.Lock()
	defer favMu.Unlock()
	b, err := json.MarshalIndent(favData, "", "  ")
	if err != nil {
		return
	}
	tmp := favPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, favPath())
	}
}

func favTypeLabel(t string) string {
	switch t {
	case "soc":
		return "SoC"
	case "phone":
		return "手机"
	case "gpu":
		return "显卡"
	case "cpu":
		return "CPU"
	}
	return t
}

func parseFavType(s string) (string, bool) {
	switch strings.ToLower(s) {
	case "soc", "芯片", "处理器":
		return "soc", true
	case "手机", "phone":
		return "phone", true
	case "显卡", "gpu":
		return "gpu", true
	case "cpu", "电脑cpu":
		return "cpu", true
	}
	return "", false
}

// resolveFav 把用户输入解析成榜单/数据库里的标准名称
func resolveFav(typ, kw string) (string, bool) {
	switch typ {
	case "soc":
		if c, ok := findChip(kw); ok {
			return c.Name, true
		}
	case "phone":
		items := tuba.SearchItems(kw, "phone", 1)
		if len(items) > 0 {
			return items[0].Name, true
		}
	case "gpu", "cpu":
		data, err := ladderOf(typ)
		if err != nil {
			return "", false
		}
		q := normName(kw)
		best := ""
		for _, t := range data.Tiers {
			for _, m := range t.Models {
				if strings.Contains(normName(m), q) {
					if best == "" || len(m) < len(best) {
						best = m
					}
				}
			}
		}
		if best != "" {
			return best, true
		}
	}
	return "", false
}

func cmdFavAdd(ctx *zero.Ctx) {
	typRaw := arg(ctx, 1)
	kw := arg(ctx, 2)
	typ, ok := parseFavType(typRaw)
	if !ok {
		reply(ctx, "收藏类别支持：SoC / 手机 / 显卡 / CPU\n例如：收藏 SoC 天玑9500")
		return
	}
	name, ok := resolveFav(typ, kw)
	if !ok {
		reply(ctx, fmt.Sprintf("没有找到%s「%s」。", favTypeLabel(typ), kw))
		return
	}
	uid := strconv.FormatInt(ctx.Event.UserID, 10)
	favMu.Lock()
	list := favData[uid]
	for _, e := range list {
		if e.Type == typ && normName(e.Name) == normName(name) {
			favMu.Unlock()
			reply(ctx, fmt.Sprintf("已经收藏过 %s：%s", favTypeLabel(typ), e.Name))
			return
		}
	}
	if len(list) >= 50 {
		favMu.Unlock()
		reply(ctx, "收藏已达上限（50 条），请先取消一些。")
		return
	}
	favData[uid] = append(list, favEntry{Type: typ, Name: name, At: time.Now().Unix()})
	favMu.Unlock()
	saveFav()
	reply(ctx, fmt.Sprintf("已收藏 %s：%s\n发送「收藏列表」查看全部。", favTypeLabel(typ), name))
}

func cmdFavList(ctx *zero.Ctx) {
	uid := strconv.FormatInt(ctx.Event.UserID, 10)
	favMu.Lock()
	list := make([]favEntry, len(favData[uid]))
	copy(list, favData[uid])
	favMu.Unlock()
	if len(list) == 0 {
		reply(ctx, "还没有收藏，发送「收藏 SoC 天玑9500」试试。")
		return
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].At < list[j].At })
	var b strings.Builder
	fmt.Fprintf(&b, "我的收藏（%d 条）：\n", len(list))
	for i, e := range list {
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, favTypeLabel(e.Type), e.Name)
	}
	b.WriteString("发送「取消收藏 序号」可移除。")
	reply(ctx, b.String())
}

func cmdFavDel(ctx *zero.Ctx) {
	n, err := strconv.Atoi(arg(ctx, 1))
	if err != nil || n < 1 {
		return
	}
	uid := strconv.FormatInt(ctx.Event.UserID, 10)
	favMu.Lock()
	list := favData[uid]
	if n > len(list) {
		favMu.Unlock()
		reply(ctx, "没有这个序号，发送「收藏列表」查看。")
		return
	}
	removed := list[n-1]
	favData[uid] = append(list[:n-1], list[n:]...)
	favMu.Unlock()
	saveFav()
	reply(ctx, fmt.Sprintf("已取消收藏 [%s] %s", favTypeLabel(removed.Type), removed.Name))
}
