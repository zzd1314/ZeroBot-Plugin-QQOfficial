package wordcloud

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/FloatTech/gg"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// 画布与版面常量：1200x800 横版，顶部留标题区、底部留页脚区
const (
	imgW      = 1200
	imgH      = 800
	marginX   = 30
	usableTop = 112
	usableBot = imgH - 60
	maxSize   = 104.0
	minSize   = 30.0
	blurSigma = 14.0
)

const (
	titleFontPath = "data/Font/GlowSansSC-Normal-ExtraBold.ttf"
	textFontPath  = "data/Font/regular-bold.ttf"
)

// fontCollection 全量解析一次字体集合（GlowSans 约 11MB，opentype.ParseCollection
// 数十毫秒），之后按字号用 NewFace 低成本生成 Face，避免逐词 ParseFontFace
// 反复解析整个文件。
type fontCollection struct {
	coll *opentype.Collection
}

func loadFontCollection(path string) (*fontCollection, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := opentype.ParseCollection(b)
	if err != nil {
		return nil, err
	}
	return &fontCollection{coll: c}, nil
}

func (fc *fontCollection) face(size float64) (font.Face, error) {
	f, err := fc.coll.Font(0)
	if err != nil {
		return nil, err
	}
	return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 96})
}

var (
	fontOnce    sync.Once
	glowFont    *fontCollection // 词与标题（ExtraBold）
	boldFont    *fontCollection // 副标题与页脚（regular-bold）
	fontInitErr error
)

func getFonts() (glow, bold *fontCollection, err error) {
	fontOnce.Do(func() {
		glowFont, fontInitErr = loadFontCollection(titleFontPath)
		if fontInitErr != nil {
			return
		}
		boldFont, fontInitErr = loadFontCollection(textFontPath)
	})
	return glowFont, boldFont, fontInitErr
}

// palette 配色方案：背景竖向渐变 + bokeh 圆斑（模糊后成柔光），词色轮转
type palette struct {
	name       string
	bgTop      color.RGBA
	bgBot      color.RGBA
	bokeh      []color.RGBA
	wordColors []color.RGBA
	scrim      color.RGBA // 模糊背景上的整版罩色，保证文字对比度
	titleColor color.RGBA
	subColor   color.RGBA
}

var palettes = []palette{
	{
		name:  "霞光",
		bgTop: color.RGBA{R: 0xFF, G: 0xF3, B: 0xE0, A: 0xFF},
		bgBot: color.RGBA{R: 0xFF, G: 0xD9, B: 0xBE, A: 0xFF},
		bokeh: []color.RGBA{
			{R: 0xFF, G: 0x8C, B: 0x69, A: 0x70}, {R: 0xFF, G: 0xB3, B: 0x47, A: 0x70},
			{R: 0xFF, G: 0x6F, B: 0x91, A: 0x70}, {R: 0xF4, G: 0xA2, B: 0x62, A: 0x70},
		},
		wordColors: []color.RGBA{
			{R: 0xD6, G: 0x28, B: 0x28, A: 0xFF}, {R: 0xE7, G: 0x6F, B: 0x51, A: 0xFF},
			{R: 0x9D, G: 0x4E, B: 0xDD, A: 0xFF}, {R: 0x2A, G: 0x9D, B: 0x8F, A: 0xFF},
			{R: 0xE9, G: 0x4F, B: 0x64, A: 0xFF}, {R: 0x5F, G: 0x0F, B: 0x40, A: 0xFF},
		},
		scrim:      color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0x26},
		titleColor: color.RGBA{R: 0x6A, G: 0x2C, B: 0x14, A: 0xE6},
		subColor:   color.RGBA{R: 0x6A, G: 0x2C, B: 0x14, A: 0x96},
	},
	{
		name:  "深空",
		bgTop: color.RGBA{R: 0x0F, G: 0x20, B: 0x27, A: 0xFF},
		bgBot: color.RGBA{R: 0x20, G: 0x3A, B: 0x43, A: 0xFF},
		bokeh: []color.RGBA{
			{R: 0x2C, G: 0x53, B: 0x64, A: 0xA0}, {R: 0x4C, G: 0xA1, B: 0xAF, A: 0x8C},
			{R: 0x1B, G: 0x49, B: 0x65, A: 0xA0}, {R: 0x5B, G: 0xC0, B: 0xEB, A: 0x64},
		},
		wordColors: []color.RGBA{
			{R: 0x7A, G: 0xE7, B: 0xC7, A: 0xFF}, {R: 0xFF, G: 0xD1, B: 0x66, A: 0xFF},
			{R: 0xEF, G: 0x47, B: 0x6F, A: 0xFF}, {R: 0x83, G: 0xE0, B: 0xFF, A: 0xFF},
			{R: 0xC3, G: 0xF5, B: 0x84, A: 0xFF}, {R: 0xF4, G: 0xA4, B: 0xFF, A: 0xFF},
		},
		scrim:      color.RGBA{R: 0x00, G: 0x00, B: 0x00, A: 0x20},
		titleColor: color.RGBA{R: 0xE0, G: 0xFB, B: 0xFC, A: 0xE6},
		subColor:   color.RGBA{R: 0xE0, G: 0xFB, B: 0xFC, A: 0x8C},
	},
	{
		name:  "薄荷",
		bgTop: color.RGBA{R: 0xEA, G: 0xFB, B: 0xF1, A: 0xFF},
		bgBot: color.RGBA{R: 0xC9, G: 0xF2, B: 0xDB, A: 0xFF},
		bokeh: []color.RGBA{
			{R: 0x52, G: 0xB7, B: 0x88, A: 0x70}, {R: 0x95, G: 0xD5, B: 0xB2, A: 0x78},
			{R: 0x74, G: 0xC6, B: 0x9D, A: 0x70}, {R: 0xB7, G: 0xE4, B: 0xC7, A: 0x78},
		},
		wordColors: []color.RGBA{
			{R: 0x1B, G: 0x43, B: 0x32, A: 0xFF}, {R: 0x2D, G: 0x6A, B: 0x4F, A: 0xFF},
			{R: 0x40, G: 0x91, B: 0x6C, A: 0xFF}, {R: 0xD8, G: 0x11, B: 0x59, A: 0xFF},
			{R: 0x48, G: 0x9F, B: 0xB5, A: 0xFF}, {R: 0x6A, G: 0x01, B: 0x36, A: 0xFF},
		},
		scrim:      color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0x26},
		titleColor: color.RGBA{R: 0x1B, G: 0x43, B: 0x32, A: 0xE6},
		subColor:   color.RGBA{R: 0x1B, G: 0x43, B: 0x32, A: 0x96},
	},
	{
		name:  "暮色",
		bgTop: color.RGBA{R: 0x1A, G: 0x1A, B: 0x2E, A: 0xFF},
		bgBot: color.RGBA{R: 0x3D, G: 0x2C, B: 0x5A, A: 0xFF},
		bokeh: []color.RGBA{
			{R: 0x7B, G: 0x2C, B: 0xBF, A: 0x8C}, {R: 0xC7, G: 0x7D, B: 0xFF, A: 0x78},
			{R: 0x9D, G: 0x4E, B: 0xDD, A: 0x8C}, {R: 0xFF, G: 0x6F, B: 0x91, A: 0x5A},
		},
		wordColors: []color.RGBA{
			{R: 0xFF, G: 0x9E, B: 0xDB, A: 0xFF}, {R: 0xFF, G: 0xD6, B: 0xA5, A: 0xFF},
			{R: 0xA0, G: 0xE7, B: 0xFF, A: 0xFF}, {R: 0xF7, G: 0x25, B: 0x85, A: 0xFF},
			{R: 0xB5, G: 0xE4, B: 0x8C, A: 0xFF}, {R: 0x9B, G: 0xF6, B: 0xFF, A: 0xFF},
		},
		scrim:      color.RGBA{R: 0x00, G: 0x00, B: 0x00, A: 0x20},
		titleColor: color.RGBA{R: 0xFD, G: 0xF6, B: 0xFF, A: 0xE6},
		subColor:   color.RGBA{R: 0xFD, G: 0xF6, B: 0xFF, A: 0x8C},
	},
}

// placedWord 已完成布局的词：中心点 + 字号 + 实测包围盒
type placedWord struct {
	freqPair
	size   float64
	cx, cy float64
	w, h   float64
}

// fillCircleSoft 手工光栅化半透明软边圆，在预乘 RGBA 上做 src-over 混合。
// 背景须为不透明（词云底图恒为 255）。
func fillCircleSoft(dst *image.RGBA, cx, cy, r float64, col color.RGBA) {
	crf := float64(col.R) / 255
	cgf := float64(col.G) / 255
	cbf := float64(col.B) / 255
	caf := float64(col.A) / 255
	x0, y0 := int(math.Floor(cx-r))-1, int(math.Floor(cy-r))-1
	x1, y1 := int(math.Ceil(cx+r))+1, int(math.Ceil(cy+r))+1
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()
	for py := y0; py <= y1; py++ {
		if py < 0 || py >= h {
			continue
		}
		for px := x0; px <= x1; px++ {
			if px < 0 || px >= w {
				continue
			}
			d := math.Hypot(float64(px)+0.5-cx, float64(py)+0.5-cy)
			cov := math.Min(1, math.Max(0, r-d+0.5)) // 1px 软边抗锯齿
			if cov <= 0 {
				continue
			}
			a := caf * cov
			i := py*dst.Stride + px*4
			dst.Pix[i] = uint8(float64(dst.Pix[i])*(1-a) + crf*255*a)
			dst.Pix[i+1] = uint8(float64(dst.Pix[i+1])*(1-a) + cgf*255*a)
			dst.Pix[i+2] = uint8(float64(dst.Pix[i+2])*(1-a) + cbf*255*a)
		}
	}
}

type rect struct{ x0, y0, w, h float64 }

func (r rect) intersects(o rect) bool {
	const gap = 4 // 词间距
	return r.x0-gap < o.x0+o.w && o.x0-gap < r.x0+r.w &&
		r.y0-gap < o.y0+o.h && o.y0-gap < r.y0+r.h
}

func overlapsAny(placed []placedWord, r rect) bool {
	for i := range placed {
		ri := rect{placed[i].cx - placed[i].w/2, placed[i].cy - placed[i].h/2, placed[i].w, placed[i].h}
		if ri.intersects(r) {
			return true
		}
	}
	return false
}

// layoutWords 阿基米德螺旋放置 + 矩形碰撞检测。字号按 sqrt(词频) 插值，
// 放不下的词逐级缩号重试，仍失败则跳过。rng 由调用方注入保证可复现。
func layoutWords(c *gg.Context, words []freqPair, fc *fontCollection, rng *rand.Rand) []placedWord {
	if len(words) == 0 {
		return nil
	}
	cmax := words[0].Count
	cmin := words[len(words)-1].Count
	sizeFor := func(cnt int) float64 {
		if cmax == cmin {
			return (maxSize + minSize) / 2
		}
		lo, hi := math.Sqrt(float64(cmin)), math.Sqrt(float64(cmax))
		return minSize + (maxSize-minSize)*(math.Sqrt(float64(cnt))-lo)/(hi-lo)
	}
	// 密度自适应：按词包围盒总面积整体缩号，目标覆盖率 ≤45%（词云常规密度，
	// 超出会导致尾部词放不下）；词少时允许放大到 1.15 倍填补版面
	usable := float64(imgW-2*marginX) * float64(usableBot-usableTop)
	total := 0.0
	for i := range words {
		sz := sizeFor(words[i].Count)
		total += float64(len([]rune(words[i].Word))) * sz * sz * 1.18
	}
	scale := 1.0
	if total > 0 {
		scale = math.Sqrt(0.45 * usable / total)
		if scale > 1.15 {
			scale = 1.15
		}
	}
	const pad = 6
	placed := make([]placedWord, 0, len(words))
	for _, w := range words {
		size := sizeFor(w.Count) * scale
		if size < 18 {
			size = 18
		}
		if size > 110 {
			size = 110
		}
		ok := false
		for shrink := 0; shrink < 6 && !ok; shrink++ {
			sz := size * math.Pow(0.85, float64(shrink))
			face, err := fc.face(sz)
			if err != nil {
				break
			}
			c.SetFontFace(face)
			tw, th := c.MeasureString(w.Word)
			rw, rh := tw+2*pad, th+2*pad
			if rw >= imgW-2*marginX {
				continue
			}
			a0 := rng.Float64() * 2 * math.Pi
			dir := 1.0
			if rng.Intn(2) == 0 {
				dir = -1
			}
			cx0 := marginX + rw/2 + rng.Float64()*(imgW-2*marginX-rw)
			cy0 := usableTop + rh/2 + rng.Float64()*(usableBot-usableTop-rh)
			for t := 0.0; t < 1400; t += 2 {
				x := cx0 + (16+0.85*t)*math.Cos(a0+dir*t*0.055)
				y := cy0 + (16+0.85*t)*math.Sin(a0+dir*t*0.055)*0.72
				if x-rw/2 < marginX || y-rh/2 < usableTop ||
					x+rw/2 > imgW-marginX || y+rh/2 > usableBot {
					continue
				}
				if !overlapsAny(placed, rect{x - rw/2, y - rh/2, rw, rh}) {
					placed = append(placed, placedWord{
						freqPair: w, size: sz, cx: x, cy: y, w: tw, h: th,
					})
					ok = true
					break
				}
			}
		}
		// 四次缩号仍放不下则丢弃该词
	}
	return placed
}

// gpuLabel 渲染来源标签（gpuaccel 故障降级后 GPUAvailable 翻转为 false）
func gpuLabel(gpuUsed bool) string {
	if gpuUsed {
		return "GPU加速"
	}
	return "CPU渲染"
}

// renderWordCloud 渲染词云并返回 JPEG 字节。
// blur 注入模糊算子：生产用 gpuaccel.Blur（GPU 失败自动回退 CPU），
// 测试可注入 imaging.Blur 走纯 CPU 以做性能对比。
func renderWordCloud(words []freqPair, groupName string, msgCount, paletteID int, seed int64,
	blur func(image.Image, float64) *image.NRGBA) (out []byte, gpuUsed bool, elapsed time.Duration, err error) {
	t0 := time.Now()
	defer func() { elapsed = time.Since(t0) }()

	glow, bold, ferr := getFonts()
	if ferr != nil {
		return nil, false, 0, fmt.Errorf("加载字体失败: %w", ferr)
	}
	if len(words) == 0 {
		return nil, false, 0, errors.New("词列表为空")
	}
	pal := &palettes[(paletteID-1)%len(palettes)]
	rng := rand.New(rand.NewSource(seed))

	// === 1. 背景：竖向渐变 + bokeh 圆斑 → GPU 高斯模糊 ===
	bg := gg.NewContext(imgW, imgH)
	for y := 0; y < imgH; y++ {
		t := float64(y) / imgH
		bg.SetColor(color.RGBA{
			R: uint8(int(pal.bgTop.R) + int(float64(int(pal.bgBot.R)-int(pal.bgTop.R))*t)),
			G: uint8(int(pal.bgTop.G) + int(float64(int(pal.bgBot.G)-int(pal.bgTop.G))*t)),
			B: uint8(int(pal.bgTop.B) + int(float64(int(pal.bgBot.B)-int(pal.bgTop.B))*t)),
			A: 0xFF,
		})
		bg.DrawRectangle(0, float64(y), imgW, 1)
		bg.Fill()
	}
	for i := 0; i < 14; i++ {
		// gg fork 的圆弧填充对半透明色会丢颜色写成黑色（探针实测，同 Stroke 的
		// 已知坑），bokeh 必须手工光栅化而不是 DrawCircle+Fill
		fillCircleSoft(bg.Image().(*image.RGBA),
			rng.Float64()*imgW, rng.Float64()*imgH, 40+rng.Float64()*130,
			pal.bokeh[rng.Intn(len(pal.bokeh))])
	}
	blurred := blur(bg.Image(), blurSigma)
	gpuUsed = gpuaccel.GPUAvailable()

	c := gg.NewContextForImage(blurred)
	c.SetColor(pal.scrim)
	c.DrawRectangle(0, 0, imgW, imgH)
	c.Fill()

	// === 2. 布局 ===
	placed := layoutWords(c, words, glow, rng)
	if len(placed) == 0 {
		return nil, gpuUsed, 0, errors.New("可用版面不足，未能放置任何词")
	}

	// === 3. 标题区 ===
	if tf, e := glow.face(40); e == nil {
		c.SetFontFace(tf)
		c.SetColor(pal.titleColor)
		c.DrawString("群聊词云", marginX+2, 60)
	}
	if sf, e := bold.face(20); e == nil {
		c.SetFontFace(sf)
		c.SetColor(pal.subColor)
		c.DrawStringAnchored("「"+ellipsizeRunes(groupName, 16)+"」 · "+strconv.Itoa(msgCount)+" 条消息 · "+time.Now().Format("2006-01-02"), marginX+2, 88, 0, 0.5)
	}

	// === 4. 词 ===
	for i := range placed {
		face, e := glow.face(placed[i].size)
		if e != nil {
			continue
		}
		c.SetFontFace(face)
		c.SetColor(pal.wordColors[i%len(pal.wordColors)])
		c.DrawStringAnchored(placed[i].Word, placed[i].cx, placed[i].cy, 0.5, 0.5)
	}

	// === 5. 页脚：资源占用情况（耗时 + 渲染来源 + 配色）===
	if ff, e := bold.face(17); e == nil {
		c.SetFontFace(ff)
		c.SetColor(pal.subColor)
		c.DrawStringAnchored(fmt.Sprintf("渲染 %dms · %s · 配色·%s", time.Since(t0).Milliseconds(), gpuLabel(gpuUsed), pal.name), imgW-marginX, imgH-28, 1, 0.5)
	}

	// === 6. 编码 JPEG ===
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, c.Image(), &jpeg.Options{Quality: 92}); err != nil {
		return nil, gpuUsed, 0, err
	}
	return buf.Bytes(), gpuUsed, time.Since(t0), nil
}

// ellipsizeRunes 按 rune 数截断（群名过长时保排版），rune 安全
func ellipsizeRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
