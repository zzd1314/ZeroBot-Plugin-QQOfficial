// list.go 表情包列表：仅展示已手动命名的表情包（名称账本 names.json），
// 仿 Windows 图片文件夹「大图标视图」分页浏览；支持按名称 / 添加时间 / 大小排序
// 与「搜关键词」按名称筛选。懒加载映射：一次只解码/渲染当前页（视口）内的图片。
package memepack

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/FloatTech/gg"
	"github.com/FloatTech/gg/factory"
	"github.com/FloatTech/zbputils/ctxext"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const (
	// listPageSize 每页瓦片数（懒加载视口大小）：6 列 × 6 行
	listPageSize = 36
	// maxNameRunes 自定义名称长度上限（符文数）
	maxNameRunes = 24
)

// 列表尾参 token：排序关键字 / 搜索词 / 页码，最多组合 3 个、顺序无关
const listToken = `(?:大小|时间|名称|文件名|按大小|按时间|按名称|搜\S{1,24}|第?\d{1,3}页?)`

var (
	// reList 匹配「表情包列表XX [排序|搜词|页码]...」。尾参仅识别上述 token，
	// 其它尾参经回溯并入分类名，避免「分类名带空格」误切。
	reList = regexp.MustCompile(`^(?:\[CQ:reply,id=-?\d+\])?表情包列表(.{1,16}?)(?:\s+(` + listToken + `(?:\s+` + listToken + `){0,2}))?$`)
	// reListCats 匹配无参的「表情包列表」：返回所有已收藏分类（文件夹）的总览
	reListCats = regexp.MustCompile(`^(?:\[CQ:reply,id=-?\d+\])?表情包列表\s*$`)
	// reName / reUnname 命名与取消命名：命名XX表情包 编号 名字 / 取消命名XX表情包 编号
	reName   = regexp.MustCompile(`^(?:\[CQ:reply,id=-?\d+\])?命名(.{1,16}?)表情包\s*(\d{1,4})\s*(.+)$`)
	reUnname = regexp.MustCompile(`^(?:\[CQ:reply,id=-?\d+\])?取消命名(.{1,16}?)表情包\s*(\d{1,4})\s*$`)
)

// 列表视图配色（浅色，Windows 风格；徽标/页面底色与 render.go 共用）
var (
	colLTileBg   = color.RGBA{0xFF, 0xFF, 0xFF, 255} // 瓦片白底
	colLTileBd   = color.RGBA{0xE1, 0xE4, 0xE8, 255} // 瓦片描边
	colLLabel    = color.RGBA{0x3A, 0x3F, 0x45, 255} // 名称标签
	colLFailBg   = color.RGBA{0xF0, 0xF1, 0xF3, 255} // 加载失败底
	colLFailX    = color.RGBA{0xD9, 0x53, 0x4F, 255} // 失败叉号
	colFolderTab = color.RGBA{0xFF, 0xD0, 0x66, 255} // 文件夹背板
	colFolderBd  = color.RGBA{0xFF, 0xC2, 0x4B, 255} // 文件夹主体
)

// namedItem 已命名的表情包条目
type namedItem struct {
	memeItem
	Name string
}

var namesMu sync.Mutex

// namesPath 某分类的名称账本路径（与图片同目录）
func namesPath(cat string) string { return filepath.Join(catDir(cat), "names.json") }

// loadNames 读取名称账本：编号字符串 → 名称；文件不存在或损坏视为空
func loadNames(cat string) map[string]string {
	m := map[string]string{}
	b, err := os.ReadFile(namesPath(cat))
	if err != nil {
		return m
	}
	_ = json.Unmarshal(b, &m)
	return m
}

func storeNames(cat string, m map[string]string) error {
	if err := os.MkdirAll(catDir(cat), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(namesPath(cat), append(b, '\n'), 0644)
}

// setName 给指定编号命名（重复命名覆盖旧名）
func setName(cat string, num int, name string) error {
	namesMu.Lock()
	defer namesMu.Unlock()
	m := loadNames(cat)
	m[strconv.Itoa(num)] = name
	return storeNames(cat, m)
}

// clearName 移除指定编号的名称；原本没有名称时返回 false
func clearName(cat string, num int) (removed bool, err error) {
	namesMu.Lock()
	defer namesMu.Unlock()
	m := loadNames(cat)
	key := strconv.Itoa(num)
	if _, ok := m[key]; !ok {
		return false, nil
	}
	delete(m, key)
	return true, storeNames(cat, m)
}

// sanitizeName 清洗自定义名称：截掉粘连的 CQ 码（如命令后附图的场景），
// 去首尾空白；空或超长返回空串
func sanitizeName(raw string) string {
	if i := strings.Index(raw, "[CQ:"); i >= 0 {
		raw = raw[:i]
	}
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return ""
	}
	return name
}

// listNamed 列出分类下所有已命名的表情包（名称账本与实际文件取交集，孤儿名称跳过），按编号升序
func listNamed(cat string) []namedItem {
	names := loadNames(cat)
	if len(names) == 0 {
		return nil
	}
	items, err := listMemes(cat)
	if err != nil {
		return nil
	}
	named := make([]namedItem, 0, len(names))
	for _, it := range items {
		if name, ok := names[strconv.Itoa(it.Num)]; ok {
			named = append(named, namedItem{memeItem: it, Name: name})
		}
	}
	return named
}

// filterNamed 按关键词筛选：名称大小写不敏感子串匹配；关键词为空原样返回
func filterNamed(items []namedItem, kw string) []namedItem {
	if kw == "" {
		return items
	}
	kw = strings.ToLower(kw)
	out := items[:0:0]
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.Name), kw) {
			out = append(out, it)
		}
	}
	return out
}

// catStat 分类总览条目：文件夹名与收藏情况
type catStat struct {
	Name  string
	Total int
	Named int
	Size  int64
}

// catStats 遍历数据目录下所有分类文件夹，统计张数 / 已命名数 / 总大小，按名称排序
func catStats() []catStat {
	entries, err := os.ReadDir(dataFolder)
	if err != nil {
		return nil
	}
	out := make([]catStat, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		items, err := listMemes(e.Name())
		if err != nil || len(items) == 0 {
			continue // 空文件夹不展示
		}
		st := catStat{Name: e.Name(), Total: len(items)}
		for _, it := range items {
			st.Size += it.Size
		}
		st.Named = len(listNamed(e.Name()))
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// sortNamed 原地排序：默认按名称 rune 序（字母顺序），time=添加时间降序（新在前），
// size=大小降序；同值时按编号升序保持稳定
func sortNamed(items []namedItem, sortKey string) {
	switch sortKey {
	case "size":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Size != items[j].Size {
				return items[i].Size > items[j].Size
			}
			return items[i].Num < items[j].Num
		})
	case "time":
		sort.SliceStable(items, func(i, j int) bool {
			if !items[i].Mod.Equal(items[j].Mod) {
				return items[i].Mod.After(items[j].Mod)
			}
			return items[i].Num < items[j].Num
		})
	default:
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Name != items[j].Name {
				return items[i].Name < items[j].Name
			}
			return items[i].Num < items[j].Num
		})
	}
}

// parseListArg 解析尾参（顺序无关，可组合）：返回排序键（""=按名称）、页码与搜索关键词
func parseListArg(arg string) (sortKey string, page int, keyword string) {
	page = 1
	for _, f := range strings.Fields(arg) {
		switch f {
		case "大小", "按大小":
			sortKey = "size"
		case "时间", "按时间":
			sortKey = "time"
		case "名称", "按名称", "文件名":
			sortKey = ""
		default:
			if kw := strings.TrimPrefix(f, "搜"); kw != f && kw != "" {
				keyword = kw
				continue
			}
			s := strings.TrimSuffix(strings.TrimPrefix(f, "第"), "页")
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				page = n
			}
		}
	}
	return sortKey, page, keyword
}

// paginate 计算分页：返回 start/end 切片下标（[start,end)）与总页数，页码越界自动收敛
func paginate(total, page int) (start, end, pages int) {
	if total <= 0 {
		return 0, 0, 1
	}
	pages = (total + listPageSize - 1) / listPageSize
	if page < 1 {
		page = 1
	}
	if page > pages {
		page = pages
	}
	return (page - 1) * listPageSize, min(page*listPageSize, total), pages
}

// sortLabel 排序说明文案
func sortLabel(sortKey string) string {
	switch sortKey {
	case "size":
		return "按大小排序"
	case "time":
		return "按时间排序"
	default:
		return "按名称排序"
	}
}

// drawFolderIcon 画一个黄色文件夹图标（仿资源管理器，2x 画布尺寸）
func drawFolderIcon(c *gg.Context, x, y float64) {
	c.DrawRoundedRectangle(x, y, 92, 26, 8)
	c.SetColor(colFolderTab)
	c.Fill()
	c.DrawRoundedRectangle(x, y+14, 92, 62, 10)
	c.SetColor(colFolderBd)
	c.Fill()
}

// drawFailTile 加载失败占位（w×h 矩形）：灰底 + 向量叉号（避免字体缺字形）
func drawFailTile(w, h int, radius float64) image.Image {
	c := gg.NewContext(w, h)
	c.DrawRoundedRectangle(0, 0, float64(w), float64(h), radius)
	c.SetColor(colLFailBg)
	c.Fill()
	c.SetColor(colLFailX)
	c.SetLineWidth(float64(w) / 16)
	m := float64(w) / 3 // 叉号边距
	c.DrawLine(m, m, float64(w)-m, float64(h)-m)
	c.DrawLine(float64(w)-m, m, m, float64(h)-m)
	c.Stroke()
	return c.Image()
}

// drawNumBadge 在缩略图左上角画编号徽标（白底描边 pill，与「查看」汇总图同款，2x 画布尺寸）
func drawNumBadge(c *gg.Context, x, y, num int) {
	label := strconv.Itoa(num)
	if err := c.LoadFontFace(fontBody, 26); err != nil {
		return
	}
	tw, _ := c.MeasureString(label)
	pw, ph := tw+28, float64(40)
	bx, by := float64(x)+8, float64(y)+8
	// gg fork 圆角 Stroke 有坑，描边用底层 2px 填色矩形实现
	c.DrawRoundedRectangle(bx, by, pw, ph, ph/2)
	c.SetColor(colBadgeBd)
	c.Fill()
	c.DrawRoundedRectangle(bx+2, by+2, pw-4, ph-4, (ph-4)/2)
	c.SetColor(colBadgeBg)
	c.Fill()
	c.SetColor(colBadgeFg)
	c.DrawStringAnchored(label, bx+pw/2, by+ph/2, 0.5, 0.5)
}

// fitLabel 按最大像素宽截断文本并追加省略号
func fitLabel(c *gg.Context, s string, maxW float64) string {
	if w, _ := c.MeasureString(s); w <= maxW {
		return s
	}
	rs := []rune(s)
	for i := len(rs) - 1; i > 0; i-- {
		t := string(rs[:i]) + "…"
		if w, _ := c.MeasureString(t); w <= maxW {
			return t
		}
	}
	return "…"
}

// renderListView 渲染 Windows 大图标视图列表页（仅当前页参与解码 = 懒加载视口）。
// items 为当前页的已命名条目；subtitle 为统计栏文案；hint 为页脚右侧提示
func renderListView(cat string, items []namedItem, page, pages int, subtitle, hint string) (image.Image, error) {
	// 2x 超采样：全部尺寸按 2 倍渲染，手机端缩显时文字与圆角更锐利
	const (
		margin  = 72
		tileW   = 340 // 瓦片宽
		thumbH  = 268 // 缩略图区高（等比内嵌，不裁切）
		labelH  = 68  // 名称标签区高
		tileH   = thumbH + labelH
		gap     = 32
		headerH = 184
		footerH = 92
	)
	cols := 6
	rows := (len(items) + cols - 1) / cols
	if rows == 0 {
		rows = 1
	}
	w := margin*2 + cols*tileW + (cols-1)*gap
	h := margin + headerH + rows*(tileH+gap) + footerH + margin

	c := gg.NewContext(w, h)
	c.SetColor(colPageBg)
	c.DrawRectangle(0, 0, float64(w), float64(h))
	c.Fill()

	// 头部：文件夹图标 + 分类名 + 统计栏（已命名口径 + 总大小 MB 两位小数 + 排序/搜索说明）
	drawFolderIcon(c, float64(margin), float64(margin+8))
	if err := c.LoadFontFace(fontTitle, 60); err != nil {
		return nil, err
	}
	c.SetColor(colTitle)
	c.DrawString(cat, float64(margin+116), float64(margin+32+52))
	if err := c.LoadFontFace(fontBody, 32); err != nil {
		return nil, err
	}
	c.SetColor(colSub)
	c.DrawString(subtitle, float64(margin+116), float64(margin+104+36))

	// 瓦片网格：缩略图 + 左上角编号徽标 + 自定义名称标签
	topY := margin + headerH
	for i, it := range items {
		row, col := i/cols, i%cols
		x := margin + col*(tileW+gap)
		y := topY + row*(tileH+gap)

		// 柔和投影 + 瓦片白底 + 描边（gg fork 圆角 Stroke 有坑，用底层 2px 填色矩形）
		drawSoftShadow(c, float64(x), float64(y), float64(tileW), float64(tileH), 20)
		c.DrawRoundedRectangle(float64(x), float64(y), float64(tileW), float64(tileH), 20)
		c.SetColor(colLTileBd)
		c.Fill()
		c.DrawRoundedRectangle(float64(x)+2, float64(y)+2, float64(tileW)-4, float64(tileH)-4, 18)
		c.SetColor(colLTileBg)
		c.Fill()

		// 缩略图：等比内嵌不裁切，不失真；仅加载失败时才绘制叉号占位，
		// 避免占位垫底在正常缩略图周围透出
		tw, th := tileW-4, thumbH-4
		var thumb image.Image
		if src, err := loadImageFile(it.Path); err == nil {
			thumb = roundedThumbRect(src, tw, th, 18)
		} else {
			thumb = drawFailTile(tw, th, 18)
		}
		bw, bh := thumb.Bounds().Dx(), thumb.Bounds().Dy()
		c.DrawImage(thumb, x+2+(tw-bw)/2, y+2+(th-bh)/2)

		// 编号徽标（左上角）
		drawNumBadge(c, x, y, it.Num)

		// 自定义名称标签（超宽省略号截断）
		if err := c.LoadFontFace(fontBody, 32); err != nil {
			return nil, err
		}
		c.SetColor(colLLabel)
		label := fitLabel(c, it.Name, float64(tileW-20))
		c.DrawStringAnchored(label, float64(x)+float64(tileW)/2, float64(y)+float64(thumbH)+(float64(labelH)/2), 0.5, 0.5)
	}

	// 底部：页码与提示
	if err := c.LoadFontFace(fontBody, 30); err != nil {
		return nil, err
	}
	c.SetColor(colFoot)
	c.DrawString(fmt.Sprintf("第 %d/%d 页", page, pages), float64(margin+4), float64(h-margin-32))
	tw2, _ := c.MeasureString(hint)
	c.DrawString(hint, float64(w-margin-4)-tw2, float64(h-margin-32))
	return c.Image(), nil
}

// renderCatsView 渲染分类总览：每个分类一张「文件夹瓦片」（图标 + 分类名 + 数量）。
// 2x 超采样：全部尺寸按 2 倍渲染，手机端缩显时更锐利
func renderCatsView(cats []catStat, subtitle, hint string) (image.Image, error) {
	const (
		margin  = 72
		tileW   = 400 // 分类瓦片宽
		iconH   = 180 // 文件夹图标区高
		labelH  = 68  // 分类名行高
		subH    = 44  // 数量行高
		tileH   = iconH + labelH + subH
		gap     = 32
		headerH = 184
		footerH = 92
	)
	cols := 4
	rows := (len(cats) + cols - 1) / cols
	if rows == 0 {
		rows = 1
	}
	w := margin*2 + cols*tileW + (cols-1)*gap
	h := margin + headerH + rows*(tileH+gap) + footerH + margin

	c := gg.NewContext(w, h)
	c.SetColor(colPageBg)
	c.DrawRectangle(0, 0, float64(w), float64(h))
	c.Fill()

	// 头部：文件夹图标 + 标题 + 统计栏
	drawFolderIcon(c, float64(margin), float64(margin+8))
	if err := c.LoadFontFace(fontTitle, 60); err != nil {
		return nil, err
	}
	c.SetColor(colTitle)
	c.DrawString("表情包分类", float64(margin+116), float64(margin+32+52))
	if err := c.LoadFontFace(fontBody, 32); err != nil {
		return nil, err
	}
	c.SetColor(colSub)
	c.DrawString(subtitle, float64(margin+116), float64(margin+104+36))

	// 分类瓦片网格
	topY := margin + headerH
	for i, st := range cats {
		row, col := i/cols, i%cols
		x := margin + col*(tileW+gap)
		y := topY + row*(tileH+gap)

		// 柔和投影 + 瓦片白底 + 描边（与列表视图同款）
		drawSoftShadow(c, float64(x), float64(y), float64(tileW), float64(tileH), 20)
		c.DrawRoundedRectangle(float64(x), float64(y), float64(tileW), float64(tileH), 20)
		c.SetColor(colLTileBd)
		c.Fill()
		c.DrawRoundedRectangle(float64(x)+2, float64(y)+2, float64(tileW)-4, float64(tileH)-4, 18)
		c.SetColor(colLTileBg)
		c.Fill()

		// 黄色文件夹图标居中
		drawFolderIcon(c, float64(x)+(float64(tileW)-92)/2, float64(y)+(float64(iconH)-76)/2)

		// 分类名（超宽省略号截断）
		if err := c.LoadFontFace(fontBody, 32); err != nil {
			return nil, err
		}
		c.SetColor(colLLabel)
		label := fitLabel(c, st.Name, float64(tileW-20))
		c.DrawStringAnchored(label, float64(x)+float64(tileW)/2, float64(y)+float64(iconH)+(float64(labelH)/2), 0.5, 0.5)

		// 数量行：N 张 · 已命名 M
		if err := c.LoadFontFace(fontBody, 26); err != nil {
			return nil, err
		}
		c.SetColor(colSub)
		cnt := fmt.Sprintf("%d 张 · 已命名 %d", st.Total, st.Named)
		c.DrawStringAnchored(cnt, float64(x)+float64(tileW)/2, float64(y)+float64(iconH+labelH)+(float64(subH)/2), 0.5, 0.5)
	}

	// 底部提示
	if err := c.LoadFontFace(fontBody, 30); err != nil {
		return nil, err
	}
	c.SetColor(colFoot)
	tw2, _ := c.MeasureString(hint)
	c.DrawString(hint, float64(w-margin-4)-tw2, float64(h-margin-32))
	return c.Image(), nil
}

func init() { // 命名 / 取消命名 / 表情包列表命令
	engine.OnRegex(reListCats.String()).SetBlock(true).Limit(ctxext.LimitByUser).Handle(func(ctx *zero.Ctx) {
		cats := catStats()
		if len(cats) == 0 {
			ctx.SendChain(message.Text("还没有收藏任何表情包，发送「添加分类名表情包」并附带图片开始收藏"))
			return
		}
		total := 0
		for _, st := range cats {
			total += st.Total
		}
		sub := fmt.Sprintf("共 %d 个分类 · 合计 %d 张", len(cats), total)
		hint := "发送「表情包列表分类名」查看该分类的已命名列表"
		img, err := renderCatsView(cats, sub, hint)
		if err != nil {
			ctx.SendChain(message.Text("渲染失败: ", err))
			return
		}
		sendimg, err := factory.ToBytes(img)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if id := ctx.SendChain(message.ImageBytes(sendimg)); id.ID() == 0 {
			ctx.SendChain(message.Text("ERROR: 可能被风控了"))
		}
	})

	engine.OnRegex(reName.String()).SetBlock(true).Limit(ctxext.LimitByUser).Handle(func(ctx *zero.Ctx) {
		m := ctx.State["regex_matched"].([]string)
		cat := sanitizeCategory(m[1])
		if cat == "" {
			ctx.SendChain(message.Text("分类名不合法：请使用 1~16 位文字或数字，且不包含特殊符号"))
			return
		}
		num, nerr := strconv.Atoi(m[2])
		if nerr != nil || num <= 0 {
			ctx.SendChain(message.Text("编号不合法：请发送「查看", cat, "表情包」确认编号"))
			return
		}
		name := sanitizeName(m[3])
		if name == "" {
			ctx.SendChain(message.Text("名称不合法：请使用 1~24 位文字，且不包含特殊符号"))
			return
		}
		items, err := listMemes(cat)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		exist := false
		for _, it := range items {
			if it.Num == num {
				exist = true
				break
			}
		}
		if !exist {
			ctx.SendChain(message.Text("「", cat, "」没有第 ", num, " 张表情包，发送「查看", cat, "表情包」确认编号"))
			return
		}
		if err = setName(cat, num, name); err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		ctx.SendChain(message.Text("已把「", cat, "」第 ", num, " 张命名为「", name, "」\n发送「表情包列表", cat, "」查看已命名列表"))
	})

	engine.OnRegex(reUnname.String()).SetBlock(true).Limit(ctxext.LimitByUser).Handle(func(ctx *zero.Ctx) {
		m := ctx.State["regex_matched"].([]string)
		cat := sanitizeCategory(m[1])
		if cat == "" {
			ctx.SendChain(message.Text("分类名不合法：请使用 1~16 位文字或数字，且不包含特殊符号"))
			return
		}
		num, nerr := strconv.Atoi(m[2])
		if nerr != nil || num <= 0 {
			ctx.SendChain(message.Text("编号不合法：请发送「查看", cat, "表情包」确认编号"))
			return
		}
		removed, err := clearName(cat, num)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if !removed {
			ctx.SendChain(message.Text("「", cat, "」第 ", num, " 张还没有命名"))
			return
		}
		ctx.SendChain(message.Text("已取消「", cat, "」第 ", num, " 张的名称，列表中将不再展示该表情包"))
	})

	engine.OnRegex(reList.String()).SetBlock(true).Limit(ctxext.LimitByUser).Handle(func(ctx *zero.Ctx) {
		m := ctx.State["regex_matched"].([]string)
		cat := sanitizeCategory(m[1])
		if cat == "" {
			ctx.SendChain(message.Text("分类名不合法：请使用 1~16 位文字或数字，且不包含特殊符号"))
			return
		}
		sortKey, page, keyword := parseListArg(m[2])
		all, err := listMemes(cat)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if len(all) == 0 {
			ctx.SendChain(message.Text("「", cat, "」还没有表情包，发送「添加", cat, "表情包」并附带图片开始收藏"))
			return
		}
		named := filterNamed(listNamed(cat), keyword)
		if len(named) == 0 {
			if keyword != "" {
				ctx.SendChain(message.Text("没有找到名称包含「", keyword, "」的表情包"))
			} else {
				ctx.SendChain(message.Text("「", cat, "」已收藏 ", len(all), " 张，但还没有命名的\n发送「查看", cat, "表情包」确认编号，再用「命名", cat, "表情包 编号 名字」命名"))
			}
			return
		}
		sortNamed(named, sortKey)
		totalSize := int64(0)
		for _, it := range named {
			totalSize += it.Size
		}
		mb := float64(totalSize) / (1024 * 1024)
		sub := fmt.Sprintf("已命名 %d / 共 %d 张 · 总大小 %.2f MB · %s", len(named), len(all), mb, sortLabel(sortKey))
		if keyword != "" {
			sub = fmt.Sprintf("搜「%s」命中 %d 张 · 总大小 %.2f MB · %s", keyword, len(named), mb, sortLabel(sortKey))
		}
		start, end, pages := paginate(len(named), page)
		if page > pages {
			page = pages
		}
		hint := "发送「表情包列表" + cat + " 搜名字」快速查找"
		switch {
		case pages > 1 && page < pages:
			hint = fmt.Sprintf("发送「表情包列表%s %d页」查看下一页", cat, page+1)
		case pages > 1:
			hint = "已是最后一页"
		case keyword != "":
			hint = "发送「表情包列表" + cat + "」查看全部"
		}
		img, err := renderListView(cat, named[start:end], page, pages, sub, hint)
		if err != nil {
			ctx.SendChain(message.Text("渲染失败: ", err))
			return
		}
		sendimg, err := factory.ToBytes(img)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if id := ctx.SendChain(message.ImageBytes(sendimg)); id.ID() == 0 {
			ctx.SendChain(message.Text("ERROR: 可能被风控了"))
		}
	})
}
