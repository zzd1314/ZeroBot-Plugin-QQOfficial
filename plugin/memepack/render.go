// render.go 查看表情包的编号缩略图汇总渲染。
// 布局随数量自适应分三档：≤20 张 4 列大图、≤60 张 6 列中图、更多时 8 列小图，
// 保证表情包数量增长后仍能单图清晰展示；编号始终标注在缩略图正下方。
package memepack

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"

	"github.com/FloatTech/gg"
	"github.com/disintegration/imaging"
)

const (
	fontTitle = "data/Font/GlowSansSC-Normal-ExtraBold.ttf"
	fontBody  = "data/Font/regular-bold.ttf"
)

// 配色（浅色主题，三视图共用）
var (
	colPageBg  = color.RGBA{0xF5, 0xF6, 0xF8, 255} // 页面底色
	colAccent  = color.RGBA{0x5B, 0x8D, 0xEF, 255} // 标题强调条
	colTitle   = color.RGBA{0x2B, 0x2F, 0x36, 255} // 标题文字
	colSub     = color.RGBA{0x8A, 0x90, 0x99, 255} // 副标题
	colBorder  = color.RGBA{0xDC, 0xE0, 0xE6, 255} // 缩略图描边
	colFoot    = color.RGBA{0x9A, 0xA1, 0xAB, 255} // 页脚
	colPhBg    = color.RGBA{0xED, 0xEF, 0xF2, 255} // 占位块底
	colPhFg    = color.RGBA{0xB4, 0xBA, 0xC3, 255} // 占位块问号
	colBadgeBg = color.RGBA{0xFF, 0xFF, 0xFF, 255} // 徽标白底
	colBadgeBd = color.RGBA{0xC9, 0xCF, 0xD6, 255} // 徽标描边
	colBadgeFg = color.RGBA{0x2B, 0x2F, 0x36, 255} // 徽标文字
)

// gridTier 布局档位参数
type gridTier struct {
	cols    int
	cell    int
	gap     int
	badgeH  int
	badgePt float64
	thumbR  float64
}

func pickTier(n int) gridTier {
	// 2x 超采样：文字与圆角在高分辨率画布上渲染，手机端缩显时更锐利
	switch {
	case n <= 20:
		return gridTier{cols: 4, cell: 400, gap: 32, badgeH: 56, badgePt: 40, thumbR: 28}
	case n <= 60:
		return gridTier{cols: 6, cell: 260, gap: 24, badgeH: 44, badgePt: 30, thumbR: 20}
	default:
		return gridTier{cols: 8, cell: 200, gap: 20, badgeH: 36, badgePt: 24, thumbR: 16}
	}
}

// roundedThumb 把图片等比缩放到 size×size 内（小图放大、大图缩小）并裁圆角
func roundedThumb(src image.Image, size int, radius float64) image.Image {
	return roundedThumbRect(src, size, size, radius)
}

// roundedThumbRect 等比缩放到 maxW×maxH 内（不失真、不裁切内容）并按实际尺寸裁圆角。
// 缩小用 Lanczos；放大（小源图）时插值易发糊，缩放后做锐化补偿保持锐利
func roundedThumbRect(src image.Image, maxW, maxH int, radius float64) image.Image {
	b := src.Bounds()
	bw, bh := b.Dx(), b.Dy()
	if bw <= 0 || bh <= 0 {
		return drawPlaceholder(maxW, radius)
	}
	scale := math.Min(float64(maxW)/float64(bw), float64(maxH)/float64(bh))
	nw, nh := int(float64(bw)*scale+0.5), int(float64(bh)*scale+0.5)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	fitted := imaging.Resize(src, nw, nh, imaging.Lanczos)
	if scale > 1.1 { // 放大场景：unsharp 补偿插值模糊
		fitted = imaging.Sharpen(fitted, 0.5)
	}
	c := gg.NewContext(nw, nh)
	c.DrawRoundedRectangle(0, 0, float64(nw), float64(nh), radius)
	c.Clip()
	c.DrawImage(fitted, 0, 0)
	return c.Image()
}

// drawSoftShadow 画柔和投影：由外到内多层低不透明度黑圆角矩形叠加，
// alpha 分量均合法（premultiplied 下 0 ≤ RGB），避开半透明白变黑的 fork 坑。
// 外扩步长按 2x 超采样画布设计
func drawSoftShadow(c *gg.Context, x, y, w, h, r float64) {
	for i := 3; i >= 1; i-- {
		g := float64(i) * 3 // 逐层外扩
		c.DrawRoundedRectangle(x-g, y-g, w+g*2, h+g*2, r+g)
		c.SetColor(color.RGBA{0, 0, 0, uint8(6 * i)}) // 18/12/6 由浓到淡
		c.Fill()
	}
}

// drawPlaceholder 画一个灰底问号占位块（图片解码失败时使用）
func drawPlaceholder(size int, radius float64) image.Image {
	c := gg.NewContext(size, size)
	c.DrawRoundedRectangle(0, 0, float64(size), float64(size), radius)
	c.SetColor(colPhBg)
	c.Fill()
	_ = c.LoadFontFace(fontBody, float64(size)*0.3)
	c.SetColor(colPhFg)
	c.DrawStringAnchored("?", float64(size)/2, float64(size)/2, 0.5, 0.5)
	return c.Image()
}

// renderGrid 渲染分类表情包汇总图
func renderGrid(cat string, items []memeItem) (image.Image, error) {
	if len(items) == 0 {
		return nil, errors.New("分类为空")
	}
	tier := pickTier(len(items))
	margin := 64
	headerH := 176
	footerH := tier.badgeH + 128 // 页脚与末行编号徽标保持间距
	rows := (len(items) + tier.cols - 1) / tier.cols
	rowH := tier.cell + tier.badgeH
	w := margin*2 + tier.cols*tier.cell + (tier.cols-1)*tier.gap
	h := margin + headerH + rows*rowH + (rows-1)*tier.gap + footerH

	c := gg.NewContext(w, h)
	// 背景
	c.SetColor(colPageBg)
	c.DrawRectangle(0, 0, float64(w), float64(h))
	c.Fill()

	// 标题区：左侧强调条 + 分类名 + 数量说明
	c.DrawRoundedRectangle(float64(margin), float64(margin+12), 12, 80, 6)
	c.SetColor(colAccent)
	c.Fill()
	if err := c.LoadFontFace(fontTitle, 68); err != nil {
		return nil, err
	}
	c.SetColor(colTitle)
	c.DrawString(cat+"表情包", float64(margin+36), float64(margin+28+56))
	if err := c.LoadFontFace(fontBody, 34); err != nil {
		return nil, err
	}
	c.SetColor(colSub)
	c.DrawString(fmt.Sprintf("共 %d 张 · 图下数字为唯一编号", len(items)), float64(margin+40), float64(margin+12+80+44))

	// 缩略图网格
	topY := margin + headerH
	for i, it := range items {
		row, col := i/tier.cols, i%tier.cols
		x := margin + col*(tier.cell+tier.gap)
		y := topY + row*(rowH+tier.gap)

		src, err := loadImageFile(it.Path)
		var thumb image.Image
		if err != nil {
			thumb = drawPlaceholder(tier.cell, tier.thumbR)
		} else {
			thumb = roundedThumb(src, tier.cell, tier.thumbR)
		}
		// 柔和投影 + 描边（gg fork 的 Stroke 对圆角存在忽略颜色的坑，描边用底层 2px 填色圆角矩形实现）
		drawSoftShadow(c, float64(x), float64(y), float64(tier.cell), float64(tier.cell), tier.thumbR)
		c.DrawRoundedRectangle(float64(x)-2, float64(y)-2, float64(tier.cell)+4, float64(tier.cell)+4, tier.thumbR+2)
		c.SetColor(colBorder)
		c.Fill()
		c.DrawImage(thumb, x, y)

		// 编号徽标（白底描边 pill，与列表视图同款）
		if err := c.LoadFontFace(fontBody, tier.badgePt); err != nil {
			return nil, err
		}
		label := fmt.Sprintf("%d", it.Num)
		tw, _ := c.MeasureString(label)
		pw, ph := tw+36, float64(tier.badgeH)
		px := float64(x) + (float64(tier.cell)-pw)/2
		py := float64(y+tier.cell) + 8
		c.DrawRoundedRectangle(px, py, pw, ph, ph/2)
		c.SetColor(colBadgeBd)
		c.Fill()
		c.DrawRoundedRectangle(px+2, py+2, pw-4, ph-4, (ph-4)/2)
		c.SetColor(colBadgeBg)
		c.Fill()
		c.SetColor(colBadgeFg)
		c.DrawStringAnchored(label, px+pw/2, py+ph/2, 0.5, 0.5)
	}

	// 页脚说明
	if err := c.LoadFontFace(fontBody, 30); err != nil {
		return nil, err
	}
	c.SetColor(colFoot)
	c.DrawString("编号即表情包唯一标识，可用于后续删除 / 排序等操作", float64(margin+4), float64(h-margin-28))
	return c.Image(), nil
}

// loadImageFile 读取并解码单个表情包文件（动图取第一帧）
func loadImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return img, nil
}
