package lexicon

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/FloatTech/ZeroBot-Plugin/kanban/banner"
	"github.com/FloatTech/gg"
	"github.com/disintegration/imaging"
)

// 复刻自检插件（aifalse）的状态卡视觉：毛玻璃背景 + 圆角卡片 + 圆环进度。
const (
	scW      = 1280
	scMargin = 70
	scCardW  = scW - scMargin*2
	scTopPad = 70
	scGap    = 40
	scTitleH = 240
	scBasicH = 360
	scRowH   = 44
	scHeadH  = 70
)

type statusCardData struct {
	osName  string
	uptime  string
	cpu     float64
	memUsed float64
	memFree float64
	memAll  float64
	diskUse float64
	diskFre float64
	diskAll float64

	users     int64
	signins   int64
	groups    int64
	todayRecv int64
	totalRecv int64
	todaySent int64
	totalSent int64

	lexName string
	lexSize int64
}

// fnStatusCard 生成自检风格的状态卡片并返回临时图片路径。
func (e *Exec) fnStatusCard() string {
	d := e.collectStatusCardData()
	img, err := renderStatusCard(d)
	if err != nil {
		e.logf("red", "状态卡生成失败: %v", err)
		return ""
	}
	dir := filepath.Join(os.TempDir(), "2", "zerobot_lexicon")
	if err = os.MkdirAll(dir, 0o755); err != nil {
		e.logf("red", "状态卡目录创建失败: %v", err)
		return ""
	}
	path := filepath.Join(dir, fmt.Sprintf("status_%d.png", time.Now().UnixNano()))
	f, err := os.Create(path)
	if err != nil {
		e.logf("red", "状态卡保存失败: %v", err)
		return ""
	}
	defer f.Close()
	if err = png.Encode(f, img); err != nil {
		e.logf("red", "状态卡编码失败: %v", err)
		return ""
	}
	return path
}

func (e *Exec) collectStatusCardData() *statusCardData {
	uin := e.botUin()
	st := getStatusStats(uin)
	d := &statusCardData{
		osName:    "Windows",
		uptime:    formatStatusUptime(time.Since(processStart)),
		users:     st.users,
		signins:   statusStoreInt(uin, "atri/全体签到", "sum"),
		groups:    st.groups,
		todayRecv: st.todayRecv,
		totalRecv: st.totalRecv,
		todaySent: st.todaySent,
		totalSent: st.totalSent,
	}
	d.cpu = sysCPUUsage()
	d.memUsed, d.memFree, d.memAll = sysMemory()
	d.diskUse, d.diskFre, d.diskAll = sysDisk(processDir)
	if e.Lex != nil {
		d.lexName = e.Lex.Name
		if st, err := os.Stat(e.Lex.Path); err == nil {
			d.lexSize = st.Size()
		}
	}
	return d
}

func statusStoreInt(uin int64, rel, key string) int64 {
	v := strings.TrimSpace(storeGet(uin, rel, key, "0"))
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func formatStatusUptime(d time.Duration) string {
	s := int64(d.Seconds())
	if s < 0 {
		s = 0
	}
	day, hour, min, sec := s/86400, s%86400/3600, s%3600/60, s%60
	switch {
	case day > 0:
		return fmt.Sprintf("%d天%d时%d分", day, hour, min)
	case hour > 0:
		return fmt.Sprintf("%d时%d分%d秒", hour, min, sec)
	case min > 0:
		return fmt.Sprintf("%d分%d秒", min, sec)
	default:
		return fmt.Sprintf("%d秒", sec)
	}
}

func renderStatusCard(d *statusCardData) (image.Image, error) {
	font := loadStatusFont()
	if len(font) == 0 {
		return nil, fmt.Errorf("没有可用字体")
	}
	isday := time.Now().Hour() > 7 && time.Now().Hour() < 19
	back := loadStatusBackground()

	envRows := [][2]string{
		{"操作系统", d.osName},
		{"内存可用", fmt.Sprintf("%.2f GB", d.memFree)},
		{"内存总共", fmt.Sprintf("%.2f GB", d.memAll)},
		{"储存可用", fmt.Sprintf("%.2f GB", d.diskFre)},
		{"储存总共", fmt.Sprintf("%.2f GB", d.diskAll)},
	}
	runRows := [][2]string{
		{"运行时间", d.uptime},
		{"今接消息", fmt.Sprintf("%d 条", d.todayRecv)},
		{"今发信息", fmt.Sprintf("%d 条", d.todaySent)},
		{"总接消息", fmt.Sprintf("%d 条", d.totalRecv)},
		{"总发消息", fmt.Sprintf("%d 条", d.totalSent)},
		{"使用群数", fmt.Sprintf("%d 个", d.groups)},
		{"用户数量", fmt.Sprintf("%d 位", d.users)},
		{"今日签到", fmt.Sprintf("%d 位", d.signins)},
	}
	lexRows := [][2]string{
		{"词库名称", d.lexName},
		{"词库大小", fmt.Sprintf("%.1f KB", float64(d.lexSize)/1024)},
	}
	envH := scHeadH + scRowH*len(envRows) + 16
	runH := scHeadH + scRowH*len(runRows) + 16
	lexH := scHeadH + scRowH*len(lexRows) + 16
	totalH := scTopPad + scTitleH + scGap + scBasicH + scGap + envH + scGap + runH + scGap + lexH + scGap + 60

	canvas := gg.NewContext(scW, totalH)
	bw, bh := back.Bounds().Dx(), back.Bounds().Dy()
	scale := math.Max(float64(scW)/float64(bw), float64(totalH)/float64(bh))
	back = imaging.Resize(back, int(math.Ceil(float64(bw)*scale)), int(math.Ceil(float64(bh)*scale)), imaging.Lanczos)
	canvas.DrawImageAnchored(back, scW/2, totalH/2, 0.5, 0.5)
	blur := gpuaccel.Blur(canvas.Image(), 8)
	if !isday {
		canvas.SetRGBA255(0, 0, 0, 50)
		canvas.DrawRectangle(0, 0, float64(scW), float64(totalH))
		canvas.Fill()
	}

	fg := statusFontColor(isday)
	titleTop := scTopPad
	title := newStatusCard(titleTop, scTitleH, blur, isday)
	statusText(title, font, 64, fg, "ATRIbot 服务器状态", 50, 85, 0, 0.5)
	title.SetColor(statusStrokeColor(isday))
	title.SetLineWidth(2)
	title.NewSubPath()
	title.MoveTo(50, 130)
	title.LineTo(float64(scCardW)-50, 130)
	title.Stroke()
	statusText(title, font, 26, fg, d.osName+" · 在线", 50, 172, 0, 0.5)
	statusText(title, font, 26, fg, "运行 "+d.uptime, 50, 210, 0, 0.5)
	statusText(title, font, 24, fg,
		fmt.Sprintf("收 %d · 发 %d · 群 %d · 用户 %d", d.todayRecv, d.todaySent, d.groups, d.users),
		float64(scCardW)-50, 210, 1, 0.5)
	canvas.DrawImage(title.Image(), scMargin, titleTop)

	basicTop := titleTop + scTitleH + scGap
	basic := newStatusCard(basicTop, scBasicH, blur, isday)
	drawStatusRings(basic, d, font, isday)
	canvas.DrawImage(basic.Image(), scMargin, basicTop)

	y := basicTop + scBasicH + scGap
	drawStatusInfoCard(canvas, blur, y, envH, "运行环境", envRows, font, isday)
	y += envH + scGap
	drawStatusInfoCard(canvas, blur, y, runH, "运行状态", runRows, font, isday)
	y += runH + scGap
	drawStatusInfoCard(canvas, blur, y, lexH, "词库信息", lexRows, font, isday)

	statusText(canvas, font, 20, fg, "Created By ZeroBot-Plugin-QQOfficial "+banner.Version,
		float64(scW)/2, float64(totalH)-35, 0.5, 0.5)
	return canvas.Image(), nil
}

func drawStatusRings(c *gg.Context, d *statusCardData, font []byte, isday bool) {
	fg := statusFontColor(isday)
	values := []struct {
		name string
		pct  float64
		sub  string
	}{
		{"CPU", d.cpu, "系统占用"},
		{"内存", d.memUsed, fmt.Sprintf("%.2f / %.2f GB", d.memFree, d.memAll)},
		{"磁盘", d.diskUse, fmt.Sprintf("%.2f / %.2f GB", d.diskFre, d.diskAll)},
	}
	for i, v := range values {
		cx := float64(scCardW) / 6 * float64(2*i+1)
		cy := 120.0
		if isday {
			c.SetRGBA255(235, 235, 235, 255)
		} else {
			c.SetRGBA255(57, 57, 57, 255)
		}
		c.DrawCircle(cx, cy, 100)
		c.Fill()

		c.SetColor(statusRingColor(v.pct, isday))
		c.NewSubPath()
		c.MoveTo(cx, cy)
		c.DrawEllipticalArc(cx, cy, 100, 100, -0.5*math.Pi, -0.5*math.Pi+2*v.pct*0.01*math.Pi)
		c.Fill()

		if isday {
			c.SetRGBA255(255, 255, 255, 255)
		} else {
			c.SetRGBA255(0, 0, 0, 255)
		}
		c.DrawCircle(cx, cy, 80)
		c.Fill()

		statusText(c, font, 42, fg, fmt.Sprintf("%.0f%%", v.pct), cx, cy, 0.5, 0.5)
		statusText(c, font, 30, fg, v.name, cx, 252, 0.5, 0.5)
		statusText(c, font, 20, fg, v.sub, cx, 292, 0.5, 0.5)
	}
}

func drawStatusInfoCard(canvas *gg.Context, blur image.Image, top, h int, title string, rows [][2]string, font []byte, isday bool) {
	card := newStatusCard(top, h, blur, isday)
	fg := statusFontColor(isday)
	statusText(card, font, 32, fg, title, 40, 45, 0, 0.5)
	card.SetColor(statusStrokeColor(isday))
	card.SetLineWidth(1.5)
	card.NewSubPath()
	card.MoveTo(40, 68)
	card.LineTo(float64(scCardW)-40, 68)
	card.Stroke()
	for i, row := range rows {
		y := float64(scHeadH) + 22 + float64(i)*scRowH
		statusText(card, font, 26, fg, row[0], 40, y, 0, 0.5)
		statusText(card, font, 26, fg, row[1], float64(scCardW)-40, y, 1, 0.5)
	}
	canvas.DrawImage(card.Image(), scMargin, top)
}

// newStatusCard 创建一张与自检插件一致的毛玻璃圆角卡片。
func newStatusCard(topY, h int, blur image.Image, isday bool) *gg.Context {
	c := gg.NewContext(scCardW, h)
	c.DrawRoundedRectangle(1, 1, float64(scCardW-2), float64(h-2), 16)
	c.ClipPreserve()
	c.DrawImage(blur, -scMargin, -topY)
	if isday {
		c.SetColor(color.NRGBA{255, 255, 255, 140})
	} else {
		c.SetColor(color.NRGBA{0, 0, 0, 100})
	}
	c.FillPreserve()
	c.SetLineWidth(3)
	c.SetColor(statusStrokeColor(isday))
	c.ResetClip()
	c.Stroke()
	return c
}

func statusText(c *gg.Context, font []byte, size float64, col color.Color, s string, x, y, ax, ay float64) {
	if err := c.ParseFontFace(font, size); err != nil {
		return
	}
	c.SetColor(col)
	c.DrawStringAnchored(s, x, y, ax, ay)
}

func statusFontColor(isday bool) color.Color {
	if isday {
		return color.NRGBA{30, 30, 30, 255}
	}
	return color.NRGBA{235, 235, 235, 255}
}

func statusStrokeColor(isday bool) color.Color {
	if isday {
		return color.NRGBA{255, 255, 255, 100}
	}
	return color.NRGBA{0, 0, 0, 100}
}

func statusRingColor(pct float64, isday bool) color.Color {
	if isday {
		switch {
		case pct > 90:
			return color.NRGBA{255, 70, 0, 255}
		case pct > 70:
			return color.NRGBA{255, 165, 0, 255}
		default:
			return color.NRGBA{145, 240, 145, 255}
		}
	}
	switch {
	case pct > 90:
		return color.NRGBA{215, 50, 0, 255}
	case pct > 70:
		return color.NRGBA{205, 135, 0, 255}
	default:
		return color.NRGBA{115, 200, 115, 255}
	}
}

var (
	scFontOnce sync.Once
	scFontData []byte

	scBgMu    sync.Mutex
	scBgCache image.Image
)

func loadStatusFont() []byte {
	scFontOnce.Do(func() {
		base := filepath.Dir(cfg.dataBase())
		candidates := []string{
			filepath.Join(base, "Font", "GlowSansSC-Normal-ExtraBold.ttf"),
			filepath.Join(base, "Font", "regular-bold.ttf"),
			filepath.Join(base, "Font", "regular.ttf"),
			filepath.Join(cfg.dataBase(), "szzt.ttf"),
		}
		for _, p := range candidates {
			if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
				scFontData = b
				return
			}
		}
	})
	return scFontData
}

// loadStatusBackground 复用自检插件的 data/aifalse 背景图，随机选一张并缓存。
func loadStatusBackground() image.Image {
	scBgMu.Lock()
	defer scBgMu.Unlock()
	if scBgCache != nil {
		return scBgCache
	}
	dir := filepath.Join(filepath.Dir(cfg.dataBase()), "aifalse")
	entries, _ := os.ReadDir(dir)
	exts := map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && exts[strings.ToLower(filepath.Ext(e.Name()))] {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	if len(files) > 0 {
		pick := files[rand.Intn(len(files))]
		if data, err := os.ReadFile(pick); err == nil {
			if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
				scBgCache = imaging.Fit(img, 1600, 1600, imaging.Box)
				return scBgCache
			}
		}
	}
	scBgCache = fallbackStatusBackground()
	return scBgCache
}

func fallbackStatusBackground() image.Image {
	w, h := 1280, 720
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		t := float64(y) / float64(h)
		col := color.RGBA{R: uint8(24 + 20*t), G: uint8(30 + 24*t), B: uint8(45 + 40*t), A: 255}
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	return img
}
