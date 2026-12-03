// owner_render.go 主人状态横屏卡片渲染：仿「米环数据监测」网页看板风格——
// 深蓝黑底 + 青紫氛围光晕、卡片垂直渐变（#171d2b→#121722）、1px 微光描边、
// 青/玫红/靛蓝/琥珀霓虹配色、图标圆角块、平滑曲线 + 渐变面积图。
// 布局为横屏网格（2560 宽 2x 超采样，逻辑宽 1280）：头部横幅 + 双列两行四卡。
// 注意：本文件全部颜色不透明（半透明效果用预混合色实现，规避 gg 半透明圆 Fill 丢色 bug）。
package aifalse

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/kanban/banner"
	"github.com/FloatTech/gg"
	"github.com/FloatTech/gg/factory"
)

// 主人状态卡行高（横屏网格，对齐网页布局：心率通栏 + 双列两行 + 上报记录通栏）
const (
	ownerHeadH = 210 // 头部横幅
	ownerHRH   = 400 // 实时心率通栏卡
	ownerRow1H = 470 // 今日活动 / 近7日步数
	ownerRow2H = 470 // 最近睡眠 / 睡眠趋势
	ownerHistH = 440 // 最近上报记录通栏卡
)

// 网页看板配色（米环数据监测 index.html :root）
var (
	ownerBg     = color.NRGBA{R: 10, G: 13, B: 19, A: 255}    // #0a0d13 页面底色
	ownerCardHi = color.NRGBA{R: 26, G: 33, B: 48, A: 255}    // #1a2130 卡片渐变亮端（略提亮）
	ownerCardLo = color.NRGBA{R: 18, G: 23, B: 34, A: 255}    // #121722 卡片渐变暗端
	ownerTxt    = color.NRGBA{R: 231, G: 235, B: 243, A: 255} // #e7ebf3 主文字
	ownerMuted  = color.NRGBA{R: 139, G: 147, B: 167, A: 255} // #8b93a7 次要文字
	ownerCyan   = color.NRGBA{R: 34, G: 211, B: 238, A: 255}  // #22d3ee 步数
	ownerRose   = color.NRGBA{R: 251, G: 113, B: 133, A: 255} // #fb7185 心率
	ownerIndigo = color.NRGBA{R: 99, G: 102, B: 241, A: 255}  // #6366f1 深睡
	ownerSky    = color.NRGBA{R: 56, G: 189, B: 248, A: 255}  // #38bdf8 浅睡
	ownerViolet = color.NRGBA{R: 167, G: 139, B: 250, A: 255} // #a78bfa REM
	ownerAmber  = color.NRGBA{R: 245, G: 158, B: 11, A: 255}  // #f59e0b 清醒/目标
	ownerGreen  = color.NRGBA{R: 52, G: 211, B: 153, A: 255}  // #34d399 在线
	ownerGrid   = color.NRGBA{R: 44, G: 51, B: 66, A: 255}    // #2c3342 网格/描边（预混合）
)

// ownerRenderData 渲染所需的全部米环数据
type ownerRenderData struct {
	Sum       *mibandSummary
	HRPoints  []mibandHRPoint // 24h 心率曲线
	Steps     []mibandStep    // 近 7 日步数
	Sleep     *mibandSleep    // 最近一次睡眠
	SleepList []mibandSleep   // 最近 14 次睡眠（趋势图）
	History   []mibandHistory // 最近上报记录
}

// mixc 两个不透明颜色按 t 线性插值（预混合替代半透明叠加）
func mixc(a, b color.NRGBA, t float64) color.NRGBA {
	return color.NRGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		A: 255,
	}
}

// mixOn 底色 base 上叠加 alpha 比例的 col（等价 col@alpha 画在 base 上）
func mixOn(base, col color.NRGBA, alpha float64) color.NRGBA {
	return mixc(base, col, alpha)
}

// renderOwnerCard 渲染主人状态横屏长图（网页看板风格，恒定深色主题）
func renderOwnerCard(d *ownerRenderData) (image.Image, error) {
	fontbyte, err := getFont()
	if err != nil {
		return nil, err
	}

	// ---------- 横屏网格布局：头部 + 心率通栏 + 双列两行 + 上报记录通栏 ----------
	y := ovTopPad + ownerHeadH + ovGapY
	cards := []ovCard{
		{x: ovPad, y: y, w: ovFullW, h: ownerHRH}, // 心率（网页 wide 布局）
	}
	y += ownerHRH + ovGapY
	cards = append(cards,
		ovCard{x: ovPad, y: y, w: ovColW, h: ownerRow1H},                   // 今日活动
		ovCard{x: ovPad + ovColW + ovGapX, y: y, w: ovColW, h: ownerRow1H}, // 近7日步数
	)
	y += ownerRow1H + ovGapY
	cards = append(cards,
		ovCard{x: ovPad, y: y, w: ovColW, h: ownerRow2H},                   // 最近睡眠
		ovCard{x: ovPad + ovColW + ovGapX, y: y, w: ovColW, h: ownerRow2H}, // 睡眠趋势（最近14次）
	)
	y += ownerRow2H + ovGapY
	cards = append(cards, ovCard{x: ovPad, y: y, w: ovFullW, h: ownerHistH}) // 最近上报记录
	y += ownerHistH
	totalH := y + ovFootH

	canvas := gg.NewContext(ovW, totalH)

	// ---------- 背景：深蓝黑 + 青/紫氛围光晕（低分辨率绘制后放大，天然平滑） ----------
	canvas.SetRGBA255(int(ownerBg.R), int(ownerBg.G), int(ownerBg.B), 255)
	canvas.DrawRectangle(0, 0, float64(canvas.W()), float64(canvas.H()))
	canvas.Fill()
	drawOwnerAmbient(canvas, totalH)

	// ---------- 头部卡 ----------
	headCard := newOwnerCard(ovPad, ovTopPad, ovFullW, ownerHeadH)
	drawOwnerHead(headCard, fontbyte, d)

	// ---------- 分区卡 ----------
	cardImgs := make([]*gg.Context, len(cards))
	for i, cd := range cards {
		c := newOwnerCard(cd.x, cd.y, cd.w, cd.h)
		switch i {
		case 0:
			drawOwnerHRCard(c, fontbyte, d)
		case 1:
			drawOwnerActivityCard(c, fontbyte, d)
		case 2:
			drawOwnerStepsCard(c, fontbyte, d)
		case 3:
			drawOwnerSleepCard(c, fontbyte, d)
		case 4:
			drawOwnerTrendCard(c, fontbyte, d)
		case 5:
			drawOwnerHistoryCard(c, fontbyte, d)
		}
		cardImgs[i] = c
	}

	// ---------- 合成（深底上轻阴影） ----------
	shadow := gg.NewContext(canvas.W(), canvas.H())
	shadow.SetRGBA255(0, 0, 0, 70)
	shadow.SetLineWidth(18)
	for _, cd := range append([]ovCard{{x: ovPad, y: ovTopPad, w: ovFullW, h: ownerHeadH}}, cards...) {
		shadow.DrawRoundedRectangle(float64(cd.x), float64(cd.y), float64(cd.w), float64(cd.h), 32)
		shadow.Stroke()
	}
	canvas.DrawImage(shadow.Image(), 0, 0)
	canvas.DrawImage(headCard.Image(), ovPad, ovTopPad)
	for i, cd := range cards {
		canvas.DrawImage(cardImgs[i].Image(), cd.x, cd.y)
	}

	if err = canvas.ParseFontFace(fontbyte, 48); err != nil {
		return nil, err
	}
	footCol := mixOn(ownerBg, ownerMuted, 0.55) // #58627a 落款
	canvas.SetRGBA255(int(footCol.R), int(footCol.G), int(footCol.B), 255)
	canvas.DrawStringAnchored("米环数据监测 · Created By ZeroBot-Plugin-QQOfficial "+banner.Version,
		float64(canvas.W())/2, float64(canvas.H())-float64(ovFootH)/2, 0.5, 0.5)

	return canvas.Image(), nil
}

// drawOwnerAmbient 网页同款氛围光晕：右上青色 + 左下紫色（小画布同心环光栅化后放大）
func drawOwnerAmbient(canvas *gg.Context, totalH int) {
	gw, gh := ovW/4, totalH/4
	glow := gg.NewContext(gw, gh)
	// 网页：radial 1200x500 at 80% -10% cyan 8%；radial 900x400 at 10% 110% violet 7%
	fw, fh := float64(gw), float64(gh)
	drawGlowDisc(glow, fw*0.80, -fh*0.10, fw*0.55, ownerCyan, 0.10)
	drawGlowDisc(glow, fw*0.10, fh*1.10, fw*0.45, ownerViolet, 0.09)
	canvas.DrawImageAnchored(factory.Size(glow.Image(), ovW, totalH).Image(), 0, 0, 0, 0)
}

// drawGlowDisc 同心环光晕：中心最强向外衰减（不透明预混合，规避半透明圆 bug）
func drawGlowDisc(c *gg.Context, cx, cy, maxR float64, col color.NRGBA, maxA float64) {
	const step = 4 // 小画布上 4px 步长足够平滑
	for r := maxR; r > 0; r -= step {
		t := r / maxR
		a := maxA * t * t // 二次衰减更接近高斯光晕
		cc := mixc(ownerBg, col, a)
		c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
		c.DrawCircle(cx, cy, r)
		c.Fill()
	}
}

// newOwnerCard 网页风卡片：垂直渐变（亮→暗）圆角矩形 + 1px 微光描边
func newOwnerCard(x, y, w, h int) *gg.Context {
	c := gg.NewContext(w, h)
	c.DrawRoundedRectangle(1, 1, float64(w-2), float64(h-2), 32)
	c.ClipPreserve()
	// 渐变：24 条横带插值 ownerCardHi→ownerCardLo
	const bands = 24
	bh := float64(h) / bands
	for i := 0; i < bands; i++ {
		cc := mixc(ownerCardLo, ownerCardHi, 1-float64(i)/float64(bands-1))
		c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
		c.DrawRectangle(0, float64(i)*bh, float64(w), bh+1)
		c.Fill()
	}
	c.ResetClip()
	// 1px 描边（2x 画布用 2px），预混合到卡色
	edge := mixOn(ownerCardLo, ownerTxt, 0.09)
	c.SetRGBA255(int(edge.R), int(edge.G), int(edge.B), 255)
	c.SetLineWidth(2)
	c.DrawRoundedRectangle(1, 1, float64(w-2), float64(h-2), 32)
	c.Stroke()
	return c
}

// ownerIconKind 卡片标题图标类型
type ownerIconKind int

const (
	iconHeart  ownerIconKind = iota // 心率
	iconFeet                        // 今日步数
	iconMoon                        // 睡眠
	iconBars                        // 步数柱状
	iconLayers                      // 睡眠趋势（分段堆叠）
	iconList                        // 上报记录
)

// drawOwnerIcon 主题色圆角图标块 + 矢量符号（网页 .icon 样式）
func drawOwnerIcon(c *gg.Context, kind ownerIconKind, col color.NRGBA, x, y float64) {
	// 60x60 圆角块，主题色 12% 叠在卡色上（矩形半透明 Fill 无丢色 bug）
	c.SetRGBA255(int(col.R), int(col.G), int(col.B), 32)
	c.DrawRoundedRectangle(x, y, 60, 60, 18)
	c.Fill()
	cx, cy := x+30, y+30
	c.SetRGBA255(int(col.R), int(col.G), int(col.B), 255)
	switch kind {
	case iconHeart: // 实心心形：两圆 + 三角
		c.DrawCircle(cx-9, cy-6, 10)
		c.Fill()
		c.DrawCircle(cx+9, cy-6, 10)
		c.Fill()
		c.MoveTo(cx-18, cy-2)
		c.LineTo(cx+18, cy-2)
		c.LineTo(cx, cy+18)
		c.ClosePath()
		c.Fill()
	case iconFeet: // 双脚印：两个错位圆角竖胶囊
		c.DrawRoundedRectangle(cx-17, cy-16, 13, 26, 6.5)
		c.Fill()
		c.DrawRoundedRectangle(cx+4, cy-10, 13, 26, 6.5)
		c.Fill()
	case iconMoon: // 月牙：主题色圆 + 卡底色圆覆盖
		c.DrawCircle(cx-2, cy, 16)
		c.Fill()
		c.SetRGBA255(int(ownerCardHi.R), int(ownerCardHi.G), int(ownerCardHi.B), 255)
		c.DrawCircle(cx+8, cy-7, 14)
		c.Fill()
	case iconBars: // 三根小柱
		c.DrawRoundedRectangle(cx-18, cy+2, 9, 14, 3)
		c.Fill()
		c.DrawRoundedRectangle(cx-4.5, cy-6, 9, 22, 3)
		c.Fill()
		c.DrawRoundedRectangle(cx+9, cy-16, 9, 32, 3)
		c.Fill()
	case iconLayers: // 三层分段横条（睡眠趋势）
		c.DrawRoundedRectangle(cx-16, cy-17, 32, 9, 4.5)
		c.Fill()
		c.DrawRoundedRectangle(cx-20, cy-4.5, 40, 9, 4.5)
		c.Fill()
		c.DrawRoundedRectangle(cx-13, cy+8, 26, 9, 4.5)
		c.Fill()
	case iconList: // 三行记录（上报明细）
		for i := 0; i < 3; i++ {
			ly := cy - 13 + float64(i)*13
			c.DrawCircle(cx-13, ly, 4.5)
			c.Fill()
			c.DrawRoundedRectangle(cx-3, ly-4, 30, 8, 4)
			c.Fill()
		}
	}
}

// drawOwnerCardHead 卡片标题：图标块 + 标题 + 右对齐副标题（网页 .panel-head 样式）
func drawOwnerCardHead(c *gg.Context, fontbyte []byte, kind ownerIconKind, col color.NRGBA, title, sub string) {
	drawOwnerIcon(c, kind, col, 40, 38)
	_ = c.ParseFontFace(fontbyte, 40)
	c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
	c.DrawStringAnchored(title, 118, 68, 0, 0.5)
	if sub != "" {
		_ = c.ParseFontFace(fontbyte, 26)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored(sub, float64(c.W())-40, 68, 1, 0.5)
	}
}

// ownerChip 画一个胶囊 chip（网页 .chip 样式），返回占用宽度
func ownerChip(c *gg.Context, fontbyte []byte, text string, dotCol *color.NRGBA, rightX, cy float64) float64 {
	_ = c.ParseFontFace(fontbyte, 26)
	tw, _ := c.MeasureString(text)
	dotW := 0.0
	if dotCol != nil {
		dotW = 30
	}
	w := 40 + dotW + tw
	x := rightX - w
	h := 52.0
	// 胶囊底（白 2% 预混合）+ 描边
	bg := mixOn(ownerCardHi, ownerTxt, 0.03)
	c.SetRGBA255(int(bg.R), int(bg.G), int(bg.B), 255)
	c.DrawRoundedRectangle(x, cy-h/2, w, h, h/2)
	c.Fill()
	c.SetRGBA255(int(ownerGrid.R), int(ownerGrid.G), int(ownerGrid.B), 255)
	c.SetLineWidth(2)
	c.DrawRoundedRectangle(x, cy-h/2, w, h, h/2)
	c.Stroke()
	if dotCol != nil {
		// 状态点带辉光（两层预混合环）
		glow := mixOn(ownerCardHi, *dotCol, 0.35)
		c.SetRGBA255(int(glow.R), int(glow.G), int(glow.B), 255)
		c.DrawCircle(x+34, cy, 14)
		c.Fill()
		c.SetRGBA255(int(dotCol.R), int(dotCol.G), int(dotCol.B), 255)
		c.DrawCircle(x+34, cy, 8)
		c.Fill()
	}
	c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
	c.DrawStringAnchored(text, x+40+dotW, cy, 0, 0.5)
	return w
}

// drawOwnerHead 头部横幅：logo 辉光点 + 标题 + 右侧 chips + 三行摘要
func drawOwnerHead(c *gg.Context, fontbyte []byte, d *ownerRenderData) {
	s := d.Sum
	W := float64(c.W())

	// logo 圆点（网页同款：在线时青色脉冲，离线灰）
	logoCol := &ownerCyan
	dotCol := &ownerGreen
	if !s.Online {
		logoCol = &ownerMuted
		dotCol = &ownerMuted
	}
	glowC := mixOn(ownerCardHi, *logoCol, 0.30)
	c.SetRGBA255(int(glowC.R), int(glowC.G), int(glowC.B), 255)
	c.DrawCircle(66, 64, 22)
	c.Fill()
	c.SetRGBA255(int(logoCol.R), int(logoCol.G), int(logoCol.B), 255)
	c.DrawCircle(66, 64, 12)
	c.Fill()

	_ = c.ParseFontFace(fontbyte, 62)
	c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
	c.DrawStringAnchored("主人状态", 102, 64, 0, 0.5)

	// 右侧 chips：在线状态 + 更新时间
	reportTxt := "更新于 --"
	if s.LastReport.Ts > 0 {
		reportTxt = "更新于 " + time.UnixMilli(s.LastReport.Ts).Local().Format("15:04")
	}
	onlineTxt := "在线"
	if !s.Online {
		onlineTxt = "离线"
	}
	right := W - 44
	w2 := ownerChip(c, fontbyte, reportTxt, nil, right, 64)
	_ = c.ParseFontFace(fontbyte, 26)
	w1 := ownerChip(c, fontbyte, onlineTxt, dotCol, right-w2-16, 64)
	_ = w1

	// 摘要三行
	_ = c.ParseFontFace(fontbyte, 30)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	for i, ln := range ownerHeadLines(d) {
		c.DrawStringAnchored(ln, 102, 126+float64(i)*34, 0, 0.5)
	}
}

// ownerHeadLines 头部三行摘要文案
func ownerHeadLines(d *ownerRenderData) []string {
	s := d.Sum
	reportTxt := "暂无上报"
	if s.LastReport.Ts > 0 {
		reportTxt = time.UnixMilli(s.LastReport.Ts).Local().Format("01-02 15:04")
		if s.LastReport.Source != "" {
			reportTxt += "（" + s.LastReport.Source + "）"
		}
	}
	line0 := "最近上报 " + reportTxt
	if s.LastReport.BandBattery != nil {
		line0 += fmt.Sprintf(" · 手环电量 %d%%", *s.LastReport.BandBattery)
	}
	sleepTxt := "昨夜睡眠 --"
	if h := sleepHours(d.Sleep); h >= 0 {
		sleepTxt = fmt.Sprintf("昨夜睡眠 %.1f 小时", h)
	}
	line1 := fmt.Sprintf("今日 %d 步 · 心率 %s 次/分 · %s · 距离 %.2f km · 消耗 %.0f 千卡",
		s.Today.Steps, ownerHRText(s), sleepTxt, s.Today.Distance/1000, s.Today.Calories)
	return []string{line0, line1, "生成于 " + time.Now().Format("2006-01-02 15:04:05")}
}

// ownerHRText 当前心率文本（无数据时为 --）
func ownerHRText(s *mibandSummary) string {
	if s.HR.Latest > 0 {
		return strconv.Itoa(s.HR.Latest)
	}
	if s.LastReport.HR > 0 {
		return strconv.Itoa(s.LastReport.HR)
	}
	return "--"
}

// sleepHours 最近睡眠总时长（小时），无数据返回 -1
// 时间戳为毫秒，直接按 3.6e6 ms/h 换算（勿用 time.Duration，其单位是纳秒）
func sleepHours(sl *mibandSleep) float64 {
	if sl == nil || sl.EndTs <= sl.StartTs {
		return -1
	}
	return float64(sl.EndTs-sl.StartTs) / 3.6e6
}

// ownerPt 折线图数据点
type ownerPt struct {
	X float64 // 归一化 0~1
	V float64
}

// drawOwnerAxisChart 网页风折线图：网格 + 刻度 + 平滑曲线 + 渐变面积 + 均值虚线
// 返回绘图区实际使用范围（供调试，暂不使用）
func drawOwnerAxisChart(c *gg.Context, fontbyte []byte, x, y, w, h float64, pts []ownerPt, col color.NRGBA, avg float64, unit string) {
	if len(pts) < 2 || w <= 0 || h <= 0 {
		_ = c.ParseFontFace(fontbyte, 30)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored("暂无采样数据", x+w/2, y+h/2, 0.5, 0.5)
		return
	}
	// 量程（网页：min = max(0, min-6)，上限留 6 余量）
	minV, maxV := pts[0].V, pts[0].V
	for _, p := range pts {
		if p.V < minV {
			minV = p.V
		}
		if p.V > maxV {
			maxV = p.V
		}
	}
	minV = math.Max(0, math.Floor(minV-6))
	maxV += 6
	if maxV-minV < 1 {
		maxV = minV + 1
	}
	// y 轴刻度文字预留宽度，图区右移
	_ = c.ParseFontFace(fontbyte, 24)
	tickW := 0.0
	tickN := 4
	ticks := make([]string, tickN+1)
	for i := 0; i <= tickN; i++ {
		v := minV + (maxV-minV)*float64(i)/float64(tickN)
		ticks[i] = fmt.Sprintf("%.0f%s", v, unit)
		if tw, _ := c.MeasureString(ticks[i]); tw > tickW {
			tickW = tw
		}
	}
	gx := x + tickW + 18
	gw := w - tickW - 60 // 右侧留均值标注空间
	if gw < 120 {
		gw = 120
	}
	yOf := func(v float64) float64 { return y + h - (v-minV)/(maxV-minV)*h }

	// 网格线与刻度（rgba(255,255,255,.06) 预混合）
	grid := mixOn(ownerCardLo, ownerTxt, 0.07)
	tickTxt := ownerMuted
	for i := 0; i <= tickN; i++ {
		gy := yOf(minV + (maxV-minV)*float64(i)/float64(tickN))
		c.SetRGBA255(int(grid.R), int(grid.G), int(grid.B), 255)
		c.SetLineWidth(1)
		c.MoveTo(gx, gy)
		c.LineTo(gx+gw, gy)
		c.Stroke()
		_ = c.ParseFontFace(fontbyte, 24)
		c.SetRGBA255(int(tickTxt.R), int(tickTxt.G), int(tickTxt.B), 255)
		c.DrawStringAnchored(ticks[i], gx-10, gy, 1, 0.5)
	}

	// 采样点映射
	n := len(pts)
	pxOf := func(i int) float64 { return gx + gw*pts[i].X }
	pyOf := func(i int) float64 { return yOf(pts[i].V) }

	// 中点二次贝塞尔平滑采样
	smooth := ownerSmoothPath(pxOf, pyOf, n)

	// 渐变面积：列×行光栅化（半透明用预混合，避免 Clip 交集 + gg DrawRectangle 会
	// 追加进当前 path 导致的「多边形∪矩形」误裁剪问题）
	const rows = 14
	rowH := h / rows
	colW := gw / 90
	for ci := 0; ci < 90; ci++ {
		tx := (float64(ci) + 0.5) / 90
		yc := ownerCurveYAt(pts, tx, yOf)
		startRow := int((yc - y) / rowH)
		if startRow < 0 {
			startRow = 0
		}
		for ri := startRow; ri < rows; ri++ {
			ry := y + rowH*float64(ri)
			a := 0.28 * (1 - float64(ri)/(rows-1))
			cc := mixOn(ownerCardLo, col, a)
			c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
			c.DrawRectangle(gx+colW*float64(ci), ry, colW+0.6, rowH+0.6)
			c.Fill()
		}
	}

	// 平滑主线（默认圆线帽）
	c.SetRGBA255(int(col.R), int(col.G), int(col.B), 255)
	c.SetLineWidth(5)
	c.MoveTo(smooth[0][0], smooth[0][1])
	for _, p := range smooth[1:] {
		c.LineTo(p[0], p[1])
	}
	c.Stroke()

	// 均值虚线（网页 markLine：灰虚线 + 左端标注）
	if avg > 0 && avg > minV && avg < maxV {
		ay := yOf(avg)
		c.SetRGBA255(int(ownerGrid.R), int(ownerGrid.G), int(ownerGrid.B), 255)
		c.SetLineWidth(3)
		c.SetDash(14, 10)
		c.MoveTo(gx, ay)
		c.LineTo(gx+gw, ay)
		c.Stroke()
		c.SetDash()
		_ = c.ParseFontFace(fontbyte, 22)
		lbl := fmt.Sprintf("均值 %.0f", avg)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored(lbl, gx+8, ay-12, 0, 0.5)
	}
}

// ownerCurveYAt 取归一化横坐标 tx（0~1）处曲线的像素 y（线性插值）
func ownerCurveYAt(pts []ownerPt, tx float64, yOf func(float64) float64) float64 {
	for i := 1; i < len(pts); i++ {
		if tx <= pts[i].X {
			t0, t1 := pts[i-1].X, pts[i].X
			f := 0.0
			if t1 > t0 {
				f = (tx - t0) / (t1 - t0)
			}
			v := pts[i-1].V + (pts[i].V-pts[i-1].V)*f
			return yOf(v)
		}
	}
	return yOf(pts[len(pts)-1].V)
}

// ownerSmoothPath 中点二次贝塞尔平滑采样（返回足够密的点列）
func ownerSmoothPath(pxOf func(int) float64, pyOf func(int) float64, n int) [][2]float64 {
	var out [][2]float64
	p0 := [2]float64{pxOf(0), pyOf(0)}
	out = append(out, p0)
	for i := 1; i < n; i++ {
		prev := [2]float64{pxOf(i - 1), pyOf(i - 1)}
		cur := [2]float64{pxOf(i), pyOf(i)}
		mid := [2]float64{(prev[0] + cur[0]) / 2, (prev[1] + cur[1]) / 2}
		// QuadraticTo(prev 为控制点, mid 为终点) 的 8 级采样
		for k := 1; k <= 8; k++ {
			t := float64(k) / 8
			mt := 1 - t
			qx := mt*mt*prev[0] + 2*mt*t*prev[0] + t*t*mid[0]
			qy := mt*mt*prev[1] + 2*mt*t*prev[1] + t*t*mid[1]
			out = append(out, [2]float64{qx, qy})
		}
	}
	return out
}

// drawOwnerHRCard 心率卡：当前心率大数字 + 24h 平滑曲线（rose 渐变面积 + 均值虚线）
func drawOwnerHRCard(c *gg.Context, fontbyte []byte, d *ownerRenderData) {
	s := d.Sum
	sub := "24 小时趋势"
	if s.HR.Cnt24 > 0 {
		sub = fmt.Sprintf("24 小时趋势 · 采样 %d 点", s.HR.Cnt24)
	}
	drawOwnerCardHead(c, fontbyte, iconHeart, ownerRose, "实时心率", sub)
	W, H := float64(c.W()), float64(c.H())

	// 左侧大数字
	_ = c.ParseFontFace(fontbyte, 150)
	c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
	hrTxt := ownerHRText(s)
	c.DrawStringAnchored(hrTxt, 110, 226, 0, 0.5)
	nw, _ := c.MeasureString(hrTxt)
	_ = c.ParseFontFace(fontbyte, 32)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	c.DrawStringAnchored("bpm", 110+nw+16, 226, 0, 0.5)
	_ = c.ParseFontFace(fontbyte, 28)
	c.DrawStringAnchored("当前心率", 110, 316, 0, 0.5)

	// 右侧 24h 曲线（起点避开左侧大数字与单位文字）
	pts := make([]ownerPt, 0, len(d.HRPoints))
	for i, p := range d.HRPoints {
		pts = append(pts, ownerPt{X: float64(i) / math.Max(1, float64(len(d.HRPoints)-1)), V: float64(p.Value)})
	}
	drawOwnerAxisChart(c, fontbyte, 460, 100, W-540, 236, pts, ownerRose, s.HR.Avg24, "")

	// 底行统计
	_ = c.ParseFontFace(fontbyte, 28)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	if s.HR.Cnt24 > 0 {
		c.DrawStringAnchored(fmt.Sprintf("24h 均值 %.1f · 最低 %d · 最高 %d",
			s.HR.Avg24, s.HR.Min24, s.HR.Max24), 40, H-32, 0, 0.5)
	} else {
		c.DrawStringAnchored("暂无 24h 统计数据", 40, H-32, 0, 0.5)
	}
}

// drawProgressRing 环形进度：底槽圆环 + 进度弧 + 中心百分比（cyan conic 风）
func drawProgressRing(c *gg.Context, fontbyte []byte, cx, cy, r, lw float64, pct float64, col color.NRGBA) {
	// 底槽：白 8% 预混合到卡色（不透明，规避半透明 stroke 风险）
	slot := mixOn(ownerCardLo, ownerTxt, 0.08)
	c.SetRGBA255(int(slot.R), int(slot.G), int(slot.B), 255)
	c.SetLineWidth(lw)
	c.NewSubPath()
	c.DrawArc(cx, cy, r, 0, 2*math.Pi)
	c.Stroke()
	if pct > 0.001 {
		c.SetRGBA255(int(col.R), int(col.G), int(col.B), 255)
		c.NewSubPath()
		c.DrawArc(cx, cy, r, -math.Pi/2, -math.Pi/2+2*math.Pi*pct)
		c.Stroke()
	}
	_ = c.ParseFontFace(fontbyte, 56)
	c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
	c.DrawStringAnchored(fmt.Sprintf("%.0f%%", pct*100), cx, cy-12, 0.5, 0.5)
	_ = c.ParseFontFace(fontbyte, 24)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	c.DrawStringAnchored("目标完成度", cx, cy+38, 0.5, 0.5)
}

// drawOwnerActivityCard 今日活动卡：步数大数字 + cyan 环形进度 + 距离/卡路里
func drawOwnerActivityCard(c *gg.Context, fontbyte []byte, d *ownerRenderData) {
	s := d.Sum
	sub := "目标 " + strconv.Itoa(s.StepGoal) + " 步"
	if s.StepGoal <= 0 {
		sub = "未设置步数目标"
	}
	drawOwnerCardHead(c, fontbyte, iconFeet, ownerCyan, "今日活动", sub)
	W, H := float64(c.W()), float64(c.H())

	_ = c.ParseFontFace(fontbyte, 150)
	c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
	stepTxt := strconv.Itoa(s.Today.Steps)
	c.DrawStringAnchored(stepTxt, 110, 250, 0, 0.5)
	nw, _ := c.MeasureString(stepTxt)
	_ = c.ParseFontFace(fontbyte, 32)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	c.DrawStringAnchored("步", 110+nw+16, 250, 0, 0.5)
	_ = c.ParseFontFace(fontbyte, 28)
	c.DrawStringAnchored("今日步数", 110, 340, 0, 0.5)

	if s.StepGoal > 0 {
		pct := float64(s.Today.Steps) / float64(s.StepGoal)
		if pct > 1 {
			pct = 1
		}
		drawProgressRing(c, fontbyte, W-230, 240, 100, 28, pct, ownerCyan)
	}

	_ = c.ParseFontFace(fontbyte, 28)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	c.DrawStringAnchored(fmt.Sprintf("距离 %.2f km · 消耗 %.0f 千卡",
		s.Today.Distance/1000, s.Today.Calories), 40, H-32, 0, 0.5)
}

// 睡眠分段配色（网页堆叠柱配色：indigo/sky/violet/amber）
var sleepSegColors = [4]color.NRGBA{ownerIndigo, ownerSky, ownerViolet, ownerAmber}

// drawOwnerSleepCard 睡眠卡：总时长 + 分段条 + 图例 + 入睡/醒来
func drawOwnerSleepCard(c *gg.Context, fontbyte []byte, d *ownerRenderData) {
	sl := d.Sleep
	sub := "昨夜分段"
	if sl != nil && sl.Date != "" {
		sub = sl.Date
	}
	drawOwnerCardHead(c, fontbyte, iconMoon, ownerIndigo, "最近睡眠", sub)
	W, H := float64(c.W()), float64(c.H())

	_ = c.ParseFontFace(fontbyte, 150)
	c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
	durTxt := "--"
	if h := sleepHours(sl); h >= 0 {
		durTxt = fmt.Sprintf("%.1f", h)
	}
	c.DrawStringAnchored(durTxt, 110, 228, 0, 0.5)
	nw, _ := c.MeasureString(durTxt)
	_ = c.ParseFontFace(fontbyte, 32)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	c.DrawStringAnchored("小时", 110+nw+16, 228, 0, 0.5)
	_ = c.ParseFontFace(fontbyte, 28)
	c.DrawStringAnchored("总时长", 110, 318, 0, 0.5)

	if sl != nil {
		drawSleepBar(c, fontbyte, 430, 160, W-480, 46, sl)
	}

	_ = c.ParseFontFace(fontbyte, 28)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	if sl != nil && sl.EndTs > 0 {
		bottom := fmt.Sprintf("入睡 %s · 醒来 %s",
			time.UnixMilli(sl.StartTs).Local().Format("15:04"),
			time.UnixMilli(sl.EndTs).Local().Format("15:04"))
		if sl.Score != nil {
			bottom += fmt.Sprintf(" · 睡眠评分 %d", *sl.Score)
		}
		c.DrawStringAnchored(bottom, 40, H-32, 0, 0.5)
	} else {
		c.DrawStringAnchored("暂无睡眠记录", 40, H-32, 0, 0.5)
	}
}

// drawSleepBar 圆角睡眠分段条（深/浅/REM/清醒按分钟占比）+ 下方图例
func drawSleepBar(c *gg.Context, fontbyte []byte, x, y, w, h float64, sl *mibandSleep) {
	segs := []int{sl.Deep, sl.Light, sl.Rem, sl.Awake}
	total := 0
	for _, v := range segs {
		total += v
	}
	if total <= 0 {
		_ = c.ParseFontFace(fontbyte, 30)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored("暂无分段数据", x+w/2, y+h/2, 0.5, 0.5)
		return
	}
	// 圆角裁剪后逐段填充，最后描一圈微光细边
	c.DrawRoundedRectangle(x, y, w, h, h/2)
	c.ClipPreserve()
	cw := 0.0
	for i, v := range segs {
		if v <= 0 {
			continue
		}
		sw := w * float64(v) / float64(total)
		cc := sleepSegColors[i]
		c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
		c.DrawRectangle(x+cw, y, sw+0.6, h)
		c.Fill()
		cw += sw
	}
	c.ResetClip()
	edge := mixOn(ownerCardLo, ownerTxt, 0.10)
	c.SetRGBA255(int(edge.R), int(edge.G), int(edge.B), 255)
	c.SetLineWidth(2)
	c.DrawRoundedRectangle(x, y, w, h, h/2)
	c.Stroke()

	// 图例（单行四项均分）
	names := []string{"深睡", "浅睡", "REM", "清醒"}
	_ = c.ParseFontFace(fontbyte, 26)
	slot := w / float64(len(segs))
	for i, name := range names {
		lx := x + slot*float64(i) + 26
		ly := y + h + 56
		cc := sleepSegColors[i]
		c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
		c.DrawCircle(lx, ly, 9)
		c.Fill()
		c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
		c.DrawStringAnchored(fmt.Sprintf("%s %d分", name, segs[i]), lx+20, ly, 0, 0.5)
	}
}

// drawOwnerBars 网页风柱状图：cyan 渐变圆角柱 + amber 目标虚线 + 日期标签
func drawOwnerBars(c *gg.Context, fontbyte []byte, x, y, w, h float64, vals []float64, labels []string, goal float64, col color.NRGBA, unit string) {
	if len(vals) == 0 {
		_ = c.ParseFontFace(fontbyte, 30)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored("暂无数据", x+w/2, y+h/2, 0.5, 0.5)
		return
	}
	maxV := goal
	for _, v := range vals {
		if v > maxV {
			maxV = v
		}
	}
	if maxV <= 0 {
		maxV = 1
	}
	maxV *= 1.12
	// y 轴刻度预留
	_ = c.ParseFontFace(fontbyte, 24)
	tickW := 0.0
	ticks := make([]string, 5)
	for i := 0; i <= 4; i++ {
		v := maxV * float64(i) / 4
		t := fmt.Sprintf("%.0f%s", v, unit)
		if maxV >= 10000 {
			t = fmt.Sprintf("%.1fk%s", v/1000, unit)
		}
		ticks[i] = t
		if tw, _ := c.MeasureString(t); tw > tickW {
			tickW = tw
		}
	}
	gx := x + tickW + 18
	gw := w - tickW - 24
	yOf := func(v float64) float64 { return y + h - v/maxV*h }
	grid := mixOn(ownerCardLo, ownerTxt, 0.07)
	for i := 0; i <= 4; i++ {
		gy := yOf(maxV * float64(i) / 4)
		c.SetRGBA255(int(grid.R), int(grid.G), int(grid.B), 255)
		c.SetLineWidth(1)
		c.MoveTo(gx, gy)
		c.LineTo(gx+gw, gy)
		c.Stroke()
		_ = c.ParseFontFace(fontbyte, 24)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored(ticks[i], gx-10, gy, 1, 0.5)
	}
	// 圆角渐变柱
	n := len(vals)
	slot := gw / float64(n)
	barW := math.Min(56, slot*0.55)
	for i, v := range vals {
		cx := gx + slot*float64(i) + slot/2
		top := yOf(v)
		bot := y + h
		if top >= bot-2 {
			top = bot - 2
		}
		// 柱体：10 层横带渐变（顶部亮 → 底部暗）+ 圆角裁剪
		const bands = 10
		bandH := (bot - top) / bands
		c.DrawRoundedRectangle(cx-barW/2, top, barW, bot-top, 12)
		c.ClipPreserve()
		for bi := 0; bi < bands; bi++ {
			cc := mixc(col, mixOn(ownerCardLo, col, 0.35), float64(bi)/float64(bands-1))
			c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
			c.DrawRectangle(cx-barW/2-1, top+float64(bi)*bandH, barW+2, bandH+1)
			c.Fill()
		}
		c.ResetClip()
	}
	// 目标虚线（amber 50% 预混合）+ 标注
	if goal > 0 && goal < maxV {
		gy := yOf(goal)
		gcol := mixOn(ownerCardLo, ownerAmber, 0.55)
		c.SetRGBA255(int(gcol.R), int(gcol.G), int(gcol.B), 255)
		c.SetLineWidth(3)
		c.SetDash(14, 10)
		c.MoveTo(gx, gy)
		c.LineTo(gx+gw, gy)
		c.Stroke()
		c.SetDash()
		_ = c.ParseFontFace(fontbyte, 22)
		c.SetRGBA255(int(ownerAmber.R), int(ownerAmber.G), int(ownerAmber.B), 255)
		c.DrawStringAnchored("目标 "+fmt.Sprintf("%.0f", goal), gx+gw-4, gy-12, 1, 0.5)
	}
	// 日期标签
	_ = c.ParseFontFace(fontbyte, 24)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	for i, lb := range labels {
		cx := gx + slot*float64(i) + slot/2
		tw, _ := c.MeasureString(lb)
		c.DrawStringAnchored(lb, math.Min(cx-tw/2, gx+gw-tw), y+h+30, 0, 0.5)
	}
}

// drawOwnerStepsCard 近 7 日步数卡：渐变柱状图 + 日均/峰值底行
func drawOwnerStepsCard(c *gg.Context, fontbyte []byte, d *ownerRenderData) {
	drawOwnerCardHead(c, fontbyte, iconBars, ownerViolet, "近 7 日步数", "每日累计")
	W, H := float64(c.W()), float64(c.H())
	if len(d.Steps) == 0 {
		drawOwnerBars(c, fontbyte, 120, 110, W-170, H-210, nil, nil, 0, ownerCyan, "步")
		return
	}
	vals := make([]float64, len(d.Steps))
	labels := make([]string, len(d.Steps))
	for i, s := range d.Steps {
		vals[i] = float64(s.Steps)
		dt := s.Date
		if len(dt) >= 10 {
			dt = dt[5:]
		}
		labels[i] = dt
	}
	goal := float64(d.Sum.StepGoal)
	drawOwnerBars(c, fontbyte, 120, 110, W-170, H-210, vals, labels, goal, ownerCyan, "步")

	_ = c.ParseFontFace(fontbyte, 28)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	sum, maxI := 0.0, 0
	for i, s := range d.Steps {
		sum += float64(s.Steps)
		if s.Steps > d.Steps[maxI].Steps {
			maxI = i
		}
	}
	best := d.Steps[maxI]
	bestDate := best.Date
	if len(bestDate) >= 10 {
		bestDate = bestDate[5:]
	}
	c.DrawStringAnchored(fmt.Sprintf("日均 %.0f 步 · 最高 %d 步（%s）", sum/float64(len(d.Steps)), best.Steps, bestDate), 40, H-32, 0, 0.5)
}

// drawOwnerTrendCard 睡眠趋势卡：最近 14 次睡眠分段堆叠柱状图（网页「睡眠分段」面板）
func drawOwnerTrendCard(c *gg.Context, fontbyte []byte, d *ownerRenderData) {
	n := len(d.SleepList)
	sub := fmt.Sprintf("最近 %d 次", n)
	if n == 0 {
		sub = "暂无记录"
	}
	drawOwnerCardHead(c, fontbyte, iconLayers, ownerViolet, "睡眠趋势", sub)
	W, H := float64(c.W()), float64(c.H())
	if n == 0 {
		_ = c.ParseFontFace(fontbyte, 30)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored("暂无睡眠记录", W/2, H/2, 0.5, 0.5)
		return
	}
	// API 最新在前 → 图表从左到右按时间正序（网页 slice().reverse()）
	rows := make([]mibandSleep, n)
	for i := 0; i < n; i++ {
		rows[i] = d.SleepList[n-1-i]
	}
	vals := make([]float64, n) // 各次总时长（小时，含清醒）
	labels := make([]string, n)
	maxV := 0.0
	for i, sl := range rows {
		vals[i] = float64(sl.Deep+sl.Light+sl.Rem+sl.Awake) / 60
		if vals[i] > maxV {
			maxV = vals[i]
		}
		dt := sl.Date
		if len(dt) >= 10 {
			dt = dt[5:]
		}
		labels[i] = dt
	}
	if maxV < 4 {
		maxV = 4
	}
	maxV *= 1.08

	// 图区（下方留日期标签与图例）
	x0, y0 := 120.0, 115.0
	cw, ch := W-170, H-265
	_ = c.ParseFontFace(fontbyte, 24)
	tickW := 0.0
	ticks := make([]string, 5)
	for i := 0; i <= 4; i++ {
		v := maxV * float64(i) / 4
		t := fmt.Sprintf("%.0fh", v)
		if maxV < 8 {
			t = fmt.Sprintf("%.1fh", v)
		}
		ticks[i] = t
		if tw, _ := c.MeasureString(t); tw > tickW {
			tickW = tw
		}
	}
	gx := x0 + tickW + 18
	gw := cw - tickW - 18
	yOf := func(v float64) float64 { return y0 + ch - v/maxV*ch }
	grid := mixOn(ownerCardLo, ownerTxt, 0.07)
	for i := 0; i <= 4; i++ {
		gy := yOf(maxV * float64(i) / 4)
		c.SetRGBA255(int(grid.R), int(grid.G), int(grid.B), 255)
		c.SetLineWidth(1)
		c.MoveTo(gx, gy)
		c.LineTo(gx+gw, gy)
		c.Stroke()
		_ = c.ParseFontFace(fontbyte, 24)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored(ticks[i], gx-10, gy, 1, 0.5)
	}
	// 堆叠柱（深→浅→REM→清醒自下而上，圆角裁剪）
	slot := gw / float64(n)
	barW := math.Min(46, slot*0.6)
	rad := math.Min(10, barW/2)
	for i, sl := range rows {
		segs := []int{sl.Deep, sl.Light, sl.Rem, sl.Awake}
		total := 0
		for _, v := range segs {
			total += v
		}
		if total <= 0 {
			continue
		}
		bx := gx + slot*float64(i) + slot/2 - barW/2
		bot := y0 + ch
		bh := vals[i] / maxV * ch
		c.DrawRoundedRectangle(bx, bot-bh, barW, bh, rad)
		c.ClipPreserve()
		cyCur := bot
		for si, v := range segs {
			if v <= 0 {
				continue
			}
			sh := bh * float64(v) / float64(total)
			cc := sleepSegColors[si]
			c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
			c.DrawRectangle(bx-1, cyCur-sh, barW+2, sh+0.6)
			c.Fill()
			cyCur -= sh
		}
		c.ResetClip()
	}
	// 日期标签（放不下时隔一跳绘制）
	_ = c.ParseFontFace(fontbyte, 24)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	lbw, _ := c.MeasureString(labels[0])
	lstep := 1
	if slot < lbw+10 {
		lstep = 2
	}
	for i := 0; i < n; i += lstep {
		cx := gx + slot*float64(i) + slot/2
		tw, _ := c.MeasureString(labels[i])
		c.DrawStringAnchored(labels[i], math.Min(cx-tw/2, gx+gw-tw), y0+ch+32, 0, 0.5)
	}
	// 图例（底部单行四项，同网页 legend）
	names := []string{"深睡", "浅睡", "REM", "清醒"}
	_ = c.ParseFontFace(fontbyte, 26)
	ly := H - 44
	lslot := (W - 80) / float64(len(names))
	for i, name := range names {
		lx := 40 + lslot*float64(i) + 13
		cc := sleepSegColors[i]
		c.SetRGBA255(int(cc.R), int(cc.G), int(cc.B), 255)
		c.DrawCircle(lx, ly, 9)
		c.Fill()
		c.SetRGBA255(int(ownerTxt.R), int(ownerTxt.G), int(ownerTxt.B), 255)
		c.DrawStringAnchored(name, lx+20, ly, 0, 0.5)
	}
}

// drawOwnerHistoryCard 最近上报记录卡：双列明细表（网页「最近上报记录」表格）
func drawOwnerHistoryCard(c *gg.Context, fontbyte []byte, d *ownerRenderData) {
	drawOwnerCardHead(c, fontbyte, iconList, ownerGreen, "最近上报记录", "模块采集入库明细")
	W, H := float64(c.W()), float64(c.H())
	if len(d.History) == 0 {
		_ = c.ParseFontFace(fontbyte, 30)
		c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
		c.DrawStringAnchored("暂无上报记录", W/2, H/2, 0.5, 0.5)
		return
	}
	const perCol = 5
	cols := (len(d.History) + perCol - 1) / perCol
	if cols > 2 {
		cols = 2
	}
	colW := (W - 80 - 60) / float64(cols)
	headY := 152.0
	rowH := 52.0
	heads := []string{"时间", "步数", "心率", "距离", "卡路里", "来源"}
	fracs := []float64{0.30, 0.13, 0.13, 0.15, 0.15, 0.14}
	headLine := mixOn(ownerCardLo, ownerTxt, 0.08)
	rowLine := mixOn(ownerCardLo, ownerTxt, 0.045)
	// 表头 + 分隔线
	_ = c.ParseFontFace(fontbyte, 26)
	c.SetRGBA255(int(ownerMuted.R), int(ownerMuted.G), int(ownerMuted.B), 255)
	for g := 0; g < cols; g++ {
		gx := 40 + float64(g)*(colW+60)
		cx := gx
		for i, h := range heads {
			c.DrawStringAnchored(h, cx, headY, 0, 0.5)
			cx += colW * fracs[i]
		}
		c.SetRGBA255(int(headLine.R), int(headLine.G), int(headLine.B), 255)
		c.SetLineWidth(2)
		c.MoveTo(gx, headY+28)
		c.LineTo(gx+colW, headY+28)
		c.Stroke()
	}
	// 数据行
	for idx, r := range d.History {
		g, row := idx/perCol, idx%perCol
		if g >= cols {
			break
		}
		gx := 40 + float64(g)*(colW+60)
		ry := headY + 28 + rowH*float64(row) + rowH/2
		stepsTxt := "--"
		if r.Steps != nil {
			stepsTxt = strconv.Itoa(*r.Steps)
		}
		hrTxt := "--"
		if r.HR != nil && *r.HR > 0 {
			hrTxt = strconv.Itoa(*r.HR) + " bpm"
		}
		distTxt := "--"
		if r.Distance > 0 {
			if r.Distance >= 1000 {
				distTxt = fmt.Sprintf("%.2f km", r.Distance/1000)
			} else {
				distTxt = fmt.Sprintf("%.0f m", r.Distance)
			}
		}
		calTxt := "--"
		if r.Calories > 0 {
			calTxt = fmt.Sprintf("%.0f", r.Calories)
		}
		cells := []string{
			time.UnixMilli(r.Ts).Local().Format("01-02 15:04:05"),
			stepsTxt, hrTxt, distTxt, calTxt, r.Source,
		}
		cx := gx
		for i, txt := range cells {
			col := ownerTxt
			if i == 5 || txt == "--" || txt == "" {
				col = ownerMuted
			}
			_ = c.ParseFontFace(fontbyte, 27)
			c.SetRGBA255(int(col.R), int(col.G), int(col.B), 255)
			c.DrawStringAnchored(txt, cx, ry, 0, 0.5)
			cx += colW * fracs[i]
		}
		// 行分隔线
		if row < perCol-1 {
			c.SetRGBA255(int(rowLine.R), int(rowLine.G), int(rowLine.B), 255)
			c.SetLineWidth(1)
			c.MoveTo(gx, ry+rowH/2)
			c.LineTo(gx+colW, ry+rowH/2)
			c.Stroke()
		}
	}
	_ = H
}
