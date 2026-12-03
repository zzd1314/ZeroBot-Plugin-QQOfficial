// stats_render.go 数据总览图表渲染：毛玻璃卡片 + 纯 gg 绘制的柱状/饼/折线图，
// 与 aifalse 自检卡保持同一视觉风格（背景模糊、3px 描边、140/100 白色叠层、日夜主题）。
// 布局为横屏网格（2560 宽 2x 超采样，逻辑宽 1280）：头部横幅 + 双列卡片，
// 手机缩显更锐利；单分区命令（数据排行/数据响应）渲染为整幅单卡。
package aifalse

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/FloatTech/ZeroBot-Plugin/kanban/banner"
	"github.com/FloatTech/gg"
	"github.com/FloatTech/gg/factory"
)

// 总览卡分区开关
const (
	sectRank = 1 << iota
	sectResp
	sectUser
	sectRender
	sectErr
	sectRes
	sectGroupRank // 当前群聊调用排行
	sectTraffic   // 数据收发
	// 数据总览只展示：全局功能排行、当前群聊排行、数据收发
	sectAll = sectRank | sectGroupRank | sectTraffic
)

// 横屏画布参数（2x 超采样）
const (
	ovW      = 2560                         // 画布总宽
	ovPad    = 100                          // 画布两侧留白
	ovGapX   = 60                           // 双列卡片列间距
	ovGapY   = 28                           // 行间距
	ovTopPad = 56                           // 顶部留白
	ovHeadH  = 210                          // 头部卡高
	ovAlertH = 80                           // 预警横幅高
	ovFootH  = 64                           // 底部落款高度
	ovColW   = (ovW - 2*ovPad - ovGapX) / 2 // 1150 半宽列
	ovFullW  = ovW - 2*ovPad                // 2360 整幅宽
)

// chartColors 图表系列配色（日/夜通用的高饱和色）
var chartColors = []color.NRGBA{
	{R: 78, G: 140, B: 255, A: 255},  // 蓝
	{R: 255, G: 150, B: 60, A: 255},  // 橙
	{R: 100, G: 205, B: 120, A: 255}, // 绿
	{R: 255, G: 100, B: 110, A: 255}, // 红
	{R: 170, G: 130, B: 255, A: 255}, // 紫
	{R: 70, G: 200, B: 190, A: 255},  // 青
	{R: 240, G: 200, B: 70, A: 255},  // 黄
	{R: 185, G: 185, B: 185, A: 255}, // 灰（其他）
}

// ovCard 横屏网格中的一张分区卡
type ovCard struct {
	x, y, w, h int
	sect       int // 0 = 预警横幅
}

// renderOverviewCard 渲染数据总览横屏图。sect 指定包含的分区（sectAll / 单分区聚焦卡）。
func renderOverviewCard(view *RangeView, alerts []alertItem, sect int, uid int64, gid int64) (image.Image, error) {
	fontbyte, err := getFont()
	if err != nil {
		return nil, err
	}
	back := loadBackground()
	avatarbuf, _ := loadAvatar(uid)

	rangeTxt := fmt.Sprintf("近%d天", view.Days)
	switch view.Days {
	case 1:
		rangeTxt = "今日"
	case 7:
		rangeTxt = "近7天"
	case 30:
		rangeTxt = "近30天"
	}
	titleTxt := "数据总览"
	switch sect {
	case sectRank:
		titleTxt = "功能调用排行"
	case sectResp:
		titleTxt = "响应速度分析"
	case sectGroupRank:
		titleTxt = "当前群聊调用排行"
	case sectTraffic:
		titleTxt = "数据收发"
	}
	subtitle := fmt.Sprintf("%s · %s ~ %s", rangeTxt,
		view.Points[0].Date, view.Points[len(view.Points)-1].Date)

	// ---------- 素材阶段 ----------
	var avatarf *factory.Factory
	if len(avatarbuf) > 0 {
		if avatar, _, derr := image.Decode(bytes.NewReader(avatarbuf)); derr == nil {
			avatarf = factory.Size(avatar, 150, 150)
		}
	}

	// ---------- 横屏网格布局 ----------
	// 卡片网格从头部卡下方开始，避免与头部重叠
	y := ovTopPad + ovHeadH + ovGapY
	var cards []ovCard
	addFull := func(h, s int) {
		cards = append(cards, ovCard{x: ovPad, y: y, w: ovFullW, h: h, sect: s})
		y += h + ovGapY
	}
	addRow := func(h, s1, s2 int) {
		cards = append(cards,
			ovCard{x: ovPad, y: y, w: ovColW, h: h, sect: s1},
			ovCard{x: ovPad + ovColW + ovGapX, y: y, w: ovColW, h: h, sect: s2})
		y += h + ovGapY
	}
	if len(alerts) > 0 {
		addFull(ovAlertH, 0)
	}
	switch sect {
	case sectRank:
		addFull(620, sectRank)
	case sectResp:
		addFull(560, sectResp)
	case sectGroupRank:
		addFull(620, sectGroupRank)
	case sectTraffic:
		addFull(360, sectTraffic)
	default: // 组合分区（订阅推送可只带全局排行+收发）
		if sect&sectRank != 0 && sect&sectGroupRank != 0 {
			addRow(620, sectRank, sectGroupRank)
		} else if sect&sectRank != 0 {
			addFull(620, sectRank)
		} else if sect&sectGroupRank != 0 {
			addFull(620, sectGroupRank)
		}
		if sect&sectTraffic != 0 {
			addFull(360, sectTraffic)
		}
	}
	totalH := y - ovGapY + ovFootH

	canvas := gg.NewContext(ovW, totalH)
	cw, ch := float64(canvas.W()), float64(canvas.H())
	bh, bw := float64(back.Bounds().Dy()), float64(back.Bounds().Dx())
	if bh/bw < ch/cw {
		back = factory.Size(back, int(bw*ch/bh), int(bh*ch/bh)).Image()
		canvas.DrawImageAnchored(back, canvas.W()/2, canvas.H()/2, 0.5, 0.5)
	} else {
		back = factory.Size(back, int(bw*cw/bw), int(bh*cw/bw)).Image()
		canvas.DrawImage(back, 0, 0)
	}
	blurback := gpuaccel.Blur(canvas.Image(), 16)
	if !isday {
		canvas.SetRGBA255(0, 0, 0, 50)
		canvas.DrawRectangle(0, 0, cw, ch)
		canvas.Fill()
	}

	// ---------- 头部卡 ----------
	titleCard := newCardAt(ovPad, ovTopPad, ovFullW, ovHeadH, blurback)
	if avatarf != nil {
		titleCard.DrawImage(avatarf.Circle(0).Image(), 30, 30)
	}
	if err = titleCard.ParseFontFace(fontbyte, 84); err != nil {
		return nil, err
	}
	titleCard.SetColor(fontcolorswitch())
	titleCard.DrawStringAnchored(titleTxt, 210, 62, 0, 0.5)
	if err = titleCard.ParseFontFace(fontbyte, 30); err != nil {
		return nil, err
	}
	titleCard.SetColor(fontcolorswitch())
	lines := []string{
		subtitle,
		fmt.Sprintf("命令调用 %d 次 · 收到消息 %d 条 · 发送消息 %d 条 · 活跃用户 %d 人",
			view.TotalCalls, view.TotalMsgs, view.TotalSent, view.UniqueUsers),
		"生成于 " + time.Now().Format("2006-01-02 15:04:05") + " · " + alertThresholdSummary(),
	}
	for i, ln := range lines {
		titleCard.DrawStringAnchored(ln, 210, 124+float64(i)*33, 0, 0.5)
	}

	// ---------- 分区卡 ----------
	cardsImg := make([]*gg.Context, len(cards))
	for i, cd := range cards {
		c := newCardAt(cd.x, cd.y, cd.w, cd.h, blurback)
		switch cd.sect {
		case 0: // 预警横幅
			drawAlertCard(c, fontbyte, alerts)
		case sectRank:
			drawRankCard(c, fontbyte, view)
		case sectGroupRank:
			drawGroupRankCard(c, fontbyte, view, gid)
		case sectTraffic:
			drawTrafficCard(c, fontbyte, view)
		case sectResp:
			drawRespCard(c, fontbyte, view)
		case sectUser:
			drawUserCard(c, fontbyte, view)
		case sectRender:
			drawRenderCard(c, fontbyte, view)
		case sectErr:
			drawErrCard(c, fontbyte, view)
		case sectRes:
			drawResCard(c, fontbyte, view)
		}
		cardsImg[i] = c
	}

	// ---------- 阴影与合成 ----------
	shadow := gg.NewContext(canvas.W(), canvas.H())
	shadow.SetRGBA255(0, 0, 0, 100)
	shadow.SetLineWidth(20)
	shadow.DrawRoundedRectangle(float64(ovPad), float64(ovTopPad), float64(ovFullW), float64(ovHeadH), 16)
	shadow.Stroke()
	for _, cd := range cards {
		shadow.DrawRoundedRectangle(float64(cd.x), float64(cd.y), float64(cd.w), float64(cd.h), 16)
		shadow.Stroke()
	}
	canvas.DrawImage(gpuaccel.Blur(shadow.Image(), 40), 0, 0)
	canvas.DrawImage(titleCard.Image(), ovPad, ovTopPad)
	for i, cd := range cards {
		canvas.DrawImage(cardsImg[i].Image(), cd.x, cd.y)
	}

	if err = canvas.ParseFontFace(fontbyte, 48); err != nil {
		return nil, err
	}
	canvas.SetRGBA255(0, 0, 0, 255)
	canvas.DrawStringAnchored("Created By ZeroBot-Plugin-QQOfficial "+banner.Version, float64(canvas.W())/2+4, float64(canvas.H())-float64(ovFootH)/2+4, 0.5, 0.5)
	canvas.SetRGBA255(255, 255, 255, 255)
	canvas.DrawStringAnchored("Created By ZeroBot-Plugin-QQOfficial "+banner.Version, float64(canvas.W())/2, float64(canvas.H())-float64(ovFootH)/2, 0.5, 0.5)

	return canvas.Image(), nil
}

// renderOverviewTimed renderOverviewCard 的计时包装，向统计埋点渲染三段耗时
func renderOverviewTimed(view *RangeView, alerts []alertItem, sect int, uid int64, gid int64) (sendimg []byte, err error) {
	assetStart := time.Now()
	img, err := renderOverviewCard(view, alerts, sect, uid, gid)
	if err != nil {
		return nil, err
	}
	// renderOverviewCard 内部素材阶段与绘制阶段已合并计算，此处以整体近似拆分：
	// 素材≈字体/背景/头像加载，绘制≈整卡渲染，编码≈PNG 压缩
	assetMS := time.Since(assetStart).Seconds() * 1000
	encodeStart := time.Now()
	sendimg, err = factory.ToBytes(img)
	if err != nil {
		return nil, err
	}
	encodeMS := time.Since(encodeStart).Seconds() * 1000
	// 素材阶段约占 15%（经验值）：背景解码缩放 + 模糊是大头
	assetPart := assetMS * 0.15
	drawPart := assetMS - assetPart
	name := "数据总览"
	switch sect {
	case sectRank:
		name = "数据排行"
	case sectResp:
		name = "数据响应"
	case sectGroupRank:
		name = "群聊排行"
	case sectTraffic:
		name = "数据收发"
	}
	trackRender(name, assetPart, drawPart, encodeMS)
	return sendimg, nil
}

// newCardAt 在横屏画布 (x, y) 处创建 w×h 毛玻璃卡片，背景取自整幅模糊底图对应区域
func newCardAt(x, y, w, h int, blurback image.Image) *gg.Context {
	c := gg.NewContext(w, h)
	c.DrawRoundedRectangle(1, 1, float64(w-2), float64(h-2), 16)
	c.ClipPreserve()
	c.DrawImage(blurback, -x, -y)
	c.SetColor(colorswitch(140))
	c.FillPreserve()
	c.SetLineWidth(3)
	c.SetColor(colorswitch(100))
	c.ResetClip()
	c.Stroke()
	return c
}

// ---------- 各分区卡绘制 ----------

func cardTitle(c *gg.Context, fontbyte []byte, title, sub string) {
	_ = c.ParseFontFace(fontbyte, 44)
	c.SetColor(fontcolorswitch())
	c.DrawStringAnchored(title, 40, 54, 0, 0.5)
	if sub != "" {
		tw, _ := c.MeasureString(title)
		_ = c.ParseFontFace(fontbyte, 28)
		// 副标题右对齐，与标题之间保留间距，超宽省略，避免碰撞或越界
		maxSub := float64(c.W()) - 80 - tw - 40
		if maxSub <= 0 {
			return
		}
		if fw, _ := c.MeasureString(sub); fw > maxSub {
			sub = ellipsizeCard(c, sub, maxSub)
		}
		fw, _ := c.MeasureString(sub)
		c.SetColor(colorswitch(160))
		c.DrawStringAnchored(sub, float64(c.W())-40-fw, 54, 0, 0.5)
	}
}

func drawPlaceholder(c *gg.Context, fontbyte []byte, text string) {
	_ = c.ParseFontFace(fontbyte, 36)
	c.SetColor(colorswitch(140))
	c.DrawStringAnchored(text, float64(c.W())/2, float64(c.H())/2, 0.5, 0.5)
}

// drawAlertCard 预警横幅：红色描边 + 三角警示图标 + 单行合并文案（横屏空间下不再逐条堆叠）
func drawAlertCard(c *gg.Context, fontbyte []byte, alerts []alertItem) {
	c.SetRGBA255(255, 82, 82, 70)
	c.DrawRoundedRectangle(1, 1, float64(c.W()-2), float64(c.H()-2), 16)
	c.Fill()
	c.SetLineWidth(3)
	c.SetRGBA255(255, 82, 82, 200)
	c.DrawRoundedRectangle(1, 1, float64(c.W()-2), float64(c.H()-2), 16)
	c.Stroke()
	// 三角形 + ! 图标
	tx, ty := float64(64), float64(c.H())/2
	c.SetRGBA255(255, 82, 82, 255)
	c.NewSubPath()
	c.MoveTo(tx, ty-24)
	c.LineTo(tx+26, ty+18)
	c.LineTo(tx-26, ty+18)
	c.ClosePath()
	c.Fill()
	_ = c.ParseFontFace(fontbyte, 28)
	c.SetRGBA255(255, 255, 255, 255)
	c.DrawStringAnchored("!", tx, ty+2, 0.5, 0.5)

	// 合并为单行，超宽省略
	_ = c.ParseFontFace(fontbyte, 30)
	texts := make([]string, 0, len(alerts))
	for i, a := range alerts {
		if i >= 3 {
			break
		}
		texts = append(texts, a.Text)
	}
	joined := strings.Join(texts, "　|　")
	if fw, _ := c.MeasureString(joined); fw > float64(c.W())-180 {
		joined = ellipsizeCard(c, joined, float64(c.W())-180)
	}
	c.SetRGBA255(255, 120, 120, 255)
	c.DrawStringAnchored(joined, 116, ty, 0, 0.5)
}

// drawRankCard 排行卡：左侧 top8 横向条形（行尾标注次数与占比），右侧占比饼图。
// 条形颜色与饼图扇区一一对应，占比直接写在条形行尾，不再另绘图例，避免文字被截断。
func drawRankCard(c *gg.Context, fontbyte []byte, view *RangeView) {
	cardTitle(c, fontbyte, "功能调用排行", fmt.Sprintf("合计 %d 次", view.TotalCalls))
	if len(view.Rank) == 0 {
		drawPlaceholder(c, fontbyte, "暂无命令调用数据（统计自插件启用后开始累积）")
		return
	}
	top := view.Rank
	if len(top) > 8 {
		top = top[:8]
	}
	W, H := float64(c.W()), float64(c.H())
	var maxCnt int64
	for _, r := range top {
		if r.Count > maxCnt {
			maxCnt = r.Count
		}
	}
	// 几何参数：整幅宽版 / 半幅窄版
	var by, rowH, labelW, barX, barW, pieCx, pieCy, pieR float64
	if W >= 1600 {
		by, rowH = 120, 58
		labelW, barX, barW = 320, 380, 1120
		pieCx, pieCy, pieR = W-350, (120+H)/2-10, 180
	} else {
		by, rowH = 110, 44
		labelW, barX, barW = 240, 290, 310
		pieCx, pieCy, pieR = W-230, (110+H-30)/2, 120
	}
	_ = c.ParseFontFace(fontbyte, 26)
	for i, r := range top {
		rowY := by + float64(i)*rowH
		midY := rowY + rowH/2
		col := chartColors[i%len(chartColors)]
		name := r.Name
		if r.Plugin != "" && r.Plugin != "aifalse" {
			name += " · " + r.Plugin
		}
		if fw, _ := c.MeasureString(name); fw > labelW {
			name = ellipsizeCard(c, name, labelW)
		}
		// 名称与条形同行居中对齐，修复行高不齐
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(name, 40, midY, 0, 0.5)
		// 底槽
		c.SetColor(slotColor())
		c.DrawRoundedRectangle(barX, midY-9, barW, 18, 9)
		c.Fill()
		ratio := 0.0
		if maxCnt > 0 {
			ratio = float64(r.Count) / float64(maxCnt)
		}
		if ratio < 0.02 {
			ratio = 0.02
		}
		c.SetColor(col)
		c.DrawRoundedRectangle(barX, midY-9, barW*ratio, 18, 9)
		c.Fill()
		// 次数 + 占比
		pct := 0
		if view.TotalCalls > 0 {
			pct = int(float64(r.Count) / float64(view.TotalCalls) * 100)
		}
		val := strconv.FormatInt(r.Count, 10) + " 次 · " + strconv.Itoa(pct) + "%"
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(val, barX+barW+20, midY, 0, 0.5)
	}
	// 右侧饼图（颜色与条形一致，无需图例）
	drawPieDisc(c, pieCx, pieCy, pieR, rankSlices(view))
}

// drawGroupRankCard 当前群聊功能调用排行（按群统计）
func drawGroupRankCard(c *gg.Context, fontbyte []byte, view *RangeView, gid int64) {
	cmds := view.GroupCmds[gid]
	var total int64
	for _, n := range cmds {
		total += n
	}
	cardTitle(c, fontbyte, "当前群聊调用排行", fmt.Sprintf("本群合计 %d 次", total))
	if len(cmds) == 0 {
		drawPlaceholder(c, fontbyte, "本群暂无功能调用数据（统计自插件启用后开始累积）")
		return
	}
	type row struct {
		name string
		cnt  int64
	}
	rows := make([]row, 0, len(cmds))
	var maxCnt int64
	for name, n := range cmds {
		rows = append(rows, row{name: name, cnt: n})
		if n > maxCnt {
			maxCnt = n
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].cnt > rows[j].cnt })
	if len(rows) > 8 {
		rows = rows[:8]
	}
	W := float64(c.W())
	var by, rowH, labelW, barX, barW float64
	if W >= 1600 {
		by, rowH = 120, 58
		labelW, barX, barW = 320, 380, 1120
	} else {
		by, rowH = 110, 44
		labelW, barX, barW = 240, 290, 310
	}
	_ = c.ParseFontFace(fontbyte, 26)
	for i, r := range rows {
		midY := by + float64(i)*rowH + rowH/2
		col := chartColors[i%len(chartColors)]
		name := r.name
		if fw, _ := c.MeasureString(name); fw > labelW {
			name = ellipsizeCard(c, name, labelW)
		}
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(name, 40, midY, 0, 0.5)
		c.SetColor(slotColor())
		c.DrawRoundedRectangle(barX, midY-9, barW, 18, 9)
		c.Fill()
		ratio := 0.0
		if maxCnt > 0 {
			ratio = float64(r.cnt) / float64(maxCnt)
		}
		if ratio < 0.02 {
			ratio = 0.02
		}
		c.SetColor(col)
		c.DrawRoundedRectangle(barX, midY-9, barW*ratio, 18, 9)
		c.Fill()
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(strconv.FormatInt(r.cnt, 10)+" 次", barX+barW+20, midY, 0, 0.5)
	}
}

// drawTrafficCard 数据收发：区间收到的消息数 vs 机器人发送的消息数
func drawTrafficCard(c *gg.Context, fontbyte []byte, view *RangeView) {
	cardTitle(c, fontbyte, "数据收发", fmt.Sprintf("近 %d 天", view.Days))
	W := float64(c.W())
	days := float64(view.Days)
	if days < 1 {
		days = 1
	}
	recv, sent := view.TotalMsgs, view.TotalSent
	maxV := recv
	if sent > maxV {
		maxV = sent
	}
	blocks := []struct {
		label string
		value int64
		col   color.NRGBA
		x     float64
	}{
		{label: "收到消息", value: recv, col: chartColors[0], x: 90},
		{label: "机器人发送", value: sent, col: chartColors[2], x: W/2 + 60},
	}
	barW := W/2 - 150
	for _, b := range blocks {
		_ = c.ParseFontFace(fontbyte, 30)
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(b.label, b.x, 130, 0, 0.5)
		_ = c.ParseFontFace(fontbyte, 72)
		c.SetColor(b.col)
		c.DrawStringAnchored(strconv.FormatInt(b.value, 10), b.x, 202, 0, 0.5)
		_ = c.ParseFontFace(fontbyte, 26)
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(fmt.Sprintf("条 · 日均 %.1f 条", float64(b.value)/days), b.x, 256, 0, 0.5)
		ratio := 0.0
		if maxV > 0 {
			ratio = float64(b.value) / float64(maxV)
		}
		if ratio < 0.02 {
			ratio = 0.02
		}
		c.SetColor(slotColor())
		c.DrawRoundedRectangle(b.x, 288, barW, 20, 10)
		c.Fill()
		c.SetColor(b.col)
		c.DrawRoundedRectangle(b.x, 288, barW*ratio, 20, 10)
		c.Fill()
	}
}

// rankSlices 排行占比切片（top5 + 其他）
func rankSlices(view *RangeView) []donutSlice {
	var slices []donutSlice
	rest := view.TotalCalls
	for i, r := range view.Rank {
		if i >= 5 {
			break
		}
		slices = append(slices, donutSlice{Label: r.Name, Value: float64(r.Count), Color: chartColors[i]})
		rest -= r.Count
	}
	if rest > 0 {
		slices = append(slices, donutSlice{Label: "其他", Value: float64(rest), Color: chartColors[7]})
	}
	return slices
}

func slotColor() color.RGBA {
	if isday {
		return color.RGBA{R: 210, G: 210, B: 210, A: 255}
	}
	return color.RGBA{R: 60, G: 60, B: 60, A: 255}
}

// drawPieDisc 饼图（仅底盘与扇区，占比标注由条形行承担）
func drawPieDisc(c *gg.Context, cx, cy, r float64, slices []donutSlice) {
	var total float64
	for _, s := range slices {
		total += s.Value
	}
	// 底盘
	c.SetColor(slotColor())
	c.DrawCircle(cx, cy, r)
	c.Fill()
	if total <= 0 {
		return
	}
	angle := -0.5 * math.Pi
	for _, s := range slices {
		sweep := s.Value / total * 2 * math.Pi
		if sweep <= 0 {
			continue
		}
		c.SetColor(s.Color)
		c.NewSubPath()
		c.MoveTo(cx, cy)
		c.DrawEllipticalArc(cx, cy, r, r, angle, angle+sweep)
		c.ClosePath()
		c.Fill()
		angle += sweep
	}
}

// drawRespCard 响应速度卡：平均 / P95 折线
func drawRespCard(c *gg.Context, fontbyte []byte, view *RangeView) {
	var avgPts, p95Pts []float64
	has := false
	for _, p := range view.Points {
		avgPts = append(avgPts, p.AvgMS)
		p95Pts = append(p95Pts, p.P95MS)
		if p.RespN > 0 {
			has = true
		}
	}
	if !has {
		drawPlaceholder(c, fontbyte, "暂无响应耗时数据（依赖命令回显或自有命令计时）")
		return
	}
	labels := make([]string, len(view.Points))
	for i, p := range view.Points {
		labels[i] = p.Date[5:]
	}
	W, H := float64(c.W()), float64(c.H())
	drawLineChart(c, fontbyte, 120, 104, W-170, H-206,
		[]lineSeries{
			{Name: "平均响应", Color: chartColors[0], Points: avgPts},
			{Name: "95%响应", Color: chartColors[3], Points: p95Pts},
		}, labels, "ms")
	// 底部统计行与 x 轴标签之间已预留间距
	_ = c.ParseFontFace(fontbyte, 28)
	c.SetColor(colorswitch(150))
	last := view.Points[len(view.Points)-1]
	c.DrawStringAnchored(fmt.Sprintf("最新: 平均 %.0fms · P95 %.0fms · 样本 %d",
		last.AvgMS, last.P95MS, last.RespN), 40, H-30, 0, 0.5)
}

// drawUserCard 用户交互卡：左消息量折线，右活跃用户/群折线
func drawUserCard(c *gg.Context, fontbyte []byte, view *RangeView) {
	cardTitle(c, fontbyte, "用户交互统计", fmt.Sprintf("累计 %d 条 · 去重 %d 人", view.TotalMsgs, view.UniqueUsers))
	var msgs, dau, grps []float64
	for _, p := range view.Points {
		msgs = append(msgs, float64(p.Msgs))
		dau = append(dau, float64(p.DAU))
		grps = append(grps, float64(p.Groups))
	}
	labels := make([]string, len(view.Points))
	for i, p := range view.Points {
		labels[i] = p.Date[5:]
	}
	W, H := float64(c.W()), float64(c.H())
	// 左侧预留 y 轴刻度文字宽度，两图之间预留中缝与第二图刻度位
	w1 := (W - 320) / 2
	chartH := H - 174
	drawLineChart(c, fontbyte, 130, 104, w1, chartH,
		[]lineSeries{{Name: "消息量", Color: chartColors[1], Points: msgs}}, labels, "条")
	drawLineChart(c, fontbyte, 130+w1+150, 104, w1, chartH,
		[]lineSeries{
			{Name: "活跃用户", Color: chartColors[2], Points: dau},
			{Name: "活跃群", Color: chartColors[4], Points: grps},
		}, labels, "个")
}

// drawRenderCard 渲染性能卡：素材加载/绘制/编码三段横向条形
func drawRenderCard(c *gg.Context, fontbyte []byte, view *RangeView) {
	cardTitle(c, fontbyte, "渲染性能监测", "对应 FCP/LCP 口径的图片渲染分段耗时")
	if len(view.Renders) == 0 {
		drawPlaceholder(c, fontbyte, "暂无渲染样本")
		return
	}
	// 聚合所有卡片类型
	var asset, draw, encode float64
	for _, r := range view.Renders {
		asset += r.Asset
		draw += r.Draw
		encode += r.Encode
	}
	n := float64(len(view.Renders))
	asset /= n
	draw /= n
	encode /= n
	total := asset + draw + encode
	phases := []struct {
		name  string
		ms    float64
		color color.NRGBA
	}{
		{"素材加载", asset, chartColors[4]},
		{"绘制", draw, chartColors[0]},
		{"PNG编码", encode, chartColors[2]},
	}
	_ = c.ParseFontFace(fontbyte, 28)
	W, H := float64(c.W()), float64(c.H())
	barX, barEnd := 240.0, W-160
	for i, p := range phases {
		rowY := 130 + float64(i)*84
		midY := rowY + 16
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(p.name, 40, midY, 0, 0.5)
		c.SetColor(slotColor())
		c.DrawRoundedRectangle(barX, rowY, barEnd-barX, 32, 14)
		c.Fill()
		ratio := 0.0
		if total > 0 {
			ratio = p.ms / total
		}
		if ratio < 0.02 {
			ratio = 0.02
		}
		c.SetColor(p.color)
		c.DrawRoundedRectangle(barX, rowY, (barEnd-barX)*ratio, 32, 14)
		c.Fill()
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(fmt.Sprintf("%.0fms", p.ms), W-140, midY, 0, 0.5)
	}
	_ = c.ParseFontFace(fontbyte, 26)
	c.SetColor(colorswitch(150))
	c.DrawStringAnchored(fmt.Sprintf("合计 %.0fms/次 · 覆盖 %d 类卡片 · 样本按近 %d 次聚合",
		total, len(view.Renders), renderStatsCap), 40, H-32, 0, 0.5)
}

// drawErrCard 错误率卡：逐日错误率折线 + 阈值线
func drawErrCard(c *gg.Context, fontbyte []byte, view *RangeView) {
	cfg := snapshotOverviewCfg()
	var rates []float64
	has := false
	for _, p := range view.Points {
		rates = append(rates, p.ErrRate)
		if p.Calls > 0 {
			has = true
		}
	}
	if !has {
		drawPlaceholder(c, fontbyte, "暂无调用数据，错误率无法计算")
		return
	}
	labels := make([]string, len(view.Points))
	for i, p := range view.Points {
		labels[i] = p.Date[5:]
	}
	W, H := float64(c.W()), float64(c.H())
	series := []lineSeries{{Name: "错误率", Color: chartColors[3], Points: rates}}
	drawErrLineChart(c, fontbyte, 120, 104, W-170, H-206, series, labels, cfg.Err)
	_ = c.ParseFontFace(fontbyte, 28)
	c.SetColor(colorswitch(150))
	c.DrawStringAnchored(fmt.Sprintf("最新 %.2f%% · 范围错误率 %.2f%%（%d 错 / %d 调用）· 阈值 %.0f%%",
		view.Points[len(view.Points)-1].ErrRate, rangeErrRate(view), view.TotalErrs, view.TotalCalls, cfg.Err), 40, H-30, 0, 0.5)
}

// drawErrLineChart 带阈值虚线的折线图（错误率专用，上限固定 100%）
func drawErrLineChart(c *gg.Context, fontbyte []byte, x, y, w, h float64, series []lineSeries, xLabels []string, threshold float64) {
	drawLineChartCapped(c, fontbyte, x, y, w, h, series, xLabels, "%", 100)
	if threshold > 0 && threshold < 100 {
		_ = c.ParseFontFace(fontbyte, 24)
		ty := y + h - h*threshold/100
		c.SetRGBA255(255, 100, 100, 160)
		c.SetLineWidth(3)
		c.SetDash(12, 9)
		c.MoveTo(x, ty)
		c.LineTo(x+w, ty)
		c.Stroke()
		c.SetDash()
		// 标注画在虚线左端上方（右端有图例，左端更空），贴近图例或 x 轴时省略文字
		if ty-16 > y+64 && ty+16 < y+h {
			c.DrawStringAnchored(fmt.Sprintf("阈值 %.0f%%", threshold), x+6, ty-16, 0, 0.5)
		}
	}
}

// drawResCard 资源占用卡：当日逐时 CPU/内存折线 + 实时数值
func drawResCard(c *gg.Context, fontbyte []byte, view *RangeView) {
	cardTitle(c, fontbyte, "资源占用", fmt.Sprintf("进程内存 %.0f MB · 采样粒度 1 分钟", view.ProcMB))
	var cpu, mem []float64
	has := false
	for h := 0; h < 24; h++ {
		cpu = append(cpu, view.CPUHourly[h])
		mem = append(mem, view.MemHourly[h])
		if view.CPUHourly[h] > 0 || view.MemHourly[h] > 0 {
			has = true
		}
	}
	if !has {
		drawPlaceholder(c, fontbyte, "暂无资源采样（每小时自动聚合，请稍后再来）")
		return
	}
	hours := make([]string, 24)
	for h := range hours {
		hours[h] = strconv.Itoa(h) + "时"
	}
	W, H := float64(c.W()), float64(c.H())
	drawLineChart(c, fontbyte, 120, 104, W-170, H-206,
		[]lineSeries{
			{Name: "CPU", Color: chartColors[0], Points: cpu},
			{Name: "内存", Color: chartColors[2], Points: mem},
		}, hours, "%")
	_ = c.ParseFontFace(fontbyte, 28)
	c.SetColor(colorswitch(150))
	c.DrawStringAnchored(fmt.Sprintf("CPU 实时 %.0f%% · 内存实时 %.0f%%（阈值为经验参考，资源卡不受预警阈值影响）",
		cpu[len(cpu)-1], mem[len(mem)-1]), 40, H-30, 0, 0.5)
}

// ---------- 通用图表原语 ----------

// lineSeries 折线序列
type lineSeries struct {
	Name   string
	Color  color.NRGBA
	Points []float64
}

// donutSlice 饼图切片
type donutSlice struct {
	Label string
	Value float64
	Color color.NRGBA
}

// drawLineChart 网格折线图：自动量程（从 0 起）、图例、x 轴抽样标签
func drawLineChart(c *gg.Context, fontbyte []byte, x, y, w, h float64, series []lineSeries, xLabels []string, yUnit string) {
	drawLineChartCore(c, fontbyte, x, y, w, h, series, xLabels, yUnit, 0, true)
}

// drawLineChartCapped 固定量程上限的折线图
func drawLineChartCapped(c *gg.Context, fontbyte []byte, x, y, w, h float64, series []lineSeries, xLabels []string, yUnit string, cap float64) {
	drawLineChartCore(c, fontbyte, x, y, w, h, series, xLabels, yUnit, cap, false)
}

func drawLineChartCore(c *gg.Context, fontbyte []byte, x, y, w, h float64, series []lineSeries, xLabels []string, yUnit string, cap float64, autoMax bool) {
	if w <= 0 || h <= 0 {
		return
	}
	maxV := cap
	if autoMax {
		for _, s := range series {
			for _, p := range s.Points {
				if p > maxV {
					maxV = p
				}
			}
		}
		if maxV <= 0 {
			maxV = 1
		}
		maxV *= 1.15
	}
	// y 轴刻度：先测量最宽刻度文本，图区整体右移完整容纳，避免被卡片左缘裁切
	_ = c.ParseFontFace(fontbyte, 26)
	tickTexts := make([]string, 5)
	tickW := 0.0
	for i := 0; i <= 4; i++ {
		val := maxV * float64(i) / 4
		txt := fmt.Sprintf("%.0f%s", val, yUnit)
		if maxV >= 1000 {
			txt = fmt.Sprintf("%.1fk%s", val/1000, yUnit)
		}
		tickTexts[i] = txt
		if fw, _ := c.MeasureString(txt); fw > tickW {
			tickW = fw
		}
	}
	if shift := tickW + 16 - x; shift > 0 {
		x += shift
		w -= shift
	}
	for i := 0; i <= 4; i++ {
		frac := float64(i) / 4
		gy := y + h - h*frac
		c.SetColor(colorswitch(40))
		c.SetLineWidth(1)
		c.MoveTo(x, gy)
		c.LineTo(x+w, gy)
		c.Stroke()
		c.SetColor(colorswitch(130))
		fw, _ := c.MeasureString(tickTexts[i])
		px := x - fw - 10
		if px < 0 { // 度量偏差兜底：贴卡片左缘完整显示
			px = 0
		}
		c.DrawStringAnchored(tickTexts[i], px, gy, 0, 0.5)
	}
	if maxV <= 0 {
		maxV = 1
	}
	n := 0
	for _, s := range series {
		if len(s.Points) > n {
			n = len(s.Points)
		}
	}
	if n == 0 {
		return
	}
	padL := 20.0
	innerW := w - padL*2
	for _, s := range series {
		if len(s.Points) == 0 {
			continue
		}
		c.SetColor(s.Color)
		c.SetLineWidth(5)
		c.NewSubPath()
		var pts [][2]float64
		for i, p := range s.Points {
			frac := p / maxV
			if frac > 1 {
				frac = 1
			}
			if frac < 0 {
				frac = 0
			}
			px := x + padL
			if n > 1 {
				px = x + padL + innerW*float64(i)/float64(n-1)
			}
			py := y + h - h*frac
			pts = append(pts, [2]float64{px, py})
			if i == 0 {
				c.MoveTo(px, py)
			} else {
				c.LineTo(px, py)
			}
		}
		c.Stroke()
		for _, pt := range pts {
			c.DrawCircle(pt[0], pt[1], 6)
			c.Fill()
		}
	}
	// x 轴标签：按图宽自适应抽样（每标签约 120px），避免相邻文字重叠
	if len(xLabels) > 0 {
		_ = c.ParseFontFace(fontbyte, 26)
		maxLabels := int(w / 120)
		if maxLabels < 1 {
			maxLabels = 1
		}
		step := (n + maxLabels - 1) / maxLabels
		if step < 1 {
			step = 1
		}
		c.SetColor(colorswitch(130))
		for i := 0; i < n; i += step {
			px := x + padL
			if n > 1 {
				px = x + padL + innerW*float64(i)/float64(n-1)
			}
			lbl := xLabels[i]
			fw, _ := c.MeasureString(lbl)
			px -= fw / 2
			if px < x {
				px = x
			}
			if px+fw > x+w {
				px = x + w - fw
			}
			c.DrawStringAnchored(lbl, px, y+h+24, 0, 0.5)
		}
	}
	// 图例（右上，纵向排列避免相互重叠）
	_ = c.ParseFontFace(fontbyte, 26)
	lx := x + w
	for i, s := range series {
		fw, _ := c.MeasureString(s.Name)
		ly := y + 18 + float64(i)*36
		c.SetColor(s.Color)
		c.DrawRectangle(lx-fw-36, ly-10, 20, 20)
		c.Fill()
		c.SetColor(fontcolorswitch())
		c.DrawStringAnchored(s.Name, lx-8, ly, 1, 0.5)
	}
}

// rangeErrRate 范围内总错误率
func rangeErrRate(v *RangeView) float64 {
	if v.TotalCalls == 0 {
		return 0
	}
	return float64(v.TotalErrs) / float64(v.TotalCalls) * 100
}

// alertThresholdSummary 阈值摘要文本
func alertThresholdSummary() string {
	cfg := snapshotOverviewCfg()
	return fmt.Sprintf("阈值 CPU %.0f%% · 内存 %.0f%% · 错误率 %.0f%%", cfg.CPU, cfg.Mem, cfg.Err)
}
