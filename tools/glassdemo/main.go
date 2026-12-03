// glassdemo 液态玻璃效果测试渲染器（iOS Liquid Glass 原理实现）
// 核心特征：凸透镜放大(magnification) + 重度磨砂 + 边缘折射 + 色散 + 轮廓光 + 奶白洗白
// 运行: go run ./tools/glassdemo   → 输出 glass_demo.png 到项目根目录
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"

	"github.com/FloatTech/gg"
	"github.com/disintegration/imaging"
)

// ============ 工具函数 ============

func smoothstep(a, b, t float64) float64 {
	x := (t - a) / (b - a)
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x * x * (3 - 2*x)
}

func clampf(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ============ 液态玻璃参数 ============

type liquidGlassParams struct {
	Blur       float64 // 背景模糊半径（磨砂强度，目标风格需要 18-28）
	Magnify    float64 // 凸透镜放大倍率（1.15-1.4，核心特征）
	Refraction float64 // 边缘折射强度（像素）
	Dispersion float64 // 色散强度（0-1），RGB 通道分离
	RimAlpha   uint8   // 顶部轮廓光
	BottomDark uint8   // 底部内阴影
	Tint       color.RGBA
	TintAlpha  uint8   // 奶白洗白强度（目标风格 45-65）
	Saturate   float64 // 饱和度提升（目标风格 1.25-1.4）
	TopLight   uint8   // 顶部高光带
	Shadow     bool
	Brightness float64
}

// ============ 液态玻璃渲染 ============

// renderLiquidCard 渲染液态玻璃卡片：
// 凸透镜放大(全卡) → 边缘折射(附加) → RGB 色散 → 轮廓光 → 亮度/饱和 → 奶白洗白
func renderLiquidCard(bg *image.RGBA, card image.Rectangle, p liquidGlassParams) *image.RGBA {
	w := card.Dx()
	h := card.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	bw := float64(w)
	bh := float64(h)
	cx := bw / 2
	cy := bh / 2
	aspect := bh / bw

	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			// 卡片内坐标 → 归一化 UV [-0.5, 0.5]
			uvx := float64(px)/bw - 0.5
			uvy := float64(py)/bh - 0.5

			// 圆角矩形 alpha（像素空间）：内部全不透明，仅最外 1.5px 渐隐
			hw := bw / 2
			hh := bh / 2
			qx := math.Abs(float64(px)+0.5-hw) - (hw - 18)
			qy := math.Abs(float64(py)+0.5-hh) - (hh - 18)
			dEdge := math.Min(math.Max(qx, qy), 0) + math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) - 18
			alphaF := smoothstep(1.5, -0.5, dEdge)
			if alphaF <= 0 {
				out.Set(px, py, color.RGBA{0, 0, 0, 0})
				continue
			}

			// === 1. 凸透镜放大（核心）：采样区缩小 = 背景被放大 ===
			sx := (float64(px)-cx)/p.Magnify + cx
			sy := (float64(py)-cy)/p.Magnify + cy

			// === 2. 边缘折射（附加，指向中心把边缘背景"压"进来）===
			nx := uvx / 0.46
			ny := uvy / 0.46
			dist := math.Hypot(nx, ny)
			strength := smoothstep(0.3, 1.0, dist)
			dirx, diry := 0.0, 0.0
			if dist > 1e-6 {
				dirx = -nx / dist
				diry = -ny / dist
			}
			dx := dirx * strength * p.Refraction
			dy := diry * strength * p.Refraction * aspect * 1.2
			sx += dx
			sy += dy

			// === 3. RGB 色散：R 前移，B 后移 ===
			ab := p.Dispersion
			r := float64(sampleBilinear(bg, card, sx+dx*ab, sy+dy*ab).R)
			g := float64(sampleBilinear(bg, card, sx, sy).G)
			b := float64(sampleBilinear(bg, card, sx-dx*ab, sy-dy*ab).B)

			// === 4. 轮廓光：上半白高光 ===
			rim := smoothstep(0.45, 0.95, strength)
			topFactor := clampf(0.5-uvy, 0, 1)
			rimTop := rim * topFactor
			wr := float64(p.RimAlpha) / 255.0
			r = float64(r)*(1-rimTop*wr) + 255*rimTop*wr
			g = float64(g)*(1-rimTop*wr) + 255*rimTop*wr
			b = float64(b)*(1-rimTop*wr) + 255*rimTop*wr

			// === 5. 底部内阴影（玻璃厚度）===
			botFactor := clampf(uvy-0.05, 0, 1) * 1.3
			bd := float64(p.BottomDark) / 255.0
			r *= 1 - botFactor*bd
			g *= 1 - botFactor*bd
			b *= 1 - botFactor*bd

			// === 6. 亮度 + 饱和度 ===
			r *= p.Brightness
			g *= p.Brightness
			b *= p.Brightness
			gray := 0.2126*r + 0.7152*g + 0.0722*b
			r = gray + (r-gray)*p.Saturate
			g = gray + (g-gray)*p.Saturate
			b = gray + (b-gray)*p.Saturate

			// === 7. 奶白洗白（液态玻璃的 milk 质感）===
			a := float64(p.TintAlpha) / 255.0
			r = r*(1-a) + float64(p.Tint.R)*a
			g = g*(1-a) + float64(p.Tint.G)*a
			b = b*(1-a) + float64(p.Tint.B)*a

			out.Set(px, py, color.RGBA{
				R: uint8(clampf(r, 0, 255) + 0.5),
				G: uint8(clampf(g, 0, 255) + 0.5),
				B: uint8(clampf(b, 0, 255) + 0.5),
				A: uint8(255 * alphaF),
			})
		}
	}
	return out
}

// sampleBilinear 双线性插值采样（bg 为全局背景坐标）
func sampleBilinear(bg *image.RGBA, card image.Rectangle, sx, sy float64) color.RGBA {
	gx := sx + float64(card.Min.X)
	gy := sy + float64(card.Min.Y)
	x0 := int(math.Floor(gx))
	y0 := int(math.Floor(gy))
	tx := gx - float64(x0)
	ty := gy - float64(y0)

	x1, y1 := x0+1, y0+1
	W := bg.Bounds().Dx()
	H := bg.Bounds().Dy()
	clamp := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	x0 = clamp(x0, 0, W-1)
	x1 = clamp(x1, 0, W-1)
	y0 = clamp(y0, 0, H-1)
	y1 = clamp(y1, 0, H-1)

	c00 := bg.At(x0, y0).(color.RGBA)
	c10 := bg.At(x1, y0).(color.RGBA)
	c01 := bg.At(x0, y1).(color.RGBA)
	c11 := bg.At(x1, y1).(color.RGBA)

	lerp := func(a, b, t float64) float64 { return a + (b-a)*t }
	rr := lerp(lerp(float64(c00.R), float64(c10.R), tx), lerp(float64(c01.R), float64(c11.R), tx), ty)
	gg2 := lerp(lerp(float64(c00.G), float64(c10.G), tx), lerp(float64(c01.G), float64(c11.G), tx), ty)
	bb := lerp(lerp(float64(c00.B), float64(c10.B), tx), lerp(float64(c01.B), float64(c11.B), tx), ty)
	return color.RGBA{R: uint8(rr + 0.5), G: uint8(gg2 + 0.5), B: uint8(bb + 0.5), A: 255}
}

// loadAnimeBG 从 data/aifalse 加载一张真实背景图并缩放铺满画布
func loadAnimeBG(W, H int) *image.RGBA {
	files, _ := filepath.Glob("data/aifalse/*.jpg")
	pngs, _ := filepath.Glob("data/aifalse/*.png")
	files = append(files, pngs...)
	sort.Strings(files)
	if len(files) == 0 {
		return nil
	}
	src, err := imaging.Open(files[0], imaging.AutoOrientation(true))
	if err != nil {
		return nil
	}
	// cover 铺满
	scale := math.Max(float64(W)/float64(src.Bounds().Dx()), float64(H)/float64(src.Bounds().Dy()))
	nw := int(float64(src.Bounds().Dx()) * scale)
	nh := int(float64(src.Bounds().Dy()) * scale)
	resized := imaging.Resize(src, nw, nh, imaging.Linear)
	// 居中裁剪
	offX := (nw - W) / 2
	offY := (nh - H) / 2
	if offX < 0 {
		offX = 0
	}
	if offY < 0 {
		offY = 0
	}
	crop := imaging.Crop(resized, image.Rect(offX, offY, offX+W, offY+H))
	return toRGBA(crop)
}

// ============ 主程序：模拟服务列表布局 ============

func main() {
	const W, H = 900, 760

	// 1. 真实动漫背景
	img := loadAnimeBG(W, H)
	if img == nil {
		fmt.Println("未找到 data/aifalse 背景图")
		return
	}

	// 2. 轻度压暗背景（保持外面可见）
	base := gg.NewContext(W, H)
	base.DrawImage(img, 0, 0)
	base.SetColor(color.RGBA{20, 20, 40, 60})
	base.DrawRectangle(0, 0, W, H)
	base.Fill()
	img = toRGBA(base.Image())

	// 3. 模拟服务列表：header + 2列x3行小卡片
	// 三个参数方案各渲染一列对比
	variants := []struct {
		name string
		p    liquidGlassParams
	}{
		{
			// V1: 接近目标图（强放大 + 重磨砂 + 奶白）
			name: "V1 放大1.3+磨砂30",
			p: liquidGlassParams{
				Blur: 30, Magnify: 1.3, Refraction: 14, Dispersion: 0.25,
				RimAlpha: 90, BottomDark: 40,
				Tint: color.RGBA{255, 255, 255, 255}, TintAlpha: 68,
				Saturate: 1.22, TopLight: 100, Shadow: true, Brightness: 1.08,
			},
		},
		{
			// V2: 更通透（放大稍小，洗白轻一点）
			name: "V2 放大1.22+磨砂26",
			p: liquidGlassParams{
				Blur: 26, Magnify: 1.22, Refraction: 12, Dispersion: 0.22,
				RimAlpha: 85, BottomDark: 36,
				Tint: color.RGBA{255, 255, 255, 255}, TintAlpha: 58,
				Saturate: 1.18, TopLight: 90, Shadow: true, Brightness: 1.06,
			},
		},
		{
			// V3: 更厚重（放大更大 + 洗白更重）
			name: "V3 放大1.4+磨砂34",
			p: liquidGlassParams{
				Blur: 34, Magnify: 1.4, Refraction: 18, Dispersion: 0.3,
				RimAlpha: 95, BottomDark: 44,
				Tint: color.RGBA{255, 252, 253, 255}, TintAlpha: 76,
				Saturate: 1.25, TopLight: 110, Shadow: true, Brightness: 1.1,
			},
		},
	}

	// 每个方案画一块 900x760 画布，横向拼接
	nVariants := len(variants)
	vw := W
	totalW := vw * nVariants
	final := gg.NewContext(totalW, H)

	for vi, v := range variants {
		canvas := gg.NewContext(W, H)
		canvas.DrawImage(img, 0, 0)

		// 背景模糊（每个方案自己的模糊半径）
		bgBlur := toRGBA(imaging.Blur(img, v.p.Blur))

		// === header 卡 ===
		hx, hy, hw, hh := 40, 40, W-80, 200
		drawCard(canvas, bgBlur, hx, hy, hw, hh, v.p)

		// header 文字
		canvas.SetColor(color.RGBA{255, 255, 255, 245})
		canvas.LoadFontFace("data/Font/GlowSansSC-Normal-ExtraBold.ttf", 44)
		canvas.DrawString("ZeroBot-Plugin", float64(hx+24), float64(hy+56))
		canvas.LoadFontFace("data/Font/regular-bold.ttf", 19)
		canvas.DrawString("OneBot + ZeroBot + Golang", float64(hx+24), float64(hy+92))
		canvas.DrawString("v1.10.22 · FloatTech", float64(hx+24), float64(hy+122))

		// === 2列x3行插件卡片 ===
		cards := []struct{ name, brief string }{
			{"job", "定时指令触发器"}, {"chat", "基础反应"},
			{"chatcount", "聊天时长统计"}, {"sleepmanage", "睡眠小助手"},
			{"atri", "atri人格文本回复"}, {"manager", "群管插件"},
		}
		cw := (W - 80 - 20) / 2
		ch := 90
		for ci, card := range cards {
			col := ci % 2
			row := ci / 2
			x := 40 + col*(cw+20)
			y := 40 + hh + 20 + row*(ch+18)
			drawCard(canvas, bgBlur, x, y, cw, ch, v.p)

			// 状态色条
			canvas.SetRGBA255(136, 178, 0, 255)
			canvas.DrawRoundedRectangle(float64(x)+6, float64(y+14), 5, float64(ch-28), 2)
			canvas.Fill()

			// 文字
			canvas.SetColor(color.RGBA{255, 255, 255, 250})
			canvas.LoadFontFace("data/Font/GlowSansSC-Normal-ExtraBold.ttf", 21)
			canvas.DrawString(card.name, float64(x+22), float64(y+38))
			canvas.SetColor(color.RGBA{255, 255, 255, 200})
			canvas.LoadFontFace("data/Font/regular-bold.ttf", 14)
			canvas.DrawString(card.brief, float64(x+22), float64(y+64))
		}

		// 方案标签
		canvas.SetRGBA255(0, 0, 0, 160)
		canvas.DrawRectangle(float64(vi*vw), 0, 180, 34)
		canvas.Fill()
		canvas.SetColor(color.RGBA{255, 255, 255, 255})
		canvas.LoadFontFace("data/Font/regular-bold.ttf", 18)
		canvas.DrawString(v.name, float64(vi*vw+10), 24)

		final.DrawImage(canvas.Image(), vi*vw, 0)
	}

	// 4. 保存
	outPath := "glass_demo.png"
	f, err := os.Create(outPath)
	if err != nil {
		fmt.Println("创建文件失败:", err)
		return
	}
	defer f.Close()
	if err := png.Encode(f, final.Image()); err != nil {
		fmt.Println("编码 PNG 失败:", err)
		return
	}
	fmt.Println("已输出:", outPath)
}

// drawCard 画一张液态玻璃卡（高斯模糊阴影→玻璃→高光→描边）
func drawCard(c *gg.Context, bgBlur *image.RGBA, x, y, w, h int, p liquidGlassParams) {
	radius := 18.0

	// 高斯模糊阴影（干净无角部残影）
	const pad = 24
	sc := gg.NewContext(w+pad*2, h+pad*2)
	sc.SetColor(color.RGBA{R: 15, G: 15, B: 35, A: 95})
	sc.DrawRoundedRectangle(pad, pad, float64(w), float64(h), radius)
	sc.Fill()
	shadow := toRGBA(imaging.Blur(sc.Image(), 9))
	c.DrawImage(shadow, x-pad+4, y-pad+7)

	// 液态玻璃底
	glass := renderLiquidCard(bgBlur, image.Rect(x, y, x+w, y+h), p)
	c.DrawImage(glass, x, y)

	// 圆角裁剪高光（避免高光溢出直角）
	c.DrawRoundedRectangle(float64(x), float64(y), float64(w), float64(h), radius)
	c.Clip()
	// 顶部高光带
	hl := gg.NewLinearGradient(0, float64(y), 0, float64(y)+float64(h)*0.45)
	hl.AddColorStop(0, color.RGBA{R: 255, G: 255, B: 255, A: p.TopLight})
	hl.AddColorStop(0.5, color.RGBA{R: 255, G: 255, B: 255, A: uint8(int(p.TopLight) / 3)})
	hl.AddColorStop(1, color.RGBA{R: 255, G: 255, B: 255, A: 0})
	c.SetFillStyle(hl)
	c.DrawRectangle(float64(x), float64(y), float64(w), float64(h)*0.45)
	c.Fill()
	c.ResetClip()

	// 边缘细描边
	c.SetLineWidth(1.2)
	c.SetRGBA255(255, 255, 255, 65)
	c.DrawRoundedRectangle(float64(x)+0.5, float64(y)+0.5, float64(w)-1, float64(h)-1, radius)
	c.Stroke()
}

func toRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			dst.Set(x, y, src.At(x+b.Min.X, y+b.Min.Y))
		}
	}
	return dst
}
