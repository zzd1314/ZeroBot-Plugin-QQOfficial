// Package splayer 「音乐状态」播放卡渲染，视觉对齐 SPlayer-Next 的 Apple 布局：
// 左侧圆角封面 + 标题/歌手 + 收藏/更多 + 进度/音质 + 播放控制 + 音量，
// 右侧逐行歌词（含翻译、模糊的非当前行），背景为封面放大模糊 + 压暗。
// 字体使用 Microsoft YaHei UI（与 SPlayer-Next 在 Windows 上的字体栈一致），
// 图标直接使用 SPlayer-Next 的 SVG 资源预渲染为 PNG，保证形状一致。
// 渲染禁忌：曲线描边/圆角 Stroke 有垃圾像素 bug；半透明颜色统一 SetRGBA255。
package splayer

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/FloatTech/gg"
	"github.com/disintegration/imaging"
	"github.com/sirupsen/logrus"
)

const (
	// 与 SPlayer-Next 在 Windows 上的字体栈（Segoe UI / Microsoft YaHei UI）对齐
	fontBold    = "data/Font/msyh-ui-bold.ttf"
	fontReg     = "data/Font/msyh-ui.ttf"
	fontRegular = "data/Font/msyh-ui.ttf"
)

//go:embed icons/*.png
var iconFS embed.FS

var iconCache sync.Map // "name|size" -> *image.Alpha

// coverCache 曲目封面缓存（key = 曲目ID|URL），避免每次刷新重复拉取
var (
	coverCache   = map[string]image.Image{}
	coverCacheMu sync.Mutex
	coverClient  = &http.Client{Timeout: 10 * time.Second}
)

// coverURL 规范化封面地址（相对路径补 apiBase）
func coverURL(raw string) string {
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	if strings.HasPrefix(raw, "/") {
		return apiBase + raw
	}
	return raw
}

// fetchCover 拉取当前曲目封面并预裁为 400x400；无地址或失败返回 nil（占位图回退）
func fetchCover(t *track) image.Image {
	raw := t.CoverOriginal
	if raw == "" {
		raw = t.Cover
	}
	u := coverURL(raw)
	if u == "" {
		return nil
	}
	key := t.ID + "|" + u
	coverCacheMu.Lock()
	if img, ok := coverCache[key]; ok {
		coverCacheMu.Unlock()
		return img
	}
	coverCacheMu.Unlock()

	resp, err := coverClient.Get(u)
	if err != nil {
		logrus.Warnf("[splayer] 拉取封面失败: %v", err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logrus.Warnf("[splayer] 拉取封面返回 %d", resp.StatusCode)
		return nil
	}
	img, _, err := image.Decode(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		logrus.Warnf("[splayer] 解码封面失败: %v", err)
		return nil
	}
	small := imaging.Fill(img, 400, 400, imaging.Center, imaging.Lanczos)
	coverCacheMu.Lock()
	coverCache[key] = small
	coverCacheMu.Unlock()
	return small
}

// renderNowPlayingCard 渲染播放卡：内部补拉歌词与封面
func renderNowPlayingCard(np *nowPlaying) ([]byte, error) {
	var ld *lyricData
	if np.Track != nil && np.LyricAvailable {
		if l, err := getLyric(); err == nil && l.TrackID == np.Track.ID {
			ld = l
		}
	}
	return renderCard(np, ld)
}

// cardBgCache 播放卡模糊背景缓存（key = 曲目 ID|封面 URL）
type cardBgEntry struct {
	key string
	img *image.RGBA
}

var (
	cardBgMu    sync.Mutex
	cardBgCache []cardBgEntry
)

const cardBgCacheMax = 4

// cachedCardBg 由封面生成 1024×608 模糊背景，按曲目缓存：
// 放大裁切 + 饱和度提升 + σ38 高斯模糊，贴近 SPlayer-Next 的模糊背景。
func cachedCardBg(t *track, cover image.Image) *image.RGBA {
	key := t.ID + "|" + coverURL(t.Cover) + "|" + fmtF1(bgBlur)
	cardBgMu.Lock()
	for _, e := range cardBgCache {
		if e.key == key {
			img := e.img
			cardBgMu.Unlock()
			return img
		}
	}
	cardBgMu.Unlock()

	rgba := image.NewRGBA(image.Rect(0, 0, cardW, cardH))
	bg := imaging.Fill(cover, cardW, cardH, imaging.Center, imaging.Lanczos)
	bg = imaging.AdjustSaturation(bg, 18)
	bg = gpuaccel.Blur(bg, bgBlur)
	draw.Draw(rgba, rgba.Bounds(), bg, image.Point{}, draw.Src)
	cardBgMu.Lock()
	if len(cardBgCache) >= cardBgCacheMax {
		cardBgCache = cardBgCache[1:]
	}
	cardBgCache = append(cardBgCache, cardBgEntry{key: key, img: rgba})
	cardBgMu.Unlock()
	return rgba
}

// 布局变量：默认值见 layout.go 的 defaultCardLayout()，
// 可被 data/splayer/layout.json 覆盖（用 tools/nowplaying-designer.html 调整导出）。
var (
	cardW, cardH int

	coverX, coverY, coverS, coverR float64

	titleY, titleSize   float64
	artistY, artistSize float64

	starX, starY, moreX, btnR float64

	progressY, progressW, progressH float64
	timesY, timeSize                float64

	controlsY                               float64
	heartX, rewX, playX, fwdX, repX         float64
	heartSize, rwFwdSize, playSize, repSize float64

	volumeY, spkLX, spkRX, spkSize                           float64
	volTrackX, volTrackW, volH, volFill, volTrackA, volFillA float64

	lyricX, lyricY, lyricW, lyricLH                  float64
	curSize, curLH, transSize, transGap              float64
	romanSize, romanGap, romanA                      float64
	sideSize, sideLH, sideTransSize, nextA, sideBlur float64
	sideA                                            [4]float64

	bgBlur, bgDark, bgLeftDark, bgLeftW float64

	brX1, brX2, brY, brSize float64

	jpegQ int
)

// applyLayout 把当前布局同步到包级变量，每次渲染前调用
func applyLayout() {
	l := currentLayout()
	cardW, cardH = int(l.CardW), int(l.CardH)
	coverX, coverY, coverS, coverR = l.CoverX, l.CoverY, l.CoverS, l.CoverR
	titleY, titleSize = l.TitleY, l.TitleSize
	artistY, artistSize = l.ArtistY, l.ArtistSize
	starX, starY, moreX, btnR = l.StarX, l.StarY, l.MoreX, l.BtnR
	progressY, progressW, progressH = l.ProgressY, l.ProgressW, l.ProgressH
	timesY, timeSize = l.TimesY, l.TimeSize
	controlsY = l.ControlsY
	heartX, rewX, playX, fwdX, repX = l.HeartX, l.RewX, l.PlayX, l.FwdX, l.RepX
	heartSize, rwFwdSize, playSize, repSize = l.HeartSize, l.RwFwdSize, l.PlaySize, l.RepSize
	volumeY, spkLX, spkRX, spkSize = l.VolumeY, l.SpkLX, l.SpkRX, l.SpkSize
	volTrackX, volTrackW = l.VolTrackX, l.VolTrackW
	volH, volFill, volTrackA, volFillA = l.VolH, l.VolFill, l.VolTrackA, l.VolFillA
	lyricX, lyricY, lyricW, lyricLH = l.LyricX, l.LyricY, l.LyricW, l.LyricLH
	curSize, curLH = l.CurSize, l.CurLH
	transSize, transGap = l.TransSize, l.TransGap
	romanSize, romanGap, romanA = l.RomanSize, l.RomanGap, l.RomanA
	sideSize, sideLH, sideTransSize = l.SideSize, l.SideLH, l.SideTransSize
	nextA, sideBlur = l.NextA, l.SideBlur
	sideA = [4]float64{l.SideA1, l.SideA2, l.SideA3, l.SideA4}
	bgBlur, bgDark, bgLeftDark, bgLeftW = l.BgBlur, l.BgDark, l.BgLeftDark, l.BgLeftW
	brX1, brX2, brY, brSize = l.BrX1, l.BrX2, l.BrY, l.BrSize
	jpegQ = int(l.JpegQ)
}

// renderCard 纯渲染（ld 可为 nil），测试可直接注入伪造数据
func renderCard(np *nowPlaying, ld *lyricData) ([]byte, error) {
	applyLayout()
	c := gg.NewContext(cardW, cardH)

	// === 背景：封面全屏模糊 + 50% 压暗（与 SPlayer-Next 背景一致）===
	cover := fetchCover(np.Track)
	ui := color.RGBA{R: 239, G: 239, B: 239, A: 255}
	if cover != nil {
		bg := cachedCardBg(np.Track, cover)
		draw.Draw(c.Image().(*image.RGBA), image.Rect(0, 0, cardW, cardH), bg, image.Point{}, draw.Src)
		c.SetRGBA255(0, 0, 0, int(bgDark))
		c.DrawRectangle(0, 0, float64(cardW), float64(cardH))
		c.Fill()
		// 左侧再压一层横向渐变，让封面区域更沉（对齐播放器背景层次）
		lg := gg.NewLinearGradient(0, 0, bgLeftW, 0)
		lg.AddColorStop(0, color.RGBA{R: 0, G: 0, B: 0, A: uint8(bgLeftDark)})
		lg.AddColorStop(1, color.RGBA{R: 0, G: 0, B: 0, A: 0})
		c.SetFillStyle(lg)
		c.DrawRectangle(0, 0, bgLeftW, float64(cardH))
		c.Fill()
		c.SetFillStyle(gg.NewSolidPattern(color.RGBA{R: 0, G: 0, B: 0, A: 255}))
		ui = coverUIColor(cover)
	} else {
		g := gg.NewLinearGradient(0, 0, float64(cardW), float64(cardH))
		g.AddColorStop(0, color.RGBA{R: 44, G: 50, B: 78, A: 255})
		g.AddColorStop(1, color.RGBA{R: 18, G: 20, B: 34, A: 255})
		c.SetFillStyle(g)
		c.DrawRectangle(0, 0, float64(cardW), float64(cardH))
		c.Fill()
	}

	// === 顶部收起把手 ===
	setColor(c, withAlpha(ui, 100))
	c.DrawRoundedRectangle(float64(cardW)/2-28, 14, 56, 5, 2.5)
	c.Fill()

	// === 专辑封面：rounded-xl（12px）+ 大投影 ===
	for i := 18; i >= 1; i-- {
		c.SetRGBA255(0, 0, 0, 3)
		c.DrawRoundedRectangle(coverX-float64(i)*0.6, coverY+10-float64(i)*0.6,
			coverS+float64(i)*1.2, coverS+float64(i)*1.2, 12+float64(i)*0.6)
		c.Fill()
	}
	if cover != nil {
		drawImageRounded(c.Image().(*image.RGBA), cover, int(coverX), int(coverY), int(coverS), coverR)
	} else {
		drawCoverPlaceholder(c, int(coverX), int(coverY), int(coverS), coverR)
	}

	t := np.Track
	if t == nil {
		t = &track{}
	}

	// === 封面下方：标题、歌手、收藏/更多、进度、音质、控制、音量 ===
	drawAppleControls(c, np, t, ld, ui)

	// === 右侧歌词（含翻译，非当前行模糊）===
	drawAppleLyrics(c, np, ld, ui)

	// === 右下角歌词/播放列表开关 ===
	drawIcon(c, "am-lyrics", brX1, brY, brSize, withAlpha(ui, 150))
	drawIcon(c, "am-playlist", brX2, brY, brSize, withAlpha(ui, 150))

	// JPEG 高质量：播放卡是深色摄影底+文字，JPEG 肉眼无损且体积约为 PNG 的
	// 1/6，base64 上传给 QQ 的传输耗时随之大幅下降
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, c.Image(), &jpeg.Options{Quality: jpegQ}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// drawAppleControls 左侧控制区（对齐播放器截图的 Apple 式排布）
func drawAppleControls(c *gg.Context, np *nowPlaying, t *track, ld *lyricData, ui color.RGBA) {
	// 标题 + 收藏/更多按钮
	title := ellipsizeByWidth(c, t.Title, fontRegular, titleSize, 245)
	if strings.TrimSpace(title) == "" {
		title = "未知歌曲"
	}
	drawPlainText(c, title, fontRegular, titleSize, coverX, titleY, withAlpha(ui, 235))

	btnBg := color.RGBA{R: 18, G: 19, B: 24, A: 80}
	drawIconCircle(c, starX, starY, btnR, btnBg)
	drawIcon(c, "am-star-filled", starX, starY, 15, withAlpha(ui, 235))
	drawIconCircle(c, moreX, starY, btnR, btnBg)
	drawMoreDots(c, moreX, starY, withAlpha(ui, 235))

	// 歌手
	names := make([]string, 0, len(t.Artists))
	for _, a := range t.Artists {
		names = append(names, a.Name)
	}
	artist := strings.Join(names, ", ")
	if artist == "" {
		artist = "未知歌手"
	}
	drawPlainText(c, ellipsizeByWidth(c, artist, fontRegular, artistSize, 318),
		fontRegular, artistSize, coverX, artistY, withAlpha(ui, 110))

	// 进度条（8px 高、无滑块）
	dur := int64(0)
	if t != nil {
		dur = t.Duration
	}
	drawProgressSlider(c, np.Position, dur, ui)

	// 时间与音质标签
	drawPlainText(c, fmtClock(np.Position), fontRegular, timeSize, coverX, timesY, withAlpha(ui, 120))
	totalTime := fmtClock(dur)
	loadFont(c, fontRegular, timeSize)
	if tw, _ := c.MeasureString(totalTime); tw > 0 {
		setColor(c, withAlpha(ui, 120))
		c.DrawString(totalTime, coverX+progressW-tw, timesY)
	}
	if q := qualityLabel(t); q != "" {
		drawQualityChip(c, coverX+progressW/2, timesY, q, ui)
	}

	// 控制栏：收藏 / 上一曲 / 播放暂停 / 下一曲 / 循环
	drawIcon(c, "heart", heartX, controlsY, heartSize, withAlpha(ui, 225))
	drawIcon(c, "am-rewind", rewX, controlsY, rwFwdSize, withAlpha(ui, 230))
	if np.Playing {
		drawIcon(c, "am-pause", playX, controlsY, playSize, withAlpha(ui, 240))
	} else {
		drawIcon(c, "am-play", playX, controlsY, playSize, withAlpha(ui, 240))
	}
	drawIcon(c, "am-forward", fwdX, controlsY, rwFwdSize, withAlpha(ui, 230))
	drawRepeatOutline(c, repX, controlsY, repSize, withAlpha(ui, 225))

	// 音量行
	drawIcon(c, "am-speaker", spkLX, volumeY, spkSize, withAlpha(ui, 170))
	setColor(c, withAlpha(ui, uint8(volTrackA)))
	c.DrawRoundedRectangle(volTrackX, volumeY-volH/2, volTrackW, volH, volH/2)
	c.Fill()
	setColor(c, withAlpha(ui, uint8(volFillA)))
	c.DrawRoundedRectangle(volTrackX, volumeY-volH/2, volTrackW*volFill, volH, volH/2)
	c.Fill()
	drawIcon(c, "am-speaker-max", spkRX, volumeY, spkSize+2, withAlpha(ui, 170))
}

// drawRepeatOutline 循环按钮：圆角方框描边 + 内部循环箭头（对齐截图）
func drawRepeatOutline(c *gg.Context, cx, cy, size float64, col color.RGBA) {
	half := size / 2
	c.SetColor(col)
	c.SetLineWidth(2.2)
	c.DrawRoundedRectangle(cx-half, cy-half, size, size, size*0.32)
	c.Stroke()
	drawIcon(c, "am-repeat", cx, cy, size*0.62, col)
}

// drawProgressSlider 8px 圆角进度条
func drawProgressSlider(c *gg.Context, position, duration int64, ui color.RGBA) {
	setColor(c, withAlpha(ui, 55))
	c.DrawRoundedRectangle(coverX, progressY, progressW, progressH, progressH/2)
	c.Fill()
	if duration <= 0 {
		return
	}
	p := clampF64(float64(position)/float64(duration), 0, 1)
	setColor(c, withAlpha(ui, 225))
	c.DrawRoundedRectangle(coverX, progressY, progressW*p, progressH, progressH/2)
	c.Fill()
}

// fmtClock 播放器时间格式：m:ss（分钟不补零，与播放器截图一致）
func fmtClock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// drawQualityChip 音质标签：封面主题色底 + Lossless 图标
func drawQualityChip(c *gg.Context, cx, baseline float64, label string, ui color.RGBA) {
	loadFont(c, fontRegular, 9.5)
	tw, _ := c.MeasureString(label)
	const iconSize = 11.0
	w := tw + iconSize + 10
	h := 15.0
	x := cx - w/2
	y := baseline - 11
	setColor(c, withAlpha(ui, 30))
	c.DrawRoundedRectangle(x, y, w, h, 4)
	c.Fill()
	drawIcon(c, "lossless", x+6, y+h/2, iconSize, withAlpha(ui, 205))
	setColor(c, withAlpha(ui, 205))
	c.DrawString(label, x+iconSize+1, baseline-1)
}

// qualityLabel 把音频编码转换成播放器风格的音质标签
func qualityLabel(t *track) string {
	switch strings.ToLower(strings.TrimSpace(t.Codec)) {
	case "flac", "alac", "ape", "wav", "dsd", "dsf":
		return "Lossless"
	}
	if t.BitRate > 0 {
		return fmt.Sprintf("%d kbps", t.BitRate/1000)
	}
	return ""
}

// drawAppleLyrics 右侧歌词墙：当前行及其翻译清晰，其余行先画到透明层再高斯模糊
func drawAppleLyrics(c *gg.Context, np *nowPlaying, ld *lyricData, ui color.RGBA) {
	if ld == nil || len(ld.Lyric) == 0 {
		drawPlainText(c, "暂无歌词", fontRegular, curSize, lyricX, lyricY, withAlpha(ui, 120))
		return
	}
	cur := ld.currentLine(np.Position)
	highlight := cur >= 0
	if !highlight {
		cur = 0
	}

	// 非当前行：固定槽位（上方 2 行、下方 4 行），整体高斯模糊；
	// 紧随当前行的下一句加粗高亮（对齐播放器行为）
	above := []float64{lyricY - lyricLH, lyricY - lyricLH*2}
	below := []float64{lyricY + lyricLH, lyricY + lyricLH*2, lyricY + lyricLH*3, lyricY + lyricLH*4}
	layer := gg.NewContext(cardW, cardH)
	for i := 1; i <= 4; i++ {
		idx := cur + i
		if idx < 0 || idx >= len(ld.Lyric) {
			continue
		}
		drawSideLine(layer, &ld.Lyric[idx], below[i-1], ui, sideLyricAlpha(i), i == 1)
	}
	for i := 1; i <= 2; i++ {
		idx := cur - i
		if idx < 0 || idx >= len(ld.Lyric) {
			continue
		}
		drawSideLine(layer, &ld.Lyric[idx], above[i-1], ui, sideLyricAlpha(i), false)
	}
	blurred := imaging.Blur(layer.Image(), 1.9)
	draw.Draw(c.Image().(*image.RGBA), image.Rect(0, 0, cardW, cardH), blurred, image.Point{}, draw.Over)

	if !highlight {
		return
	}
	// 当前行：最多两行，粗体无描边；翻译常规字重，下方可带罗马音
	line := &ld.Lyric[cur]
	lines := wrapText(c, lineMain(line), fontBold, curSize, lyricW, 2)
	y := lyricY
	for _, ln := range lines {
		drawPlainText(c, ln, fontBold, curSize, lyricX, y, ui)
		y += curLH
	}
	y -= curLH
	if trans := strings.TrimSpace(line.TranslatedLyric); trans != "" {
		drawPlainText(c, ellipsizeByWidth(c, trans, fontRegular, transSize, lyricW),
			fontRegular, transSize, lyricX, y+transGap, withAlpha(ui, 200))
		y += transGap
	}
	if rom := strings.TrimSpace(line.RomanLyric); rom != "" {
		drawPlainText(c, ellipsizeByWidth(c, rom, fontBold, romanSize, lyricW),
			fontBold, romanSize, lyricX, y+romanGap, withAlpha(ui, uint8(romanA)))
	}
}

// drawSideLine 非当前歌词（主歌词最多两行 + 翻译）画到指定图层；
// highlight 为 true 时用粗体、更高透明度（当前行的下一句）
func drawSideLine(c *gg.Context, line *lyricLine, y float64, ui color.RGBA, alpha uint8, highlight bool) {
	mainText := lineMain(line)
	if strings.TrimSpace(mainText) == "" {
		return
	}
	font := fontRegular
	if highlight {
		font = fontBold
	}
	lines := wrapText(c, mainText, font, sideSize, lyricW, 2)
	for _, ln := range lines {
		drawPlainText(c, ln, font, sideSize, lyricX, y, withAlpha(ui, alpha))
		y += sideLH
	}
	transAlpha := float64(alpha) * 0.85
	if highlight {
		transAlpha = float64(alpha) * 0.55
	}
	if trans := strings.TrimSpace(line.TranslatedLyric); trans != "" {
		drawPlainText(c, ellipsizeByWidth(c, trans, fontRegular, sideTransSize, lyricW),
			fontRegular, sideTransSize, lyricX, y+2, withAlpha(ui, uint8(transAlpha)))
	}
}

// wrapText 按像素宽度换行（英文按空格断词，中文按 rune 断行），最多 maxLines 行
func wrapText(c *gg.Context, text, fontPath string, size, maxW float64, maxLines int) []string {
	loadFont(c, fontPath, size)
	text = strings.TrimSpace(text)
	if text == "" || maxLines <= 0 {
		return nil
	}
	if tw, _ := c.MeasureString(text); tw <= maxW {
		return []string{text}
	}
	var lines []string
	runes := []rune(text)
	start := 0
	for start < len(runes) && len(lines) < maxLines {
		lo, hi := start, len(runes)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if w, _ := c.MeasureString(string(runes[start:mid])); w <= maxW {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		end := lo
		if end <= start {
			end = start + 1
		}
		if end < len(runes) {
			for i := end; i > start; i-- {
				if runes[i-1] == ' ' {
					end = i - 1
					break
				}
			}
		}
		line := strings.TrimSpace(string(runes[start:end]))
		if line != "" {
			lines = append(lines, line)
		}
		start = end
		for start < len(runes) && runes[start] == ' ' {
			start++
		}
	}
	if start < len(runes) && len(lines) > 0 {
		last := []rune(lines[len(lines)-1])
		for len(last) > 1 {
			if w, _ := c.MeasureString(string(last) + "..."); w <= maxW {
				break
			}
			last = last[:len(last)-1]
		}
		lines[len(lines)-1] = string(last) + "..."
	}
	return lines
}

// sideLyricAlpha 非当前行透明度：离当前行越远越淡（档位可配置）
func sideLyricAlpha(off int) uint8 {
	d := off
	if d < 0 {
		d = -d
	}
	if d < 1 {
		d = 1
	}
	if d > 4 {
		d = 4
	}
	return uint8(sideA[d-1])
}

// === 封面取色 ===

// coverUIColor 从封面提取代表色，并收敛为 SPlayer-Next 的 text-cover 浅色调：
// 取色彩较鲜艳像素的加权平均，保留色相，低饱和、高亮度（tone≈88）。
func coverUIColor(cover image.Image) color.RGBA {
	if cover == nil {
		return color.RGBA{R: 239, G: 239, B: 239, A: 255}
	}
	b := cover.Bounds()
	step := b.Dx() / 48
	if step < 1 {
		step = 1
	}
	var rr, gg, bb, weight float64
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r16, g16, b16, _ := cover.At(x, y).RGBA()
			r := float64(r16>>8) / 255
			g := float64(g16>>8) / 255
			bl := float64(b16>>8) / 255
			_, s, l := rgbToHSL(r, g, bl)
			if s < 0.12 || l < 0.12 || l > 0.9 {
				continue
			}
			w := s
			rr += r * w
			gg += g * w
			bb += bl * w
			weight += w
		}
	}
	if weight == 0 {
		return color.RGBA{R: 239, G: 239, B: 239, A: 255}
	}
	h, s, _ := rgbToHSL(rr/weight, gg/weight, bb/weight)
	if s < 0.12 {
		return color.RGBA{R: 239, G: 239, B: 239, A: 255}
	}
	if s = s * 0.5; s > 0.3 {
		s = 0.3
	} else if s < 0.12 {
		s = 0.12
	}
	r, g, bl := hslToRGB(h, s, 0.88)
	return color.RGBA{R: uint8(r * 255), G: uint8(g * 255), B: uint8(bl * 255), A: 255}
}

// rgbToHSL RGB(0..1) -> HSL(0..1)
func rgbToHSL(r, g, b float64) (h, s, l float64) {
	maxV := math.Max(r, math.Max(g, b))
	minV := math.Min(r, math.Min(g, b))
	l = (maxV + minV) / 2
	if maxV == minV {
		return 0, 0, l
	}
	d := maxV - minV
	if l > 0.5 {
		s = d / (2 - maxV - minV)
	} else {
		s = d / (maxV + minV)
	}
	switch maxV {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h / 6, s, l
}

// hslToRGB HSL(0..1) -> RGB(0..1)
func hslToRGB(h, s, l float64) (r, g, b float64) {
	if s == 0 {
		return l, l, l
	}
	var q float64
	if l < 0.5 {
		q = l * (1 + s)
	} else {
		q = l + s - l*s
	}
	p := 2*l - q
	hue := func(t float64) float64 {
		if t < 0 {
			t++
		}
		if t > 1 {
			t--
		}
		switch {
		case t < 1.0/6:
			return p + (q-p)*6*t
		case t < 0.5:
			return q
		case t < 2.0/3:
			return p + (q-p)*(2.0/3-t)*6
		default:
			return p
		}
	}
	return hue(h + 1.0/3), hue(h), hue(h - 1.0/3)
}

// withAlpha 替换颜色透明度
func withAlpha(c color.RGBA, a uint8) color.RGBA {
	c.A = a
	return c
}

// setColor 使用 NRGBA 方式设置颜色：FloatTech/gg 直接 SetColor(color.RGBA)
// 处理半透明色会因预乘 alpha 产生异常色块，统一走 SetRGBA255。
func setColor(c *gg.Context, col color.RGBA) {
	c.SetRGBA255(int(col.R), int(col.G), int(col.B), int(col.A))
}

// === 图标（SPlayer-Next SVG 资源预渲染为白色 PNG，运行时按主题色着色）===

// iconAlpha 读取并缩放图标 alpha 蒙版（按 name|size 缓存）
func iconAlpha(name string, size int) *image.Alpha {
	key := fmt.Sprintf("%s|%d", name, size)
	if v, ok := iconCache.Load(key); ok {
		return v.(*image.Alpha)
	}
	b, err := iconFS.ReadFile("icons/" + name + ".png")
	if err != nil {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	scaled := imaging.Fit(img, size, size, imaging.Lanczos)
	mask := image.NewAlpha(image.Rect(0, 0, size, size))
	sb := scaled.Bounds()
	offX := (size - sb.Dx()) / 2
	offY := (size - sb.Dy()) / 2
	draw.Draw(mask, image.Rect(offX, offY, offX+sb.Dx(), offY+sb.Dy()), scaled, sb.Min, draw.Src)
	iconCache.Store(key, mask)
	return mask
}

// drawIcon 以主题色绘制图标（居中）
func drawIcon(c *gg.Context, name string, cx, cy, size float64, col color.RGBA) {
	n := int(size + 0.5)
	mask := iconAlpha(name, n)
	if mask == nil {
		return
	}
	rect := image.Rect(int(cx-size/2+0.5), int(cy-size/2+0.5),
		int(cx+size/2+0.5), int(cy+size/2+0.5))
	solid := image.NewUniform(color.NRGBA{R: col.R, G: col.G, B: col.B, A: col.A})
	draw.DrawMask(c.Image().(*image.RGBA), rect, solid, image.Point{}, mask, image.Point{}, draw.Over)
}

// drawIconCircle 半透明圆形按钮底
func drawIconCircle(c *gg.Context, cx, cy, r float64, col color.RGBA) {
	setColor(c, col)
	c.DrawCircle(cx, cy, r)
	c.Fill()
}

// drawMoreDots 更多：横向三点
func drawMoreDots(c *gg.Context, cx, cy float64, col color.RGBA) {
	setColor(c, col)
	for i := -1; i <= 1; i++ {
		c.DrawCircle(cx+float64(i)*5.5, cy, 1.8)
		c.Fill()
	}
}

// === 歌词逐字渲染 ===

// lineMain 行主歌词（不含翻译）
func lineMain(l *lyricLine) string {
	var b strings.Builder
	for _, w := range l.Words {
		b.WriteString(w.Word)
	}
	return b.String()
}

// spanAlpha [start,end] 时间区间内 position 的点亮程度 0(未唱)..1(已唱)
func spanAlpha(start, end, position int64) float64 {
	if end <= start {
		if position >= start {
			return 1
		}
		return 0
	}
	if position >= end {
		return 1
	}
	if position <= start {
		return 0
	}
	return float64(position-start) / float64(end-start)
}

// karaokeAlphas 计算行内每个 rune 的点亮程度 0..1。词级时间戳可用时按词
// 精确定位；缺失或与主歌词 rune 数错位时回退为行内字符匀速近似。
func karaokeAlphas(l *lyricLine, runes []rune, positionMs int64) []float64 {
	total := len(runes)
	alphas := make([]float64, total)
	wordTimed := len(l.Words) >= 2
	if wordTimed {
		hasTime := false
		for _, w := range l.Words {
			if w.StartTime > 0 || w.EndTime > 0 {
				hasTime = true
				break
			}
		}
		wordTimed = hasTime
	}
	if wordTimed {
		idx := 0
		ok := true
		for _, w := range l.Words {
			a := spanAlpha(w.StartTime, w.EndTime, positionMs)
			for range w.Word {
				if idx >= total {
					ok = false
					break
				}
				alphas[idx] = a
				idx++
			}
			if !ok {
				break
			}
		}
		if ok && idx == total {
			return alphas
		}
		for i := range alphas {
			alphas[i] = 0
		}
	}
	prog := 1.0
	if l.EndTime > l.StartTime {
		prog = clampF64(float64(positionMs-l.StartTime)/float64(l.EndTime-l.StartTime), 0, 1)
	}
	for i := 0; i < total; i++ {
		lo := float64(i) / float64(total)
		hi := float64(i+1) / float64(total)
		switch {
		case prog >= hi:
			alphas[i] = 1
		case prog > lo:
			alphas[i] = (prog - lo) / (hi - lo)
		}
	}
	return alphas
}

func clampF64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// drawKaraokeLine 逐字点亮当前歌词行：整行暗色描边底，主体逐 rune 按进度着色
func drawKaraokeLine(c *gg.Context, l *lyricLine, positionMs int64, fontPath string, size, x, y, maxW float64, ui color.RGBA) {
	loadFont(c, fontPath, size)
	runes := []rune(lineMain(l))
	if len(runes) == 0 {
		return
	}
	alphas := karaokeAlphas(l, runes, positionMs)
	main := string(runes)
	if tw, _ := c.MeasureString(main); tw > maxW {
		lo, hi := 0, len(runes)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if w, _ := c.MeasureString(string(runes[:mid]) + "..."); w <= maxW {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		runes = runes[:lo]
		alphas = alphas[:lo]
		main = string(runes) + "..."
	}
	c.SetRGBA255(15, 16, 24, 90)
	for _, d := range [...][2]float64{
		{-1, 0}, {1, 0}, {0, -1}, {0, 1},
		{-0.71, -0.71}, {0.71, -0.71}, {-0.71, 0.71}, {0.71, 0.71},
	} {
		c.DrawString(main, x+d[0], y+d[1])
	}
	cx := x
	for i, r := range runes {
		s := string(r)
		a := 150 + int(math.Round(alphas[i]*105))
		setColor(c, withAlpha(ui, uint8(a)))
		c.DrawString(s, cx, y)
		if w, _ := c.MeasureString(s); w > 0 {
			cx += w
		}
	}
}

// === 通用绘制工具 ===

// drawPlainText 无描边文字
func drawPlainText(c *gg.Context, text, fontPath string, size, x, y float64, col color.RGBA) {
	loadFont(c, fontPath, size)
	setColor(c, col)
	c.DrawString(text, x, y)
}

// drawCoverPlaceholder 无封面占位：深色圆角底 + 矢量音符（纯填充）
func drawCoverPlaceholder(c *gg.Context, x, y, size int, radius float64) {
	c.SetRGBA255(52, 58, 82, 255)
	c.DrawRoundedRectangle(float64(x), float64(y), float64(size), float64(size), radius)
	c.Fill()
	cx, cy := float64(x)+float64(size)/2, float64(y)+float64(size)/2
	c.SetRGBA255(255, 255, 255, 220)
	c.DrawCircle(cx-17, cy+16, 9)
	c.Fill()
	c.DrawCircle(cx+15, cy+22, 9)
	c.Fill()
	c.DrawRectangle(cx-10, cy-20, 4.5, 36)
	c.Fill()
	c.DrawRectangle(cx+22, cy-14, 4.5, 36)
	c.Fill()
	c.MoveTo(cx-10, cy-24)
	c.LineTo(cx+26.5, cy-18)
	c.LineTo(cx+26.5, cy-10)
	c.LineTo(cx-10, cy-16)
	c.Fill()
}

// roundedAlphaMask 生成圆角方形 alpha 蒙版（圆角图片用 DrawMask，勿用 gg Clip）
func roundedAlphaMask(size int, radius float64) *image.Alpha {
	mc := gg.NewContext(size, size)
	mc.SetRGBA255(255, 255, 255, 255)
	mc.DrawRoundedRectangle(0, 0, float64(size), float64(size), radius)
	mc.Fill()
	m := image.NewAlpha(image.Rect(0, 0, size, size))
	draw.Draw(m, m.Rect, mc.Image(), image.Point{}, draw.Src)
	return m
}

// drawImageRounded 以圆角蒙版把 src 缩放到目标尺寸后绘制
func drawImageRounded(dst *image.RGBA, src image.Image, x, y, size int, radius float64) {
	scaled := imaging.Resize(src, size, size, imaging.Lanczos)
	rect := image.Rect(x, y, x+size, y+size)
	draw.DrawMask(dst, rect, scaled, image.Point{}, roundedAlphaMask(size, radius), image.Point{}, draw.Over)
}

// loadFont 加载字体，失败时回退到项目自带 GlowSans，避免文字整体消失
func loadFont(c *gg.Context, path string, size float64) {
	if err := c.LoadFontFace(path, size); err == nil {
		return
	}
	fallback := "data/Font/regular.ttf"
	if strings.Contains(path, "bold") {
		fallback = "data/Font/GlowSansSC-Normal-ExtraBold.ttf"
	}
	if err := c.LoadFontFace(fallback, size); err != nil {
		logrus.Warnf("[splayer] 加载字体失败 %s: %v", path, err)
	}
}

// ellipsizeByWidth 按像素宽度截断文本（rune 安全），超宽以 "..." 结尾
func ellipsizeByWidth(c *gg.Context, text, fontPath string, size, maxW float64) string {
	loadFont(c, fontPath, size)
	if tw, _ := c.MeasureString(text); tw <= maxW {
		return text
	}
	const ell = "..."
	runes := []rune(text)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if w, _ := c.MeasureString(string(runes[:mid]) + ell); w <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + ell
}
